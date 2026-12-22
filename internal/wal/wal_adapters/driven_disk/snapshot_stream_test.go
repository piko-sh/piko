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
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/wal/wal_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

// plainKeyCodec encodes string keys without the fast or append extensions.
type plainKeyCodec struct{}

func (plainKeyCodec) EncodeKey(key string) ([]byte, error) { return []byte(key), nil }

func (plainKeyCodec) DecodeKey(data []byte) (string, error) { return string(data), nil }

// appendingKeyCodec adds the append extension to plainKeyCodec.
type appendingKeyCodec struct{ plainKeyCodec }

func (appendingKeyCodec) AppendKey(buffer []byte, key string) ([]byte, error) {
	return append(buffer, key...), nil
}

// plainValueCodec encodes test values without the fast or append extensions.
type plainValueCodec struct{}

func (plainValueCodec) EncodeValue(value testValue) ([]byte, error) {
	return binaryValueCodec{}.EncodeValue(value)
}

func (plainValueCodec) DecodeValue(data []byte) (testValue, error) {
	return binaryValueCodec{}.DecodeValue(data)
}

// appendingValueCodec adds the append extension to plainValueCodec, failing for values
// named "fail".
type appendingValueCodec struct{ plainValueCodec }

func (appendingValueCodec) AppendValue(buffer []byte, value testValue) ([]byte, error) {
	if value.Name == "fail" {
		return buffer, errors.New("value append error")
	}
	encoded, err := binaryValueCodec{}.EncodeValue(value)
	return append(buffer, encoded...), err
}

// hintingValueCodec adds a size hint, taken from the value's count, to
// appendingValueCodec.
type hintingValueCodec struct{ appendingValueCodec }

func (hintingValueCodec) SizeHint(value testValue) int { return value.Count }

func streamTestEntries(count int) []wal_domain.Entry[string, testValue] {
	entries := make([]wal_domain.Entry[string, testValue], count)
	for i := range entries {
		size := 10 + i%200
		switch {
		case i == count/2:
			size = 2*snapshotIOBufferSize + 17
		case i%97 == 0:
			size = snapshotEntryHeadroom + i
		}
		entries[i] = wal_domain.Entry[string, testValue]{
			Operation: wal_domain.OpSet,
			Key:       fmt.Sprintf("key-%05d", i),
			Value:     testValue{Name: strings.Repeat(string(rune('a'+i%26)), size), Count: i},
			Tags:      []string{"tag", fmt.Sprintf("group-%d", i%7)},
			Timestamp: int64(i),
			ExpiresAt: int64(i * 3),
		}
	}
	return entries
}

func TestBinaryCodec_AppendWithLengthAndCRCMatchesEncode(t *testing.T) {
	entries := []wal_domain.Entry[string, testValue]{
		{Operation: wal_domain.OpSet, Key: "set", Value: testValue{Name: "value", Count: 7}, Tags: []string{"a", "bb"}, Timestamp: 11, ExpiresAt: 22},
		{Operation: wal_domain.OpSet, Key: "", Value: testValue{Name: "", Count: 0}},
		{Operation: wal_domain.OpDelete, Key: "gone", Timestamp: 33},
		{Operation: wal_domain.OpClear, Timestamp: 44},
		{Operation: wal_domain.OpBatch, Timestamp: 55, Batch: []wal_domain.Entry[string, testValue]{
			{Operation: wal_domain.OpSet, Key: "member", Value: testValue{Name: "m", Count: 1}},
			{Operation: wal_domain.OpDelete, Key: "other"},
		}},
	}
	codecs := []struct {
		codec *BinaryCodec[string, testValue]
		name  string
	}{
		{name: "fast", codec: newTestCodec()},
		{name: "plain", codec: NewBinaryCodec[string, testValue](plainKeyCodec{}, plainValueCodec{})},
		{name: "appending", codec: NewBinaryCodec[string, testValue](appendingKeyCodec{}, appendingValueCodec{})},
		{name: "appending key only", codec: NewBinaryCodec[string, testValue](appendingKeyCodec{}, plainValueCodec{})},
	}
	for _, testCase := range codecs {
		t.Run(testCase.name, func(t *testing.T) {
			for _, entry := range entries {
				payload, err := testCase.codec.Encode(entry)
				require.NoError(t, err)
				want := binary.BigEndian.AppendUint32(nil, uint32(crcSize+len(payload)))
				want = binary.BigEndian.AppendUint32(want, crc32.Checksum(payload, crcTable))
				want = append(want, payload...)

				got, err := testCase.codec.AppendWithLengthAndCRC([]byte("prefix"), entry)
				require.NoError(t, err)
				assert.Equal(t, want, got[len("prefix"):], "operation %s", entry.Operation)

				result, err := testCase.codec.EncodeWithLengthAndCRC(entry)
				require.NoError(t, err)
				assert.Equal(t, want, result.Data, "operation %s", entry.Operation)
				result.Release()
			}
		})
	}
}

func TestBinaryCodec_AppendWithLengthAndCRCFastCodecsEncodeInPlace(t *testing.T) {
	codec := newTestCodec()
	entry := wal_domain.Entry[string, testValue]{
		Operation: wal_domain.OpSet, Key: "key", Value: testValue{Name: "value", Count: 3},
		Tags: []string{"tag"}, Timestamp: 1, ExpiresAt: 2,
	}
	buffer := make([]byte, 0, 4096)

	var encodeErr error
	encodedLength := 0
	allocations := testing.AllocsPerRun(100, func() {
		encoded, err := codec.AppendWithLengthAndCRC(buffer[:0], entry)
		encodeErr, encodedLength = err, len(encoded)
	})
	require.NoError(t, encodeErr)
	require.Positive(t, encodedLength)
	assert.Zero(t, allocations, "a buffer with room takes the entry without a separate payload")
}

func TestBinaryCodec_AppendWithLengthAndCRCLeavesBufferOnError(t *testing.T) {
	codec := NewBinaryCodec[string, testValue](appendingKeyCodec{}, appendingValueCodec{})
	got, err := codec.AppendWithLengthAndCRC([]byte("prefix"), wal_domain.Entry[string, testValue]{
		Operation: wal_domain.OpSet, Key: "k", Value: testValue{Name: "fail"},
	})
	require.Error(t, err)
	assert.Equal(t, "prefix", string(got))
}

func TestDiskSnapshot_StreamsEntriesLargerThanItsBuffers(t *testing.T) {
	entries := streamTestEntries(1500)
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", compressed), func(t *testing.T) {
			directory := t.TempDir()
			config := wal_domain.Config{Dir: directory, EnableCompression: compressed, CompressionLevel: 3}
			snapshot, err := NewDiskSnapshot(t.Context(), config, NewBinaryCodec[string, testValue](appendingKeyCodec{}, appendingValueCodec{}))
			require.NoError(t, err)
			t.Cleanup(func() { _ = snapshot.Close() })

			require.NoError(t, snapshot.Save(t.Context(), entries))
			loaded, err := collectEntries(snapshot.Load(t.Context()))
			require.NoError(t, err)
			require.Len(t, loaded, len(entries))
			for i := range entries {
				assert.Equal(t, entries[i], loaded[i], "entry %d", i)
			}

			_, err = os.Stat(filepath.Join(directory, snapshot.config.SnapshotFileName+".tmp"))
			assert.ErrorIs(t, err, os.ErrNotExist, "no temp file is left behind")
		})
	}
}

func TestDiskSnapshot_CorruptDataYieldsNoEntries(t *testing.T) {
	snapshot, directory := newTestSnapshot(t, false)
	entries := streamTestEntries(400)
	require.NoError(t, snapshot.Save(t.Context(), entries))

	snapshotPath := filepath.Join(directory, snapshot.config.SnapshotFileName)
	data, err := os.ReadFile(snapshotPath)
	require.NoError(t, err)
	data[len(data)-3] ^= 0xFF
	require.NoError(t, os.WriteFile(snapshotPath, data, 0o600))

	yielded := 0
	var loadErr error
	for _, err := range snapshot.Load(t.Context()) {
		if err != nil {
			loadErr = err
			break
		}
		yielded++
	}
	require.ErrorIs(t, loadErr, wal_domain.ErrCorrupted)
	assert.Zero(t, yielded, "the data CRC is checked before any entry is yielded")
}

func TestDiskSnapshot_TruncatedFileFailsItsCRC(t *testing.T) {
	snapshot, directory := newTestSnapshot(t, false)
	require.NoError(t, snapshot.Save(t.Context(), streamTestEntries(50)))

	snapshotPath := filepath.Join(directory, snapshot.config.SnapshotFileName)
	info, err := os.Stat(snapshotPath)
	require.NoError(t, err)
	require.NoError(t, os.Truncate(snapshotPath, info.Size()-100))

	_, err = collectEntries(snapshot.Load(t.Context()))
	assert.ErrorIs(t, err, wal_domain.ErrCorrupted)
}

func TestDiskSnapshot_FailedSaveKeepsPreviousSnapshot(t *testing.T) {
	directory := t.TempDir()
	config := wal_domain.Config{Dir: directory}
	codec := NewBinaryCodec[string, testValue](appendingKeyCodec{}, appendingValueCodec{})
	snapshot, err := NewDiskSnapshot(t.Context(), config, codec)
	require.NoError(t, err)
	t.Cleanup(func() { _ = snapshot.Close() })

	original := streamTestEntries(20)
	require.NoError(t, snapshot.Save(t.Context(), original))

	failing := streamTestEntries(5000)
	failing[4000].Value.Name = "fail"
	err = snapshot.Save(t.Context(), failing)
	require.ErrorContains(t, err, "encoding entry 4000")

	loaded, err := collectEntries(snapshot.Load(t.Context()))
	require.NoError(t, err)
	assert.Equal(t, original, loaded)
	_, err = os.Stat(filepath.Join(directory, snapshot.config.SnapshotFileName+".tmp"))
	assert.ErrorIs(t, err, os.ErrNotExist, "the failed save's temp file is removed")
}

func TestDiskSnapshot_HeaderRecordsCountAndTime(t *testing.T) {
	directory := t.TempDir()
	at := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	snapshot, err := NewDiskSnapshot(t.Context(), wal_domain.Config{Dir: directory}, newTestCodec(),
		WithSnapshotClock[string, testValue](clock.NewMockClock(at)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = snapshot.Close() })

	require.NoError(t, snapshot.Save(t.Context(), streamTestEntries(9)))
	data, err := os.ReadFile(filepath.Join(directory, snapshot.config.SnapshotFileName))
	require.NoError(t, err)
	entryCount, _, err := snapshot.parseHeader(data[:snapshotHeaderSize])
	require.NoError(t, err)
	assert.Equal(t, uint64(9), entryCount)
	assert.Equal(t, uint64(at.UnixNano()), binary.BigEndian.Uint64(data[16:24]))
	assert.Equal(t, crc32.Checksum(data[snapshotHeaderSize:], crcTable), binary.BigEndian.Uint32(data[headerOffsetDataCRC:]))
}

func TestDiskSnapshot_CancelledSaveKeepsPreviousSnapshot(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", compressed), func(t *testing.T) {
			directory := t.TempDir()
			config := wal_domain.Config{Dir: directory, EnableCompression: compressed, CompressionLevel: 3}
			snapshot, err := NewDiskSnapshot(t.Context(), config, newTestCodec())
			require.NoError(t, err)
			t.Cleanup(func() { _ = snapshot.Close() })

			original := streamTestEntries(20)
			require.NoError(t, snapshot.Save(t.Context(), original))

			cause := errors.New("shutting down")
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(cause)
			err = snapshot.Save(ctx, streamTestEntries(3*snapshotCancelCheckInterval))
			require.ErrorIs(t, err, context.Canceled)
			require.ErrorIs(t, err, cause)

			loaded, err := collectEntries(snapshot.Load(t.Context()))
			require.NoError(t, err)
			assert.Equal(t, original, loaded)
			_, err = os.Stat(filepath.Join(directory, snapshot.config.SnapshotFileName+".tmp"))
			assert.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestDiskSnapshot_RefusesEntryLargerThanLoadAccepts(t *testing.T) {
	snapshot, directory := newTestSnapshot(t, false)
	original := streamTestEntries(3)
	require.NoError(t, snapshot.Save(t.Context(), original))

	oversized := streamTestEntries(3)
	oversized[1].Value.Name = strings.Repeat("x", maxEntrySize)
	err := snapshot.Save(t.Context(), oversized)
	require.ErrorIs(t, err, wal_domain.ErrEntryTooLarge)
	require.ErrorContains(t, err, "encoding entry 1")

	loaded, err := collectEntries(snapshot.Load(t.Context()))
	require.NoError(t, err)
	assert.Equal(t, original, loaded)
	_, err = os.Stat(filepath.Join(directory, snapshot.config.SnapshotFileName+".tmp"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestBinaryCodec_AppendWithLengthAndCRCRefusesOversizeEntry(t *testing.T) {
	codec := NewBinaryCodec[string, testValue](appendingKeyCodec{}, appendingValueCodec{})
	got, err := codec.AppendWithLengthAndCRC([]byte("prefix"), wal_domain.Entry[string, testValue]{
		Operation: wal_domain.OpSet, Key: "k", Value: testValue{Name: strings.Repeat("x", maxEntrySize)},
	})
	require.ErrorIs(t, err, wal_domain.ErrEntryTooLarge)
	assert.Equal(t, "prefix", string(got))
}

func TestDiskSnapshot_StreamEndingEarlyIsCorrupt(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", compressed), func(t *testing.T) {
			snapshot, directory := newTestSnapshot(t, compressed)
			entries := streamTestEntries(5)
			require.NoError(t, snapshot.Save(t.Context(), entries))

			snapshotPath := filepath.Join(directory, snapshot.config.SnapshotFileName)
			data, err := os.ReadFile(snapshotPath)
			require.NoError(t, err)
			_, flags, err := snapshot.parseHeader(data[:snapshotHeaderSize])
			require.NoError(t, err)
			dataCRC := binary.BigEndian.Uint32(data[headerOffsetDataCRC:])
			copy(data, snapshot.buildSnapshotHeader(7, dataCRC, flags))
			require.NoError(t, os.WriteFile(snapshotPath, data, 0o600))

			loaded, err := collectEntries(snapshot.Load(t.Context()))
			require.ErrorIs(t, err, wal_domain.ErrCorrupted)
			assert.ErrorContains(t, err, "snapshot ended after 5 of 7 entries")
			assert.Equal(t, entries, loaded)
		})
	}
}

func TestDiskSnapshot_ReadSnapshotEntryCutShortIsCorrupt(t *testing.T) {
	snapshot, _ := newTestSnapshot(t, false)

	testCases := []struct {
		name string
		data []byte
	}{
		{name: "length prefix cut short", data: []byte{0x00, 0x00}},
		{name: "entry body cut short", data: append(binary.BigEndian.AppendUint32(nil, 100), make([]byte, 10)...)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, done, err := snapshot.readSnapshotEntry(bytes.NewReader(testCase.data))
			require.ErrorIs(t, err, wal_domain.ErrCorrupted)
			assert.False(t, done)
		})
	}

	_, done, err := snapshot.readSnapshotEntry(bytes.NewReader(nil))
	require.NoError(t, err)
	assert.True(t, done, "a clean end between entries is not corruption")
}

func TestDiskSnapshot_CompressedDataSizeLimit(t *testing.T) {
	entries := make([]wal_domain.Entry[string, testValue], 200)
	for i := range entries {
		entries[i] = wal_domain.Entry[string, testValue]{
			Operation: wal_domain.OpSet, Key: fmt.Sprintf("key-%03d", i), Value: testValue{Name: strings.Repeat("z", 500)},
		}
	}
	directory := t.TempDir()
	config := wal_domain.Config{Dir: directory, EnableCompression: true, CompressionLevel: 3}
	writer, err := NewDiskSnapshot(t.Context(), config, newTestCodec())
	require.NoError(t, err)
	require.NoError(t, writer.Save(t.Context(), entries))
	require.NoError(t, writer.Close())

	info, err := os.Stat(filepath.Join(directory, config.WithDefaults().SnapshotFileName))
	require.NoError(t, err)
	compressedSize := info.Size() - snapshotHeaderSize
	decompressedSize := int64(0)
	codec := newTestCodec()
	for _, entry := range entries {
		encoded, err := codec.AppendWithLengthAndCRC(nil, entry)
		require.NoError(t, err)
		decompressedSize += int64(len(encoded))
	}
	require.Less(t, compressedSize, decompressedSize)

	testCases := []struct {
		wantErr error
		name    string
		limit   int64
	}{
		{name: "compressed data over the limit", limit: compressedSize - 1, wantErr: wal_domain.ErrSnapshotTooLarge},
		{name: "decompressed data over the limit", limit: decompressedSize - 1, wantErr: wal_domain.ErrSnapshotTooLarge},
		{name: "decompressed data exactly at the limit", limit: decompressedSize, wantErr: nil},
		{name: "a limit below one keeps the default", limit: 0, wantErr: nil},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			snapshot, err := NewDiskSnapshot(t.Context(), config, newTestCodec(),
				withMaxSnapshotDataSize[string, testValue](testCase.limit))
			require.NoError(t, err)
			t.Cleanup(func() { _ = snapshot.Close() })

			loaded, err := collectEntries(snapshot.Load(t.Context()))
			if testCase.wantErr != nil {
				assert.ErrorIs(t, err, testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, entries, loaded)
		})
	}
}

func TestLimitedDataReader_MarksDecoderMemoryErrors(t *testing.T) {
	for _, decoderErr := range []error{zstd.ErrDecoderSizeExceeded, zstd.ErrWindowSizeExceeded} {
		reader := &limitedDataReader{reader: iotest.ErrReader(decoderErr), remaining: 10, limit: 10}
		_, err := reader.Read(make([]byte, 4))
		assert.ErrorIs(t, err, wal_domain.ErrSnapshotTooLarge)
		assert.ErrorIs(t, err, decoderErr)
	}
	reader := &limitedDataReader{reader: iotest.ErrReader(io.ErrUnexpectedEOF), remaining: 0, limit: 10}
	_, err := reader.Read(make([]byte, 4))
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.NotErrorIs(t, err, wal_domain.ErrSnapshotTooLarge)
}

func TestDiskSnapshot_FailedWriteRemovesTempFile(t *testing.T) {
	injected := errors.New("injected disk failure")
	testCases := []struct {
		inject  func(sandbox *safedisk.MockSandbox, file *safedisk.MockFileHandle)
		name    string
		wantErr string
	}{
		{name: "write", wantErr: "writing snapshot header", inject: func(_ *safedisk.MockSandbox, file *safedisk.MockFileHandle) { file.WriteErr = injected }},
		{name: "write at", wantErr: "writing snapshot header", inject: func(_ *safedisk.MockSandbox, file *safedisk.MockFileHandle) { file.WriteAtErr = injected }},
		{name: "sync", wantErr: "syncing snapshot file", inject: func(_ *safedisk.MockSandbox, file *safedisk.MockFileHandle) { file.SyncErr = injected }},
		{name: "close", wantErr: "closing snapshot file", inject: func(_ *safedisk.MockSandbox, file *safedisk.MockFileHandle) { file.CloseErr = injected }},
		{name: "rename", wantErr: "renaming snapshot file", inject: func(sandbox *safedisk.MockSandbox, _ *safedisk.MockFileHandle) { sandbox.RenameErr = injected }},
	}
	for _, testCase := range testCases {
		for _, compressed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/compressed=%v", testCase.name, compressed), func(t *testing.T) {
				snapshot := newMockSandboxSnapshot(t, compressed)
				sandbox, ok := snapshot.sandbox.(*safedisk.MockSandbox)
				require.True(t, ok)
				tempName := snapshot.config.SnapshotFileName + ".tmp"
				testCase.inject(sandbox, sandbox.AddFile(tempName, nil))

				err := snapshot.Save(t.Context(), streamTestEntries(30))
				require.ErrorIs(t, err, injected)
				assert.ErrorContains(t, err, testCase.wantErr)
				assert.Nil(t, sandbox.GetFile(tempName), "the temp file is removed")
				assert.Nil(t, sandbox.GetFile(snapshot.config.SnapshotFileName), "no snapshot is published")
			})
		}
	}
}

func TestDiskSnapshot_SavesThroughMockSandbox(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", compressed), func(t *testing.T) {
			snapshot := newMockSandboxSnapshot(t, compressed)
			entries := streamTestEntries(30)
			require.NoError(t, snapshot.Save(t.Context(), entries))
			loaded, err := collectEntries(snapshot.Load(t.Context()))
			require.NoError(t, err)
			assert.Equal(t, entries, loaded)
		})
	}
}

func TestBinaryCodec_AppendCapacityUsesValueSizeHint(t *testing.T) {
	hinting := NewBinaryCodec[string, testValue](appendingKeyCodec{}, hintingValueCodec{})
	plain := NewBinaryCodec[string, testValue](appendingKeyCodec{}, appendingValueCodec{})
	overhead := lengthSize + crcSize + minPayloadSize + appendKeySizeEstimate

	testCases := []struct {
		codec *BinaryCodec[string, testValue]
		name  string
		entry wal_domain.Entry[string, testValue]
		want  int
	}{
		{name: "no hint", codec: plain, entry: wal_domain.Entry[string, testValue]{Operation: wal_domain.OpSet, Value: testValue{Count: 5000}}, want: appendBufferCapacity},
		{name: "small hint", codec: hinting, entry: wal_domain.Entry[string, testValue]{Operation: wal_domain.OpSet, Value: testValue{Count: 10}}, want: appendBufferCapacity},
		{name: "large hint", codec: hinting, entry: wal_domain.Entry[string, testValue]{Operation: wal_domain.OpSet, Value: testValue{Count: 5000}}, want: overhead + 5000},
		{name: "hint past the entry limit", codec: hinting, entry: wal_domain.Entry[string, testValue]{Operation: wal_domain.OpSet, Value: testValue{Count: 2 * maxEntrySize}}, want: lengthSize + maxEntrySize},
		{name: "delete has no value", codec: hinting, entry: wal_domain.Entry[string, testValue]{Operation: wal_domain.OpDelete, Value: testValue{Count: 5000}}, want: appendBufferCapacity},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, testCase.codec.appendCapacity(testCase.entry))
		})
	}

	entry := wal_domain.Entry[string, testValue]{Operation: wal_domain.OpSet, Key: "k", Value: testValue{Name: strings.Repeat("v", 3000), Count: 3000}}
	result, err := hinting.EncodeWithLengthAndCRC(entry)
	require.NoError(t, err)
	defer result.Release()
	assert.Equal(t, 4096, cap(result.Data), "the buffer comes from the pool class the hint selects")
}

// newMockSandboxSnapshot returns a snapshot store over an in-memory sandbox.
func newMockSandboxSnapshot(t *testing.T, compressed bool) *DiskSnapshot[string, testValue] {
	t.Helper()
	config := wal_domain.Config{Dir: "/snapshots", EnableCompression: compressed, CompressionLevel: 3}.WithDefaults()
	sandbox := safedisk.NewMockSandbox("/snapshots", safedisk.ModeReadWrite)
	snapshot := &DiskSnapshot[string, testValue]{
		clock:       clock.RealClock(),
		sandbox:     sandbox,
		codec:       newTestCodec(),
		encoder:     nil,
		decoder:     nil,
		config:      config,
		maxDataSize: defaultMaxSnapshotDataSize,
		mu:          sync.Mutex{},
	}
	if compressed {
		require.NoError(t, snapshot.initialiseCompression(t.Context(), sandbox))
	}
	t.Cleanup(func() { _ = snapshot.Close() })
	return snapshot
}
