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
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

type indexCountingReader struct {
	inner *mockFSReader
	reads map[string]int
	mu    sync.Mutex
}

func (r *indexCountingReader) ReadFile(ctx context.Context, path string) ([]byte, error) {
	r.mu.Lock()
	r.reads[path]++
	r.mu.Unlock()
	return r.inner.ReadFile(ctx, path)
}

func (r *indexCountingReader) StatFile(ctx context.Context, filePath string) (fs.FileInfo, error) {
	return r.inner.StatFile(ctx, filePath)
}

func (r *indexCountingReader) takeReads() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	reads := r.reads
	r.reads = make(map[string]int)
	return reads
}

type indexTestTree struct {
	files fstest.MapFS
}

func (t indexTestTree) Stat(relPath string) (fs.FileInfo, error) {
	return fs.Stat(t.files, relPath)
}

func (t indexTestTree) WalkDir(relPath string, walkFunction fs.WalkDirFunc) error {
	return fs.WalkDir(t.files, relPath, walkFunction)
}

func newIndexedHarness(t *testing.T) (*testHarness, *indexCountingReader, *sourceset_domain.SourceIndex) {
	t.Helper()
	h := newTestHarness(t)
	h.service.Shutdown(t.Context())
	files := map[string]string{
		"go.mod":           "module test-module\n",
		"main.go":          "package main\n",
		"pages/index.pk":   "<template><p>one</p></template>",
		"partials/card.pk": "<template><div>card</div></template>",
	}
	tree := indexTestTree{files: fstest.MapFS{}}
	for name, content := range files {
		tree.files[name] = &fstest.MapFile{Data: []byte(content)}
		h.fsReader.setFile("/project/"+name, []byte(content))
		h.sandbox.AddFile(name, []byte(content))
	}
	reader := &indexCountingReader{inner: h.fsReader, reads: make(map[string]int), mu: sync.Mutex{}}
	index := sourceset_domain.NewSourceIndex(func(string) sourceset_domain.SourceTreePort { return tree })
	index.SetCoverage(func(string) bool { return true }, true)
	service := NewService(t.Context(), h.annotator, h.cache, h.introspectionCache, reader, h.resolver, WithSourceIndex(index), WithBaseDirSandbox(h.sandbox))
	coordinator, ok := service.(*coordinatorService)
	require.True(t, ok)
	h.service = coordinator
	t.Cleanup(func() { h.service.Shutdown(context.Background()) })
	return h, reader, index
}

func TestSourceIndex_TemplateKeystrokeReadsOneFileAndWalksNothing(t *testing.T) {
	h, reader, index := newIndexedHarness(t)
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	first, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	require.NotEmpty(t, reader.takeReads())
	walksAfterStart := index.Stats().Walks

	h.fsReader.setFile("/project/pages/index.pk", []byte("<template><p>two</p></template>"))
	index.FileChanged("/project/pages/index.pk")
	second, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)

	assert.Equal(t, map[string]int{"/project/pages/index.pk": 1}, reader.takeReads())
	assert.Equal(t, walksAfterStart, index.Stats().Walks)
	assert.NotEqual(t, first.inputHash, second.inputHash)
	assert.Equal(t, first.inputPaths, second.inputPaths)
}

func TestSourceIndex_UnchangedRebuildReadsNothing(t *testing.T) {
	h, reader, _ := newIndexedHarness(t)
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	first, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	reader.takeReads()
	second, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)

	assert.Empty(t, reader.takeReads())
	assert.Equal(t, first.inputHash, second.inputHash)
}

func TestSourceIndex_VerifyModeBypassesIndexedHashes(t *testing.T) {
	h, reader, _ := newIndexedHarness(t)
	h.service.verifyFileHashesOnHit = true
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	_, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	reader.takeReads()
	h.fsReader.setFile("/project/pages/index.pk", []byte("<template><p>missed</p></template>"))
	_, err = h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)

	assert.Equal(t, 1, reader.takeReads()["/project/pages/index.pk"])
}

func TestSourceSnapshot_ContentUnchangedAnswersFromRecordedHashes(t *testing.T) {
	snapshot := newSourceSnapshot(&mockFSReader{Files: map[string][]byte{}}, time.Now())
	snapshot.recordHash("/project/pages/index.pk", hashBytes([]byte("one")))

	assert.True(t, snapshot.ContentUnchanged(t.Context(), "/project/pages/index.pk", []byte("one")))
	assert.False(t, snapshot.ContentUnchanged(t.Context(), "/project/pages/index.pk", []byte("two")))
	assert.False(t, snapshot.ContentUnchanged(t.Context(), "/project/pages/unknown.pk", []byte("one")))
}

func TestSourceIndex_UnchangedContentsAreReusedAcrossBuilds(t *testing.T) {
	h, reader, index := newIndexedHarness(t)
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	first, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	_, err = first.loadContents(t.Context())
	require.NoError(t, err)
	reader.takeReads()

	h.fsReader.setFile("/project/pages/index.pk", []byte("<template><p>edited</p></template>"))
	index.FileChanged("/project/pages/index.pk")
	second, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	contents, err := second.loadContents(t.Context())
	require.NoError(t, err)

	assert.Equal(t, map[string]int{"/project/pages/index.pk": 1}, reader.takeReads(), "only the edited file is read again")
	assert.Equal(t, "<template><p>edited</p></template>", string(contents["/project/pages/index.pk"]))
	assert.Equal(t, "package main\n", string(contents["/project/main.go"]))
}

func TestRecentContents_MatchesOnlyTheSameHash(t *testing.T) {
	t.Parallel()

	recent := newRecentContents(DefaultRecentContentsBytes)
	recent.put("/a.pk", "h1", []byte("one"))

	content, ok := recent.get("/a.pk", "h1")
	assert.True(t, ok)
	assert.Equal(t, "one", string(content))
	_, ok = recent.get("/a.pk", "h2")
	assert.False(t, ok)
	_, ok = (*recentContents)(nil).get("/a.pk", "h1")
	assert.False(t, ok)
}

func TestRecentContents_EvictsTheLeastRecentlyUsedWithinItsByteBound(t *testing.T) {
	t.Parallel()

	entryBytes := recentContentBytes("/a.pk", recentContent{hash: "h", content: []byte("0123456789")})
	tests := []struct {
		name       string
		remembered map[string]bool
		put        []string
		touch      string
	}{
		{
			name:       "a third file evicts the least recently used one, not every file",
			put:        []string{"/a.pk", "/b.pk", "/c.pk"},
			touch:      "/a.pk",
			remembered: map[string]bool{"/a.pk": true, "/b.pk": false, "/c.pk": true},
		},
		{
			name:       "without a read the oldest file goes first",
			put:        []string{"/a.pk", "/b.pk", "/c.pk"},
			remembered: map[string]bool{"/a.pk": false, "/b.pk": true, "/c.pk": true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recent := newRecentContents(2 * entryBytes)
			for index, path := range tc.put {
				recent.put(path, "h", []byte("0123456789"))
				if index == 1 && tc.touch != "" {
					_, ok := recent.get(tc.touch, "h")
					require.True(t, ok)
				}
			}
			for path, want := range tc.remembered {
				_, ok := recent.get(path, "h")
				assert.Equal(t, want, ok, path)
			}
		})
	}
}

func TestRecentContents_SkipsAFileLargerThanItsBound(t *testing.T) {
	t.Parallel()

	recent := newRecentContents(8)
	recent.put("/large.pk", "h", []byte("much larger than eight bytes"))

	_, ok := recent.get("/large.pk", "h")
	assert.False(t, ok)
}
