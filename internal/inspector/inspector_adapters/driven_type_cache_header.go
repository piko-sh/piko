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

package inspector_adapters

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"

	"github.com/cespare/xxhash/v2"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// typeCacheHeaderMagic identifies the supported binary type cache format.
	typeCacheHeaderMagic = "PKTYPES5"

	// typeCacheHeaderFixedSize is the size of the magic, the encoder version and the module
	// root length.
	typeCacheHeaderFixedSize = len(typeCacheHeaderMagic) + typeCacheHeaderFieldSize + typeCacheHeaderFieldSize

	// typeCacheHeaderFieldSize is the size in bytes of each little-endian uint32 field in
	// the fixed header.
	typeCacheHeaderFieldSize = 4

	// maxTypeCacheModuleRootLength bounds the module root a header may carry.
	maxTypeCacheModuleRootLength = 64 * 1024

	// initialTypeCacheHeaderRead sets the initial buffer size for binary header reads.
	initialTypeCacheHeaderRead = 64 * 1024

	// defaultTypeCacheMaxFileBytes limits the size of cache files read into memory by
	// default.
	defaultTypeCacheMaxFileBytes = safedisk.DefaultReadFileMaxBytes

	// maxTypeCacheStoreKeyLength bounds the store key a header may carry.
	maxTypeCacheStoreKeyLength = 1024

	// maxTypeCacheExternalPackages bounds the external package names a header may carry.
	maxTypeCacheExternalPackages = 1 << 20

	// maxTypeCachePackagePathLength bounds one external package name.
	maxTypeCachePackagePathLength = 4096

	// maxTypeCacheReplaceDirectories bounds the replace-target package directories a header
	// may carry.
	maxTypeCacheReplaceDirectories = 1 << 16

	// maxTypeCacheDirectoryLength bounds one replace-target package directory.
	maxTypeCacheDirectoryLength = 64 * 1024

	// typeCacheLengthSize is the size of one length prefix.
	typeCacheLengthSize = 4

	// typeCacheChecksumSize is the size of the checksum ending the header.
	typeCacheChecksumSize = 8

	// typeCacheSavedAtSize is the size of the save time recorded before the checksum.
	typeCacheSavedAtSize = 8
)

var (
	// errTypeCacheHeaderBeyondFile reports a header field that extends past the end of the
	// file.
	errTypeCacheHeaderBeyondFile = fmt.Errorf("%w: header longer than the file", errCorruptTypeData)

	// errTypeCacheHeaderMissing reports a file without a recognised cache header.
	errTypeCacheHeaderMissing = errors.New("type cache file has no header")

	// errJSONCacheHeaderTooLong reports a JSON cache header line longer than any valid
	// header.
	errJSONCacheHeaderTooLong = errors.New("JSON type cache header line is too long")
)

// typeCacheHeader is the part of a persisted entry stored ahead of the type data.
type typeCacheHeader struct {
	// modulePackageKeys maps module-layer package paths to their encode memo keys.
	modulePackageKeys map[string]string

	// moduleRoot is the module root the entry was built for.
	moduleRoot string

	// storeKey names the external type store a layered entry or a store segment belongs to,
	// or empty for an entry holding its whole closure.
	storeKey string

	// externalPackages lists the external packages a layered entry needs from the store.
	externalPackages []string

	// replaceDirectories lists the directories of the replace-target packages the build
	// loaded.
	replaceDirectories []string

	// encoderVersion is the version of the encoder that produced the type data.
	encoderVersion int

	// savedAtUnixNano records the write time in Unix nanoseconds and orders encodings of the
	// same package.
	savedAtUnixNano int64

	// checksum is the xxhash of the header after the magic, up to the checksum, and of the
	// payload that follows the header.
	checksum uint64

	// replaceDirectoriesRecorded is true when the writer recorded replaceDirectories.
	replaceDirectoriesRecorded bool
}

// headerFieldReader reads length-prefixed header fields, keeping the first error.
type headerFieldReader struct {
	// err records the first field error and prevents further decoding.
	err error

	// data holds the available prefix of the cache file.
	data []byte

	// offset is the position of the next field.
	offset int
}

// externalPackages reads the counted list of external package paths.
//
// Returns []string which holds the paths, or is nil for an empty list. Discard the result
// if the reader records an error.
func (r *headerFieldReader) externalPackages() []string {
	count := r.length(maxTypeCacheExternalPackages)
	if count == 0 || r.err != nil {
		return nil
	}
	paths := make([]string, 0, min(count, len(r.data)/typeCacheLengthSize))
	for index := 0; index < count && r.err == nil; index++ {
		paths = append(paths, r.lengthPrefixed(maxTypeCachePackagePathLength))
	}
	return paths
}

// modulePackageKeys reads the counted list of module package paths and memo keys.
//
// Returns map[string]string which holds the package keys, or is nil for an empty list.
// Discard the result if the reader records an error.
func (r *headerFieldReader) modulePackageKeys() map[string]string {
	count := r.length(maxTypeCacheExternalPackages)
	if count == 0 || r.err != nil {
		return nil
	}
	keys := make(map[string]string, min(count, len(r.data)/(2*typeCacheLengthSize)))
	for index := 0; index < count && r.err == nil; index++ {
		path := r.lengthPrefixed(maxTypeCachePackagePathLength)
		keys[path] = r.lengthPrefixed(maxTypeCacheStoreKeyLength)
	}
	return keys
}

// replaceDirectories reads the counted list of replace-target package directories.
//
// Returns []string which holds the directories, or is nil for an empty list. Discard the
// result if the reader records an error.
func (r *headerFieldReader) replaceDirectories() []string {
	count := r.length(maxTypeCacheReplaceDirectories)
	if count == 0 || r.err != nil {
		return nil
	}
	directories := make([]string, 0, min(count, len(r.data)/typeCacheLengthSize))
	for index := 0; index < count && r.err == nil; index++ {
		directories = append(directories, r.lengthPrefixed(maxTypeCacheDirectoryLength))
	}
	return directories
}

// length reads one length prefix.
//
// Takes limit (int) which is the largest accepted value.
//
// Returns int which is the length, zero after an error.
func (r *headerFieldReader) length(limit int) int {
	if r.err != nil {
		return 0
	}
	if r.offset+typeCacheLengthSize > len(r.data) {
		r.err = errTypeCacheHeaderBeyondFile
		return 0
	}
	value := int(binary.LittleEndian.Uint32(r.data[r.offset:]))
	r.offset += typeCacheLengthSize
	if value > limit {
		r.err = fmt.Errorf("%w: header field length %d out of range", errCorruptTypeData, value)
		return 0
	}
	return value
}

// savedAt reads the save time recorded before the checksum.
//
// Returns int64 which is the save time in Unix nanoseconds, zero after an error.
func (r *headerFieldReader) savedAt() int64 {
	if r.err != nil {
		return 0
	}
	if r.offset+typeCacheSavedAtSize > len(r.data) {
		r.err = errTypeCacheHeaderBeyondFile
		return 0
	}
	value := binary.LittleEndian.Uint64(r.data[r.offset:])
	r.offset += typeCacheSavedAtSize
	if value > math.MaxInt64 {
		r.err = fmt.Errorf("%w: save time out of range", errCorruptTypeData)
		return 0
	}
	return int64(value)
}

// checksum reads the checksum ending the header.
//
// Returns uint64 which is the checksum, zero after an error.
func (r *headerFieldReader) checksum() uint64 {
	if r.err != nil {
		return 0
	}
	if r.offset+typeCacheChecksumSize > len(r.data) {
		r.err = errTypeCacheHeaderBeyondFile
		return 0
	}
	value := binary.LittleEndian.Uint64(r.data[r.offset:])
	r.offset += typeCacheChecksumSize
	return value
}

// lengthPrefixed reads one length-prefixed string.
//
// Takes limit (int) which is the longest accepted string.
//
// Returns string which is the field, empty after an error.
func (r *headerFieldReader) lengthPrefixed(limit int) string {
	size := r.length(limit)
	if r.err != nil {
		return ""
	}
	if r.offset+size > len(r.data) {
		r.err = errTypeCacheHeaderBeyondFile
		return ""
	}
	value := string(r.data[r.offset : r.offset+size])
	r.offset += size
	return value
}

// appendTypeCacheHeader writes a header in front of a payload.
//
// Takes header (typeCacheHeader) which is the header to write.
// Takes payloadSize (int) which is the size the caller will append, used to size the
// buffer.
//
// Returns []byte which holds the header with capacity for the payload.
func appendTypeCacheHeader(header typeCacheHeader, payloadSize int) []byte {
	layeredSize := typeCacheLengthSize + len(header.storeKey) + 2*typeCacheLengthSize
	for _, path := range header.externalPackages {
		layeredSize += typeCacheLengthSize + len(path)
	}
	for path, key := range header.modulePackageKeys {
		layeredSize += 2*typeCacheLengthSize + len(path) + len(key)
	}
	layeredSize += 2 * typeCacheLengthSize
	for _, directory := range header.replaceDirectories {
		layeredSize += typeCacheLengthSize + len(directory)
	}
	layeredSize += typeCacheSavedAtSize + typeCacheChecksumSize
	buffer := make([]byte, 0, typeCacheHeaderFixedSize+len(header.moduleRoot)+layeredSize+payloadSize)
	buffer = append(buffer, typeCacheHeaderMagic...)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(max(header.encoderVersion, 0))) //nolint:gosec // encoder versions are small positive constants
	buffer = appendLengthPrefixed(buffer, header.moduleRoot)
	buffer = appendLengthPrefixed(buffer, header.storeKey)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(len(header.externalPackages))) //nolint:gosec // bounded by maxTypeCacheExternalPackages on read
	for _, path := range header.externalPackages {
		buffer = appendLengthPrefixed(buffer, path)
	}
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(len(header.modulePackageKeys))) //nolint:gosec // bounded by maxTypeCacheExternalPackages on read
	for _, path := range slices.Sorted(maps.Keys(header.modulePackageKeys)) {
		buffer = appendLengthPrefixed(buffer, path)
		buffer = appendLengthPrefixed(buffer, header.modulePackageKeys[path])
	}
	buffer = appendReplaceDirectories(buffer, header)
	buffer = binary.LittleEndian.AppendUint64(buffer, uint64(max(header.savedAtUnixNano, 0))) //nolint:gosec // clamped to non-negative
	return binary.LittleEndian.AppendUint64(buffer, 0)
}

// sealTypeCacheFile writes the checksum of a file's header fields and payload into the
// end of its header.
//
// Takes file ([]byte) which holds the header and the payload.
// Takes headerSize (int) which is the size of the header, checksum included.
func sealTypeCacheFile(file []byte, headerSize int) {
	binary.LittleEndian.PutUint64(file[headerSize-typeCacheChecksumSize:], typeCacheChecksum(file, headerSize))
}

// typeCacheChecksum hashes the header after the magic and the following payload,
// excluding the checksum field.
//
// Takes file ([]byte) which holds the header and the payload.
// Takes headerSize (int) which is the size of the header, checksum included.
//
// Returns uint64 which is the checksum.
func typeCacheChecksum(file []byte, headerSize int) uint64 {
	hasher := xxhash.New()
	_, _ = hasher.Write(file[len(typeCacheHeaderMagic) : headerSize-typeCacheChecksumSize])
	_, _ = hasher.Write(file[headerSize:])
	return hasher.Sum64()
}

// appendReplaceDirectories appends whether the replace-target directories were recorded,
// then their counted list.
//
// Takes buffer ([]byte) which receives the fields.
// Takes header (typeCacheHeader) which holds the directories.
//
// Returns []byte which is the extended buffer.
func appendReplaceDirectories(buffer []byte, header typeCacheHeader) []byte {
	recorded := uint32(0)
	if header.replaceDirectoriesRecorded {
		recorded = 1
	}
	buffer = binary.LittleEndian.AppendUint32(buffer, recorded)
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(len(header.replaceDirectories))) //nolint:gosec // bounded by maxTypeCacheReplaceDirectories on read
	for _, directory := range header.replaceDirectories {
		buffer = appendLengthPrefixed(buffer, directory)
	}
	return buffer
}

// appendLengthPrefixed appends a string preceded by its little-endian length.
//
// Takes buffer ([]byte) which receives the string.
// Takes value (string) which is the string to append.
//
// Returns []byte which is the extended buffer.
func appendLengthPrefixed(buffer []byte, value string) []byte {
	buffer = binary.LittleEndian.AppendUint32(buffer, uint32(len(value))) //nolint:gosec // bounded by the per-field limits on read
	return append(buffer, value...)
}

// splitTypeCacheHeader separates a cache file into its header and payload, checking the
// header fields and the payload against the header's checksum.
//
// Takes data ([]byte) which is the whole cache file.
//
// Returns typeCacheHeader which is the decoded header.
// Returns []byte which is the payload after the header.
// Returns error when the header is missing or malformed or the file does not match its
// checksum.
func splitTypeCacheHeader(data []byte) (typeCacheHeader, []byte, error) {
	header, size, err := parseTypeCacheHeader(data)
	if err != nil {
		return typeCacheHeader{}, nil, err
	}
	if typeCacheChecksum(data, size) != header.checksum {
		return typeCacheHeader{}, nil, fmt.Errorf("%w: checksum mismatch", errCorruptTypeData)
	}
	return header, data[size:], nil
}

// parseTypeCacheHeader decodes the header at the start of data.
//
// Takes data ([]byte) which starts with the header.
//
// Returns typeCacheHeader which is the decoded header.
// Returns int which is the header's size in bytes.
// Returns error when the header is missing or malformed.
func parseTypeCacheHeader(data []byte) (typeCacheHeader, int, error) {
	encoderVersion, moduleRootLength, err := parseFixedTypeCacheHeader(data)
	if err != nil {
		return typeCacheHeader{}, 0, err
	}
	size := typeCacheHeaderFixedSize + moduleRootLength
	if size > len(data) {
		return typeCacheHeader{}, 0, errTypeCacheHeaderBeyondFile
	}
	reader := headerFieldReader{err: nil, data: data, offset: size}
	var header typeCacheHeader
	header.encoderVersion = encoderVersion
	header.moduleRoot = string(data[typeCacheHeaderFixedSize:size])
	header.storeKey = reader.lengthPrefixed(maxTypeCacheStoreKeyLength)
	header.externalPackages = reader.externalPackages()
	header.modulePackageKeys = reader.modulePackageKeys()
	header.replaceDirectoriesRecorded = reader.length(1) == 1
	header.replaceDirectories = reader.replaceDirectories()
	header.savedAtUnixNano = reader.savedAt()
	header.checksum = reader.checksum()
	if reader.err != nil {
		return typeCacheHeader{}, 0, reader.err
	}
	return header, reader.offset, nil
}

// parseFixedTypeCacheHeader decodes the fixed-size start of a header.
//
// Takes data ([]byte) which starts with the header.
//
// Returns encoderVersion (int) which is the recorded encoder version.
// Returns moduleRootLength (int) which is the length of the module root that follows.
// Returns err (error) when the magic is missing or the length is out of range.
func parseFixedTypeCacheHeader(data []byte) (encoderVersion int, moduleRootLength int, err error) {
	if len(data) < typeCacheHeaderFixedSize || !bytes.Equal(data[:len(typeCacheHeaderMagic)], []byte(typeCacheHeaderMagic)) {
		return 0, 0, errTypeCacheHeaderMissing
	}
	offset := len(typeCacheHeaderMagic)
	encoderVersion = int(binary.LittleEndian.Uint32(data[offset:]))
	moduleRootLength = int(binary.LittleEndian.Uint32(data[offset+typeCacheHeaderFieldSize:]))
	if moduleRootLength > maxTypeCacheModuleRootLength {
		return 0, 0, fmt.Errorf("%w: module root length %d out of range", errCorruptTypeData, moduleRootLength)
	}
	return encoderVersion, moduleRootLength, nil
}

// readTypeCacheHeaderModuleRoot reads only the header of a binary cache file and returns
// its module root, without reading the type data.
//
// Takes sandbox (safedisk.Sandbox) which holds the cache directory.
// Takes fileName (string) which is the cache file.
//
// Returns string which is the module root.
// Returns error when the file cannot be read or has no valid header.
func readTypeCacheHeaderModuleRoot(sandbox safedisk.Sandbox, fileName string) (string, error) {
	file, err := sandbox.Open(fileName)
	if err != nil {
		return "", fmt.Errorf("opening %s: %w", fileName, err)
	}
	defer func() { _ = file.Close() }()

	fixed := make([]byte, typeCacheHeaderFixedSize)
	if _, err := io.ReadFull(file, fixed); err != nil {
		return "", fmt.Errorf("%w: %s: %w", errTypeCacheHeaderMissing, fileName, err)
	}
	_, moduleRootLength, err := parseFixedTypeCacheHeader(fixed)
	if err != nil {
		return "", err
	}
	moduleRoot := make([]byte, moduleRootLength)
	if _, err := io.ReadFull(file, moduleRoot); err != nil {
		return "", fmt.Errorf("%w: %s: %w", errCorruptTypeData, fileName, err)
	}
	return string(moduleRoot), nil
}

// readTypeCacheHeader decodes a binary cache header without verifying the payload
// checksum.
//
// Takes sandbox (safedisk.Sandbox) which holds the cache directory.
// Takes fileName (string) which is the cache file.
// Takes maxBytes (int64) which limits the requested header size, with a minimum of
// typeCacheHeaderFixedSize.
//
// Returns typeCacheHeader which is the decoded header.
// Returns error when the read fails or the header is missing, malformed or too large.
func readTypeCacheHeader(sandbox safedisk.Sandbox, fileName string, maxBytes int64) (typeCacheHeader, error) {
	file, err := sandbox.Open(fileName)
	if err != nil {
		return typeCacheHeader{}, fmt.Errorf("opening %s: %w", fileName, err)
	}
	defer func() { _ = file.Close() }()

	limit := max(safeconv.Int64ToInt(maxBytes), typeCacheHeaderFixedSize)
	data := make([]byte, 0, min(initialTypeCacheHeaderRead, limit))
	for {
		read, readErr := io.ReadFull(file, data[len(data):cap(data)])
		data = data[:len(data)+read]
		header, _, parseErr := parseTypeCacheHeader(data)
		if parseErr == nil {
			return header, nil
		}
		if !errors.Is(parseErr, errTypeCacheHeaderBeyondFile) {
			return typeCacheHeader{}, fmt.Errorf("%s: %w", fileName, parseErr)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
				return typeCacheHeader{}, fmt.Errorf("%s: %w", fileName, parseErr)
			}
			return typeCacheHeader{}, fmt.Errorf("reading the header of %s: %w", fileName, readErr)
		}
		if cap(data) >= limit {
			return typeCacheHeader{}, fmt.Errorf("%w: %s: header longer than %d bytes", errCorruptTypeData, fileName, limit)
		}
		data = slices.Grow(data, min(cap(data), limit-cap(data)))
	}
}
