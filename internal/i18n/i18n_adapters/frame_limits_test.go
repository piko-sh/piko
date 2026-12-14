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

package i18n_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/safedisk"

	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
)

func TestUnconfiguredManifestEnforcesItsPreset(t *testing.T) {
	i18nManifestDefault.Reset()
	t.Cleanup(i18nManifestDefault.Reset)

	unsealed, err := i18n_pwk.EncodeI18nManifest(nil, &i18n_pwk.I18nManifest{DefaultLocale: "en-GB"},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = i18n_pwk.OpenI18nManifest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a manifest without a checksum")

	sandbox := safedisk.NewMockSandbox("/dist", safedisk.ModeReadOnly)
	t.Cleanup(func() { _ = sandbox.Close() })
	sandbox.AddFile("i18n.bin", unsealed)
	_, err = newManifestProvider(sandbox, "i18n.bin", ManifestMaxBytes).load(t.Context())
	require.Error(t, err, "an unconfigured package still requires a checksum")

	assert.True(t, i18nManifestDefault.Limits().RequireFingerprint)
	assert.Equal(t, uint64(ManifestMaxBytes), i18nManifestDefault.Limits().MaxBytes)
}

func TestManifestFrameLimitsCopiesTheRegisteredDefault(t *testing.T) {
	limits := ManifestFrameLimits(wire.WithMaxSliceLength(7))
	assert.Equal(t, i18nManifestDefault.Limits().MaxBytes, limits.MaxBytes)
	assert.Equal(t, uint32(7), limits.MaxSliceLength)
}
