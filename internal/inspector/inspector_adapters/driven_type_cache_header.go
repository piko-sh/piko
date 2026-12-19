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
	"io"
	"math"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// maxTypeCacheModuleRootLength bounds the module root a header may carry.
	maxTypeCacheModuleRootLength = 64 * 1024

	// defaultTypeCacheMaxFileBytes limits the size of cache files read into memory by
	// default.
	defaultTypeCacheMaxFileBytes = safedisk.DefaultReadFileMaxBytes

	// maxTypeCacheStoreKeyLength limits the byte length of each store or memo key.
	maxTypeCacheStoreKeyLength = 1024

	// maxTypeCacheExternalPackages limits the counts of external packages and module package
	// keys separately.
	maxTypeCacheExternalPackages = 1 << 20

	// maxTypeCachePackagePathLength limits each package path in bytes.
	maxTypeCachePackagePathLength = 4096

	// maxTypeCacheReplaceDirectories bounds the replace-target package directories a header
	// may carry.
	maxTypeCacheReplaceDirectories = 1 << 16

	// maxTypeCacheDirectoryLength bounds one replace-target package directory.
	maxTypeCacheDirectoryLength = 64 * 1024

	// maxTypeCacheHeaderStringBytes sets the frame's string limit to the largest field
	// limit.
	maxTypeCacheHeaderStringBytes = max(maxTypeCacheModuleRootLength, maxTypeCacheDirectoryLength)

	// typeCacheHeaderMinimumBytes is the size of the fixed part of a header frame.
	typeCacheHeaderMinimumBytes = wire.HeaderSize
)

var (
	// errTypeCacheHeaderBeyondFile reports a header frame that extends past the end of the
	// file.
	errTypeCacheHeaderBeyondFile = fmt.Errorf("%w: header longer than the file", errCorruptTypeData)

	// errTypeCacheHeaderMissing reports a file without a recognised cache header.
	errTypeCacheHeaderMissing = errors.New("type cache file has no header")

	// errTypeCacheHeaderOutOfRange reports a header field beyond its bound.
	errTypeCacheHeaderOutOfRange = errors.New("type cache header field out of range")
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

	// replaceDirectoriesRecorded is true when the writer recorded replaceDirectories.
	replaceDirectoriesRecorded bool
}

// appendTypeCacheHeader writes a header frame after the existing bytes of destination.
//
// Takes destination ([]byte) which receives the frame. Its spare capacity is used first,
// so the caller can reserve room for the type data frame that follows.
// Takes header (typeCacheHeader) which is the header to write.
// Takes options (wire.EncodeOptions) which configure encoding. The encoder checks the
// frame against the registered limits unless options carry their own.
//
// Returns []byte which is destination followed by the header frame.
// Returns error when a field is beyond its bound or the frame cannot be encoded.
func appendTypeCacheHeader(destination []byte, header typeCacheHeader, options wire.EncodeOptions) ([]byte, error) {
	if err := checkTypeCacheHeaderBounds(header); err != nil {
		return nil, err
	}
	if header.encoderVersion < 0 || header.encoderVersion > math.MaxUint32 {
		return nil, fmt.Errorf("%w: encoder version %d", errTypeCacheHeaderOutOfRange, header.encoderVersion)
	}
	record := type_data_pwk.TypeCacheHeader{
		ModulePackageKeys:          header.modulePackageKeys,
		ModuleRoot:                 header.moduleRoot,
		StoreKey:                   header.storeKey,
		ExternalPackages:           header.externalPackages,
		ReplaceDirectories:         header.replaceDirectories,
		SavedAtUnixNano:            header.savedAtUnixNano,
		EncoderVersion:             safeconv.IntToUint32(header.encoderVersion),
		ReplaceDirectoriesRecorded: header.replaceDirectoriesRecorded,
	}
	typeCacheHeaderDefault.Ensure()
	encoded, err := type_data_pwk.EncodeTypeCacheHeaderWithOptions(destination, &record, options)
	if err != nil {
		return nil, fmt.Errorf("encoding type cache header: %w", err)
	}
	return encoded, nil
}

// splitTypeCacheHeader verifies the cache header and separates the stored type data.
//
// Takes data ([]byte) which holds the whole file and backs both results.
//
// Returns typeCacheHeader which contains the decoded header.
// Returns []byte which holds the unverified, possibly compressed type data.
// Returns error when the header is missing, malformed, too large or fails verification.
func splitTypeCacheHeader(data []byte) (typeCacheHeader, []byte, error) {
	size, err := typeCacheHeaderFrameSize(data)
	if err != nil {
		return typeCacheHeader{}, nil, err
	}
	if size > len(data) {
		return typeCacheHeader{}, nil, errTypeCacheHeaderBeyondFile
	}
	header, err := openTypeCacheHeader(data[:size])
	if err != nil {
		return typeCacheHeader{}, nil, err
	}
	return header, data[size:], nil
}

// openTypeCacheHeader verifies one header frame and copies its fields out of the view.
//
// Takes frame ([]byte) which holds exactly the header frame. Header strings borrow it.
//
// Returns typeCacheHeader which is the decoded header.
// Returns error which wraps errTypeDataSchemaMismatch for a header from another schema,
// errTypeDataLimitExceeded for a frame beyond the limits, and errCorruptTypeData when the
// frame fails verification or a field is beyond its bound.
func openTypeCacheHeader(frame []byte) (typeCacheHeader, error) {
	typeCacheHeaderDefault.Ensure()
	view, err := type_data_pwk.OpenTypeCacheHeader(frame, nil)
	if err != nil {
		return typeCacheHeader{}, classifyTypeDataOpenError(err)
	}
	header := typeCacheHeader{
		modulePackageKeys:          headerModulePackageKeys(&view),
		moduleRoot:                 view.ModuleRootPinned(),
		storeKey:                   view.StoreKeyPinned(),
		externalPackages:           pwkframe.ReadStrings(view.ExternalPackagesLen(), view.ExternalPackagesPinnedAt),
		replaceDirectories:         pwkframe.ReadStrings(view.ReplaceDirectoriesLen(), view.ReplaceDirectoriesPinnedAt),
		encoderVersion:             int(view.EncoderVersion()),
		savedAtUnixNano:            view.SavedAtUnixNano(),
		replaceDirectoriesRecorded: view.ReplaceDirectoriesRecorded(),
	}
	if err := checkTypeCacheHeaderBounds(header); err != nil {
		return typeCacheHeader{}, fmt.Errorf("%w: %w", errCorruptTypeData, err)
	}
	return header, nil
}

// typeCacheHeaderFrameSize reads the declared length of the cache header frame.
//
// Takes data ([]byte) which starts with the fixed part of the frame.
//
// Returns int which is the declared length in bytes.
// Returns error which matches errTypeCacheHeaderMissing if the header is missing,
// unreadable or has the wrong root, or errCorruptTypeData if the declared length is too
// small.
func typeCacheHeaderFrameSize(data []byte) (int, error) {
	if len(data) < typeCacheHeaderMinimumBytes {
		return 0, errTypeCacheHeaderMissing
	}
	frameHeader, err := wire.ParseHeader(data)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errTypeCacheHeaderMissing, err)
	}
	if frameHeader.RootSectionID != type_data_pwk.RootTypeCacheHeaderSectionID {
		return 0, fmt.Errorf("%w: the file starts with another frame", errTypeCacheHeaderMissing)
	}
	if frameHeader.TotalByteLength < typeCacheHeaderMinimumBytes {
		return 0, fmt.Errorf("%w: header frame length %d", errCorruptTypeData, frameHeader.TotalByteLength)
	}
	return int(frameHeader.TotalByteLength), nil
}

// readTypeCacheHeader reads and verifies the header frame of a cache file without reading
// the type data.
//
// Takes sandbox (safedisk.Sandbox) which holds the cache directory.
// Takes fileName (string) which is the cache file.
// Takes maxBytes (int64) which bounds how much is read. The registered limits bound the
// header frame itself.
//
// Returns typeCacheHeader which is the decoded header.
// Returns error when the read fails or the header is missing, malformed, too large or
// fails verification.
func readTypeCacheHeader(sandbox safedisk.Sandbox, fileName string, maxBytes int64) (typeCacheHeader, error) {
	file, err := sandbox.Open(fileName)
	if err != nil {
		return typeCacheHeader{}, fmt.Errorf("opening %s: %w", fileName, err)
	}
	defer func() { _ = file.Close() }()

	fixed := make([]byte, typeCacheHeaderMinimumBytes)
	if _, err := io.ReadFull(file, fixed); err != nil {
		return typeCacheHeader{}, fmt.Errorf("%w: %s: %w", errTypeCacheHeaderMissing, fileName, err)
	}
	size, err := typeCacheHeaderFrameSize(fixed)
	if err != nil {
		return typeCacheHeader{}, fmt.Errorf("%s: %w", fileName, err)
	}
	if int64(size) > maxBytes {
		return typeCacheHeader{}, fmt.Errorf("%w: %s: header frame of %d bytes exceeds %d", errTypeDataLimitExceeded, fileName, size, maxBytes)
	}
	frame := make([]byte, size)
	copy(frame, fixed)
	if _, err := io.ReadFull(file, frame[len(fixed):]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return typeCacheHeader{}, fmt.Errorf("%s: %w", fileName, errTypeCacheHeaderBeyondFile)
		}
		return typeCacheHeader{}, fmt.Errorf("reading the header of %s: %w", fileName, err)
	}
	header, err := openTypeCacheHeader(frame)
	if err != nil {
		return typeCacheHeader{}, fmt.Errorf("%s: %w", fileName, err)
	}
	return header, nil
}

// checkTypeCacheHeaderBounds checks string lengths and entry counts in a cache header.
//
// Takes header (typeCacheHeader) which supplies the fields to check.
//
// Returns error which wraps errTypeCacheHeaderOutOfRange for the first violation, or nil
// if all fields fit.
func checkTypeCacheHeaderBounds(header typeCacheHeader) error {
	switch {
	case len(header.moduleRoot) > maxTypeCacheModuleRootLength:
		return fmt.Errorf("%w: module root of %d bytes", errTypeCacheHeaderOutOfRange, len(header.moduleRoot))
	case len(header.storeKey) > maxTypeCacheStoreKeyLength:
		return fmt.Errorf("%w: store key of %d bytes", errTypeCacheHeaderOutOfRange, len(header.storeKey))
	case len(header.externalPackages) > maxTypeCacheExternalPackages:
		return fmt.Errorf("%w: %d external packages", errTypeCacheHeaderOutOfRange, len(header.externalPackages))
	case len(header.modulePackageKeys) > maxTypeCacheExternalPackages:
		return fmt.Errorf("%w: %d module package keys", errTypeCacheHeaderOutOfRange, len(header.modulePackageKeys))
	case len(header.replaceDirectories) > maxTypeCacheReplaceDirectories:
		return fmt.Errorf("%w: %d replace directories", errTypeCacheHeaderOutOfRange, len(header.replaceDirectories))
	}
	for _, path := range header.externalPackages {
		if len(path) > maxTypeCachePackagePathLength {
			return fmt.Errorf("%w: external package path of %d bytes", errTypeCacheHeaderOutOfRange, len(path))
		}
	}
	for path, key := range header.modulePackageKeys {
		if len(path) > maxTypeCachePackagePathLength || len(key) > maxTypeCacheStoreKeyLength {
			return fmt.Errorf("%w: module package key for a path of %d bytes", errTypeCacheHeaderOutOfRange, len(path))
		}
	}
	for _, directory := range header.replaceDirectories {
		if len(directory) > maxTypeCacheDirectoryLength {
			return fmt.Errorf("%w: replace directory of %d bytes", errTypeCacheHeaderOutOfRange, len(directory))
		}
	}
	return nil
}

// headerModulePackageKeys maps module package paths to memo keys.
//
// Takes view (*type_data_pwk.TypeCacheHeaderView) which supplies the verified header.
//
// Returns map[string]string which borrows both paths and keys from the frame, or nil when
// the header has no keys.
func headerModulePackageKeys(view *type_data_pwk.TypeCacheHeaderView) map[string]string {
	count := view.ModulePackageKeysLen()
	if count == 0 {
		return nil
	}
	keys := make(map[string]string, count)
	for index := range count {
		keys[view.ModulePackageKeysKeyPinnedAt(index)] = view.ModulePackageKeysValuePinnedAt(index)
	}
	return keys
}
