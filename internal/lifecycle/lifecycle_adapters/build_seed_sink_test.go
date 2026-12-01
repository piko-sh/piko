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

package lifecycle_adapters

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
)

func TestBuildSeedSink_RefusesAnExternalFileWithoutASandbox(t *testing.T) {
	t.Parallel()

	assetDir := t.TempDir()
	iconPath := filepath.Join(assetDir, "arrow.svg")
	require.NoError(t, os.WriteFile(iconPath, []byte("<svg/>"), 0o600))
	bs := &buildService{registryService: failingUpsertRegistry("never-reached")}

	(&buildSeedSink{bs: bs}).SeedFile(t.Context(), lifecycle_domain.SeedFile{
		AbsPath:    iconPath,
		ArtefactID: "example.com/mod/lib/icons/arrow.svg",
		SourcePath: "arrow.svg",
		Origin:     lifecycle_domain.SeedOriginExternalAsset,
	})

	failures := bs.seedFailures.take()
	require.Len(t, failures, 1, "the file is refused and the refusal fails the build")
	assert.Equal(t, seedStageRead, failures[0].Stage)
	assert.Contains(t, failures[0].Error, errNoExternalSandbox.Error())
}

func TestBuildSeedSink_AnExternalFileOutsideItsRootsIsRefused(t *testing.T) {
	t.Parallel()

	allowed := t.TempDir()
	outside := t.TempDir()
	secretPath := filepath.Join(outside, "secret.svg")
	require.NoError(t, os.WriteFile(secretPath, []byte("<svg/>"), 0o600))
	bs := &buildService{registryService: failingUpsertRegistry("never-reached")}
	sink := &buildSeedSink{bs: bs}
	sink.PrepareExternalRoots(t.Context(), []string{allowed})
	require.Empty(t, bs.seedFailures.take())

	sink.SeedFile(t.Context(), lifecycle_domain.SeedFile{
		AbsPath:    secretPath,
		ArtefactID: "example.com/mod/secret.svg",
		SourcePath: "secret.svg",
		Origin:     lifecycle_domain.SeedOriginExternalAsset,
	})

	failures := bs.seedFailures.take()
	require.Len(t, failures, 1)
	assert.Equal(t, seedStageRead, failures[0].Stage)
}
