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

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/resolver/resolver_domain"
)

func TestEmitEmbeddedRuntime_RejectsUnsupportedScopes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantIs  error
		name    string
		wantErr string
		scope   EmbedScope
	}{
		{name: "source only", scope: EmbedSourceOnly, wantIs: ErrEmbedSourceOnlyUnimplemented},
		{name: "unknown scope", scope: EmbedScope(99), wantErr: "unknown embed scope 99"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			c.embedScope = tc.scope

			err := c.EmitEmbeddedRuntime(t.Context())

			if tc.wantIs != nil {
				require.ErrorIs(t, err, tc.wantIs)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestEmitEmbeddedRuntime_WritesPayloadIntoDist(t *testing.T) {
	c := newShutdownScopedContainer(t)
	baseDir := *c.serverConfig.Paths.BaseDir

	require.NoError(t, c.EmitEmbeddedRuntime(t.Context()))

	assert.DirExists(t, filepath.Join(baseDir, ".piko"))
	assert.DirExists(t, filepath.Join(baseDir, distDirName, "embed"))
}

func TestEmitEmbeddedRuntime_FailsWithoutSandboxFactory(t *testing.T) {
	c := newShutdownScopedContainer(t)
	factoryErr := errors.New("factory unavailable")
	c.sandboxFactoryOnce.Do(func() {})
	c.sandboxFactoryErr = factoryErr

	err := c.EmitEmbeddedRuntime(t.Context())

	require.ErrorIs(t, err, factoryErr)
}

func TestEmitEmbeddedRuntime_FailsWhenPikoDirectoryCannotBeCreated(t *testing.T) {
	c := newShutdownScopedContainer(t)
	baseFile := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(baseFile, nil, 0o600))
	c.serverConfig.Paths.BaseDir = new(baseFile)

	err := c.EmitEmbeddedRuntime(t.Context())

	require.ErrorContains(t, err, "ensuring .piko exists")
}

func TestEmitEmbeddedRuntime_StagesSnapshotOnSecondary(t *testing.T) {
	owner := newShutdownScopedContainer(t)
	_, err := owner.getOtterProvider()
	require.NoError(t, err)

	secondary := newShutdownScopedContainer(t)
	secondary.serverConfig.Paths.BaseDir = owner.serverConfig.Paths.BaseDir
	provider, err := secondary.getOtterProvider()
	require.NoError(t, err)
	require.True(t, provider.IsSecondary())

	require.NoError(t, secondary.EmitEmbeddedRuntime(t.Context()))
}

func TestEmitEmbeddedRuntime_PayloadBootsAProductionDaemon(t *testing.T) {
	skipFullBuildInShortMode(t)

	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	builder := newResolvedContainer(t, baseDir, WithReleaseID("release-embed"))
	require.NoError(t, BuildProject(context.Background(), GenerateModeAll, builder))
	require.NoError(t, builder.FlushPersistenceSnapshot(context.Background()))

	require.NoError(t, builder.EmitEmbeddedRuntime(context.Background()))

	embedDir := filepath.Join(baseDir, distDirName, "embed", "piko")
	require.DirExists(t, embedDir)
	manifest, err := os.ReadFile(filepath.Join(baseDir, distDirName, manifestFilenameBinary))
	require.NoError(t, err)

	runtime := newResolvedContainer(t, t.TempDir(),
		WithEmbeddedPikoFolder(os.DirFS(embedDir)),
		WithEmbeddedManifest(manifest),
		WithReleaseID("release-embed"),
	)
	daemon, err := Daemon(context.Background(), runModeProd, runtime, &Dependencies{AppRouter: chi.NewRouter()})

	require.NoError(t, err)
	assert.NotNil(t, daemon)
	waitForInitialTasks(t, runtime)
	assert.True(t, runtime.IsEmbeddedMode())
}

func TestCreateManifestProvider_RequiresTheManifestInEmbeddedMode(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithEmbeddedPikoFolder(os.DirFS(t.TempDir())))

	provider, err := createManifestProvider(context.Background(), c)

	require.Error(t, err)
	assert.Nil(t, provider)
	assert.Contains(t, err.Error(), "WithEmbeddedPikoFolder requires WithEmbeddedManifest")
}

func TestEmbedModuleName(t *testing.T) {
	t.Parallel()

	detected := &resolver_domain.MockResolver{GetModuleNameFunc: func() string { return "example.com/detected" }}

	t.Run("an explicit module name wins", func(t *testing.T) {
		t.Parallel()
		c := NewContainer(WithResolver(detected), WithModuleName("example.com/explicit"))
		assert.Equal(t, "example.com/explicit", c.embedModuleName(t.Context()))
	})

	t.Run("the resolver supplies the detected module", func(t *testing.T) {
		t.Parallel()
		c := NewContainer(WithResolver(detected))
		assert.Equal(t, "example.com/detected", c.embedModuleName(t.Context()))
	})

	t.Run("a resolver failure records no module", func(t *testing.T) {
		t.Parallel()
		c := NewContainer()
		c.resolverOnce.Do(func() { c.resolverErr = errors.New("no go.mod") })
		assert.Empty(t, c.embedModuleName(t.Context()))
	})
}
