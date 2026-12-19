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
	"errors"
	"fmt"
	"maps"
	"slices"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
)

const (
	// maxPageOutputKeyLength bounds a persisted key.
	maxPageOutputKeyLength = 128

	// maxPageOutputPathLength bounds a recorded path.
	maxPageOutputPathLength = 4096
)

var (
	// errPageOutputLedgerInvalid reports a persisted ledger that is truncated, corrupt, of
	// another schema or beyond its bounds. Such a ledger is ignored, never trusted.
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

// encodePageOutputLedger serialises records as a checksummed Periwinkle frame in key
// order.
//
// The frame is verified against the limits registered for readers, so a ledger that could
// not be read back is never written.
//
// Takes records (pageOutputRecords) which are the records to persist.
// Takes maxRecords (int) which bounds the records the reader accepts.
//
// Returns []byte which is the encoded ledger.
// Returns error when the records exceed the reader's limits, wrapping
// errPageOutputLedgerInvalid when there are more than maxRecords.
func encodePageOutputLedger(records pageOutputRecords, maxRecords int) ([]byte, error) {
	if len(records) > maxRecords {
		return nil, fmt.Errorf("%d records, limit %d: %w", len(records), maxRecords, errPageOutputLedgerInvalid)
	}
	ledger := generation_state_pwk.PageOutputLedger{
		Records: make([]generation_state_pwk.PageOutputRecord, 0, len(records)),
	}
	for _, key := range slices.Sorted(maps.Keys(records)) {
		file := records[key]
		ledger.Records = append(ledger.Records, generation_state_pwk.PageOutputRecord{
			Key:                string(key),
			Path:               file.path,
			Size:               file.size,
			ModTimeNanoseconds: file.modTimeNanos,
			ContentHash:        file.contentHash,
		})
	}
	pageOutputLedgerDefault.Ensure()
	frame, err := generation_state_pwk.EncodePageOutputLedger(nil, &ledger, wire.WithChecksum(true))
	if err != nil {
		return nil, fmt.Errorf("encoding the page output ledger: %w", err)
	}
	return frame, nil
}

// decodePageOutputLedger verifies a persisted ledger and checks its keys and paths.
//
// Takes data ([]byte) which is the persisted ledger frame.
// Takes maxRecords (int) which bounds the records accepted.
//
// Returns pageOutputRecords which holds the records.
// Returns error which wraps errPageOutputLedgerInvalid when any check fails.
func decodePageOutputLedger(data []byte, maxRecords int) (pageOutputRecords, error) {
	pageOutputLedgerDefault.Ensure()
	view, err := generation_state_pwk.OpenPageOutputLedger(data, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPageOutputLedgerInvalid, err)
	}
	count := view.RecordsLen()
	if count > maxRecords {
		return nil, fmt.Errorf("%d records, limit %d: %w", count, maxRecords, errPageOutputLedgerInvalid)
	}
	records := make(pageOutputRecords, count)
	for index := range count {
		key, file, err := readPageOutputRecord(view.RecordsAt(index))
		if err != nil {
			return nil, err
		}
		records[key] = file
	}
	return records, nil
}

// readPageOutputRecord checks and converts one ledger record.
//
// The frame verifier already rejects repeated keys, since records are sorted by key.
//
// Takes record (generation_state_pwk.PageOutputRecordView) which is the record.
//
// Returns PageOutputKey which is the key.
// Returns pageOutputFile which is the recorded file.
// Returns error which wraps errPageOutputLedgerInvalid when a field is not valid.
func readPageOutputRecord(record generation_state_pwk.PageOutputRecordView) (PageOutputKey, pageOutputFile, error) {
	key := record.Key()
	if key == "" || len(key) > maxPageOutputKeyLength {
		return "", pageOutputFile{}, fmt.Errorf("key of %d bytes: %w", len(key), errPageOutputLedgerInvalid)
	}
	filePath := record.Path()
	if err := validateStagedPath(filePath); err != nil {
		return "", pageOutputFile{}, fmt.Errorf("%w: %w", errPageOutputLedgerInvalid, err)
	}
	if record.Size() < 0 {
		return "", pageOutputFile{}, fmt.Errorf("negative size: %w", errPageOutputLedgerInvalid)
	}
	return PageOutputKey(key), pageOutputFile{
		path:         filePath,
		size:         record.Size(),
		modTimeNanos: record.ModTimeNanoseconds(),
		contentHash:  record.ContentHash(),
	}, nil
}
