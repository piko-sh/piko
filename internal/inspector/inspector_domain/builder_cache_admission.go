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

package inspector_domain

import (
	"context"
	"errors"
	"fmt"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// errCacheEntryEmpty reports a persisted entry without type data.
	errCacheEntryEmpty = errors.New("persisted type cache entry has no type data")

	// errCacheEntryEncoderVersion reports a persisted entry written by another encoder.
	errCacheEntryEncoderVersion = errors.New("persisted type cache entry was written by another encoder version")

	// errCacheEntryModuleRoot reports a persisted entry built for another module root.
	errCacheEntryModuleRoot = errors.New("persisted type cache entry was built for another module root")
)

// admitFromCache validates the encoder version, module root and packages of a decoded
// entry before use. It logs and invalidates a rejected entry.
//
// Takes cacheKey (string) which identifies the persisted entry.
// Takes request (inspector_dto.TypeBuildRequest) which names the module root.
//
// Returns *inspector_dto.TypeCacheEntry which is the admitted entry, or nil on a miss or
// a rejection.
func (m *TypeBuilder) admitFromCache(ctx context.Context, cacheKey string, request inspector_dto.TypeBuildRequest) *inspector_dto.TypeCacheEntry {
	ctx, l := logger_domain.From(ctx, log)
	entry, err := m.loadCachedTypeData(ctx, cacheKey)
	if err != nil || entry == nil {
		l.Internal(ctx, "[INSPECTOR] CACHE MISS or error.", logger_domain.Error(err))
		return nil
	}

	if err := admitCacheEntry(entry, cacheEntryModuleRoot(request)); err != nil {
		l.Warn(ctx, "Rejected persisted type data; rebuilding",
			logger_domain.String(logKeyCacheKey, cacheKey[:min(cacheKeyLogPrefixLength, len(cacheKey))]),
			logger_domain.Error(err))
		if invalidateErr := m.provider.InvalidateCache(ctx, cacheKey); invalidateErr != nil {
			l.Warn(ctx, "Failed to delete rejected type data", logger_domain.Error(invalidateErr))
		}
		return nil
	}
	return entry
}

// admitCacheEntry checks a persisted entry against the current encoder and the request.
//
// Takes entry (*inspector_dto.TypeCacheEntry) which is the persisted entry.
// Takes moduleRoot (string) which is the module root of the request. The check is skipped
// when either side is empty, as for an entry that records no module root.
//
// Returns error which names the first check that failed, or nil when the entry is
// admitted.
func admitCacheEntry(entry *inspector_dto.TypeCacheEntry, moduleRoot string) error {
	if entry.TypeData == nil {
		return errCacheEntryEmpty
	}
	if entry.EncoderVersion != encoderVersion {
		return fmt.Errorf("%w: entry %d, current %d", errCacheEntryEncoderVersion, entry.EncoderVersion, encoderVersion)
	}
	if moduleRoot != "" && entry.ModuleRoot != "" && entry.ModuleRoot != moduleRoot {
		return fmt.Errorf("%w: entry %q, request %q", errCacheEntryModuleRoot, entry.ModuleRoot, moduleRoot)
	}
	restoreEmptyPackageMaps(entry.TypeData)
	if err := validate(entry.TypeData); err != nil {
		return fmt.Errorf("persisted type data failed validation: %w", err)
	}
	return nil
}

// restoreEmptyPackageMaps restores empty maps omitted by serialisation so decoded
// packages satisfy the encoder's invariants.
//
// Takes typeData (*inspector_dto.TypeData) which is freshly decoded and not yet shared.
func restoreEmptyPackageMaps(typeData *inspector_dto.TypeData) {
	if typeData.Packages == nil {
		typeData.Packages = make(map[string]*inspector_dto.Package)
	}
	if typeData.FileToPackage == nil {
		typeData.FileToPackage = make(map[string]string)
	}
	for _, pkg := range typeData.Packages {
		if pkg == nil {
			continue
		}
		if pkg.FileImports == nil {
			pkg.FileImports = make(map[string]map[string]string)
		}
		if pkg.NamedTypes == nil {
			pkg.NamedTypes = make(map[string]*inspector_dto.Type)
		}
		if pkg.Funcs == nil {
			pkg.Funcs = make(map[string]*inspector_dto.Function)
		}
	}
}

// newCacheEntry wraps freshly encoded type data with the facts admission checks.
//
// Takes request (inspector_dto.TypeBuildRequest) which names the module root.
// Takes typeData (*inspector_dto.TypeData) which is the encoded type data.
//
// Returns inspector_dto.TypeCacheEntry which is ready to persist.
func newCacheEntry(request inspector_dto.TypeBuildRequest, typeData *inspector_dto.TypeData) inspector_dto.TypeCacheEntry {
	return inspector_dto.TypeCacheEntry{
		TypeData:                   typeData,
		StoreKey:                   "",
		ExternalPackages:           nil,
		ModulePackageKeys:          nil,
		ModuleRoot:                 cacheEntryModuleRoot(request),
		ReplaceDirectories:         nil,
		EncoderVersion:             encoderVersion,
		ReplaceDirectoriesRecorded: false,
	}
}

// cacheEntryModuleRoot returns the module root a request's persisted entry belongs to.
//
// Takes request (inspector_dto.TypeBuildRequest) which identifies the build.
//
// Returns string which is the universe key's module root, or the loader's base directory
// when the request carries no universe key.
func cacheEntryModuleRoot(request inspector_dto.TypeBuildRequest) string {
	if request.Universe.ModuleRoot != "" {
		return request.Universe.ModuleRoot
	}
	return request.Config.BaseDir
}
