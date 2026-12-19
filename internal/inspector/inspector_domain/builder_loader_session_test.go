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

package inspector_domain

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/quickpackages"
)

const (
	sessionModuleName = "example.com/session"
)

func sessionModuleFiles() map[string]string {
	return map[string]string{
		"go.mod":        "module " + sessionModuleName + "\n\ngo 1.22\n",
		"p/p.go":        "package p\n\nimport \"strings\"\n\ntype T struct {\n\tName string\n}\n\nfunc New() T {\n\treturn T{Name: strings.ToUpper(\"p\")}\n}\n\nfunc (t T) Label() string {\n\treturn t.Name\n}\n",
		"q/q.go":        "package q\n\nimport \"example.com/session/p\"\n\ntype Wrapper struct {\n\tp.T\n\tCount int\n}\n\nfunc Make() p.T {\n\treturn p.New()\n}\n",
		"r/r.go":        "package r\n\nimport (\n\t\"example.com/session/p\"\n\t\"example.com/session/q\"\n)\n\ntype Page struct {\n\tItem    p.T\n\tWrapped q.Wrapper\n}\n\nvar Value p.T = q.Make()\n",
		"pages/home.go": "package pages\n\nimport \"example.com/session/r\"\n\ntype Props struct {\n\tPage r.Page\n}\n\nfunc Render(props Props) string {\n\treturn props.Page.Item.Label()\n}\n",
	}
}

func sessionRequest(root string, overlay map[string][]byte) *inspector_dto.TypeBuildRequest {
	return &inspector_dto.TypeBuildRequest{
		Overlay:  overlay,
		Universe: inspector_dto.UniverseKey{},
		Config:   inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName, TolerateTypeErrors: true},
	}
}

func prepareDev(t *testing.T, builder *TypeBuilder, root string, overlay map[string][]byte) *PreparedTypes {
	t.Helper()
	prepared, err := builder.PrepareForDev(t.Context(), sessionRequest(root, overlay))
	require.NoError(t, err)
	return prepared
}

func prepareFresh(t *testing.T, root string, overlay map[string][]byte) *PreparedTypes {
	t.Helper()
	request := sessionRequest(root, overlay)
	prepared, err := NewTypeBuilder(request.Config).PrepareForBuild(t.Context(), request)
	require.NoError(t, err)
	return prepared
}

func TestSessionReloadEncodingsEqualAFreshLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName})
	overlay := overlayOf(t, root)
	pPath := filepath.Join(root, "p", "p.go")
	rPath := filepath.Join(root, "r", "r.go")

	seeded := prepareDev(t, builder, root, overlay)
	assert.Equal(t, 1, seeded.Stats().GoListInvocations)
	assert.Positive(t, seeded.Stats().ExportDecodes)
	assert.False(t, seeded.Stats().FromSession)

	bodyEdit := withEditedFile(overlay, pPath, strings.Replace(files["p/p.go"], `"p"`, `"body"`, 1))
	exportedEdit := withEditedFile(bodyEdit, pPath, strings.Replace(files["p/p.go"], "\tName string\n", "\tName   string\n\tColour string\n", 1))
	dependentEdit := withEditedFile(exportedEdit, rPath, strings.Replace(files["r/r.go"], "var Value p.T = q.Make()", "var Value p.T = q.Make()\n\nvar Other = q.Wrapper{Count: 2}", 1))
	newImport := withEditedFile(dependentEdit, rPath, strings.Replace(files["r/r.go"], "import (\n", "import (\n\t\"fmt\"\n", 1)+"\nvar Shown = fmt.Sprint(Value)\n")
	newComponent := withEditedFile(newImport, filepath.Join(root, "pages", "about", "about.go"), "package about\n\nimport \"example.com/session/p\"\n\ntype Props struct {\n\tItem p.T\n}\n")

	steps := []struct {
		name        string
		overlay     map[string][]byte
		fromSession bool
		rebuilt     bool
	}{
		{name: "body edit", overlay: bodyEdit, fromSession: true},
		{name: "exported edit", overlay: exportedEdit, fromSession: true},
		{name: "dependent edit after an exported edit", overlay: dependentEdit, fromSession: true},
		{name: "new import of a package the session does not hold", overlay: newImport, fromSession: true, rebuilt: true},
		{name: "new component", overlay: newComponent, fromSession: false},
	}
	for _, step := range steps {
		reloaded := prepareDev(t, builder, root, step.overlay)
		assert.Equal(t, step.fromSession, reloaded.Stats().FromSession, step.name)
		if step.fromSession && !step.rebuilt {
			assert.Zero(t, reloaded.Stats().GoListInvocations, step.name)
			assert.Zero(t, reloaded.Stats().ExportDecodes, step.name)
		}
		assert.Equal(t, prepareFresh(t, root, step.overlay).mustTypeData(t), reloaded.mustTypeData(t), step.name)
	}

	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+sessionModuleName+"\n\ngo 1.23\n"), 0o600))
	afterGoMod := prepareDev(t, builder, root, newComponent)
	assert.False(t, afterGoMod.Stats().FromSession)
	assert.Equal(t, prepareFresh(t, root, newComponent).mustTypeData(t), afterGoMod.mustTypeData(t))

	stats := builder.SessionStats()
	assert.Equal(t, 3, stats.Seeds)
	assert.Equal(t, 4, stats.Reloads)
	assert.Equal(t, 1, stats.Rebuilds)
	assert.Equal(t, 2, stats.Fallbacks)
	assert.Equal(t, 1, stats.Resident)
}

func TestSessionBodyAndExportedEditsRunNoGoListOrExportDecode(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName})
	overlay := overlayOf(t, root)
	pPath := filepath.Join(root, "p", "p.go")
	prepareDev(t, builder, root, overlay)

	body := prepareDev(t, builder, root, withEditedFile(overlay, pPath, strings.Replace(files["p/p.go"], `"p"`, `"other"`, 1)))
	assert.Equal(t, 0, body.Stats().GoListInvocations)
	assert.Equal(t, 0, body.Stats().ExportDecodes)
	assert.Equal(t, 1, body.Stats().PackagesTypeChecked)
	assert.Equal(t, 4, body.Stats().PackagesEncoded)

	exported := prepareDev(t, builder, root, withEditedFile(overlay, pPath, strings.Replace(files["p/p.go"], "\tName string\n", "\tName string\n\tAge  int\n", 1)))
	assert.Equal(t, 0, exported.Stats().GoListInvocations)
	assert.Equal(t, 0, exported.Stats().ExportDecodes)
	assert.Equal(t, 4, exported.Stats().PackagesTypeChecked)
}

func TestEditorOriginReloadsItsSession(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName})
	overlay := overlayOf(t, root)
	_, err := builder.PrepareForEditor(t.Context(), sessionRequest(root, overlay))
	require.NoError(t, err)
	edited := withEditedFile(overlay, filepath.Join(root, "pages", "home.go"), strings.Replace(files["pages/home.go"], "Label()", "Label() + \"!\"", 1))
	prepared, err := builder.PrepareForEditor(t.Context(), sessionRequest(root, edited))
	require.NoError(t, err)
	assert.True(t, prepared.Stats().FromSession)
	assert.Equal(t, prepareFresh(t, root, edited).mustTypeData(t), prepared.mustTypeData(t))
}

func TestOneShotBuildsKeepThePlainLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName})
	overlay := overlayOf(t, root)
	for _, content := range []string{`"one"`, `"two"`} {
		request := sessionRequest(root, withEditedFile(overlay, filepath.Join(root, "p", "p.go"), strings.Replace(files["p/p.go"], `"p"`, content, 1)))
		prepared, err := builder.PrepareForBuild(t.Context(), request)
		require.NoError(t, err)
		assert.Equal(t, 1, prepared.Stats().GoListInvocations)
		assert.False(t, prepared.Stats().FromSession)
	}
	assert.Equal(t, TypeSessionStats{}, builder.SessionStats())
}

func TestWithoutTypeSessionsLoadsInFull(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName}, WithoutTypeSessions())
	overlay := overlayOf(t, root)
	prepareDev(t, builder, root, overlay)
	edited := prepareDev(t, builder, root, withEditedFile(overlay, filepath.Join(root, "p", "p.go"), strings.Replace(files["p/p.go"], `"p"`, `"x"`, 1)))
	assert.Equal(t, 1, edited.Stats().GoListInvocations)
	assert.Equal(t, TypeSessionStats{}, builder.SessionStats())
}

func TestSessionsAreBoundedPerModuleAndDroppedUnderMemoryPressure(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	builder := NewTypeBuilder(inspector_dto.Config{})
	builder.sessions.maxSessions = 1
	firstRoot := writeLayeredModule(t, sessionModuleFiles())
	secondRoot := writeLayeredModule(t, sessionModuleFiles())
	prepareDev(t, builder, firstRoot, overlayOf(t, firstRoot))
	prepareDev(t, builder, secondRoot, overlayOf(t, secondRoot))
	stats := builder.SessionStats()
	assert.Equal(t, 2, stats.Seeds)
	assert.Equal(t, 1, stats.Dropped)
	assert.Equal(t, 1, stats.Resident)

	builder.sessions.memoryPressure = func() bool { return true }
	edited := withEditedFile(overlayOf(t, secondRoot), filepath.Join(secondRoot, "p", "p.go"), strings.Replace(sessionModuleFiles()["p/p.go"], `"p"`, `"y"`, 1))
	prepared := prepareDev(t, builder, secondRoot, edited)
	assert.False(t, prepared.Stats().FromSession)
	stats = builder.SessionStats()
	assert.Equal(t, 2, stats.Seeds)
	assert.Equal(t, 2, stats.Dropped)
	assert.Zero(t, stats.Resident)
}

func TestSessionModulesPrepareConcurrently(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	builder := NewTypeBuilder(inspector_dto.Config{})
	roots := []string{writeLayeredModule(t, sessionModuleFiles()), writeLayeredModule(t, sessionModuleFiles())}
	for _, root := range roots {
		prepareDev(t, builder, root, overlayOf(t, root))
	}
	var group sync.WaitGroup
	errs := make(chan error, 6)
	for index := range 6 {
		root := roots[index%2]
		group.Go(func() {
			content := strings.Replace(sessionModuleFiles()["p/p.go"], `"p"`, `"`+strings.Repeat("z", index+1)+`"`, 1)
			overlay := withEditedFile(overlayOf(t, root), filepath.Join(root, "p", "p.go"), content)
			_, err := builder.PrepareForDev(t.Context(), sessionRequest(root, overlay))
			errs <- err
		})
	}
	group.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 6, builder.SessionStats().Reloads)
}

func TestSessionDiamondEditsEncodeLikeAFreshLoadWithoutTypeErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName})
	strict := func(overlay map[string][]byte) *inspector_dto.TypeBuildRequest {
		request := sessionRequest(root, overlay)
		request.Config.TolerateTypeErrors = false
		return request
	}
	overlay := overlayOf(t, root)
	_, err := builder.PrepareForDev(t.Context(), strict(overlay))
	require.NoError(t, err)

	bodyEdit := withEditedFile(overlay, filepath.Join(root, "p", "p.go"), strings.Replace(files["p/p.go"], `"p"`, `"body"`, 1))
	_, err = builder.PrepareForDev(t.Context(), strict(bodyEdit))
	require.NoError(t, err)

	rEdit := withEditedFile(bodyEdit, filepath.Join(root, "r", "r.go"), strings.Replace(files["r/r.go"], "var Value p.T = q.Make()", "var Value p.T = q.Make()\n\nvar copied p.T = q.Wrapper{}.T", 1))
	prepared, err := builder.PrepareForDev(t.Context(), strict(rEdit))
	require.NoError(t, err)
	assert.True(t, prepared.Stats().FromSession)
	assert.Equal(t, 1, prepared.Stats().PackagesTypeChecked)

	fresh, err := NewTypeBuilder(inspector_dto.Config{}).PrepareForBuild(t.Context(), strict(rEdit))
	require.NoError(t, err)
	assert.Equal(t, fresh.mustTypeData(t), prepared.mustTypeData(t))
}

func TestTypeSessionCacheForgetsAModuleLockOnceNoLoadUsesIt(t *testing.T) {
	t.Parallel()

	cache := newTypeSessionCache()
	unlockFirst, err := cache.lockModule(t.Context(), "/module")
	require.NoError(t, err)
	acquired := make(chan func())
	go func() {
		unlock, lockErr := cache.lockModule(t.Context(), "/module")
		assert.NoError(t, lockErr)
		acquired <- unlock
	}()
	require.Eventually(t, func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return cache.moduleLocks["/module"].users == 2
	}, time.Second, time.Millisecond)

	unlockFirst()
	unlockSecond := <-acquired
	cache.mu.Lock()
	held := len(cache.moduleLocks)
	cache.mu.Unlock()
	unlockSecond()

	assert.Equal(t, 1, held, "the lock stays while a load holds it")
	assert.Empty(t, cache.moduleLocks, "the lock is forgotten when its last load releases it")
}

func TestTypeSessionCacheStopsWaitingForAModuleLockWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	cache := newTypeSessionCache()
	unlockFirst, err := cache.lockModule(t.Context(), "/module")
	require.NoError(t, err)
	defer unlockFirst()

	waitCtx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("caller gave up")
	cancel(cause)
	unlockSecond, err := cache.lockModule(waitCtx, "/module")

	require.ErrorIs(t, err, cause)
	assert.Nil(t, unlockSecond)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	assert.Equal(t, 1, cache.moduleLocks["/module"].users, "the abandoned wait no longer counts as a user")
}

func TestWithMaxResidentModulesBoundsSessionsAndStoresAlike(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{}, WithMaxResidentModules(6))
	assert.Equal(t, 6, builder.store.maxShards)
	assert.Equal(t, 6, builder.sessions.maxSessions)

	defaults := NewTypeBuilder(inspector_dto.Config{}, WithMaxResidentModules(0))
	assert.Equal(t, defaultMaxTypeStores, defaults.store.maxShards)
	assert.Equal(t, defaults.sessions.maxSessions, defaults.store.maxShards)
}

func TestHeapNearMemoryLimitFollowsTheSoftLimit(t *testing.T) {
	previous := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(previous) })
	retained := make([]byte, 64<<20)
	for index := range retained {
		retained[index] = byte(index)
	}
	runtime.GC()

	debug.SetMemoryLimit(math.MaxInt64)
	assert.False(t, heapNearMemoryLimit(), "no limit means no pressure")

	debug.SetMemoryLimit(1 << 40)
	assert.False(t, heapNearMemoryLimit(), "a live heap far below the limit is no pressure")

	debug.SetMemoryLimit(32 << 20)
	assert.True(t, heapNearMemoryLimit(), "a live heap above nine tenths of the limit is pressure")

	debug.SetMemoryLimit(math.MaxInt64)
	runtime.KeepAlive(retained)
}

func TestReleaseTypeSessionsDropsEveryResidentSession(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	builder := NewTypeBuilder(inspector_dto.Config{})
	root := writeLayeredModule(t, sessionModuleFiles())
	prepareDev(t, builder, root, overlayOf(t, root))
	require.Equal(t, 1, builder.SessionStats().Resident)

	assert.Equal(t, 1, builder.ReleaseTypeSessions(t.Context()))
	assert.Zero(t, builder.SessionStats().Resident)
	assert.Zero(t, builder.ReleaseTypeSessions(t.Context()))

	edited := withEditedFile(overlayOf(t, root), filepath.Join(root, "p", "p.go"), strings.Replace(sessionModuleFiles()["p/p.go"], `"p"`, `"z"`, 1))
	prepared := prepareDev(t, builder, root, edited)
	assert.False(t, prepared.Stats().FromSession, "the first build after a release loads in full")
	assert.Equal(t, 2, builder.SessionStats().Seeds)
	assert.Equal(t, 1, builder.SessionStats().Resident)
}

func TestReleaseTypeSessionsWithoutSessions(t *testing.T) {
	builder := NewTypeBuilder(inspector_dto.Config{}, WithoutTypeSessions())

	assert.Zero(t, builder.ReleaseTypeSessions(t.Context()))
}

func TestTypeSessionCacheKeepsNoSeedThatRacedARelease(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		releaseFirst bool
		wantResident bool
	}{
		{name: "a seed with no release meanwhile keeps its session", releaseFirst: false, wantResident: true},
		{name: "a seed that started before a release keeps nothing", releaseFirst: true, wantResident: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			builder := NewTypeBuilder(inspector_dto.Config{})
			cache := builder.sessions
			cache.mu.Lock()
			generation := cache.releaseGeneration
			cache.mu.Unlock()
			if testCase.releaseFirst {
				builder.ReleaseTypeSessions(t.Context())
			}

			cache.keepSeeded("/module", &quickpackages.Session{}, generation)

			_, resident := cache.lookup("/module")
			assert.Equal(t, testCase.wantResident, resident)
			assert.Equal(t, 1, builder.SessionStats().Seeds)
		})
	}
}

type fakeChangeJournal struct {
	changes  []string
	versions []uint64
	floor    uint64
	version  uint64
	mu       sync.Mutex
	covered  bool
}

func (j *fakeChangeJournal) RootsVersion([]string) (uint64, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return 0, j.covered
}

func (j *fakeChangeJournal) Version() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.version
}

func (j *fakeChangeJournal) ChangesSince(base uint64) ([]string, uint64, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if base < j.floor {
		return nil, j.version, false
	}
	var paths []string
	for index, version := range j.versions {
		if version > base {
			paths = append(paths, j.changes[index])
		}
	}
	return paths, j.version, true
}

func (j *fakeChangeJournal) changed(path string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.version++
	j.changes = append(j.changes, path)
	j.versions = append(j.versions, j.version)
}

func (j *fakeChangeJournal) forget() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.version++
	j.floor = j.version
}

func TestSessionReloadReadsOnlyTheFilesTheWatcherNames(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := sessionModuleFiles()
	root := writeLayeredModule(t, files)
	journal := &fakeChangeJournal{covered: true}
	fingerprinter := NewUniverseFingerprinter(nil, WithReplaceTargetVersions(journal))
	builder := NewTypeBuilder(inspector_dto.Config{BaseDir: root, ModuleName: sessionModuleName}, WithUniverseFingerprinter(fingerprinter))
	prepare := func(step string) *PreparedTypes {
		request := sessionRequest(root, nil)
		request.GoSourceDigest = step
		prepared, err := builder.PrepareForDev(t.Context(), request)
		require.NoError(t, err)
		return prepared
	}
	edit := func(name, from, to string) string {
		path := filepath.Join(root, filepath.FromSlash(name))
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(content), from, to, 1)), 0o600))
		return path
	}
	prepare("seed")

	journal.changed(edit("p/p.go", `"p"`, `"named"`))
	named := prepare("named")
	assert.True(t, named.Stats().FromSession)
	assert.Equal(t, 1, named.Stats().PackagesTypeChecked)
	assert.Equal(t, prepareFresh(t, root, nil).mustTypeData(t), named.mustTypeData(t))

	edit("q/q.go", "Count int", "Count int\n\tTotal int")
	journal.forget()
	unknown := prepare("unknown")
	assert.True(t, unknown.Stats().FromSession)
	assert.Equal(t, prepareFresh(t, root, nil).mustTypeData(t), unknown.mustTypeData(t), "a watcher that cannot name every change gets a full comparison")

	journal.covered = false
	journal.changed(edit("r/r.go", "var Value", "// Value is the value.\nvar Value"))
	uncovered := prepare("uncovered")
	assert.Equal(t, prepareFresh(t, root, nil).mustTypeData(t), uncovered.mustTypeData(t))

	stats := builder.SessionStats()
	assert.Equal(t, 1, stats.Seeds)
	assert.Equal(t, 3, stats.Reloads)
	assert.Equal(t, 1, stats.ChangeSetReloads)
}
