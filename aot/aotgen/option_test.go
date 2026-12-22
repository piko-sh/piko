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

package aotgen

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
	"piko.sh/piko/aot"
	"piko.sh/piko/aot/aotgen/internal/sourcedebug"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/safedisk"
)

const (
	// aotTestMap is a valid source map used by the native AOT tests.
	aotTestMap = `{"version":3,"sources":["page.ts"],"names":[],"mappings":"AAAA"}`
)

// workerContextKey is the key of a value a worker context must keep.
type workerContextKey struct{}

// newProducer creates a producer rooted in the test's temporary directory.
func newProducer(t *testing.T) *producer {
	t.Helper()
	c := bootstrap.NewContainer(Option())
	c.GetServerConfig().Paths.BaseDir = new(t.TempDir())
	return bootstrap.BuildExtension(c).(*producer)
}

// contentHash returns the hex SHA-256 of code.
//
// Takes code (string) which is the content.
//
// Returns string which is the digest.
func contentHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// readStoredMap reads the stored map of code from the container's store.
//
// Takes c (*producer) which owns the store.
// Takes code (string) which is the generated script.
//
// Returns []byte which is the map.
// Returns string which explains a missing map.
func readStoredMap(t *testing.T, c *producer, code string) ([]byte, string) {
	t.Helper()
	store, err := safedisk.NewSandbox(c.storeDirectory(), safedisk.ModeReadOnly)
	require.NoError(t, err)
	defer func() { assert.NoError(t, store.Close()) }()
	data, reason, err := sourcedebug.Read(store, contentHash(code))
	require.NoError(t, err)
	return data, reason
}

func TestSourceMapExecutionContext_CapturesOnlyDuringGeneration(t *testing.T) {
	c := newProducer(t)
	raw := context.WithValue(t.Context(), workerContextKey{}, "preserved")
	code := "function x(){}"

	require.NoError(t, sourcedebug.Write(c.ExecutionContext(raw), code, aotTestMap))
	assert.NoDirExists(t, c.storeDirectory())

	c.builds.Add(1)
	enriched := c.ExecutionContext(raw)
	assert.Equal(t, "preserved", enriched.Value(workerContextKey{}))
	require.NoError(t, sourcedebug.Write(enriched, code, aotTestMap))
	data, reason := readStoredMap(t, c, code)
	assert.Empty(t, reason)
	assert.Equal(t, aotTestMap, string(data))

	c.builds.Add(-1)
	require.NoError(t, sourcedebug.Write(c.ExecutionContext(raw), "later", aotTestMap))
	assert.NoDirExists(t, filepath.Join(c.storeDirectory(), contentHash("later")))
}

func TestSourceMapVariantNeedsRefresh_RebuildsOnlyMissingCompiledScripts(t *testing.T) {
	c := newProducer(t)
	code := "const x=1"
	artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{{VariantID: compiledJSProfile, ContentHash: contentHash(code)}}}

	assert.False(t, c.NeedsRebuild(artefact, compiledJSProfile), "no refresh outside generation")

	c.builds.Add(1)
	assert.True(t, c.NeedsRebuild(artefact, compiledJSProfile))
	assert.False(t, c.NeedsRebuild(artefact, minifiedProfile), "no minified variant exists")
	assert.False(t, c.NeedsRebuild(artefact, transpiledJSProfile), "no transpiled variant exists")

	require.NoError(t, sourcedebug.Write(c.ExecutionContext(t.Context()), code, aotTestMap))
	assert.False(t, c.NeedsRebuild(artefact, compiledJSProfile), "a stored map is not rebuilt")
}

func TestSourceMapVariantNeedsRefresh_MinifiedJavaScriptRefreshesOnlyMissingMetadata(t *testing.T) {
	c := newProducer(t)
	c.builds.Add(1)
	code := "console.log('test')"
	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{{Name: minifiedProfile, Profile: registry_dto.DesiredProfile{CapabilityName: "minify-js"}}},
		ActualVariants:  []registry_dto.Variant{{VariantID: minifiedProfile, ContentHash: contentHash(code)}},
	}

	assert.True(t, c.NeedsRebuild(artefact, minifiedProfile))
	require.NoError(t, sourcedebug.WriteUnavailable(c.ExecutionContext(t.Context()), code, "minifier: no unique upstream map"))
	assert.False(t, c.NeedsRebuild(artefact, minifiedProfile), "a recorded reason is not rebuilt")

	artefact.DesiredProfiles[0].Profile.CapabilityName = "minify-css"
	artefact.ActualVariants[0].ContentHash = contentHash("other")
	assert.False(t, c.NeedsRebuild(artefact, minifiedProfile), "CSS is never rebuilt for a map")
}

func TestSourceMapVariantNeedsRefresh_AStoreFaultNeverAsksForARebuild(t *testing.T) {
	testCases := []struct {
		breakStore  func(t *testing.T, c *producer, hash string)
		name        string
		contentHash string
	}{
		{
			name:        "invalid content hash",
			contentHash: "not-a-hash",
			breakStore:  func(*testing.T, *producer, string) {},
		},
		{
			name:        "store path is a file",
			contentHash: contentHash("x"),
			breakStore: func(t *testing.T, c *producer, _ string) {
				t.Helper()
				require.NoError(t, os.MkdirAll(filepath.Dir(c.storeDirectory()), 0o700))
				require.NoError(t, os.WriteFile(c.storeDirectory(), []byte("x"), 0o600))
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			c := newProducer(t)
			c.builds.Add(1)
			testCase.breakStore(t, c, testCase.contentHash)
			artefact := &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{{VariantID: compiledJSProfile, ContentHash: testCase.contentHash}}}

			assert.False(t, c.NeedsRebuild(artefact, compiledJSProfile))
		})
	}
}

func TestEmitAOTManifest_WritesTheManifestWithStoredMaps(t *testing.T) {
	c := newProducer(t)
	code := "export const answer = 42;"
	dist := filepath.Join(c.baseDir(), "dist")
	require.NoError(t, os.MkdirAll(dist, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "page.js"), []byte(code), 0o600))
	require.NoError(t, sourcedebug.Write(sourcedebug.WithDirectory(t.Context(), c.storeDirectory()), code, aotTestMap))

	require.NoError(t, c.AfterEmit(t.Context()))

	raw, err := os.ReadFile(filepath.Join(dist, aot.Dir, aot.ManifestName))
	require.NoError(t, err)
	var manifest aot.Manifest
	require.NoError(t, json.Unmarshal(raw, &manifest))
	apps := 0
	for _, entry := range manifest.Entries {
		if entry.Origin == aot.OriginApp {
			apps++
			assert.Equal(t, "page.js", entry.Path)
			assert.NotEmpty(t, entry.SourceMap)
		}
	}
	assert.Equal(t, 1, apps)
}

func TestEmitAOTManifest_ReportsAStoreThatCannotBeCreated(t *testing.T) {
	c := newProducer(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(c.storeDirectory()), 0o700))
	require.NoError(t, os.WriteFile(c.storeDirectory(), []byte("x"), 0o600))

	assert.Error(t, c.AfterEmit(t.Context()))
}

func TestOption_ActivatesWorkersOnlyDuringGeneration(t *testing.T) {
	assert.Nil(t, bootstrap.BuildExtension(bootstrap.NewContainer()))
	on := newProducer(t)
	assert.Equal(t, filepath.Join(on.baseDir(), ".piko", sourceMapStoreName), on.storeDirectory())
	assert.False(t, buildcapture.Enabled(on.ExecutionContext(t.Context())))
	ctx, end := on.BeginGeneration(t.Context())
	assert.True(t, buildcapture.Enabled(ctx))
	assert.True(t, buildcapture.Enabled(on.ExecutionContext(t.Context())))
	end()
	assert.False(t, buildcapture.Enabled(on.ExecutionContext(t.Context())))
}

// The web-only port carries these constants without importing the public native API.
func TestBuildCaptureUsesPublicContract(t *testing.T) {
	require.Equal(t, aot.EnvRequest, buildcapture.EnvRequest)
	require.Equal(t, aot.TypesSuffix, buildcapture.TypesSuffix)
}
