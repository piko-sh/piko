// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package driven_disk

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"iter"
	"os"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/wal/wal_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// snapshotMagic is the magic bytes identifying a snapshot file. "PIKO" in ASCII.
	snapshotMagic uint32 = 0x50494B4F

	// snapshotVersion is the current version of the snapshot file format.
	snapshotVersion uint8 = 1

	// snapshotHeaderSize is the size of the snapshot header in bytes. Layout: Magic(4) +
	// Version(1) + Flags(1) + Reserved(2) + EntryCount(8) + Timestamp(8) + DataCRC(4) +
	// HeaderCRC(4) = 32.
	snapshotHeaderSize = 32

	// flagCompressed indicates that the data has been compressed using zstd.
	flagCompressed uint8 = 0x01

	// filePermissions is the Unix permission mode for snapshot and WAL files.
	filePermissions = 0o600

	// headerOffsetDataCRC is the byte offset for the data CRC field in the header.
	headerOffsetDataCRC = 24

	// snapshotIOBufferSize is the buffer size for streaming snapshot data to and from disk.
	snapshotIOBufferSize = 256 * 1024

	// snapshotEntryHeadroom is the free buffer space below which saving flushes before
	// encoding the next entry, so most entries encode straight into the write buffer.
	snapshotEntryHeadroom = 16 * 1024

	// errFormatWritingData wraps a failure to write snapshot data.
	errFormatWritingData = "writing snapshot data: %w"

	// snapshotCancelCheckInterval is how many entries saving encodes between checks of
	// its context.
	snapshotCancelCheckInterval = 1024

	// defaultMaxSnapshotDataSize is the default limit on the compressed data of a
	// snapshot, and on the data it decompresses to (8 GiB).
	defaultMaxSnapshotDataSize int64 = 8 << 30
)

// DiskSnapshot implements the SnapshotStore interface using disk-based storage. It also
// implements io.Closer.
//
// Snapshot file format: [Header: 32 bytes] [Entries: variable, optionally compressed]
// Header format: [Magic: 4 bytes "PIKO"] [Version: 1 byte] [Flags: 1 byte] [Reserved: 2
// bytes] [EntryCount: 8 bytes] [Timestamp: 8 bytes] [DataCRC: 4 bytes] [HeaderCRC: 4
// bytes]
type DiskSnapshot[K comparable, V any] struct {
	// clock provides time functions; tests may replace this.
	clock clock.Clock

	// sandbox provides safe file operations within the snapshot folder.
	sandbox safedisk.Sandbox

	// codec encodes and decodes key-value pairs for storage.
	codec *BinaryCodec[K, V]

	// encoder is the reusable zstd encoder for compressing data.
	encoder *zstd.Encoder

	// decoder is the reusable zstd decoder for reading compressed data.
	decoder *zstd.Decoder

	// config holds the WAL domain configuration settings.
	config wal_domain.Config

	// maxDataSize is the largest compressed data a snapshot may hold, and the most data
	// it may decompress to.
	maxDataSize int64

	// mu guards concurrent access to the snapshot fields.
	mu sync.Mutex
}

var (
	_ wal_domain.SnapshotStore[string, any] = (*DiskSnapshot[string, any])(nil)
)

// SnapshotOption configures a DiskSnapshot instance.
type SnapshotOption[K comparable, V any] func(*DiskSnapshot[K, V])

// crcWriter writes through to a file, keeping the CRC and length of everything written.
type crcWriter struct {
	// file receives the bytes.
	file io.Writer

	// written is the number of bytes written so far.
	written int

	// crc is the CRC32 of the bytes written so far.
	crc uint32
}

// Write writes p to the file and folds it into the CRC.
//
// Takes p ([]byte) which holds the bytes to write.
//
// Returns int which is the number of bytes written.
// Returns error when the file write fails.
func (w *crcWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	w.crc = crc32.Update(w.crc, crcTable, p[:n])
	w.written += n
	return n, err
}

// limitedDataReader reads decompressed snapshot data, failing with
// wal_domain.ErrSnapshotTooLarge once more than its limit has been read.
type limitedDataReader struct {
	// reader supplies the decompressed data.
	reader io.Reader

	// remaining is how many more bytes may be read.
	remaining int64

	// limit is the total number of bytes that may be read.
	limit int64
}

// Read reads decompressed data, up to the limit.
//
// Takes p ([]byte) which receives the data.
//
// Returns int which is the number of bytes read.
// Returns error when reading fails, or wraps wal_domain.ErrSnapshotTooLarge when the data
// goes past the limit or needs more memory to decompress than the limit allows.
func (r *limitedDataReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		var probe [1]byte
		n, err := r.reader.Read(probe[:])
		if n > 0 {
			return 0, fmt.Errorf("%w: decompressed data is larger than %d bytes", wal_domain.ErrSnapshotTooLarge, r.limit)
		}
		return 0, r.translate(err)
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	return n, r.translate(err)
}

// translate marks the decoder's memory limit errors as wal_domain.ErrSnapshotTooLarge.
//
// Takes err (error) which is the error from the decoder, or nil.
//
// Returns error which is err, wrapped when it reports a memory limit.
func (r *limitedDataReader) translate(err error) error {
	if errors.Is(err, zstd.ErrDecoderSizeExceeded) || errors.Is(err, zstd.ErrWindowSizeExceeded) {
		return fmt.Errorf("%w: decompressing needs more than %d bytes: %w", wal_domain.ErrSnapshotTooLarge, r.limit, err)
	}
	return err
}

// initialiseCompression creates the zstd encoder and decoder, cleaning up on partial
// failure.
//
// Takes sandbox (safedisk.Sandbox) which is closed on failure to avoid resource leaks.
//
// Returns error when the encoder or decoder cannot be created.
func (s *DiskSnapshot[K, V]) initialiseCompression(ctx context.Context, sandbox safedisk.Sandbox) error {
	appCtx, l := logger_domain.From(context.WithoutCancel(ctx), log)
	level := zstd.EncoderLevelFromZstd(s.config.CompressionLevel)

	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level), zstd.WithEncoderConcurrency(1))
	if err != nil {
		if closeErr := sandbox.Close(); closeErr != nil {
			l.Warn(appCtx, "closing sandbox after zstd encoder creation failure", logger_domain.Error(closeErr))
		}
		return fmt.Errorf("creating zstd encoder: %w", err)
	}
	s.encoder = encoder

	decoder, err := zstd.NewReader(nil,
		zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxMemory(safeconv.Int64ToUint64(s.maxDataSize)))
	if err != nil {
		if closeErr := encoder.Close(); closeErr != nil {
			l.Warn(appCtx, "closing zstd encoder after decoder creation failure", logger_domain.Error(closeErr))
		}
		if closeErr := sandbox.Close(); closeErr != nil {
			l.Warn(appCtx, "closing sandbox after zstd decoder creation failure", logger_domain.Error(closeErr))
		}
		return fmt.Errorf("creating zstd decoder: %w", err)
	}
	s.decoder = decoder

	return nil
}

// Save persists a complete snapshot of all entries.
//
// Entries stream to disk as they are encoded, through the zstd encoder when compression
// is on, so saving holds no copy of the whole snapshot in memory. The context is checked
// every snapshotCancelCheckInterval entries; a cancelled save removes its temp file and
// leaves any earlier snapshot in place.
//
// Takes entries ([]wal_domain.Entry[K, V]) which contains all entries to include in the
// snapshot.
//
// Returns error when encoding, compression, or writing to disk fails, when an entry is
// larger than a snapshot may hold, or when the context is cancelled.
//
// Safe for concurrent use. Holds a mutex lock for the entire operation.
func (s *DiskSnapshot[K, V]) Save(ctx context.Context, entries []wal_domain.Entry[K, V]) error {
	startTime := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	writeData := s.streamEntries
	var flags uint8
	if s.config.EnableCompression && s.encoder != nil {
		writeData = s.writeCompressedEntries
		flags = flagCompressed
	}

	dataLen, err := s.writeSnapshotFile(ctx, len(entries), flags, func(w *bufio.Writer) error {
		return writeData(ctx, w, entries)
	})
	if err != nil {
		return fmt.Errorf("writing snapshot file: %w", err)
	}

	s.recordSaveMetrics(ctx, startTime, len(entries), dataLen, flags)

	return nil
}

// streamEntries encodes each entry with its length prefix and CRC straight into the
// write buffer.
//
// Takes w (*bufio.Writer) which receives the encoded entries.
// Takes entries ([]Entry) which contains the entries to encode.
//
// Returns error when encoding or writing any entry fails, or when the context is
// cancelled.
func (s *DiskSnapshot[K, V]) streamEntries(ctx context.Context, w *bufio.Writer, entries []wal_domain.Entry[K, V]) error {
	for i, entry := range entries {
		if i%snapshotCancelCheckInterval == 0 && ctx.Err() != nil {
			return fmt.Errorf("saving snapshot stopped after %d of %d entries: %w", i, len(entries), cancellationError(ctx))
		}
		if w.Available() < snapshotEntryHeadroom {
			if err := w.Flush(); err != nil {
				return fmt.Errorf(errFormatWritingData, err)
			}
		}
		encoded, err := s.codec.AppendWithLengthAndCRC(w.AvailableBuffer(), entry)
		if err != nil {
			return fmt.Errorf("encoding entry %d: %w", i, err)
		}
		if _, err := w.Write(encoded); err != nil {
			return fmt.Errorf(errFormatWritingData, err)
		}
	}
	return nil
}

// writeCompressedEntries streams the entries through the zstd encoder as one frame.
//
// Takes w (*bufio.Writer) which receives the compressed data.
// Takes entries ([]Entry) which contains the entries to encode.
//
// Returns error when encoding, compressing or writing fails, or when the context is
// cancelled.
func (s *DiskSnapshot[K, V]) writeCompressedEntries(ctx context.Context, w *bufio.Writer, entries []wal_domain.Entry[K, V]) error {
	s.encoder.Reset(w)
	defer s.encoder.Reset(nil)

	uncompressed := bufio.NewWriterSize(s.encoder, snapshotIOBufferSize)
	if err := s.streamEntries(ctx, uncompressed, entries); err != nil {
		return err
	}
	if err := uncompressed.Flush(); err != nil {
		return fmt.Errorf("compressing snapshot data: %w", err)
	}
	if err := s.encoder.Close(); err != nil {
		return fmt.Errorf("compressing snapshot data: %w", err)
	}
	return nil
}

// buildSnapshotHeader creates the snapshot header with CRCs.
//
// Takes entryCount (int) which specifies the number of entries in the snapshot.
// Takes dataCRC (uint32) which is the CRC of the snapshot data.
// Takes flags (uint8) which provides header flags for the snapshot.
//
// Returns []byte which contains the complete header with magic, version, flags, entry
// count, timestamp, and CRC checksums.
func (s *DiskSnapshot[K, V]) buildSnapshotHeader(entryCount int, dataCRC uint32, flags uint8) []byte {
	header := make([]byte, snapshotHeaderSize)
	offset := 0

	binary.BigEndian.PutUint32(header[offset:], snapshotMagic)
	offset += uint32Size

	header[offset] = snapshotVersion
	offset++

	header[offset] = flags
	offset++

	offset += uint16Size

	binary.BigEndian.PutUint64(header[offset:], safeconv.IntToUint64(entryCount))
	offset += uint64Size

	binary.BigEndian.PutUint64(header[offset:], safeconv.Int64ToUint64(s.clock.Now().UnixNano()))
	offset += uint64Size

	binary.BigEndian.PutUint32(header[offset:], dataCRC)
	offset += uint32Size

	binary.BigEndian.PutUint32(header[offset:], crc32.Checksum(header[:offset], crcTable))

	return header
}

// writeSnapshotFile writes a snapshot to a temp file, then atomically renames it to the
// final snapshot file.
//
// The data streams through a buffer after room for the header, whose data CRC is only
// known at the end, so the header is written last.
//
// Takes entryCount (int) which is the number of entries the data holds.
// Takes flags (uint8) which provides header flags for the snapshot.
// Takes writeData (func(*bufio.Writer) error) which writes the snapshot data.
//
// Returns int which is the length of the data written after the header.
// Returns error when the temp file cannot be created, written, or renamed.
func (s *DiskSnapshot[K, V]) writeSnapshotFile(ctx context.Context, entryCount int, flags uint8, writeData func(*bufio.Writer) error) (int, error) {
	tempName := s.config.SnapshotFileName + ".tmp"

	file, err := s.sandbox.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, filePermissions)
	if err != nil {
		return 0, fmt.Errorf("creating temp snapshot file: %w", err)
	}

	dataLen, err := s.writeAndSync(ctx, file, tempName, entryCount, flags, writeData)
	if err != nil {
		return 0, fmt.Errorf("writing and syncing snapshot: %w", err)
	}

	if err := s.sandbox.Rename(tempName, s.config.SnapshotFileName); err != nil {
		if rmErr := s.sandbox.Remove(tempName); rmErr != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "removing temp snapshot after rename failure", logger_domain.Error(rmErr))
		}
		return 0, fmt.Errorf("renaming snapshot file: %w", err)
	}

	s.syncSnapshotDirectory(ctx)

	return dataLen, nil
}

// syncSnapshotDirectory fsyncs the sandbox root so the rename of the snapshot file is
// durable on filesystems with journaled metadata. The snapshot file itself was fsynced
// before the rename; this final step flushes the directory entry for the rename so a
// crash cannot leave the file invisible after recovery.
//
// Errors are best-effort and silently dropped because the data on disk is already
// durable; the worst case is a re-replay from the WAL on next start.
func (s *DiskSnapshot[K, V]) syncSnapshotDirectory(ctx context.Context) {
	dirHandle, err := s.sandbox.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "opening snapshot directory for fsync skipped", logger_domain.Error(err))
		return
	}
	if syncErr := dirHandle.Sync(); syncErr != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "fsync of snapshot directory failed", logger_domain.Error(syncErr))
	}
	if closeErr := dirHandle.Close(); closeErr != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "closing snapshot directory handle failed", logger_domain.Error(closeErr))
	}
}

// writeAndSync writes the data and then the header to the file, syncs, and closes it.
//
// Takes file (safedisk.FileHandle) which is the open file to write to.
// Takes tempName (string) which is the temporary file path for cleanup on error.
// Takes entryCount (int) which is the number of entries the data holds.
// Takes flags (uint8) which provides header flags for the snapshot.
// Takes writeData (func(*bufio.Writer) error) which writes the snapshot data.
//
// Returns int which is the length of the data written after the header.
// Returns error when writing, syncing, or closing the file fails.
func (s *DiskSnapshot[K, V]) writeAndSync(
	ctx context.Context,
	file safedisk.FileHandle,
	tempName string,
	entryCount int,
	flags uint8,
	writeData func(*bufio.Writer) error,
) (int, error) {
	_, l := logger_domain.From(ctx, log)
	cleanup := func() {
		if closeErr := file.Close(); closeErr != nil {
			l.Warn(ctx, "closing snapshot file during cleanup", logger_domain.Error(closeErr))
		}
		if rmErr := s.sandbox.Remove(tempName); rmErr != nil {
			l.Warn(ctx, "removing temp snapshot during cleanup", logger_domain.Error(rmErr))
		}
	}

	var placeholder [snapshotHeaderSize]byte
	if _, err := file.Write(placeholder[:]); err != nil {
		cleanup()
		return 0, fmt.Errorf("writing snapshot header: %w", err)
	}

	sink := &crcWriter{file: file, written: 0, crc: 0}
	buffered := bufio.NewWriterSize(sink, snapshotIOBufferSize)
	if err := writeData(buffered); err != nil {
		cleanup()
		return 0, err
	}
	if err := buffered.Flush(); err != nil {
		cleanup()
		return 0, fmt.Errorf(errFormatWritingData, err)
	}

	if _, err := file.WriteAt(s.buildSnapshotHeader(entryCount, sink.crc, flags), 0); err != nil {
		cleanup()
		return 0, fmt.Errorf("writing snapshot header: %w", err)
	}

	if err := file.Sync(); err != nil {
		cleanup()
		return 0, fmt.Errorf("syncing snapshot file: %w", err)
	}

	if err := file.Close(); err != nil {
		if rmErr := s.sandbox.Remove(tempName); rmErr != nil {
			l.Warn(ctx, "removing temp snapshot after close failure", logger_domain.Error(rmErr))
		}
		return 0, fmt.Errorf("closing snapshot file: %w", err)
	}

	return sink.written, nil
}

// recordSaveMetrics records metrics and logs after a successful save.
//
// Takes startTime (time.Time) which is when the save operation began.
// Takes entryCount (int) which is the number of entries saved.
// Takes dataLen (int) which is the size of the data in bytes.
// Takes flags (uint8) which contains flags indicating save options.
func (s *DiskSnapshot[K, V]) recordSaveMetrics(ctx context.Context, startTime time.Time, entryCount, dataLen int, flags uint8) {
	ctx, l := logger_domain.From(ctx, log)
	totalSize := int64(snapshotHeaderSize + dataLen)
	wal_domain.SnapshotSaveTotal.Add(ctx, 1)
	wal_domain.SnapshotSaveDuration.Record(ctx, float64(s.clock.Now().Sub(startTime).Milliseconds()))
	wal_domain.SnapshotSizeBytes.Record(ctx, totalSize)

	l.Internal(ctx, "Snapshot saved",
		logger_domain.Int("entry_count", entryCount),
		logger_domain.Int64("size_bytes", totalSize),
		logger_domain.Bool("compressed", flags&flagCompressed != 0))
}

// Load returns an iterator over snapshot entries without loading all into memory.
//
// Returns iter.Seq2[wal_domain.Entry[K, V], error] which yields each entry and any error
// encountered during iteration.
//
// Safe for concurrent use. Access is serialised by an internal mutex held for the
// duration of iteration.
//
// The data CRC is checked in a streaming pass over the file before any entry is yielded;
// the entries then stream from disk in a second pass, decompressed as they are read when
// the snapshot is compressed, so only one entry is held at a time. A stream that ends
// before the header's entry count yields wal_domain.ErrCorrupted, and compressed data
// past the size limit yields wal_domain.ErrSnapshotTooLarge.
//
// IMPORTANT: The iterator holds the snapshot lock during iteration. Callers should
// consume all entries promptly or break out of the loop to release.
func (s *DiskSnapshot[K, V]) Load(ctx context.Context) iter.Seq2[wal_domain.Entry[K, V], error] {
	return func(yield func(wal_domain.Entry[K, V], error) bool) {
		var zero wal_domain.Entry[K, V]
		startTime := s.clock.Now()
		s.mu.Lock()
		defer s.mu.Unlock()

		file, header, err := s.openSnapshotFile()
		if err != nil {
			yield(zero, err)
			return
		}
		defer func() { _ = file.Close() }()

		entryCount, flags, err := s.parseHeader(header)
		if err != nil {
			yield(zero, err)
			return
		}

		reader, err := s.openSnapshotData(file, header, flags)
		if flags&flagCompressed != 0 {
			defer s.releaseDecoder(ctx)
		}
		if err != nil {
			yield(zero, err)
			return
		}

		actualCount := s.yieldEntries(ctx, reader, entryCount, yield)

		s.recordLoadMetrics(ctx, startTime, actualCount, flags)
	}
}

// yieldEntries streams entries from the data reader to the yield function.
//
// Takes reader (io.Reader) which supplies the serialised snapshot entries.
// Takes entryCount (uint64) which specifies the maximum entries to read.
// Takes yield (func(...)) which receives each entry or error and returns false to stop
// iteration.
//
// Returns int which is the number of entries successfully yielded.
//
// A stream that ends before entryCount entries yields wal_domain.ErrCorrupted.
func (s *DiskSnapshot[K, V]) yieldEntries(
	ctx context.Context,
	reader io.Reader,
	entryCount uint64,
	yield func(wal_domain.Entry[K, V], error) bool,
) int {
	var count int
	var zero wal_domain.Entry[K, V]

	for range entryCount {
		if ctx.Err() != nil {
			yield(zero, cancellationError(ctx))
			return count
		}

		entry, done, err := s.readSnapshotEntry(reader)
		if err != nil {
			yield(zero, err)
			return count
		}
		if done {
			yield(zero, fmt.Errorf("%w: snapshot ended after %d of %d entries", wal_domain.ErrCorrupted, count, entryCount))
			return count
		}

		count++
		if !yield(entry, nil) {
			return count
		}
	}

	return count
}

// readSnapshotEntry reads a single entry from the reader.
//
// Each entry gets its own buffer because fast codecs may return values that reference
// it.
//
// Takes reader (io.Reader) which provides the input data stream.
//
// Returns wal_domain.Entry[K, V] which is the decoded entry.
// Returns bool which is true when EOF has been reached.
// Returns error when reading or decoding fails.
func (s *DiskSnapshot[K, V]) readSnapshotEntry(reader io.Reader) (wal_domain.Entry[K, V], bool, error) {
	var lenBuf [lengthSize]byte

	if _, err := io.ReadFull(reader, lenBuf[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return wal_domain.Entry[K, V]{}, true, nil
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return wal_domain.Entry[K, V]{}, false, fmt.Errorf("%w: entry length is cut short: %w", wal_domain.ErrCorrupted, err)
		}
		return wal_domain.Entry[K, V]{}, false, fmt.Errorf("reading entry length: %w", err)
	}

	length := binary.BigEndian.Uint32(lenBuf[:])
	if length > maxEntrySize {
		return wal_domain.Entry[K, V]{}, false, fmt.Errorf("%w: invalid entry length %d", wal_domain.ErrCorrupted, length)
	}

	entryData := make([]byte, length)
	if _, err := io.ReadFull(reader, entryData); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return wal_domain.Entry[K, V]{}, false, fmt.Errorf("%w: entry of %d bytes is cut short: %w", wal_domain.ErrCorrupted, length, err)
		}
		return wal_domain.Entry[K, V]{}, false, fmt.Errorf("reading entry data: %w", err)
	}

	result, err := s.codec.DecodeWithCRC(entryData)
	if err != nil {
		return wal_domain.Entry[K, V]{}, false, fmt.Errorf("decoding entry: %w", err)
	}

	return result.Entry, false, nil
}

// openSnapshotFile opens the snapshot file and reads its header.
//
// Returns file (safedisk.FileHandle) which is positioned at the start of the data; the
// caller closes it.
// Returns header ([]byte) which contains the snapshot header bytes.
// Returns err (error) when the file cannot be opened or its header read.
func (s *DiskSnapshot[K, V]) openSnapshotFile() (file safedisk.FileHandle, header []byte, err error) {
	file, err = s.sandbox.Open(s.config.SnapshotFileName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, wal_domain.ErrSnapshotNotFound
		}
		return nil, nil, fmt.Errorf("opening snapshot file: %w", err)
	}

	header = make([]byte, snapshotHeaderSize)
	if _, err := io.ReadFull(file, header); err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("reading snapshot header: %w", err)
	}

	return file, header, nil
}

// openSnapshotData validates the data CRC and returns a reader over the entries.
//
// Takes file (safedisk.FileHandle) which is positioned at the start of the data.
// Takes header ([]byte) which contains the stored CRC value.
// Takes flags (uint8) which contains compression status bits.
//
// Returns io.Reader which yields the uncompressed entry data.
// Returns error when the data cannot be read, its CRC does not match, or it cannot be
// decompressed.
//
// Compressed data is decompressed as it is read; the caller must call releaseDecoder
// when done.
func (s *DiskSnapshot[K, V]) openSnapshotData(file safedisk.FileHandle, header []byte, flags uint8) (io.Reader, error) {
	buffered := bufio.NewReaderSize(file, snapshotIOBufferSize)
	dataLen, err := s.validateDataCRC(header, buffered)
	if err != nil {
		return nil, err
	}

	if _, err := file.Seek(snapshotHeaderSize, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewinding snapshot data: %w", err)
	}
	buffered.Reset(file)

	if flags&flagCompressed == 0 {
		return buffered, nil
	}
	return s.openCompressedData(buffered, dataLen)
}

// validateDataCRC streams the data and checks its CRC against the stored value in the
// header.
//
// Load reads the data once here and again to decode it, so no entry is yielded from a
// snapshot that fails its check. This doubles the start-up reads of a large snapshot,
// which costs less than holding every decoded entry in memory until the check is done.
//
// Takes header ([]byte) which contains the stored CRC value.
// Takes data (io.Reader) which supplies the data to compute the CRC for.
//
// Returns int64 which is the length of the data.
// Returns error when the data cannot be read or the computed CRC does not match the
// stored CRC.
func (*DiskSnapshot[K, V]) validateDataCRC(header []byte, data io.Reader) (int64, error) {
	hash := crc32.New(crcTable)
	dataLen, err := io.Copy(hash, data)
	if err != nil {
		return 0, fmt.Errorf("reading snapshot data: %w", err)
	}
	dataCRC := binary.BigEndian.Uint32(header[headerOffsetDataCRC : headerOffsetDataCRC+uint32Size])
	computedCRC := hash.Sum32()
	if dataCRC != computedCRC {
		return 0, fmt.Errorf("%w: data CRC mismatch (stored=%08x, computed=%08x)",
			wal_domain.ErrCorrupted, dataCRC, computedCRC)
	}
	return dataLen, nil
}

// openCompressedData checks the compressed data's size and returns a reader that
// decompresses it as it is read.
//
// Takes data (io.Reader) which supplies the compressed data.
// Takes dataLen (int64) which is the length of the compressed data.
//
// Returns io.Reader which yields the decompressed data, failing with
// wal_domain.ErrSnapshotTooLarge past maxDataSize.
// Returns error when compression is disabled, the compressed data is larger than
// maxDataSize, or the decoder cannot start.
func (s *DiskSnapshot[K, V]) openCompressedData(data io.Reader, dataLen int64) (io.Reader, error) {
	if s.decoder == nil {
		return nil, errors.New("snapshot is compressed but compression is disabled")
	}
	if dataLen > s.maxDataSize {
		return nil, fmt.Errorf("%w: compressed data is %d bytes, limit %d", wal_domain.ErrSnapshotTooLarge, dataLen, s.maxDataSize)
	}
	if err := s.decoder.Reset(data); err != nil {
		return nil, fmt.Errorf("decompressing snapshot data: %w", err)
	}
	return &limitedDataReader{reader: s.decoder, remaining: s.maxDataSize, limit: s.maxDataSize}, nil
}

// releaseDecoder detaches the zstd decoder from the snapshot file after a load.
func (s *DiskSnapshot[K, V]) releaseDecoder(ctx context.Context) {
	if s.decoder == nil {
		return
	}
	if err := s.decoder.Reset(nil); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "releasing zstd decoder after snapshot load", logger_domain.Error(err))
	}
}

// recordLoadMetrics records metrics and logs after a successful load.
//
// Takes startTime (time.Time) which marks when the load operation began.
// Takes entryCount (int) which is the number of entries that were loaded.
// Takes flags (uint8) which contains bitflags indicating load options.
func (s *DiskSnapshot[K, V]) recordLoadMetrics(ctx context.Context, startTime time.Time, entryCount int, flags uint8) {
	ctx, l := logger_domain.From(ctx, log)
	wal_domain.SnapshotLoadDuration.Record(ctx, float64(s.clock.Now().Sub(startTime).Milliseconds()))

	l.Internal(ctx, "Snapshot loaded",
		logger_domain.Int("entry_count", entryCount),
		logger_domain.Bool("compressed", flags&flagCompressed != 0))
}

// parseHeader validates and parses the snapshot header.
//
// Takes header ([]byte) which contains the raw header bytes to parse.
//
// Returns entryCount (uint64) which is the number of entries in the snapshot.
// Returns flags (uint8) which contains the header flags.
// Returns err (error) when the header is corrupt or has an unsupported version.
func (*DiskSnapshot[K, V]) parseHeader(header []byte) (entryCount uint64, flags uint8, err error) {
	offset := 0

	magic := binary.BigEndian.Uint32(header[offset:])
	offset += uint32Size
	if magic != snapshotMagic {
		return 0, 0, fmt.Errorf("%w: invalid magic bytes %08x", wal_domain.ErrCorrupted, magic)
	}

	version := header[offset]
	offset++
	if version != snapshotVersion {
		return 0, 0, fmt.Errorf("%w: unsupported version %d", wal_domain.ErrInvalidVersion, version)
	}

	flags = header[offset]
	offset++

	offset += uint16Size

	entryCount = binary.BigEndian.Uint64(header[offset:])
	offset += uint64Size

	offset += uint64Size

	offset += uint32Size

	storedHeaderCRC := binary.BigEndian.Uint32(header[offset:])
	computedHeaderCRC := crc32.Checksum(header[:offset], crcTable)
	if storedHeaderCRC != computedHeaderCRC {
		return 0, 0, fmt.Errorf("%w: header CRC mismatch", wal_domain.ErrCorrupted)
	}

	return entryCount, flags, nil
}

// Delete removes the snapshot file.
//
// Returns error when the file cannot be removed.
//
// Safe for concurrent use.
func (s *DiskSnapshot[K, V]) Delete(ctx context.Context) error {
	_, l := logger_domain.From(ctx, log)
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.sandbox.Remove(s.config.SnapshotFileName); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("removing snapshot file: %w", err)
	}

	l.Internal(ctx, "Snapshot deleted")
	return nil
}

// Close releases resources held by the snapshot store.
//
// Returns error when the encoder or sandbox fails to close.
//
// Safe for concurrent use.
func (s *DiskSnapshot[K, V]) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var errs []error

	if s.encoder != nil {
		if err := s.encoder.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing zstd encoder: %w", err))
		}
		s.encoder = nil
	}

	if s.decoder != nil {
		s.decoder.Close()
		s.decoder = nil
	}

	if s.sandbox != nil {
		if err := s.sandbox.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing snapshot sandbox: %w", err))
		}
		s.sandbox = nil
	}

	return errors.Join(errs...)
}

// Exists reports whether a snapshot file exists.
//
// Returns bool which is true if the file exists, false otherwise.
func (s *DiskSnapshot[K, V]) Exists() bool {
	_, err := s.sandbox.Stat(s.config.SnapshotFileName)
	return err == nil
}

// Path returns the path to the snapshot file.
//
// Returns string which is the full path to the snapshot file.
func (s *DiskSnapshot[K, V]) Path() string {
	return s.sandbox.Root() + "/" + s.config.SnapshotFileName
}

// WithSnapshotClock sets the clock for the snapshot store (for testing).
//
// Takes clk (clock.Clock) which provides the time source.
//
// Returns SnapshotOption[K, V] which configures the snapshot store.
func WithSnapshotClock[K comparable, V any](clk clock.Clock) SnapshotOption[K, V] {
	return func(s *DiskSnapshot[K, V]) {
		s.clock = clk
	}
}

// withMaxSnapshotDataSize sets the largest compressed data a snapshot may hold, and the
// most data it may decompress to. Loading a larger snapshot fails with
// wal_domain.ErrSnapshotTooLarge. Values below one keep the default of 8 GiB.
//
// Takes limit (int64) which is the limit in bytes.
//
// Returns SnapshotOption[K, V] which configures the snapshot store.
func withMaxSnapshotDataSize[K comparable, V any](limit int64) SnapshotOption[K, V] {
	return func(s *DiskSnapshot[K, V]) {
		if limit > 0 {
			s.maxDataSize = limit
		}
	}
}

// NewDiskSnapshot creates a new disk-based snapshot store.
//
// ctx is kept for logging in the initialisation and cleanup paths.
//
// Takes config (wal_domain.Config) which specifies the snapshot directory and file
// settings.
// Takes codec (*BinaryCodec[K, V]) which encodes and decodes entries.
// Takes opts (...SnapshotOption[K, V]) which provide optional configuration.
//
// Returns *DiskSnapshot[K, V] which is the initialised snapshot store.
// Returns error when the codec is nil, configuration is invalid, or the sandbox cannot be
// created.
func NewDiskSnapshot[K comparable, V any](
	ctx context.Context,
	config wal_domain.Config,
	codec *BinaryCodec[K, V],
	opts ...SnapshotOption[K, V],
) (*DiskSnapshot[K, V], error) {
	if codec == nil {
		return nil, wal_domain.ErrCodecRequired
	}

	config = config.WithDefaults()
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("validating snapshot config: %w", err)
	}

	sandbox, err := createSnapshotSandbox(config.Dir)
	if err != nil {
		return nil, fmt.Errorf("creating snapshot sandbox: %w", err)
	}

	snapshot := &DiskSnapshot[K, V]{
		codec:   codec,
		config:  config,
		sandbox: sandbox,

		clock:       clock.RealClock(),
		encoder:     nil,
		decoder:     nil,
		maxDataSize: defaultMaxSnapshotDataSize,
		mu:          sync.Mutex{},
	}

	for _, opt := range opts {
		opt(snapshot)
	}

	if config.EnableCompression {
		if err := snapshot.initialiseCompression(ctx, sandbox); err != nil {
			return nil, err
		}
	}

	return snapshot, nil
}

// createSnapshotSandbox creates a sandboxed filesystem for the snapshot directory. The
// directory is created automatically by safedisk for ModeReadWrite.
//
// Takes directory (string) which specifies the path to the snapshot directory.
//
// Returns safedisk.Sandbox which provides restricted filesystem access.
// Returns error when the sandbox factory or sandbox cannot be created.
func createSnapshotSandbox(directory string) (safedisk.Sandbox, error) {
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		Enabled:      true,
		AllowedPaths: []string{directory},
		CWD:          "",
	})
	if err != nil {
		return nil, fmt.Errorf("creating sandbox factory: %w", err)
	}

	sandbox, err := factory.Create("snapshot", directory, safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating sandbox: %w", err)
	}

	return sandbox, nil
}
