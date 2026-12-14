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
	"errors"
	"fmt"
	"sync/atomic"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	// minimumFrameCapacity reserves space for a type data frame.
	minimumFrameCapacity = 64 * 1024

	// maxEstimatedFrameCapacity limits the frame capacity reserved from an estimate.
	maxEstimatedFrameCapacity = 256 << 20

	// frameHeadroomDivisor sets the extra room reserved for a frame, as a fraction
	// (1/frameHeadroomDivisor) of the estimated size.
	frameHeadroomDivisor = 8
)

var (
	// errUnknownTypeDataFormat marks a cache miss for a format this build cannot read.
	errUnknownTypeDataFormat = errors.New("type cache entry holds data in an unknown format")
)

// typeCacheFileCodec reads and writes cache files with a verified header and an
// optionally compressed type data frame.
//
// The header stays uncompressed so readers can inspect it without decoding type data.
//
// Concurrency: The codec is safe for concurrent use.
type typeCacheFileCodec struct {
	// frames compresses type data frames on write and reads both compressed and plain
	// frames.
	frames *framecompress.Codec

	// bytesPerPackage tracks the last frame's average package size for buffer allocation.
	bytesPerPackage atomic.Int64

	// maxFileBytes is the largest cache file read back. ConfigureFrameLimits bounds the
	// frames inside it.
	maxFileBytes int64
}

// encode writes a cache file for an entry.
//
// The header records the encoder version because the types extracted by the inspector can
// change without a schema change.
//
// Takes entry (inspector_dto.TypeCacheEntry) which is the entry to write.
// Takes savedAtUnixNano (int64) which is the save time to record.
//
// Returns []byte which is the whole file.
// Returns error when the type data is nil, a header field is beyond its bound, a frame
// cannot be encoded within the registered limits, or the file is larger than the codec
// reads back.
func (c *typeCacheFileCodec) encode(entry inspector_dto.TypeCacheEntry, savedAtUnixNano int64) ([]byte, error) {
	if entry.TypeData == nil {
		return nil, fmt.Errorf("%w: nil type data", errCorruptTypeData)
	}
	packages := max(len(entry.TypeData.Packages), 1)
	estimate := int64(packages) * c.bytesPerPackage.Load()
	reserved := max(minimumFrameCapacity, int(min(estimate+estimate/frameHeadroomDivisor, maxEstimatedFrameCapacity)))
	frame, err := appendTypeDataFrame(make([]byte, 0, reserved), entry.TypeData, cacheTypeDataEncodeOptions)
	if err != nil {
		return nil, err
	}
	c.bytesPerPackage.Store(int64(len(frame) / packages))
	stored, err := c.frames.Encode(frame)
	if err != nil {
		return nil, fmt.Errorf("storing type data frame: %w", err)
	}
	file, err := appendTypeCacheHeader(nil, typeCacheHeader{
		modulePackageKeys:          entry.ModulePackageKeys,
		moduleRoot:                 entry.ModuleRoot,
		storeKey:                   entry.StoreKey,
		externalPackages:           entry.ExternalPackages,
		replaceDirectories:         entry.ReplaceDirectories,
		encoderVersion:             entry.EncoderVersion,
		savedAtUnixNano:            savedAtUnixNano,
		replaceDirectoriesRecorded: entry.ReplaceDirectoriesRecorded,
	}, cacheHeaderEncodeOptions)
	if err != nil {
		return nil, err
	}
	if size := int64(len(file) + len(stored)); size > c.maxFileBytes {
		return nil, fmt.Errorf("%w: %w: cache file of %d bytes, limit %d", errTypeDataLimitExceeded, wire.ErrLimitExceeded, size, c.maxFileBytes)
	}
	return append(file, stored...), nil
}

// decode splits a cache file into its header and frame and decodes both.
//
// Takes data ([]byte) which is the whole file. Decoded strings borrow it or the
// decompressed frame.
//
// Returns *inspector_dto.TypeCacheEntry which holds the decoded entry, not yet admitted.
// Returns int64 which is the save time the header records, in Unix nanoseconds.
// Returns error when the header is missing or damaged, the frame was written for another
// schema or in an unknown format, exceeds the limits, or fails verification.
func (c *typeCacheFileCodec) decode(data []byte) (*inspector_dto.TypeCacheEntry, int64, error) {
	header, frame, err := c.split(data)
	if err != nil {
		return nil, 0, err
	}
	typeData, err := decodeTypeDataFrame(frame, nil)
	if errors.Is(err, errTypeDataSchemaMismatch) {
		return nil, 0, fmt.Errorf("cache schema version mismatch, invalidated: %w", err)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("failed to decode cache file: %w", err)
	}
	return headerEntry(header, typeData), header.savedAtUnixNano, nil
}

// openSegment verifies the header and checks package admission rules without decoding the
// packages.
//
// Takes data ([]byte) which holds the whole file. The header and packages may borrow the
// buffer, so callers must never modify or reuse it.
// Takes scratch (*wire.VerifyScratch) which supplies reusable verification storage, or
// nil.
//
// Returns *inspector_dto.TypeCacheEntry which holds the header without type data.
// Returns []inspector_domain.EncodedPackage which restores empty maps when each package
// is decoded.
// Returns int64 which is the save time in Unix nanoseconds.
// Returns error when either frame is invalid, incompatible or too large, or a package
// fails admission.
func (c *typeCacheFileCodec) openSegment(data []byte, scratch *wire.VerifyScratch) (*inspector_dto.TypeCacheEntry, []inspector_domain.EncodedPackage, int64, error) {
	header, frame, err := c.split(data)
	if err != nil {
		return nil, nil, 0, err
	}
	opened, packages, err := openViewTypeData(frame, typeDataDefault.Limits(wire.WithVerifyScratch(scratch)), true)
	if errors.Is(err, errTypeDataSchemaMismatch) {
		return nil, nil, 0, fmt.Errorf("cache schema version mismatch, invalidated: %w", err)
	}
	if err != nil {
		return nil, nil, 0, fmt.Errorf("failed to open type store segment: %w", err)
	}
	if err := validateTypeDataView(&opened.view); err != nil {
		return nil, nil, 0, fmt.Errorf("type store segment failed validation: %w", err)
	}
	return headerEntry(header, nil), packages, header.savedAtUnixNano, nil
}

// split verifies the header before opening the stored type data.
//
// Takes data ([]byte) which holds the whole file and backs the header strings.
//
// Returns typeCacheHeader which contains the decoded header.
// Returns []byte which holds the unverified frame and aliases data unless decompressed.
// Returns error which wraps a header error, errUnknownTypeDataFormat for an unknown
// format, errTypeDataLimitExceeded for an oversized frame or errCorruptTypeData for other
// decompression failures.
func (c *typeCacheFileCodec) split(data []byte) (typeCacheHeader, []byte, error) {
	header, stored, err := splitTypeCacheHeader(data)
	if err != nil {
		return typeCacheHeader{}, nil, fmt.Errorf("unusable cache header: %w", err)
	}
	frame, err := c.frames.Decode(stored)
	switch {
	case err == nil:
		return header, frame, nil
	case errors.Is(err, framecompress.ErrUnknownFormat):
		return typeCacheHeader{}, nil, fmt.Errorf("%w: %w", errUnknownTypeDataFormat, err)
	case errors.Is(err, framecompress.ErrFrameTooLarge):
		return typeCacheHeader{}, nil, fmt.Errorf("%w: %w", errTypeDataLimitExceeded, err)
	default:
		return typeCacheHeader{}, nil, fmt.Errorf("%w: %w", errCorruptTypeData, err)
	}
}

// close releases the codec's compression state.
//
// Returns error when the compression state cannot be released.
func (c *typeCacheFileCodec) close() error {
	return c.frames.Close()
}

// newTypeCacheFileCodec creates a codec for cache files up to maxFileBytes.
//
// Takes maxFileBytes (int64) which is the largest cache file read back.
// Takes compress (bool) which compresses type data frames on write when true. Both
// compressed and plain frames are read either way.
//
// Returns *typeCacheFileCodec which is ready for use.
func newTypeCacheFileCodec(maxFileBytes int64, compress bool) *typeCacheFileCodec {
	return &typeCacheFileCodec{
		frames:          framecompress.New(typeDataDefault.Limits(), framecompress.WithCompression(compress)),
		bytesPerPackage: atomic.Int64{},
		maxFileBytes:    maxFileBytes,
	}
}

// discardable reports whether to remove a file after a read failure.
//
// Takes err (error) which describes the read failure.
//
// Returns bool which is false for unknown formats and oversized frames because another
// build or configuration may accept them.
func discardable(err error) bool {
	return !errors.Is(err, errUnknownTypeDataFormat) && !errors.Is(err, errTypeDataLimitExceeded)
}

// headerEntry builds a cache entry from a header and its type data.
//
// Takes header (typeCacheHeader) which holds the entry's facts.
// Takes typeData (*inspector_dto.TypeData) which is the decoded type data, or nil for a
// segment served lazily.
//
// Returns *inspector_dto.TypeCacheEntry which holds the entry.
func headerEntry(header typeCacheHeader, typeData *inspector_dto.TypeData) *inspector_dto.TypeCacheEntry {
	return &inspector_dto.TypeCacheEntry{
		TypeData:                   typeData,
		StoreKey:                   header.storeKey,
		ExternalPackages:           header.externalPackages,
		ModulePackageKeys:          header.modulePackageKeys,
		ModuleRoot:                 header.moduleRoot,
		ReplaceDirectories:         header.replaceDirectories,
		EncoderVersion:             header.encoderVersion,
		ReplaceDirectoriesRecorded: header.replaceDirectoriesRecorded,
	}
}
