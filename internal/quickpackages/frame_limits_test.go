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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
)

func TestUnconfiguredExportCacheEnforcesItsPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)
	exports := newExportEntryCodec(LoadOptions{DisableExportCacheCompression: true})
	t.Cleanup(func() { assert.NoError(t, exports.close()) })

	unsealed, err := export_cache_pwk.EncodeExportEntry(nil, &export_cache_pwk.ExportEntry{Data: []byte("export data")},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = export_cache_pwk.OpenExportEntry(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept an entry without a checksum")

	_, err = exports.decode(unsealed)
	require.ErrorIs(t, err, errExportCacheEntryCorrupt, "an unconfigured package still requires a checksum")
	assert.True(t, listingEntryDefault.Limits().RequireFingerprint)
	assert.Equal(t, uint64(storedFrameBound(defaultMaxGoListOutputBytes)), listingEntryDefault.Limits().MaxBytes)
}

func TestConfigureFrameLimitsBoundsTheExportCacheFrames(t *testing.T) {
	t.Cleanup(resetFrameLimits)

	ConfigureFrameLimits(FrameLimits{MaxGoListOutputBytes: 64, MaxExportEntryBytes: 32})

	assert.Equal(t, uint64(storedFrameBound(64)), listingEntryDefault.Limits().MaxBytes)
	assert.Equal(t, uint64(storedFrameBound(32)), exportEntryDefault.Limits().MaxBytes)
}

func resetFrameLimits() {
	exportEntryDefault.Reset()
	listingEntryDefault.Reset()
}
