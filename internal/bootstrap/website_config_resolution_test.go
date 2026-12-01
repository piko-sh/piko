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
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

type fixedManifestProvider struct {
	manifest *pagecontract_dto.Manifest
	err      error
}

func (f fixedManifestProvider) Load(context.Context) (*pagecontract_dto.Manifest, error) {
	return f.manifest, f.err
}

func TestResolveWebsiteConfig_ReadsConfigJSONWithItsFingerprint(t *testing.T) {
	baseDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(baseDir, config_domain.WebsiteConfigFileName), []byte(`{"name":"File Site"}`), 0o600))
	c := newResolvedContainer(t, baseDir)

	websiteConfig, fingerprint, err := c.resolveWebsiteConfig(t.Context())

	require.NoError(t, err)
	assert.Equal(t, "File Site", websiteConfig.Name)
	want, err := config_domain.WebsiteConfigFingerprint(config.WebsiteConfig{Name: "File Site"})
	require.NoError(t, err)
	assert.Equal(t, want, fingerprint)
}

func TestResolveWebsiteConfig_AppliesTheSizeLimitAndValidation(t *testing.T) {
	baseDir := t.TempDir()
	path := filepath.Join(baseDir, config_domain.WebsiteConfigFileName)

	require.NoError(t, os.WriteFile(path, []byte(`{"name":"A rather long website name"}`), 0o600))
	_, _, err := newResolvedContainer(t, baseDir, WithWebsiteConfigMaxBytes(8)).resolveWebsiteConfig(t.Context())
	require.ErrorIs(t, err, config_domain.ErrWebsiteConfigTooLarge)

	require.NoError(t, os.WriteFile(path, []byte(`{"i18n":{"strategy":"sideways"}}`), 0o600))
	_, _, err = newResolvedContainer(t, baseDir).resolveWebsiteConfig(t.Context())
	require.ErrorIs(t, err, config_domain.ErrInvalidWebsiteConfig)
}

func TestWebsiteConfigCheckingManifestProvider_PassesTheManifestThrough(t *testing.T) {
	t.Parallel()

	manifest := &pagecontract_dto.Manifest{WebsiteConfigFingerprint: "generated"}
	for _, fingerprint := range []string{"generated", "different"} {
		provider := &websiteConfigCheckingManifestProvider{inner: fixedManifestProvider{manifest: manifest}, fingerprint: fingerprint}

		loaded, err := provider.Load(t.Context())

		require.NoError(t, err)
		assert.Same(t, manifest, loaded)
	}

	failure := errors.New("unreadable")
	provider := &websiteConfigCheckingManifestProvider{inner: fixedManifestProvider{err: failure}, fingerprint: ""}
	_, err := provider.Load(t.Context())
	require.ErrorIs(t, err, failure)
}
