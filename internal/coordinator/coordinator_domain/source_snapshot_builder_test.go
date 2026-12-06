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

package coordinator_domain

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/cssinliner"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

type editorBufferReader struct {
	buffers map[string][]byte
	dirty   bool
	mu      sync.Mutex
}

func (r *editorBufferReader) ReadFile(_ context.Context, path string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if content, ok := r.buffers[path]; ok {
		return content, nil
	}
	return os.ReadFile(path)
}

func (r *editorBufferReader) StatFile(_ context.Context, filePath string) (fs.FileInfo, error) {
	r.mu.Lock()
	content, ok := r.buffers[filePath]
	r.mu.Unlock()
	if ok {
		return cssinliner.NewMemoryFileInfo(filePath, content), nil
	}
	return os.Stat(filePath)
}

func (r *editorBufferReader) DirtyFiles() (map[string]struct{}, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.dirty {
		return nil, true
	}
	dirty := make(map[string]struct{}, len(r.buffers))
	for path := range r.buffers {
		dirty[path] = struct{}{}
	}
	return dirty, true
}

func (r *editorBufferReader) setBuffer(path string, content []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buffers[path] = content
}

func newBufferHashingFixture(t *testing.T) (*coordinatorService, *mockFileHashCache, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "pages", "home.pk")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte("on disk"), 0o600))
	old := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(path, old, old))

	cache := newMockFileHashCache()
	base := newTargetedTestService(&mockAnnotator{})
	resolver := &resolver_domain.MockResolver{
		GetBaseDirFunc:                         func() string { return root },
		GetModuleNameFunc:                      func() string { return "test-module" },
		ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
	}
	service := newCoordinatorService(base.annotator, base.cache, base.introspectionCache, base.fsReader, resolver,
		applyCoordinatorOptions(WithFileHashCache(cache)))
	return service, cache, path
}

func TestHashSnapshotPath_EditorBufferEditsAreNeverServedFromTheStatCache(t *testing.T) {
	t.Parallel()

	service, _, path := newBufferHashingFixture(t)
	reader := &editorBufferReader{buffers: map[string][]byte{path: []byte("broken")}, dirty: true, mu: sync.Mutex{}}

	broken, err := service.hashSnapshotPath(t.Context(), newSourceSnapshot(reader, time.Now()), path)
	require.NoError(t, err)
	reader.setBuffer(path, []byte("fixed"))
	fixed, err := service.hashSnapshotPath(t.Context(), newSourceSnapshot(reader, time.Now()), path)
	require.NoError(t, err)

	assert.Equal(t, hashBytes([]byte("broken")), broken)
	assert.Equal(t, hashBytes([]byte("fixed")), fixed, "the buffer edit leaves the disk stat unchanged, so a stat-keyed hash would be stale")
}

func TestHashSnapshotPath_DiskReadsStillUseTheStatCache(t *testing.T) {
	t.Parallel()

	service, cache, path := newBufferHashingFixture(t)
	reader := &editorBufferReader{buffers: map[string][]byte{}, dirty: false, mu: sync.Mutex{}}

	first, err := service.hashSnapshotPath(t.Context(), newSourceSnapshot(reader, time.Now()), path)
	require.NoError(t, err)
	snapshot := newSourceSnapshot(reader, time.Now())
	second, err := service.hashSnapshotPath(t.Context(), snapshot, path)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.Equal(t, int64(0), snapshot.stats.hashed.Load(), "the second build takes the hash from the stat cache")
	assert.Positive(t, cache.getCalls)
}
