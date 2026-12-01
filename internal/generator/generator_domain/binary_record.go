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
	"fmt"

	"github.com/cespare/xxhash/v2"

	"piko.sh/safeconv"
)

const (
	// binaryRecordVersionSize is the size of the version that follows a record's magic.
	binaryRecordVersionSize = 4

	// binaryRecordChecksumSize is the size of the checksum that ends a record.
	binaryRecordChecksumSize = 8

	// binaryRecordHashSize is the size of a fixed 64-bit hash field.
	binaryRecordHashSize = 8
)

// binaryRecordReader reads the length-prefixed fields of a record body, checking every
// bound before anything is allocated for it.
type binaryRecordReader struct {
	// invalid is the error every malformed field wraps.
	invalid error

	// data is the record body without its checksum.
	data []byte

	// offset is the next byte to read.
	offset int
}

// count reads an entry count bounded by both the configured limit and the space left in
// the record.
//
// Takes limit (int) which bounds the count. A negative limit permits only zero.
// Takes minimumEntryBytes (int) which bounds the minimum size of each entry. Values below
// one count as one byte.
//
// Returns int which is the count.
// Returns error which wraps the reader's invalid error for a malformed count or a count
// above either bound.
func (r *binaryRecordReader) count(limit, minimumEntryBytes int) (int, error) {
	value, read := binary.Uvarint(r.data[r.offset:])
	if read <= 0 {
		return 0, fmt.Errorf("malformed count: %w", r.invalid)
	}
	if value > safeconv.IntToUint64(limit) {
		return 0, fmt.Errorf("count %d over the limit %d: %w", value, limit, r.invalid)
	}
	r.offset += read
	if remaining := len(r.data) - r.offset; value > safeconv.IntToUint64(remaining/max(minimumEntryBytes, 1)) {
		return 0, fmt.Errorf("count %d needs more than the %d bytes left: %w", value, remaining, r.invalid)
	}
	return safeconv.Uint64ToInt(value), nil
}

// unsigned reads an unsigned varint.
//
// Returns uint64 which is the value.
// Returns error when it is malformed, wrapping the reader's invalid error.
func (r *binaryRecordReader) unsigned() (uint64, error) {
	value, read := binary.Uvarint(r.data[r.offset:])
	if read <= 0 {
		return 0, fmt.Errorf("malformed integer: %w", r.invalid)
	}
	r.offset += read
	return value, nil
}

// signed reads a signed varint.
//
// Returns int64 which is the value.
// Returns error when it is malformed, wrapping the reader's invalid error.
func (r *binaryRecordReader) signed() (int64, error) {
	value, read := binary.Varint(r.data[r.offset:])
	if read <= 0 {
		return 0, fmt.Errorf("malformed integer: %w", r.invalid)
	}
	r.offset += read
	return value, nil
}

// hash reads a fixed 64-bit hash.
//
// Returns uint64 which is the hash.
// Returns error when the record is truncated, wrapping the reader's invalid error.
func (r *binaryRecordReader) hash() (uint64, error) {
	if r.offset+binaryRecordHashSize > len(r.data) {
		return 0, fmt.Errorf("truncated hash: %w", r.invalid)
	}
	value := binary.LittleEndian.Uint64(r.data[r.offset:])
	r.offset += binaryRecordHashSize
	return value, nil
}

// flag reads a single byte that must be 0 or 1.
//
// Returns bool which is true for 1.
// Returns error when the byte is missing or not a flag, wrapping the reader's invalid
// error.
func (r *binaryRecordReader) flag() (bool, error) {
	if r.offset >= len(r.data) {
		return false, fmt.Errorf("truncated flag: %w", r.invalid)
	}
	value := r.data[r.offset]
	if value > 1 {
		return false, fmt.Errorf("flag %d: %w", value, r.invalid)
	}
	r.offset++
	return value == 1, nil
}

// text reads a length-prefixed string no longer than limit.
//
// Takes limit (int) which bounds the length.
//
// Returns string which is the string.
// Returns error when it is malformed or too long, wrapping the reader's invalid error.
func (r *binaryRecordReader) text(limit int) (string, error) {
	length, err := r.count(limit, 1)
	if err != nil {
		return "", err
	}
	if r.offset+length > len(r.data) {
		return "", fmt.Errorf("truncated string: %w", r.invalid)
	}
	value := string(r.data[r.offset : r.offset+length])
	r.offset += length
	return value, nil
}

// finish checks that nothing trails the last field.
//
// Returns error when bytes remain, wrapping the reader's invalid error.
func (r *binaryRecordReader) finish() error {
	if r.offset != len(r.data) {
		return fmt.Errorf("%d trailing bytes: %w", len(r.data)-r.offset, r.invalid)
	}
	return nil
}

// binaryRecordHeader starts a record with its magic and version.
//
// Takes magic (string) which identifies the record kind.
// Takes version (uint32) which versions its layout.
//
// Returns []byte which holds the header, ready for fields to be appended.
func binaryRecordHeader(magic string, version uint32) []byte {
	return binary.LittleEndian.AppendUint32([]byte(magic), version)
}

// sealBinaryRecord ends a record with the checksum of everything before it.
//
// Takes record ([]byte) which is the complete record body.
//
// Returns []byte which is the sealed record.
func sealBinaryRecord(record []byte) []byte {
	return binary.LittleEndian.AppendUint64(record, xxhash.Sum64(record))
}

// appendBinaryString appends a length-prefixed string.
//
// Takes record ([]byte) which receives the string.
// Takes value (string) which is the string.
//
// Returns []byte which is the extended record.
func appendBinaryString(record []byte, value string) []byte {
	record = binary.AppendUvarint(record, safeconv.IntToUint64(len(value)))
	return append(record, value...)
}

// openBinaryRecord checks a record's magic, version and checksum and returns a reader
// over its fields.
//
// Takes data ([]byte) which is the sealed record.
// Takes magic (string) which the record must start with.
// Takes version (uint32) which the record must carry.
// Takes invalid (error) which every failure wraps.
//
// Returns *binaryRecordReader which reads the fields after the header.
// Returns error when the header or checksum does not match, wrapping invalid.
func openBinaryRecord(data []byte, magic string, version uint32, invalid error) (*binaryRecordReader, error) {
	headerSize := len(magic) + binaryRecordVersionSize
	if len(data) < headerSize+binaryRecordChecksumSize || string(data[:len(magic)]) != magic {
		return nil, fmt.Errorf("missing header: %w", invalid)
	}
	if got := binary.LittleEndian.Uint32(data[len(magic):headerSize]); got != version {
		return nil, fmt.Errorf("version %d, want %d: %w", got, version, invalid)
	}
	body := data[:len(data)-binaryRecordChecksumSize]
	if xxhash.Sum64(body) != binary.LittleEndian.Uint64(data[len(body):]) {
		return nil, fmt.Errorf("checksum mismatch: %w", invalid)
	}
	return &binaryRecordReader{invalid: invalid, data: body, offset: headerSize}, nil
}

// appendBinaryFlag appends a flag byte.
//
// Takes record ([]byte) which receives the flag.
// Takes value (bool) which is the flag.
//
// Returns []byte which is the extended record.
func appendBinaryFlag(record []byte, value bool) []byte {
	if value {
		return append(record, 1)
	}
	return append(record, 0)
}
