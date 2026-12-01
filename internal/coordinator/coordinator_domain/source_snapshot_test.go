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
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

type countingFSReader struct {
	inner *mockFSReader
	reads map[string]int
	mu    sync.Mutex
}

func (c *countingFSReader) ReadFile(ctx context.Context, path string) ([]byte, error) {
	c.mu.Lock()
	c.reads[path]++
	c.mu.Unlock()
	return c.inner.ReadFile(ctx, path)
}

func (c *countingFSReader) StatFile(ctx context.Context, filePath string) (fs.FileInfo, error) {
	return c.inner.StatFile(ctx, filePath)
}

func (c *countingFSReader) readsOf(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads[path]
}

type fixedFileInfo struct {
	modTime time.Time
	name    string
	size    int64
}

func (f fixedFileInfo) Name() string       { return f.name }
func (f fixedFileInfo) Size() int64        { return f.size }
func (fixedFileInfo) Mode() fs.FileMode    { return 0o644 }
func (f fixedFileInfo) ModTime() time.Time { return f.modTime }
func (fixedFileInfo) IsDir() bool          { return false }
func (fixedFileInfo) Sys() any             { return nil }

type snapshotFixture struct {
	service *coordinatorService
	reader  *countingFSReader
	cache   *mockFileHashCache
}

const (
	snapshotFixturePath = "/project/pages/index.pk"
	keyTestScript       = "\n<script type=\"application/x-go\">\npackage main\n\nimport (\n\t\"strings\"\n\t\"piko.sh/piko\"\n)\n\nfunc Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {\n\treturn piko.NoResponse{}, piko.Metadata{}, nil\n}\n</script>\n"
)

func newSnapshotFixture(t *testing.T, now, modTime time.Time, verify bool) snapshotFixture {
	t.Helper()
	content := []byte("<template><p>hello</p></template>")
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	handle := sandbox.AddFile("pages/index.pk", content)
	handle.StatInfo = fixedFileInfo{modTime: modTime, name: "index.pk", size: int64(len(content))}

	reader := &countingFSReader{
		inner: &mockFSReader{Files: map[string][]byte{snapshotFixturePath: content}},
		reads: make(map[string]int),
	}
	cache := newMockFileHashCache()
	options := []CoordinatorOption{WithBaseDirSandbox(sandbox), WithFileHashCache(cache), withClock(clock.NewMockClock(now))}
	if verify {
		options = append(options, WithVerifyFileHashesOnHit(true))
	}
	service := newTargetedTestService(&mockAnnotator{})
	configured := newCoordinatorService(service.annotator, service.cache, service.introspectionCache, reader,
		service.resolver, applyCoordinatorOptions(options...))
	return snapshotFixture{service: configured, reader: reader, cache: cache}
}

func (f snapshotFixture) hashOnce(t *testing.T) string {
	t.Helper()
	snapshot := newSourceSnapshot(f.service.fsReader, f.service.clock.Now())
	require.NoError(t, f.service.hashSnapshotPaths(context.Background(), snapshot, []string{snapshotFixturePath}))
	hash, ok := snapshot.hashOf(snapshotFixturePath)
	require.True(t, ok)
	return hash
}

func TestHashSnapshotPath_TrustsAnOldCachedHashWithoutReading(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	fixture := newSnapshotFixture(t, now, now.Add(-time.Hour), false)

	first := fixture.hashOnce(t)
	require.Equal(t, 1, fixture.reader.readsOf(snapshotFixturePath), "a cold cache reads the file")

	second := fixture.hashOnce(t)
	assert.Equal(t, first, second)
	assert.Equal(t, 1, fixture.reader.readsOf(snapshotFixturePath), "an unchanged, non-racy file is not read again")
}

func TestHashSnapshotPath_RereadsARacyFile(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	fixture := newSnapshotFixture(t, now, now.Add(-racyWindow/2), false)

	fixture.hashOnce(t)
	fixture.hashOnce(t)
	assert.Equal(t, 2, fixture.reader.readsOf(snapshotFixturePath),
		"a file modified within the racy window is re-read even on a cache hit")
}

func TestHashSnapshotPath_VerifyOnHitAlwaysReads(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	fixture := newSnapshotFixture(t, now, now.Add(-time.Hour), true)

	fixture.hashOnce(t)
	fixture.hashOnce(t)
	assert.Equal(t, 2, fixture.reader.readsOf(snapshotFixturePath), "the escape hatch distrusts the cache")
}

func TestSourceSnapshot_ReadsEachFileOnce(t *testing.T) {
	t.Parallel()

	reader := &countingFSReader{
		inner: &mockFSReader{Files: map[string][]byte{"/a.pk": []byte("a")}},
		reads: make(map[string]int),
	}
	snapshot := newSourceSnapshot(reader, time.Now())

	for range 3 {
		content, err := snapshot.ReadFile(t.Context(), "/a.pk")
		require.NoError(t, err)
		assert.Equal(t, "a", string(content))
	}
	assert.Equal(t, 1, reader.readsOf("/a.pk"))
}

type fakeTypeUniverse struct {
	fingerprint string
	mu          sync.Mutex
	calls       []string
}

func (f *fakeTypeUniverse) UniverseKey(_ context.Context, baseDir string, moduleName string) (inspector_dto.UniverseKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, baseDir+"|"+moduleName)
	return inspector_dto.UniverseKey{ModuleRoot: baseDir, Fingerprint: f.fingerprint}, nil
}

func (f *fakeTypeUniverse) callsMade() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func introspectionKey(t *testing.T, universe *fakeTypeUniverse, page, goFile string) string {
	t.Helper()
	files := map[string][]byte{
		"/project/pages/index.pk": []byte(page + keyTestScript),
		"/project/pkg/util.go":    []byte(goFile),
	}
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", files["/project/pages/index.pk"])
	sandbox.AddFile("pkg/util.go", files["/project/pkg/util.go"])

	service := newTargetedTestService(&mockAnnotator{})
	service = newCoordinatorService(service.annotator, service.cache, service.introspectionCache,
		&mockFSReader{Files: files}, service.resolver,
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox), WithTypeUniverseFingerprint(universe)))

	snapshot := newSourceSnapshot(service.fsReader, time.Now())
	key, err := service.snapshotIntrospectionHash(t.Context(), snapshot, service.resolver,
		[]string{"/project/pages/index.pk", "/project/pkg/util.go"})
	require.NoError(t, err)
	return key
}

func TestIntrospectionKeySensitivity(t *testing.T) {
	t.Parallel()

	const basePage = "<template><p>hello</p></template>"
	const baseGo = "package pkg\n"
	base := introspectionKey(t, &fakeTypeUniverse{fingerprint: "universe-1"}, basePage, baseGo)

	assert.Equal(t, base,
		introspectionKey(t, &fakeTypeUniverse{fingerprint: "universe-1"}, "<template><p>goodbye</p></template>", baseGo),
		"a template text edit keeps the key")
	assert.NotEqual(t, base,
		introspectionKey(t, &fakeTypeUniverse{fingerprint: "universe-2"}, basePage, baseGo),
		"a type universe change (go.mod, env, replace target) changes the key")
	assert.NotEqual(t, base,
		introspectionKey(t, &fakeTypeUniverse{fingerprint: "universe-1"}, `<template><p>{{ strings.ToUpper("x") }}</p></template>`, baseGo),
		"a template that starts using a script import changes the key")
	assert.NotEqual(t, base,
		introspectionKey(t, &fakeTypeUniverse{fingerprint: "universe-1"}, "<template private><p>hello</p></template>", baseGo),
		"a visibility directive changes the key")
	assert.NotEqual(t, base,
		introspectionKey(t, &fakeTypeUniverse{fingerprint: "universe-1"}, basePage, "package pkg\n\nconst X = 1\n"),
		"a Go file change changes the key")
}

func TestHashSnapshotPath_DoesNotCacheARacyHash(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	fixture := newSnapshotFixture(t, now, now.Add(-racyWindow/2), false)

	fixture.hashOnce(t)

	fixture.cache.mu.Lock()
	_, cached := fixture.cache.entries[snapshotFixturePath]
	fixture.cache.mu.Unlock()
	assert.False(t, cached, "a hash taken inside the racy window must not be cached: a same-size rewrite in the same tick would later trust it")
}

func TestSourceSnapshot_RejectsATrustedFileThatChangedBeforeItWasRead(t *testing.T) {
	t.Parallel()

	reader := &mockFSReader{Files: map[string][]byte{snapshotFixturePath: []byte("edited after hashing")}}
	snapshot := newSourceSnapshot(reader, time.Now())
	snapshot.recordHash(snapshotFixturePath, hashBytes([]byte("content the key was computed from")))

	_, err := snapshot.ReadFile(t.Context(), snapshotFixturePath)

	require.ErrorIs(t, err, errSourceChangedDuringBuild, "bytes that no longer match the trusted hash must not reach the build")
}

func TestSourceSnapshot_AcceptsATrustedFileThatIsUnchanged(t *testing.T) {
	t.Parallel()

	content := []byte("unchanged")
	snapshot := newSourceSnapshot(&mockFSReader{Files: map[string][]byte{snapshotFixturePath: content}}, time.Now())
	snapshot.recordHash(snapshotFixturePath, hashBytes(content))

	read, err := snapshot.ReadFile(t.Context(), snapshotFixturePath)

	require.NoError(t, err)
	assert.Equal(t, content, read)
}

func TestSourceSnapshot_ContentsForReadsEveryPath(t *testing.T) {
	t.Parallel()

	files := map[string][]byte{}
	paths := make([]string, 0, 40)
	for index := range 40 {
		path := fmt.Sprintf("/project/pages/page%d.pk", index)
		files[path] = []byte(path)
		paths = append(paths, path)
	}
	snapshot := newSourceSnapshot(&mockFSReader{Files: files}, time.Now())

	contents, err := snapshot.contentsFor(t.Context(), paths)

	require.NoError(t, err)
	assert.Equal(t, files, contents)
}

func TestBuildNextPending_RequeuesWhenASourceChangedDuringTheBuild(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}})
	request := coordinator_dto.NewFullBuild(preparedTestEntries(), "c").BuildRequest()
	snapshot := newSourceSnapshot(&mockFSReader{Files: map[string][]byte{snapshotFixturePath: []byte("new")}}, time.Now())
	snapshot.recordHash(snapshotFixturePath, hashBytes([]byte("old")))
	service.lanes.primary.enqueuePreparedBuild(t.Context(), request, &preparedSources{snapshot: snapshot, inputHash: "stale-hash", inputPaths: []string{snapshotFixturePath}})

	waiter := &buildWaiter{done: make(chan struct{}), signature: buildRequestSignature(request)}
	storeWaiter(service, "stale-hash", waiter)

	require.True(t, service.lanes.primary.buildNextPending(t.Context()))

	select {
	case <-waiter.done:
		t.Fatal("a waiter must not receive a result built from sources that changed under it")
	default:
	}
	assert.Len(t, service.lanes.primary.pendingOrder, 1, "the build is queued again over fresh sources")
	_, cacheErr := service.cache.Get(t.Context(), "stale-hash")
	assert.ErrorIs(t, cacheErr, ErrCacheMiss, "nothing is cached under the stale key")
}

func TestColdBuild_ReadsEachSourceOnce(t *testing.T) {
	h := newTestHarness(t)
	h.service.Shutdown(t.Context())

	counter := &countingFSReader{inner: h.fsReader, reads: make(map[string]int)}
	service, ok := NewService(t.Context(), h.annotator, h.cache, h.introspectionCache, counter, h.resolver,
		WithBaseDirSandbox(h.sandbox)).(*coordinatorService)
	require.True(t, ok)
	h.service = service
	defer h.service.Shutdown(context.Background())

	h.cache.getError = ErrCacheMiss
	_, err := h.service.GetOrBuildProject(t.Context(), coordinator_dto.NewFullBuild(h.entryPoints, ""))
	require.NoError(t, err)

	reads := counter.readsOf("/project/pages/index.pk")
	t.Logf("C1: coordinator ReadFile calls for pages/index.pk in one cold build = %d", reads)
	assert.Equal(t, 1, reads, "one read per path per build")
}
