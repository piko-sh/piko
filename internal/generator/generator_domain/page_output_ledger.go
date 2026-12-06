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

package generator_domain

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"

	"piko.sh/safeconv"
)

const (
	// pageOutputLedgerMagic starts every persisted ledger.
	pageOutputLedgerMagic = "PKOUTLDG"

	// pageOutputLedgerVersion versions the persisted ledger layout. A ledger of another
	// version is ignored.
	pageOutputLedgerVersion uint32 = 2

	// maxPageOutputKeyLength bounds a persisted key.
	maxPageOutputKeyLength = 128

	// maxPageOutputPathLength bounds a recorded path.
	maxPageOutputPathLength = 4096

	// minimumPageOutputRecordBytes is the encoded size of a record with a one-byte key,
	// path, size and modification time, including length prefixes and the content hash.
	minimumPageOutputRecordBytes = 6 + binaryRecordHashSize
)

var (
	// errPageOutputLedgerInvalid reports a persisted ledger that is truncated, corrupt, of
	// another version or beyond its bounds. Such a ledger is ignored, never trusted.
	errPageOutputLedgerInvalid = errors.New("invalid page output ledger")
)

// pageOutputFile records the path, metadata and content hash of a committed page output.
type pageOutputFile struct {
	// path is the slash-separated path relative to the project root, under dist/.
	path string

	// size is the file's size in bytes as written.
	size int64

	// modTimeNanos is the file's modification time as written, in Unix nanoseconds.
	modTimeNanos int64

	// contentHash is the xxhash of the content as written.
	contentHash uint64
}

// PageOutputFileStat is what a cheap stat reports about a generated file.
type PageOutputFileStat struct {
	// Size is the file's size in bytes.
	Size int64

	// ModTimeNanos is the file's modification time in Unix nanoseconds.
	ModTimeNanos int64
}

// pageOutputRecords maps each page output key to its committed file.
type pageOutputRecords map[PageOutputKey]pageOutputFile

// encodePageOutputLedger serialises records in key order, ending with a checksum of
// everything before it.
//
// Takes records (pageOutputRecords) which are the records to persist.
//
// Returns []byte which is the encoded ledger.
func encodePageOutputLedger(records pageOutputRecords) []byte {
	ledger := binaryRecordHeader(pageOutputLedgerMagic, pageOutputLedgerVersion)
	ledger = binary.AppendUvarint(ledger, safeconv.IntToUint64(len(records)))
	for _, key := range slices.Sorted(maps.Keys(records)) {
		file := records[key]
		ledger = appendBinaryString(ledger, string(key))
		ledger = appendBinaryString(ledger, file.path)
		ledger = binary.AppendVarint(ledger, file.size)
		ledger = binary.AppendVarint(ledger, file.modTimeNanos)
		ledger = binary.LittleEndian.AppendUint64(ledger, file.contentHash)
	}
	return sealBinaryRecord(ledger)
}

// decodePageOutputLedger checks the format, bounds, paths and checksum of a persisted
// ledger.
//
// Lengths are checked before allocation. Duplicate keys and trailing bytes are rejected.
//
// Takes data ([]byte) which is the persisted ledger.
// Takes maxRecords (int) which bounds the records accepted.
//
// Returns pageOutputRecords which holds the records.
// Returns error which wraps errPageOutputLedgerInvalid when any check fails.
func decodePageOutputLedger(data []byte, maxRecords int) (pageOutputRecords, error) {
	reader, err := openBinaryRecord(data, pageOutputLedgerMagic, pageOutputLedgerVersion, errPageOutputLedgerInvalid)
	if err != nil {
		return nil, err
	}
	count, err := reader.count(maxRecords, minimumPageOutputRecordBytes)
	if err != nil {
		return nil, err
	}
	records := make(pageOutputRecords, count)
	for range count {
		key, file, err := readPageOutputRecord(reader)
		if err != nil {
			return nil, err
		}
		if _, duplicate := records[key]; duplicate {
			return nil, fmt.Errorf("key %s repeated: %w", key, errPageOutputLedgerInvalid)
		}
		records[key] = file
	}
	if err := reader.finish(); err != nil {
		return nil, err
	}
	return records, nil
}

// readPageOutputRecord reads one key and its file.
//
// Takes reader (*binaryRecordReader) which is positioned at the record.
//
// Returns PageOutputKey which is the key.
// Returns pageOutputFile which is the recorded file.
// Returns error which wraps errPageOutputLedgerInvalid when a field is malformed.
func readPageOutputRecord(reader *binaryRecordReader) (PageOutputKey, pageOutputFile, error) {
	key, err := reader.text(maxPageOutputKeyLength)
	if err != nil {
		return "", pageOutputFile{}, err
	}
	if key == "" {
		return "", pageOutputFile{}, fmt.Errorf("empty key: %w", errPageOutputLedgerInvalid)
	}
	filePath, err := reader.text(maxPageOutputPathLength)
	if err != nil {
		return "", pageOutputFile{}, err
	}
	if err := validateStagedPath(filePath); err != nil {
		return "", pageOutputFile{}, fmt.Errorf("%w: %w", errPageOutputLedgerInvalid, err)
	}
	size, err := reader.signed()
	if err != nil {
		return "", pageOutputFile{}, err
	}
	if size < 0 {
		return "", pageOutputFile{}, fmt.Errorf("negative size: %w", errPageOutputLedgerInvalid)
	}
	modTime, err := reader.signed()
	if err != nil {
		return "", pageOutputFile{}, err
	}
	contentHash, err := reader.hash()
	if err != nil {
		return "", pageOutputFile{}, err
	}
	return PageOutputKey(key), pageOutputFile{path: filePath, size: size, modTimeNanos: modTime, contentHash: contentHash}, nil
}
