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

package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/registry/registry_schema"
)

func TestConfigureFrameLimitsRegistersTheConfiguredLimits(t *testing.T) {
	t.Cleanup(NewContainer().configureFrameLimits)

	container := NewContainer()
	container.serverConfig.Build.I18nManifestMaxBytes = new(int64(64))
	container.configureFrameLimits()

	frame, err := i18n_pwk.EncodeI18nManifest(nil, &i18n_pwk.I18nManifest{DefaultLocale: "en-GB"},
		wire.WithChecksum(true), wire.WithEncodeLimits(wire.DefaultVerifyLimits()))
	require.NoError(t, err)
	require.Greater(t, len(frame), 64)
	_, err = i18n_pwk.OpenI18nManifest(frame, nil)
	assert.ErrorIs(t, err, wire.ErrLimitExceeded, "the configured manifest limit is the registered default")

	NewContainer().configureFrameLimits()
	_, err = i18n_pwk.OpenI18nManifest(frame, nil)
	assert.NoError(t, err)
}

func TestConfigureFrameLimitsRegistersTheRegistryLimit(t *testing.T) {
	t.Cleanup(NewContainer().configureFrameLimits)

	container := NewContainer()
	container.serverConfig.Build.RegistryMetadataMaxBytes = new(int64(4096))
	container.configureFrameLimits()

	assert.Equal(t, uint64(4096), registry_schema.ArtefactMetaFrameLimits().MaxBytes)
}
