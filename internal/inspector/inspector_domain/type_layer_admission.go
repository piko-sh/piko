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
	"errors"
	"fmt"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

var (
	// errStoreSegmentStoreKey reports a persisted segment written for another store.
	errStoreSegmentStoreKey = errors.New("persisted store segment belongs to another store")
)

// admitStoreSegment checks the encoder version, store key and package data before
// accepting a segment.
//
// Decoded packages have empty maps restored in place before validation. Providers
// validate encoded packages in advance so they can stay encoded until first use.
//
// Takes segment (TypeStoreSegment) which is the segment as loaded.
// Takes storeKey (string) which is the store the segment was loaded for.
//
// Returns map[string]*PackageHandle which maps the segment's package paths to handles.
// Returns error when the segment must not be used.
func admitStoreSegment(segment TypeStoreSegment, storeKey string) (map[string]*PackageHandle, error) {
	entry := segment.Entry
	if entry == nil || (entry.TypeData == nil && segment.Packages == nil) {
		return nil, errCacheEntryEmpty
	}
	if entry.EncoderVersion != encoderVersion {
		return nil, fmt.Errorf("%w: entry %d, current %d", errCacheEntryEncoderVersion, entry.EncoderVersion, encoderVersion)
	}
	if entry.StoreKey != storeKey {
		return nil, fmt.Errorf("%w: segment %q, store %q", errStoreSegmentStoreKey, entry.StoreKey, storeKey)
	}
	if segment.Packages != nil {
		return newEncodedPackageHandles(segment.Packages), nil
	}
	restoreEmptyPackageMaps(entry.TypeData)
	if err := validate(entry.TypeData); err != nil {
		return nil, fmt.Errorf("persisted store segment failed validation: %w", err)
	}
	return newEagerPackageHandles(entry.TypeData.Packages), nil
}

// validateEncodedPackages validates only the packages a layered build encoded. Packages
// taken from the store or the module memo were validated when they were encoded or
// admitted.
//
// Takes encoded (map[string]*inspector_dto.Package) which holds the new encodings.
//
// Returns error when any package fails validation.
func validateEncodedPackages(encoded map[string]*inspector_dto.Package) error {
	if len(encoded) == 0 {
		return nil
	}
	if err := validate(&inspector_dto.TypeData{Packages: encoded, FileToPackage: nil}); err != nil {
		return fmt.Errorf("encoded TypeData failed validation: %w", err)
	}
	return nil
}
