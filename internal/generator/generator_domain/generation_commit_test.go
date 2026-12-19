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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/seo/seo_dto"
)

var (
	errCommitFault = errors.New("injected commit fault")
)

type commitFaults struct {
	log     []string
	failAt  int
	crashAt int
	writes  int
	mu      sync.Mutex
}

func (f *commitFaults) write(operation, target string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	f.log = append(f.log, operation+" "+target)
	if f.failAt > 0 && f.writes == f.failAt {
		return fmt.Errorf("%s %s: %w", operation, target, errCommitFault)
	}
	if f.crashAt > 0 && f.writes >= f.crashAt {
		return fmt.Errorf("%s %s after the process died: %w", operation, target, errCommitFault)
	}
	return nil
}

type memoryFileStore struct {
	faults *commitFaults
	files  map[string]string
	dirs   map[string]bool
}

type gatedLockFileStore struct {
	*memoryFileStore
	entered chan struct{}
	release chan struct{}
	gated   atomic.Bool
}

func (g *gatedLockFileStore) LockCommits(ctx context.Context) (io.Closer, error) {
	if g.gated.Load() {
		g.entered <- struct{}{}
		<-g.release
	}
	return g.memoryFileStore.LockCommits(ctx)
}

func newMemoryFileStore(faults *commitFaults) *memoryFileStore {
	return &memoryFileStore{faults: faults, files: map[string]string{}, dirs: map[string]bool{"dist": true}}
}

func (m *memoryFileStore) seed(files map[string]string) {
	for filePath, content := range files {
		m.files[filePath] = content
		m.addParents(filePath)
	}
}

func (m *memoryFileStore) addParents(filePath string) {
	for directory := path.Dir(filePath); directory != "."; directory = path.Dir(directory) {
		m.dirs[directory] = true
	}
}

func (m *memoryFileStore) LockCommits(context.Context) (io.Closer, error) {
	if err := m.faults.write("lock", "dist"); err != nil {
		return nil, err
	}
	return io.NopCloser(nil), nil
}

func (m *memoryFileStore) WriteFile(_ context.Context, filePath string, data []byte) error {
	if err := m.faults.write("write", filePath); err != nil {
		return err
	}
	if _, exists := m.files[filePath]; exists {
		return fs.ErrExist
	}
	m.addParents(filePath)
	m.files[filePath] = string(data)
	return nil
}

func (m *memoryFileStore) KeepCopy(from, to string) error {
	if err := m.faults.write("keep", from+" -> "+to); err != nil {
		return err
	}
	content, ok := m.files[from]
	if !ok {
		return fs.ErrNotExist
	}
	if _, exists := m.files[to]; exists {
		return fs.ErrExist
	}
	m.files[to] = content
	return nil
}

func (m *memoryFileStore) SyncDirectory(directory string) error {
	return m.faults.write("sync", directory)
}

func (m *memoryFileStore) ListFiles(directory string) ([]string, error) {
	var files []string
	for filePath := range m.files {
		if strings.HasPrefix(filePath, directory+"/") {
			files = append(files, filePath)
		}
	}
	slices.Sort(files)
	return files, nil
}

func (m *memoryFileStore) Rename(from, to string) error {
	if err := m.faults.write("rename", from+" -> "+to); err != nil {
		return err
	}
	content, ok := m.files[from]
	if !ok {
		return fs.ErrNotExist
	}
	delete(m.files, from)
	m.files[to] = content
	return nil
}

func (m *memoryFileStore) Remove(target string) error {
	if err := m.faults.write("remove", target); err != nil {
		return err
	}
	if _, ok := m.files[target]; ok {
		delete(m.files, target)
		return nil
	}
	for filePath := range m.files {
		if strings.HasPrefix(filePath, target+"/") {
			return errors.New("directory not empty")
		}
	}
	delete(m.dirs, target)
	return nil
}

func (m *memoryFileStore) RemoveAll(target string) error {
	if err := m.faults.write("remove-all", target); err != nil {
		return err
	}
	for filePath := range m.files {
		if filePath == target || strings.HasPrefix(filePath, target+"/") {
			delete(m.files, filePath)
		}
	}
	for directory := range m.dirs {
		if directory == target || strings.HasPrefix(directory, target+"/") {
			delete(m.dirs, directory)
		}
	}
	return nil
}

func (m *memoryFileStore) Exists(target string) (bool, error) {
	_, isFile := m.files[target]
	return isFile || m.dirs[target], nil
}

func (m *memoryFileStore) ReadFile(target string, limit int64) ([]byte, error) {
	content, ok := m.files[target]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", target, limit)
	}
	return []byte(content), nil
}

func (m *memoryFileStore) HoldsContent(target string, data []byte) (bool, error) {
	content, ok := m.files[target]
	return ok && content == string(data), nil
}

func (m *memoryFileStore) snapshot() map[string]string {
	state := maps.Clone(m.files)
	for directory := range m.dirs {
		state[directory+"/"] = ""
	}
	return state
}

type memoryScriptStore struct {
	faults  *commitFaults
	stamps  *ScriptGenerationStamps
	scripts map[string]string
}

func newMemoryScriptStore(faults *commitFaults) *memoryScriptStore {
	return &memoryScriptStore{faults: faults, stamps: NewScriptGenerationStamps(), scripts: map[string]string{}}
}

func (m *memoryScriptStore) StoreScripts(ctx context.Context, generation uint64, scripts []CompiledScript) error {
	return m.stamps.Store(ctx, generation, scripts, m, func(_ context.Context, script CompiledScript) error {
		if err := m.faults.write("upsert", script.ID); err != nil {
			return err
		}
		m.scripts[script.ID] = string(script.Code)
		return nil
	})
}

func (m *memoryScriptStore) UnchangedScripts(_ context.Context, scripts []CompiledScript) (map[string]struct{}, error) {
	unchanged := map[string]struct{}{}
	for _, script := range scripts {
		if code, found := m.scripts[script.ID]; found && code == string(script.Code) {
			unchanged[script.ID] = struct{}{}
		}
	}
	return unchanged, nil
}

type recordingCommitSEO struct {
	faults *commitFaults
	views  []*seo_dto.ProjectView
}

func (r *recordingCommitSEO) GenerateArtefacts(_ context.Context, view *seo_dto.ProjectView) error {
	if err := r.faults.write("seo", "sitemap.xml"); err != nil {
		return err
	}
	r.views = append(r.views, view)
	return nil
}

type commitFixture struct {
	faults  *commitFaults
	files   *memoryFileStore
	scripts *memoryScriptStore
	seo     *recordingCommitSEO
	commit  *GenerationCommitter
}

func newCommitFixture(t *testing.T) *commitFixture {
	t.Helper()
	faults := &commitFaults{}
	fixture := &commitFixture{
		faults:  faults,
		files:   newMemoryFileStore(faults),
		scripts: newMemoryScriptStore(faults),
		seo:     &recordingCommitSEO{faults: faults},
	}
	committer, err := NewGenerationCommitter(GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo})
	require.NoError(t, err)
	committer.nameToken = func() (string, error) { return "t", nil }
	fixture.commit = committer
	fixture.files.seed(map[string]string{
		"dist/manifest.bin":                     "manifest v1",
		"dist/pages/index_1/generated.go":       "index v1",
		"dist/pages/about_1/generated.go":       "about v1",
		"dist/collections/blog/data.bin":        "blog v1",
		"dist/collections/blog/generated.go":    "blog wrapper v1",
		"dist/ts/actions.gen.ts":                "actions v1",
		"dist/piko_register.go":                 "register v1",
		"dist/generated.go":                     "placeholder",
		"dist/collections/blog/search_fast.bin": "fast v1",
	})
	fixture.scripts.scripts["pk-js/pages/index.js"] = "index script v1"
	return fixture
}

func secondGeneration() (*StagedGeneration, StagedFile) {
	return &StagedGeneration{
		Manifest: &pagecontract_dto.Manifest{},
		SEOView:  &seo_dto.ProjectView{Components: []seo_dto.ComponentView{{HashedName: "index_1"}}},
		Files: []StagedFile{
			{Path: "dist/collections/blog/data.bin", Content: []byte("blog v2")},
			{Path: "dist/collections/blog/generated.go", Content: []byte("blog wrapper v2")},
			{Path: "dist/i18n.bin", Content: []byte("i18n v2")},
			{Path: "dist/ts/actions.gen.ts", Content: []byte("actions v2")},
			{Path: "dist/pages/index_1/generated.go", Content: []byte("index v2")},
			{Path: "dist/pages/contact_1/generated.go", Content: []byte("contact v2")},
			{Path: "dist/piko_register.go", Content: []byte("register v2")},
		},
		Scripts: []CompiledScript{
			{ID: "pk-js/pages/index.js", Code: []byte("index script v2")},
			{ID: "pk-js/pk/actions.gen.js", Code: []byte("actions script v2")},
		},
		OrphanDirs: []string{"dist/pages/about_1"},
		Generation: 2,
	}, StagedFile{Path: "dist/manifest.bin", Content: []byte("manifest v2")}
}

func TestGenerationCommitter_CommitsFilesThenManifestThenOrphansThenScripts(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	staged, manifest := secondGeneration()

	require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))

	state := fixture.files.snapshot()
	assert.Equal(t, "manifest v2", state["dist/manifest.bin"])
	assert.Equal(t, "index v2", state["dist/pages/index_1/generated.go"])
	assert.Equal(t, "contact v2", state["dist/pages/contact_1/generated.go"])
	assert.Equal(t, "i18n v2", state["dist/i18n.bin"])
	assert.Equal(t, "fast v1", state["dist/collections/blog/search_fast.bin"], "a file the generation did not stage is untouched")
	assert.NotContains(t, state, "dist/pages/about_1/generated.go")
	assert.NotContains(t, state, "dist/pages/about_1/")
	for filePath := range state {
		assert.NotContains(t, filePath, transactionFileMarker, "no staged or backup copy is left behind")
	}
	assert.Equal(t, map[string]string{
		"pk-js/pages/index.js":    "index script v2",
		"pk-js/pk/actions.gen.js": "actions script v2",
	}, fixture.scripts.scripts)
	require.Len(t, fixture.seo.views, 1)
	assert.Same(t, staged.SEOView, fixture.seo.views[0])

	manifestReplaced := operationIndex(t, fixture.faults.log, "rename dist/manifest.bin.piko-gen-2-t.tmp -> dist/manifest.bin")
	for _, file := range staged.Files {
		assert.Less(t, operationIndex(t, fixture.faults.log, "rename "+file.Path+".piko-gen-2-t.tmp -> "+file.Path), manifestReplaced,
			"%s is replaced before the manifest", file.Path)
	}
	orphanRemoved := operationIndex(t, fixture.faults.log, "remove-all dist/pages/about_1")
	firstUpsert := operationIndex(t, fixture.faults.log, "upsert pk-js/pages/index.js")
	seo := operationIndex(t, fixture.faults.log, "seo sitemap.xml")
	assert.Less(t, manifestReplaced, orphanRemoved)
	assert.Less(t, orphanRemoved, firstUpsert)
	assert.Less(t, firstUpsert, seo)
}

func TestGenerationCommitter_AFailedWriteLeavesTheFilesManifestAndScriptsByteIdentical(t *testing.T) {
	t.Parallel()

	counting := newCommitFixture(t)
	staged, manifest := secondGeneration()
	require.NoError(t, counting.commit.Commit(t.Context(), staged, manifest))
	committedState := counting.files.snapshot()
	commitPoint := lastOperationIndex(t, counting.faults.log, "sync ") + 1
	totalWrites := counting.faults.writes
	require.Greater(t, totalWrites, commitPoint)

	for position := 1; position <= totalWrites; position++ {
		t.Run(fmt.Sprintf("write %d", position), func(t *testing.T) {
			t.Parallel()
			fixture := newCommitFixture(t)
			filesBefore := fixture.files.snapshot()
			scriptsBefore := maps.Clone(fixture.scripts.scripts)
			fixture.faults.failAt = position
			staged, manifest := secondGeneration()

			err := fixture.commit.Commit(t.Context(), staged, manifest)

			require.ErrorIs(t, err, errCommitFault)
			failed := fixture.faults.log[position-1]
			if position <= commitPoint {
				assert.NotErrorIs(t, err, errGenerationPartlyPublished)
				assert.Equal(t, filesBefore, fixture.files.snapshot(), "files after a failed %q", failed)
				assert.Equal(t, scriptsBefore, fixture.scripts.scripts, "scripts after a failed %q", failed)
				assert.Empty(t, fixture.seo.views, "SEO after a failed %q", failed)
				return
			}
			require.ErrorIs(t, err, errGenerationPartlyPublished, "a failure after the commit is reported, never swallowed")
			state := fixture.files.snapshot()
			for _, file := range append(staged.Files, manifest) {
				assert.Equal(t, string(file.Content), state[file.Path], "committed %s after a failed %q", file.Path, failed)
			}
			assert.Equal(t, committedState["dist/manifest.bin"], state["dist/manifest.bin"])
		})
	}
}

func TestGenerationCommitter_RefusesAStaleGeneration(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	staged, manifest := secondGeneration()
	require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))
	before := fixture.files.snapshot()

	older, olderManifest := secondGeneration()
	older.Generation = 1
	err := fixture.commit.Commit(t.Context(), older, olderManifest)
	require.ErrorIs(t, err, ErrStaleGeneration)

	again, againManifest := secondGeneration()
	err = fixture.commit.Commit(t.Context(), again, againManifest)
	require.ErrorIs(t, err, ErrStaleGeneration)
	assert.Equal(t, before, fixture.files.snapshot())
}

func TestGenerationCommitter_RejectsInvalidInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mutate  func(staged *StagedGeneration, manifest *StagedFile)
		wantErr error
		name    string
	}{
		{name: "unnumbered", mutate: func(staged *StagedGeneration, _ *StagedFile) { staged.Generation = 0 }, wantErr: errUnnumberedGeneration},
		{name: "absolute path", mutate: func(staged *StagedGeneration, _ *StagedFile) { staged.Files[0].Path = "/dist/x" }, wantErr: errInvalidStagedPath},
		{name: "escaping path", mutate: func(staged *StagedGeneration, _ *StagedFile) { staged.Files[0].Path = "dist/../go.mod" }, wantErr: errInvalidStagedPath},
		{name: "outside dist", mutate: func(staged *StagedGeneration, _ *StagedFile) { staged.Files[0].Path = "main.go" }, wantErr: errInvalidStagedPath},
		{name: "staged twice", mutate: func(staged *StagedGeneration, _ *StagedFile) { staged.Files[1].Path = staged.Files[0].Path }, wantErr: errInvalidStagedPath},
		{name: "manifest without path", mutate: func(_ *StagedGeneration, manifest *StagedFile) { manifest.Path = "" }, wantErr: errInvalidStagedPath},
		{name: "orphan outside dist", mutate: func(staged *StagedGeneration, _ *StagedFile) { staged.OrphanDirs = []string{"pages"} }, wantErr: errInvalidStagedPath},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := newCommitFixture(t)
			before := fixture.files.snapshot()
			staged, manifest := secondGeneration()
			tc.mutate(staged, &manifest)

			err := fixture.commit.Commit(t.Context(), staged, manifest)

			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, before, fixture.files.snapshot())
			assert.Zero(t, fixture.faults.writes)
		})
	}

	fixture := newCommitFixture(t)
	require.ErrorIs(t, fixture.commit.Commit(t.Context(), nil, StagedFile{}), errNoStagedGeneration)
}

func TestGenerationCommitter_ACancelledCommitChangesNothing(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	before := fixture.files.snapshot()
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("build abandoned")
	cancel(cause)
	staged, manifest := secondGeneration()

	err := fixture.commit.Commit(ctx, staged, manifest)

	require.ErrorIs(t, err, cause)
	assert.Equal(t, before, fixture.files.snapshot())
	assert.Equal(t, "index script v1", fixture.scripts.scripts["pk-js/pages/index.js"])
}

func TestNewGenerationCommitter_RequiresEveryPort(t *testing.T) {
	t.Parallel()

	faults := &commitFaults{}
	complete := GenerationCommitPorts{Files: newMemoryFileStore(faults), Scripts: newMemoryScriptStore(faults), SEO: DisabledSEOService()}
	removals := map[string]func(*GenerationCommitPorts){
		"Files":   func(ports *GenerationCommitPorts) { ports.Files = nil },
		"Scripts": func(ports *GenerationCommitPorts) { ports.Scripts = nil },
		"SEO":     func(ports *GenerationCommitPorts) { ports.SEO = nil },
	}
	for name, remove := range removals {
		ports := complete
		remove(&ports)
		_, err := NewGenerationCommitter(ports)
		require.ErrorIs(t, err, errMissingCommitPort, name)
		assert.ErrorContains(t, err, name)
	}
}

func lastOperationIndex(t *testing.T, log []string, prefix string) int {
	t.Helper()
	for i, entry := range slices.Backward(log) {
		if strings.HasPrefix(entry, prefix) {
			return i
		}
	}
	require.Failf(t, "operation not found", "%q in %v", prefix, log)
	return -1
}

func operationIndex(t *testing.T, log []string, operation string) int {
	t.Helper()
	for i, entry := range log {
		if entry == operation {
			return i
		}
	}
	require.Failf(t, "operation not found", "%q in %v", operation, log)
	return -1
}

func TestGenerationCommitter_LeavesAFileHoldingItsStagedBytesAlone(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	staged, manifest := secondGeneration()
	staged.Files = append(staged.Files, StagedFile{Path: "dist/collections/blog/search_fast.bin", Content: []byte("fast v1")})
	staged.Files[0] = StagedFile{Path: "dist/collections/blog/data.bin", Content: []byte("blog v1")}

	require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))

	state := fixture.files.snapshot()
	assert.Equal(t, "blog v1", state["dist/collections/blog/data.bin"])
	assert.Equal(t, "fast v1", state["dist/collections/blog/search_fast.bin"])
	assert.Equal(t, "index v2", state["dist/pages/index_1/generated.go"])
	for _, operation := range fixture.faults.log {
		assert.NotContains(t, operation, "dist/collections/blog/data.bin", "an unchanged file is neither staged nor replaced")
		assert.NotContains(t, operation, "search_fast.bin", "an unchanged file is neither staged nor replaced")
	}
}

func TestGenerationCommitter_AnUnchangedGenerationOnlyRecordsItsNumber(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	staged, manifest := secondGeneration()
	require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))
	committed := fixture.files.snapshot()
	writesAfterFirst := fixture.faults.writes

	again, againManifest := secondGeneration()
	again.Generation = 3
	again.OrphanDirs = nil
	require.NoError(t, fixture.commit.Commit(t.Context(), again, againManifest))

	state := fixture.files.snapshot()
	assert.Equal(t, mustEncodeGenerationRecord(t, 3), []byte(state[generationRecordPath]))
	delete(state, generationRecordPath)
	delete(committed, generationRecordPath)
	assert.Equal(t, committed, state)
	for _, operation := range fixture.faults.log[writesAfterFirst:] {
		if strings.Contains(operation, generationRecordPath) || strings.Contains(operation, commitJournalPath) {
			continue
		}
		assert.NotRegexp(t, "^(write|rename|remove) ", operation, "an unchanged generation touches no generated file")
	}
}

type cancellingFileStore struct {
	*memoryFileStore
	cancel context.CancelCauseFunc
	after  string
}

func (c *cancellingFileStore) Rename(from, to string) error {
	err := c.memoryFileStore.Rename(from, to)
	if to == c.after {
		c.cancel(errors.New("build abandoned after the commit"))
	}
	return err
}

func TestGenerationCommitter_ACancellationAfterTheFilesAreCommittedStillPublishes(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	files := &cancellingFileStore{memoryFileStore: fixture.files, cancel: cancel, after: "dist/manifest.bin"}
	committer, err := NewGenerationCommitter(GenerationCommitPorts{Files: files, Scripts: fixture.scripts, SEO: fixture.seo})
	require.NoError(t, err)
	staged, manifest := secondGeneration()

	require.NoError(t, committer.Commit(ctx, staged, manifest))

	require.Error(t, ctx.Err())
	assert.Equal(t, map[string]string{
		"pk-js/pages/index.js":    "index script v2",
		"pk-js/pk/actions.gen.js": "actions script v2",
	}, fixture.scripts.scripts)
	assert.Len(t, fixture.seo.views, 1)
	assert.NotContains(t, fixture.files.snapshot(), "dist/pages/about_1/")
}

func TestGenerationCommitter_SweepsLeftoverCopiesUnderTheCommitLock(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	fixture.files.seed(map[string]string{
		"dist/pages/index_1/generated.go.piko-gen-1-dead.tmp": "interrupted staged copy",
		"dist/manifest.bin.piko-gen-1-dead.bak":               "interrupted backup",
		"dist/notes.txt":                                      "kept",
	})
	staged, manifest := secondGeneration()

	require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))

	state := fixture.files.snapshot()
	assert.NotContains(t, state, "dist/pages/index_1/generated.go.piko-gen-1-dead.tmp")
	assert.NotContains(t, state, "dist/manifest.bin.piko-gen-1-dead.bak")
	assert.Equal(t, "kept", state["dist/notes.txt"])
	assert.Equal(t, "lock dist", fixture.faults.log[0], "the commit lock is taken before anything is touched")
	assert.Less(t, operationIndex(t, fixture.faults.log, "remove dist/manifest.bin.piko-gen-1-dead.bak"),
		operationIndex(t, fixture.faults.log, "write dist/manifest.bin.piko-gen-2-t.tmp"))
}

func TestGenerationCommitter_ALockThatCannotBeTakenChangesNothing(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	before := fixture.files.snapshot()
	fixture.faults.failAt = 1
	staged, manifest := secondGeneration()

	err := fixture.commit.Commit(t.Context(), staged, manifest)

	require.ErrorIs(t, err, errCommitFault)
	assert.ErrorContains(t, err, "commit lock")
	assert.Equal(t, before, fixture.files.snapshot())
	assert.Equal(t, []string{"lock dist"}, fixture.faults.log)
}

func TestGenerationCommitter_RefusesAKnownStaleGenerationWithoutWaitingForARunningCommit(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	files := &gatedLockFileStore{memoryFileStore: fixture.files, entered: make(chan struct{}), release: make(chan struct{})}
	committer, err := NewGenerationCommitter(GenerationCommitPorts{Files: files, Scripts: fixture.scripts, SEO: fixture.seo})
	require.NoError(t, err)
	committer.nameToken = func() (string, error) { return "t", nil }
	newest, newestManifest := secondGeneration()
	newest.Generation = 5
	require.NoError(t, committer.Commit(t.Context(), newest, newestManifest))

	files.gated.Store(true)
	running := make(chan error, 1)
	go func() {
		next, nextManifest := secondGeneration()
		next.Generation = 6
		next.OrphanDirs = nil
		running <- committer.Commit(t.Context(), next, nextManifest)
	}()
	<-files.entered

	stale, staleManifest := secondGeneration()
	stale.Generation = 4
	refused := make(chan error, 1)
	go func() { refused <- committer.Commit(t.Context(), stale, staleManifest) }()
	select {
	case err := <-refused:
		require.ErrorIs(t, err, ErrStaleGeneration)
	case <-time.After(10 * time.Second):
		require.Fail(t, "the stale generation waited for the running commit")
	}

	close(files.release)
	require.NoError(t, <-running)
}

type lockedFileStore struct {
	files *memoryFileStore
	mu    sync.Mutex
}

func (s *lockedFileStore) LockCommits(ctx context.Context) (io.Closer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.LockCommits(ctx)
}

func (s *lockedFileStore) WriteFile(ctx context.Context, filePath string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.WriteFile(ctx, filePath, data)
}

func (s *lockedFileStore) KeepCopy(from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.KeepCopy(from, to)
}

func (s *lockedFileStore) Rename(from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.Rename(from, to)
}

func (s *lockedFileStore) SyncDirectory(directory string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.SyncDirectory(directory)
}

func (s *lockedFileStore) Remove(target string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.Remove(target)
}

func (s *lockedFileStore) RemoveAll(target string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.RemoveAll(target)
}

func (s *lockedFileStore) ListFiles(directory string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.ListFiles(directory)
}

func (s *lockedFileStore) Exists(target string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.Exists(target)
}

func (s *lockedFileStore) ReadFile(target string, limit int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.ReadFile(target, limit)
}

func (s *lockedFileStore) HoldsContent(target string, data []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files.HoldsContent(target, data)
}

type gatedScriptStore struct {
	scripts *memoryScriptStore
	entered chan struct{}
	release chan struct{}
	gated   atomic.Bool
}

func (g *gatedScriptStore) StoreScripts(ctx context.Context, generation uint64, scripts []CompiledScript) error {
	if g.gated.CompareAndSwap(true, false) {
		close(g.entered)
		<-g.release
	}
	return g.scripts.StoreScripts(ctx, generation, scripts)
}

func TestGenerationCommitter_ANewerGenerationCommitsWhileAnOlderOneIsStillPublishing(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	files := &lockedFileStore{files: fixture.files}
	scripts := &gatedScriptStore{scripts: fixture.scripts, entered: make(chan struct{}), release: make(chan struct{})}
	scripts.gated.Store(true)
	committer, err := NewGenerationCommitter(GenerationCommitPorts{Files: files, Scripts: scripts, SEO: fixture.seo})
	require.NoError(t, err)
	committer.nameToken = func() (string, error) { return "t", nil }

	older, olderManifest := secondGeneration()
	olderDone := make(chan error, 1)
	go func() { olderDone <- committer.Commit(t.Context(), older, olderManifest) }()
	<-scripts.entered

	newer, _ := secondGeneration()
	newer.Generation = 3
	newer.OrphanDirs = nil
	newer.SEOView = &seo_dto.ProjectView{Components: []seo_dto.ComponentView{{HashedName: "contact_1"}}}
	newer.Scripts = []CompiledScript{{ID: "pk-js/pages/index.js", Code: []byte("index script v3")}}
	newerDone := make(chan error, 1)
	go func() {
		newerDone <- committer.Commit(t.Context(), newer, StagedFile{Path: "dist/manifest.bin", Content: []byte("manifest v3")})
	}()

	require.Eventually(t, func() bool {
		manifest, err := files.ReadFile("dist/manifest.bin", 64)
		return err == nil && string(manifest) == "manifest v3"
	}, 10*time.Second, time.Millisecond, "the newer generation commits its files while the older one publishes")
	select {
	case err := <-newerDone:
		require.Failf(t, "the newer generation published before the older one", "returned %v", err)
	default:
	}

	close(scripts.release)
	require.NoError(t, <-olderDone)
	require.NoError(t, <-newerDone)

	require.Len(t, fixture.seo.views, 1, "the superseded generation leaves the SEO artefacts to the newer one")
	assert.Same(t, newer.SEOView, fixture.seo.views[0])
	assert.Equal(t, "index script v3", fixture.scripts.scripts["pk-js/pages/index.js"])
}
