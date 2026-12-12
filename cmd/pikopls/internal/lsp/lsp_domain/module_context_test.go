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

package lsp_domain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/config"
)

func newEntryPointModule(t *testing.T, pages ...string) *ModuleContext {
	t.Helper()
	moduleRoot := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(moduleRoot, "pages"), 0o750))
	for _, page := range pages {
		require.NoError(t, os.WriteFile(filepath.Join(moduleRoot, "pages", page), nil, 0o600))
	}
	mc := &ModuleContext{}
	mc.ModuleRoot = moduleRoot
	mc.ModuleName = "example.org/site"
	mc.PathsConfig = &config.PathsConfig{}
	return mc
}

func TestGetEntryPoints(t *testing.T) {
	t.Run("concurrent callers share one discovery", func(t *testing.T) {
		mc := newEntryPointModule(t, "index.pk", "about.pk")
		var callers sync.WaitGroup
		results := make([]int, 8)
		for index := range results {
			callers.Go(func() {
				entryPoints, err := mc.GetEntryPoints(t.Context())
				assert.NoError(t, err)
				results[index] = len(entryPoints)
			})
		}
		callers.Wait()

		for _, count := range results {
			assert.Equal(t, 2, count)
		}
		assert.Nil(t, mc.discovery, "a finished discovery is forgotten")
	})

	t.Run("a cancelled caller returns its cause and the discovery is still cached", func(t *testing.T) {
		mc := newEntryPointModule(t, "index.pk")
		closing := errors.New("editor closed the document")
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(closing)

		_, err := mc.GetEntryPoints(ctx)
		require.ErrorIs(t, err, closing)

		entryPoints, err := mc.GetEntryPoints(t.Context())
		require.NoError(t, err)
		assert.Len(t, entryPoints, 1)
	})

	t.Run("an invalidation makes the next call walk again", func(t *testing.T) {
		mc := newEntryPointModule(t, "index.pk")
		first, err := mc.GetEntryPoints(t.Context())
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(mc.ModuleRoot, "pages", "new.pk"), nil, 0o600))

		cached, err := mc.GetEntryPoints(t.Context())
		require.NoError(t, err)
		mc.InvalidateEntryPoints()
		fresh, err := mc.GetEntryPoints(t.Context())
		require.NoError(t, err)

		assert.Len(t, first, 1)
		assert.Len(t, cached, 1, "entry points are cached until invalidated")
		assert.Len(t, fresh, 2)
	})

	t.Run("a discovery that started before an invalidation does not store its result", func(t *testing.T) {
		mc := newEntryPointModule(t, "index.pk")
		discovery := &entryPointDiscovery{done: make(chan struct{}), epoch: mc.entryPointsEpoch}
		mc.discovery = discovery
		mc.InvalidateEntryPoints()

		mc.runDiscovery(t.Context(), discovery)

		<-discovery.done
		assert.Len(t, discovery.entryPoints, 1, "its own waiters still get the result")
		assert.False(t, mc.entryPointsValid, "the stale result is not cached")
	})
}

func TestClonePathsConfigForModule_KeepsSVGProjectRoots(t *testing.T) {
	pagesDir := "pages"
	basePaths := &config.PathsConfig{
		PagesSourceDir:  &pagesDir,
		SVGProjectRoots: []string{"assets/icons", "lib/svg"},
	}

	cloned := clonePathsConfigForModule(basePaths, "/module/root")

	require.NotNil(t, cloned.BaseDir)
	assert.Equal(t, "/module/root", *cloned.BaseDir)
	assert.Equal(t, []string{"assets/icons", "lib/svg"}, cloned.SVGProjectRoots)
}
