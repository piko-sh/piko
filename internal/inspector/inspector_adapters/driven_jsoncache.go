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
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"

	"piko.sh/json"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

// JSONCache persists type data as JSON and prunes entries according to its retention
// policy.
type JSONCache struct {
	// sandbox provides sandboxed file system operations for cache storage.
	sandbox safedisk.Sandbox

	// retention prunes the directory after each save and once at start-up.
	retention *typeCacheRetention

	// startupPrune runs the first prune on the cache's first use.
	startupPrune sync.Once

	// maxFileBytes limits the size of cache files read into memory.
	maxFileBytes int64
}

// JSONCacheOption configures a JSONCache.
type JSONCacheOption func(*JSONCache)

// jsonCacheHeader is the first line of a JSON cache file.
type jsonCacheHeader struct {
	// ModuleRoot is the module root the entry was built for.
	ModuleRoot string `json:"moduleRoot"`

	// EncoderVersion is the version of the encoder that produced the type data.
	EncoderVersion int `json:"encoderVersion"`

	// FormatVersion is the version of the file layout. A file of another version is deleted
	// and rebuilt.
	FormatVersion int `json:"formatVersion"`
}

// jsonCacheReplaceRecord is the second line of a JSON cache file.
type jsonCacheReplaceRecord struct {
	// Directories lists, sorted, the directories of the packages the build loaded from local
	// replace targets.
	Directories []string `json:"directories"`

	// Recorded is true when the writer recorded Directories.
	Recorded bool `json:"recorded"`
}

const (
	// jsonCacheSuffix is the file extension of JSON cache entries.
	jsonCacheSuffix = ".json"

	// jsonCacheHeaderSlack is the room the header line needs beyond the module root.
	jsonCacheHeaderSlack = 256

	// jsonEscapedByteGrowth bounds the bytes needed for one input byte in a JSON escape.
	jsonEscapedByteGrowth = 6

	// maxJSONCacheHeaderLength allows a header with a fully escaped, maximum-length module
	// root.
	maxJSONCacheHeaderLength = maxTypeCacheModuleRootLength*jsonEscapedByteGrowth + jsonCacheHeaderSlack

	// jsonCacheFormatVersion is the layout version written in every header. The second
	// version adds the replace-target record line.
	jsonCacheFormatVersion = 2
)

var (
	_ inspector_domain.TypeDataProvider = (*JSONCache)(nil)
)

// NewJSONCache creates a JSON cache in the sandbox root with the default retention
// policy.
//
// Takes sandbox (safedisk.Sandbox) which provides sandboxed filesystem access to the
// cache directory.
// Takes opts (...JSONCacheOption) which adjust the cache.
//
// Returns *JSONCache which is ready for use.
func NewJSONCache(sandbox safedisk.Sandbox, opts ...JSONCacheOption) *JSONCache {
	cache := &JSONCache{
		sandbox:      sandbox,
		retention:    newTypeCacheRetention(sandbox, jsonCacheSuffix, readJSONCacheModuleRoot, DefaultTypeCacheRetentionPolicy(), clock.RealClock()),
		startupPrune: sync.Once{},
		maxFileBytes: defaultTypeCacheMaxFileBytes,
	}
	for _, opt := range opts {
		opt(cache)
	}
	return cache
}

// WithJSONCacheMaxFileBytes sets the largest file the cache can read.
//
// Reads of larger files return a cache miss.
//
// Takes maxFileBytes (int64) which sets the byte limit when positive.
//
// Returns JSONCacheOption which applies the bound.
func WithJSONCacheMaxFileBytes(maxFileBytes int64) JSONCacheOption {
	return func(cache *JSONCache) {
		if maxFileBytes > 0 {
			cache.maxFileBytes = maxFileBytes
		}
	}
}

// GetTypeData reads a cached type build and marks it as used. It attempts to delete
// entries with invalid headers or corrupt data.
//
// Takes cacheKey (string) which identifies the cached entry to fetch.
//
// Returns *inspector_dto.TypeCacheEntry which holds the type data and its header.
// Returns error when the cache directory or key is empty, the cache file does not exist,
// or the cached data cannot be read.
func (fc *JSONCache) GetTypeData(ctx context.Context, cacheKey string) (*inspector_dto.TypeCacheEntry, error) {
	if fc.sandbox == nil || cacheKey == "" {
		return nil, errors.New("file cache provider requires a sandbox and key")
	}
	fc.pruneOnFirstUse(ctx)

	fileName := jsonCacheFileName(cacheKey)
	data, _, err := fc.sandbox.ReadFileLimit(fileName, fc.maxFileBytes)
	if err != nil {
		return nil, fmt.Errorf("cache miss or read error for key %s: %w", cacheKey, err)
	}

	headerLine, rest, found := bytes.Cut(data, []byte{'\n'})
	var header jsonCacheHeader
	if !found || inspector_dto.CacheAPI.Unmarshal(headerLine, &header) != nil || header.EncoderVersion == 0 || header.FormatVersion != jsonCacheFormatVersion {
		_ = fc.sandbox.Remove(fileName)
		return nil, fmt.Errorf("cache file for key %s has no current header: %w", cacheKey, errTypeCacheHeaderMissing)
	}
	replaceLine, body, found := bytes.Cut(rest, []byte{'\n'})
	var replace jsonCacheReplaceRecord
	if !found || inspector_dto.CacheAPI.Unmarshal(replaceLine, &replace) != nil {
		_ = fc.sandbox.Remove(fileName)
		return nil, fmt.Errorf("cache file for key %s has no replace-target record: %w", cacheKey, errTypeCacheHeaderMissing)
	}

	var typeData inspector_dto.TypeData
	if err := inspector_dto.CacheAPI.Unmarshal(body, &typeData); err != nil {
		_ = fc.sandbox.Remove(fileName)
		return nil, fmt.Errorf("failed to unmarshal corrupt cache file for key %s: %w", cacheKey, err)
	}
	fc.retention.touch(fileName)
	return &inspector_dto.TypeCacheEntry{
		TypeData:                   &typeData,
		StoreKey:                   "",
		ExternalPackages:           nil,
		ModulePackageKeys:          nil,
		ModuleRoot:                 header.ModuleRoot,
		ReplaceDirectories:         replace.Directories,
		EncoderVersion:             header.EncoderVersion,
		ReplaceDirectoriesRecorded: replace.Recorded,
	}, nil
}

// SaveTypeData atomically replaces the cached build for the key and then prunes the
// directory.
//
// Takes cacheKey (string) which identifies the cache entry.
// Takes entry (inspector_dto.TypeCacheEntry) which holds the type data and its header.
//
// Returns error when the sandbox or key is empty, or when any file operation fails. A
// failed prune is logged, not returned.
func (fc *JSONCache) SaveTypeData(ctx context.Context, cacheKey string, entry inspector_dto.TypeCacheEntry) error {
	if fc.sandbox == nil || cacheKey == "" {
		return errors.New("file cache saver requires a sandbox and key")
	}

	if err := fc.sandbox.MkdirAll(".", defaultDirPerm); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}
	fc.pruneOnFirstUse(ctx)

	headerLine, err := json.Marshal(jsonCacheHeader{ModuleRoot: entry.ModuleRoot, EncoderVersion: entry.EncoderVersion, FormatVersion: jsonCacheFormatVersion})
	if err != nil {
		return fmt.Errorf("failed to marshal type cache header: %w", err)
	}
	replaceLine, err := json.Marshal(jsonCacheReplaceRecord{Directories: entry.ReplaceDirectories, Recorded: entry.ReplaceDirectoriesRecorded})
	if err != nil {
		return fmt.Errorf("failed to marshal the replace-target record: %w", err)
	}
	encodedData, err := json.Marshal(entry.TypeData)
	if err != nil {
		return fmt.Errorf("failed to marshal type data for caching: %w", err)
	}

	fileData := make([]byte, 0, len(headerLine)+len(replaceLine)+2+len(encodedData))
	fileData = append(fileData, headerLine...)
	fileData = append(fileData, '\n')
	fileData = append(fileData, replaceLine...)
	fileData = append(fileData, '\n')
	fileData = append(fileData, encodedData...)
	if err := fc.sandbox.WriteFileAtomic(jsonCacheFileName(cacheKey), fileData, defaultFilePerm); err != nil {
		return fmt.Errorf("failed to write cache file atomically: %w", err)
	}

	fc.pruneAndLog(ctx)
	return nil
}

// InvalidateCache removes the cached TypeData for the given key.
//
// Takes cacheKey (string) which identifies the cache entry to remove.
//
// Returns error when the sandbox or key is empty, or when the file cannot be removed.
func (fc *JSONCache) InvalidateCache(_ context.Context, cacheKey string) error {
	if fc.sandbox == nil || cacheKey == "" {
		return errors.New("file cache invalidator requires a sandbox and key")
	}

	fileName := jsonCacheFileName(cacheKey)
	err := fc.sandbox.Remove(fileName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove cache file %s: %w", fileName, err)
	}
	return nil
}

// ClearCache removes all cached data from the cache directory.
//
// Returns error when the sandbox is not set or the directory cannot be removed.
func (fc *JSONCache) ClearCache(_ context.Context) error {
	if fc.sandbox == nil {
		return errors.New("file cache requires a sandbox to clear")
	}

	if err := fc.sandbox.RemoveAll("."); err != nil {
		return fmt.Errorf("failed to clear cache directory: %w", err)
	}
	return nil
}

// pruneOnFirstUse prunes the directory once, on the cache's first read or write in this
// process.
func (fc *JSONCache) pruneOnFirstUse(ctx context.Context) {
	fc.startupPrune.Do(func() { fc.pruneAndLog(ctx) })
}

// pruneAndLog prunes the directory and logs a failure instead of returning it.
func (fc *JSONCache) pruneAndLog(ctx context.Context) {
	if _, err := fc.retention.prune(); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Pruning the JSON type cache failed", logger_domain.Error(err))
	}
}

// jsonCacheFileName returns the file name of the entry for a cache key.
//
// Takes cacheKey (string) which identifies the entry.
//
// Returns string which is the file name inside the cache directory.
func jsonCacheFileName(cacheKey string) string {
	return typeCacheFilePrefix + cacheKey + jsonCacheSuffix
}

// readJSONCacheModuleRoot decodes the module root from the JSON header line.
//
// Takes sandbox (safedisk.Sandbox) which holds the cache directory.
// Takes fileName (string) which is the cache file.
//
// Returns string which is the module root.
// Returns error when the file is unreadable or lacks a valid, newline-terminated header
// within maxJSONCacheHeaderLength bytes.
func readJSONCacheModuleRoot(sandbox safedisk.Sandbox, fileName string) (string, error) {
	file, err := sandbox.Open(fileName)
	if err != nil {
		return "", fmt.Errorf("opening %s: %w", fileName, err)
	}
	defer func() { _ = file.Close() }()

	limited := &io.LimitedReader{R: file, N: maxJSONCacheHeaderLength}
	headerLine, err := bufio.NewReader(limited).ReadBytes('\n')
	if err != nil {
		if errors.Is(err, io.EOF) && limited.N == 0 {
			return "", fmt.Errorf("%w: %s: longer than %d bytes", errJSONCacheHeaderTooLong, fileName, maxJSONCacheHeaderLength)
		}
		return "", fmt.Errorf("%w: %s: %w", errTypeCacheHeaderMissing, fileName, err)
	}
	var header jsonCacheHeader
	if err := inspector_dto.CacheAPI.Unmarshal(headerLine, &header); err != nil {
		return "", fmt.Errorf("%w: %s: %w", errTypeCacheHeaderMissing, fileName, err)
	}
	return header.ModuleRoot, nil
}
