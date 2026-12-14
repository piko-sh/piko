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

package quickpackages

import (
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
	"piko.sh/safeconv"
)

// FrameLimits sets upper bounds on export cache frames.
//
// Individual loads can set tighter bounds through LoadOptions.
type FrameLimits struct {
	// MaxGoListOutputBytes limits the size of a cached go list result to the given number of
	// bytes, or 1 GiB when non-positive.
	MaxGoListOutputBytes int64

	// MaxExportEntryBytes limits one package's export data to the given number of bytes, or
	// 256 MiB when non-positive.
	MaxExportEntryBytes int64
}

var (
	// exportEntryDefault holds the limits registered for export data entry frames.
	exportEntryDefault = pwkframe.NewRootDefault(export_cache_pwk.SetExportEntryDefaultLimits,
		func() *wire.VerifyLimits { return cacheFrameLimits(defaultMaxExportEntryBytes) })

	// listingEntryDefault holds the limits registered for persisted listing frames.
	listingEntryDefault = pwkframe.NewRootDefault(export_cache_pwk.SetListingEntryDefaultLimits,
		func() *wire.VerifyLimits { return cacheFrameLimits(defaultMaxGoListOutputBytes) })
)

// ConfigureFrameLimits sets the size limits for export and listing cache frames.
//
// Readers and writers require a valid checksum and an exact schema match. The cache uses
// the default limits until configured.
//
// Takes limits (FrameLimits) which sets each maximum or selects its default when
// non-positive.
func ConfigureFrameLimits(limits FrameLimits) {
	listingBytes := cmp.Or(max(limits.MaxGoListOutputBytes, 0), defaultMaxGoListOutputBytes)
	entryBytes := cmp.Or(max(limits.MaxExportEntryBytes, 0), defaultMaxExportEntryBytes)
	listingEntryDefault.Set(cacheFrameLimits(listingBytes))
	exportEntryDefault.Set(cacheFrameLimits(entryBytes))
}

// ExportEntryFrameLimits returns a copy of the limits registered for export entry frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func ExportEntryFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return exportEntryDefault.Limits(options...)
}

// ListingEntryFrameLimits returns a copy of the limits registered for listing entry
// frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func ListingEntryFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return listingEntryDefault.Limits(options...)
}

// cacheFrameLimits allows room for frame metadata in addition to the payload.
//
// Takes payloadBytes (int64) which limits the uncompressed payload size.
//
// Returns *wire.VerifyLimits which requires a checksum and an exact schema match.
func cacheFrameLimits(payloadBytes int64) *wire.VerifyLimits {
	return pwkframe.CacheLimits(wire.WithMaxBytes(safeconv.Int64ToUint64(storedFrameBound(payloadBytes))))
}
