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

package pagecontract_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
)

func TestUnconfiguredManifestEnforcesItsPreset(t *testing.T) {
	manifestDefault.Reset()
	t.Cleanup(manifestDefault.Reset)

	unsealed, err := manifest_pwk.EncodeManifest(nil, &manifest_pwk.Manifest{}, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = manifest_pwk.OpenManifest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a manifest without a checksum")

	_, err = NewPeriwinkleManifestProviderFromBytes(unsealed).Load(t.Context())
	require.Error(t, err, "an unconfigured package still requires a checksum")

	assert.True(t, manifestDefault.Limits().RequireFingerprint)
	assert.Equal(t, uint64(DefaultManifestMaxBytes), manifestDefault.Limits().MaxBytes)
}

func TestManifestFrameLimitsCopiesTheRegisteredDefault(t *testing.T) {
	limits := ManifestFrameLimits(wire.WithMaxSliceLength(7))
	assert.Equal(t, manifestDefault.Limits().MaxBytes, limits.MaxBytes)
	assert.Equal(t, uint32(7), limits.MaxSliceLength)
}
