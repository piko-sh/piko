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
	"encoding/binary"
	"errors"
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
)

var (
	errFakeStore = errors.New("fake store failure")
)

type fakePageOutputStore struct {
	stats        map[string]PageOutputFileStat
	contents     map[string][]byte
	writeStarted chan struct{}
	writeGate    chan struct{}
	ledger       []byte
	readErr      error
	writeErr     error
	writes       int
	digests      int
	mu           sync.Mutex
}

func newFakePageOutputStore() *fakePageOutputStore {
	return &fakePageOutputStore{stats: map[string]PageOutputFileStat{}, contents: map[string][]byte{}}
}

func (f *fakePageOutputStore) ReadLedger(context.Context) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return nil, f.readErr
	}
	if f.ledger == nil {
		return nil, fs.ErrNotExist
	}
	return f.ledger, nil
}

func (f *fakePageOutputStore) WriteLedger(_ context.Context, data []byte) error {
	if f.writeGate != nil {
		f.writeStarted <- struct{}{}
		<-f.writeGate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return f.writeErr
	}
	f.writes++
	f.ledger = data
	return nil
}

func (f *fakePageOutputStore) DigestOutput(path string) (PageOutputFileStat, uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.digests++
	stat, ok := f.stats[path]
	if !ok {
		return PageOutputFileStat{}, 0, fs.ErrNotExist
	}
	return stat, xxhash.Sum64(f.contents[path]), nil
}

func (f *fakePageOutputStore) write(path string, content string, modTime int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.contents[path] = []byte(content)
	f.stats[path] = PageOutputFileStat{Size: int64(len(content)), ModTimeNanos: modTime}
}

func pageComponent(name string) *annotator_dto.VirtualComponent {
	hashedName := "pages_" + name + "_0001"
	return &annotator_dto.VirtualComponent{
		HashedName:             hashedName,
		CanonicalGoPackagePath: "example.com/site/dist/pages/" + hashedName,
		IsPage:                 true,
		Source:                 &annotator_dto.ParsedComponent{SourcePath: "/project/pages/" + name + ".pk"},
		VirtualGoFilePath:      "/project/dist/pages/" + hashedName + "/generated.go",
	}
}

func productionScope() pageOutputScope {
	return pageOutputScope{
		buildIdentity: "build-a",
		baseDir:       "/project",
		moduleName:    "example.com/site",
		policy:        generator_dto.ProductionPolicy(generator_dto.EmissionSettings{}),
	}
}

func TestPageOutputKeyCoversEveryInput(t *testing.T) {
	t.Parallel()
	component := pageComponent("index")
	base, ok := productionScope().keyOf("entry-1", component)
	require.True(t, ok)

	hoisting := productionScope()
	hoisting.policy = generator_dto.ProductionPolicy(generator_dto.EmissionSettings{StaticHoisting: true})
	otherBuild := productionScope()
	otherBuild.buildIdentity = "build-b"
	otherModule := productionScope()
	otherModule.moduleName = "example.com/other"
	otherRoot := productionScope()
	otherRoot.baseDir = "/elsewhere"
	interpreted := productionScope()
	interpreted.policy = generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{})
	moved := pageComponent("index")
	moved.VirtualGoFilePath = "/project/dist/pages/moved/generated.go"

	variants := map[string]func() (PageOutputKey, bool){
		"entry key":      func() (PageOutputKey, bool) { return productionScope().keyOf("entry-2", component) },
		"policy":         func() (PageOutputKey, bool) { return hoisting.keyOf("entry-1", component) },
		"origin":         func() (PageOutputKey, bool) { return interpreted.keyOf("entry-1", component) },
		"build identity": func() (PageOutputKey, bool) { return otherBuild.keyOf("entry-1", component) },
		"module":         func() (PageOutputKey, bool) { return otherModule.keyOf("entry-1", component) },
		"project root":   func() (PageOutputKey, bool) { return otherRoot.keyOf("entry-1", component) },
		"component":      func() (PageOutputKey, bool) { return productionScope().keyOf("entry-1", pageComponent("about")) },
		"output path":    func() (PageOutputKey, bool) { return productionScope().keyOf("entry-1", moved) },
	}
	for name, variant := range variants {
		key, keyed := variant()
		require.True(t, keyed, name)
		assert.NotEqual(t, base, key, name)
	}
	again, _ := productionScope().keyOf("entry-1", pageComponent("index"))
	assert.Equal(t, base, again, "the key is a pure function of its inputs")

	_, keyed := productionScope().keyOf("", component)
	assert.False(t, keyed, "a component without an entry key is never reused")
	unidentified := productionScope()
	unidentified.buildIdentity = ""
	_, keyed = unidentified.keyOf("entry-1", component)
	assert.False(t, keyed, "a key without a build identity is never derived")
}

func TestPageOutputKeyCoversEveryEmissionSetting(t *testing.T) {
	t.Parallel()
	component := pageComponent("index")
	base, ok := productionScope().keyOf("entry-1", component)
	require.True(t, ok)

	for field := range reflect.TypeFor[generator_dto.EmissionSettings]().Fields() {
		require.Equal(t, reflect.Bool, field.Type.Kind(), "%s must format the same way in every build", field.Name)
		settings := generator_dto.EmissionSettings{}
		reflect.ValueOf(&settings).Elem().FieldByIndex(field.Index).SetBool(true)
		scope := productionScope()
		scope.policy = generator_dto.ProductionPolicy(settings)

		key, keyed := scope.keyOf("entry-1", component)

		require.True(t, keyed, field.Name)
		assert.NotEqual(t, base, key, field.Name)
	}
}

func TestPageOutputLedgerRoundTrips(t *testing.T) {
	t.Parallel()
	records := pageOutputRecords{
		"key-b": {path: "dist/pages/b/generated.go", size: 12, modTimeNanos: -5, contentHash: 7},
		"key-a": {path: "dist/pages/a/generated.go", size: 0, modTimeNanos: 1_700_000_000_000_000_000, contentHash: 1<<63 + 3},
	}
	encoded := encodePageOutputLedger(records)

	decoded, err := decodePageOutputLedger(encoded, 10)

	require.NoError(t, err)
	assert.Equal(t, records, decoded)
	assert.Equal(t, encoded, encodePageOutputLedger(decoded), "encoding is deterministic")
}

func TestPageOutputLedgerRejectsWhatItCannotTrust(t *testing.T) {
	t.Parallel()
	valid := encodePageOutputLedger(pageOutputRecords{"key": {path: "dist/pages/a/generated.go", size: 3, modTimeNanos: 9, contentHash: 1}})
	reseal := func(body []byte) []byte {
		return binary.LittleEndian.AppendUint64(append([]byte{}, body...), xxhash.Sum64(body))
	}
	body := valid[:len(valid)-binaryRecordChecksumSize]
	cases := map[string]struct {
		data       []byte
		maxRecords int
	}{
		"empty":          {data: nil, maxRecords: 10},
		"truncated":      {data: valid[:len(valid)-3], maxRecords: 10},
		"foreign magic":  {data: reseal(append([]byte("NOTPIKO!"), body[len(pageOutputLedgerMagic):]...)), maxRecords: 10},
		"other version":  {data: reseal(append(append([]byte(pageOutputLedgerMagic), 1, 0, 0, 0), body[len(pageOutputLedgerMagic)+4:]...)), maxRecords: 10},
		"flipped byte":   {data: flipByte(valid, len(valid)/2), maxRecords: 10},
		"over the bound": {data: valid, maxRecords: 0},
		"count past the bytes": {
			data:       sealBinaryRecord(binary.AppendUvarint(binaryRecordHeader(pageOutputLedgerMagic, pageOutputLedgerVersion), 1000)),
			maxRecords: 1 << 20,
		},
		"trailing bytes":    {data: reseal(append(append([]byte{}, body...), 0)), maxRecords: 10},
		"escaping path":     {data: ledgerWithPath("dist/../etc/passwd"), maxRecords: 10},
		"path outside dist": {data: ledgerWithPath("pages/a/generated.go"), maxRecords: 10},
		"absolute path":     {data: ledgerWithPath("/dist/a.go"), maxRecords: 10},
	}
	for name, testCase := range cases {
		_, err := decodePageOutputLedger(testCase.data, testCase.maxRecords)
		assert.ErrorIs(t, err, errPageOutputLedgerInvalid, name)
	}
}

func flipByte(data []byte, position int) []byte {
	flipped := append([]byte{}, data...)
	flipped[position] ^= 0xff
	return flipped
}

func ledgerWithPath(path string) []byte {
	return encodePageOutputLedger(pageOutputRecords{"key": {path: path, size: 1, modTimeNanos: 1, contentHash: 1}})
}

func TestAlwaysRegenerateNeverReuses(t *testing.T) {
	t.Parallel()
	reuse := NewAlwaysRegenerate()
	session := reuse.begin(t.Context(), productionScope())

	_, keyed := session.keyOf("entry-1", pageComponent("index"))

	assert.False(t, reuse.Reuses())
	assert.False(t, keyed)
	assert.Nil(t, stagePageOutputs(session, "/project", nil))
	require.NoError(t, reuse.checkOrigin(generator_dto.PlaygroundPolicy()))
}

func TestNewPageOutputReuse_ValidatesItsArguments(t *testing.T) {
	t.Parallel()
	_, err := NewPageOutputReuse(nil, "build")
	require.ErrorIs(t, err, errNoPageOutputStore)
	_, err = NewPageOutputReuse(newFakePageOutputStore(), "")
	require.ErrorIs(t, err, errNoBuildIdentity)
	_, err = NewPageOutputReuse(newFakePageOutputStore(), "build", WithMaxPageOutputRecords(0))
	require.ErrorIs(t, err, errInvalidPageOutputLimit)

	reuse, err := NewPageOutputReuse(newFakePageOutputStore(), "build")
	require.NoError(t, err)
	require.NoError(t, reuse.checkOrigin(generator_dto.ProductionPolicy(generator_dto.EmissionSettings{})))
	require.NoError(t, reuse.checkOrigin(generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{})))
	require.ErrorIs(t, reuse.checkOrigin(generator_dto.PlaygroundPolicy()), errOutputReuseOutsideItsOrigins)
}

type reuseFixture struct {
	store *fakePageOutputStore
	reuse *PageOutputReuse
}

func newReuseFixture(t *testing.T, options ...PageOutputReuseOption) *reuseFixture {
	t.Helper()
	store := newFakePageOutputStore()
	reuse, err := NewPageOutputReuse(store, "build-a", options...)
	require.NoError(t, err)
	return &reuseFixture{store: store, reuse: reuse}
}

func (f *reuseFixture) emittedArtefact(t *testing.T, session *pageOutputSession, name, content string) *EmittedComponent {
	t.Helper()
	component := pageComponent(name)
	key, keyed := session.keyOf("entry-"+name, component)
	require.True(t, keyed)
	return &EmittedComponent{Component: component, GeneratedArtefact: generator_dto.GeneratedArtefact{SuggestedPath: component.VirtualGoFilePath, Content: []byte(content), OutputKey: string(key)}}
}

func (f *reuseFixture) commit(t *testing.T, session *pageOutputSession, artefacts ...*EmittedComponent) *stagedPageOutputs {
	t.Helper()
	outputs := stagePageOutputs(session, "/project", artefacts)
	require.NoError(t, outputs.verifyReused(t.Context()))
	for index, artefact := range artefacts {
		if !artefact.ReusedOutput {
			f.store.write(relativeStagedPath("/project", artefact.SuggestedPath), string(artefact.Content), int64(100+index))
		}
	}
	require.NoError(t, outputs.record(t.Context()))
	return outputs
}

func TestPageOutputReuseKeepsOnlyUnchangedFiles(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	first := fixture.reuse.begin(t.Context(), productionScope())
	fixture.commit(t, first,
		fixture.emittedArtefact(t, first, "index", "package index"),
		fixture.emittedArtefact(t, first, "about", "package about"))

	fresh, err := NewPageOutputReuse(fixture.store, "build-a")
	require.NoError(t, err)
	second := fresh.begin(t.Context(), productionScope())
	index := pageComponent("index")
	indexKey, _ := second.keyOf("entry-index", index)
	reused := second.reusable(indexKey, index)
	assert.True(t, reused, "a fresh process reuses an unchanged output")

	fixture.store.write("dist/pages/pages_about_0001/generated.go", "package about edited", 999)
	about := pageComponent("about")
	aboutKey, _ := second.keyOf("entry-about", about)
	reused = second.reusable(aboutKey, about)
	assert.False(t, reused, "an edited output is regenerated")

	otherKey, _ := second.keyOf("entry-index-edited", index)
	reused = second.reusable(otherKey, index)
	assert.False(t, reused, "a changed key is regenerated")
	assert.Equal(t, int64(1), second.reused.Load())
}

func TestPageOutputReuseRefusesToCommitAroundAChangedReusedFile(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	first := fixture.reuse.begin(t.Context(), productionScope())
	fixture.commit(t, first, fixture.emittedArtefact(t, first, "index", "package index"))
	second := fixture.reuse.begin(t.Context(), productionScope())
	index := pageComponent("index")
	key, _ := second.keyOf("entry-index", index)
	reused := second.reusable(key, index)
	require.True(t, reused)
	outputs := stagePageOutputs(second, "/project", []*EmittedComponent{
		{Component: index, GeneratedArtefact: generator_dto.GeneratedArtefact{SuggestedPath: index.VirtualGoFilePath, OutputKey: string(key), ReusedOutput: true}},
	})

	fixture.store.write("dist/pages/pages_index_0001/generated.go", "package index", 555)

	require.ErrorIs(t, outputs.verifyReused(t.Context()), errReusedPageOutputChanged)
}

func TestPageOutputReuseRecordsOnlyWhatTheCommitWrote(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	session := fixture.reuse.begin(t.Context(), productionScope())
	index := fixture.emittedArtefact(t, session, "index", "package index")
	about := fixture.emittedArtefact(t, session, "about", "package about")
	outputs := stagePageOutputs(session, "/project", []*EmittedComponent{index, about})
	fixture.store.write("dist/pages/pages_index_0001/generated.go", "package index", 1)
	fixture.store.write("dist/pages/pages_about_0001/generated.go", "package about, not as staged", 2)

	err := outputs.record(t.Context())

	require.ErrorIs(t, err, errPageOutputNotAsStaged)
	records, decodeErr := decodePageOutputLedger(fixture.store.ledger, 10)
	require.NoError(t, decodeErr)
	assert.Equal(t, []PageOutputKey{PageOutputKey(index.OutputKey)}, slices.Collect(maps.Keys(records)))
}

func TestPageOutputReuseBoundsTheLedger(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t, WithMaxPageOutputRecords(2))
	session := fixture.reuse.begin(t.Context(), productionScope())

	fixture.commit(t, session,
		fixture.emittedArtefact(t, session, "a", "package a"),
		fixture.emittedArtefact(t, session, "b", "package b"),
		fixture.emittedArtefact(t, session, "c", "package c"))

	records, err := decodePageOutputLedger(fixture.store.ledger, 2)
	require.NoError(t, err)
	assert.Len(t, records, 2)
}

func TestPageOutputReuseIgnoresAnInvalidOrUnreadableLedger(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(store *fakePageOutputStore){
		"corrupt":    func(store *fakePageOutputStore) { store.ledger = []byte("not a ledger") },
		"unreadable": func(store *fakePageOutputStore) { store.readErr = errFakeStore },
		"missing":    func(*fakePageOutputStore) {},
	} {
		store := newFakePageOutputStore()
		prepare(store)
		reuse, err := NewPageOutputReuse(store, "build-a")
		require.NoError(t, err)

		session := reuse.begin(t.Context(), productionScope())

		assert.Empty(t, session.previous, name)
	}
}

func TestPageOutputReuseReportsAFailedLedgerWrite(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	fixture.store.writeErr = errFakeStore
	session := fixture.reuse.begin(t.Context(), productionScope())
	index := fixture.emittedArtefact(t, session, "index", "package index")
	outputs := stagePageOutputs(session, "/project", []*EmittedComponent{index})
	fixture.store.write("dist/pages/pages_index_0001/generated.go", "package index", 1)

	require.ErrorIs(t, outputs.record(t.Context()), errFakeStore)
	assert.Equal(t, []PageOutputKey{PageOutputKey(index.OutputKey)}, slices.Collect(maps.Keys(fixture.reuse.records)), "the committed files are described in memory even when the ledger cannot be written")
}

func TestPageOutputReuseReEmitsAPageEditedWithTheSameSizeAndModificationTime(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	first := fixture.reuse.begin(t.Context(), productionScope())
	fixture.commit(t, first, fixture.emittedArtefact(t, first, "index", "package index"))
	fixture.store.write("dist/pages/pages_index_0001/generated.go", "package indey", 100)

	second := fixture.reuse.begin(t.Context(), productionScope())
	index := pageComponent("index")
	key, _ := second.keyOf("entry-index", index)
	reused := second.reusable(key, index)

	assert.False(t, reused, "an edit within the timestamp granularity is seen by its content and the page is emitted again")
}

func TestPageOutputReuseAFileChangedBeforeTheCommitFailsOnceThenRegenerates(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	first := fixture.reuse.begin(t.Context(), productionScope())
	fixture.commit(t, first,
		fixture.emittedArtefact(t, first, "index", "package index"),
		fixture.emittedArtefact(t, first, "about", "package about"))
	second := fixture.reuse.begin(t.Context(), productionScope())
	index := pageComponent("index")
	key, _ := second.keyOf("entry-index", index)
	reused := second.reusable(key, index)
	require.True(t, reused)
	outputs := stagePageOutputs(second, "/project", []*EmittedComponent{
		{Component: index, GeneratedArtefact: generator_dto.GeneratedArtefact{SuggestedPath: index.VirtualGoFilePath, OutputKey: string(key), ReusedOutput: true}},
	})

	fixture.store.write("dist/pages/pages_index_0001/generated.go", "package indey", 100)

	require.ErrorIs(t, outputs.verifyReused(t.Context()), errReusedPageOutputChanged)
	for name, reuse := range map[string]*PageOutputReuse{"this process": fixture.reuse, "the next process": mustReuse(t, fixture.store)} {
		third := reuse.begin(t.Context(), productionScope())
		reused = third.reusable(key, index)
		assert.False(t, reused, "%s regenerates the changed page instead of refusing the commit again", name)
		about := pageComponent("about")
		aboutKey, _ := third.keyOf("entry-about", about)
		reused = third.reusable(aboutKey, about)
		assert.True(t, reused, "%s still reuses the unchanged page", name)
	}
}

func mustReuse(t *testing.T, store PageOutputStorePort) *PageOutputReuse {
	t.Helper()
	reuse, err := NewPageOutputReuse(store, "build-a")
	require.NoError(t, err)
	return reuse
}

func TestPageOutputReuseDoesNotHoldItsLockWhileWritingTheLedger(t *testing.T) {
	t.Parallel()
	fixture := newReuseFixture(t)
	session := fixture.reuse.begin(t.Context(), productionScope())
	index := fixture.emittedArtefact(t, session, "index", "package index")
	outputs := stagePageOutputs(session, "/project", []*EmittedComponent{index})
	fixture.store.write("dist/pages/pages_index_0001/generated.go", "package index", 1)
	fixture.store.writeStarted = make(chan struct{})
	fixture.store.writeGate = make(chan struct{})
	recorded := make(chan error, 1)
	go func() { recorded <- outputs.record(t.Context()) }()
	<-fixture.store.writeStarted

	began := make(chan *pageOutputSession, 1)
	go func() { began <- fixture.reuse.begin(t.Context(), productionScope()) }()
	select {
	case next := <-began:
		assert.Len(t, next.previous, 1, "the new session sees the committed records")
	case <-time.After(10 * time.Second):
		assert.Fail(t, "a session waited for the ledger write")
	}

	close(fixture.store.writeGate)
	require.NoError(t, <-recorded)
}

func TestPageOutputSession_NeedsATreeOnlyForAPageItEmits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		change   func(store *fakePageOutputStore)
		name     string
		entryKey string
		want     bool
	}{
		{name: "a page whose output is kept needs no tree", entryKey: "entry-index", change: func(*fakePageOutputStore) {}, want: false},
		{
			name:     "a page whose output changed needs its tree",
			entryKey: "entry-index",
			change: func(store *fakePageOutputStore) {
				store.write("dist/pages/pages_index_0001/generated.go", "package indey", 100)
			},
			want: true,
		},
		{name: "a page under another key needs its tree", entryKey: "entry-index-edited", change: func(*fakePageOutputStore) {}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := newReuseFixture(t)
			first := fixture.reuse.begin(t.Context(), productionScope())
			fixture.commit(t, first, fixture.emittedArtefact(t, first, "index", "package index"))
			tc.change(fixture.store)
			second := fixture.reuse.begin(t.Context(), productionScope())
			index := pageComponent("index")
			digestsBefore := fixture.store.digests

			assert.Equal(t, tc.want, second.needsTree(tc.entryKey, index))
			key, _ := second.keyOf(tc.entryKey, index)
			reused := second.reusable(key, index)

			assert.Equal(t, !tc.want, reused, "the emission takes the decision the tree demand took")
			assert.LessOrEqual(t, fixture.store.digests-digestsBefore, 1, "the file is read once per generation")
			assert.Equal(t, map[bool]int64{true: 0, false: 1}[tc.want], second.reused.Load())
		})
	}
}

func TestAlwaysRegenerate_NeedsEveryTree(t *testing.T) {
	t.Parallel()

	session := NewAlwaysRegenerate().begin(t.Context(), productionScope())

	assert.True(t, session.needsTree("entry-index", pageComponent("index")))
}

func TestEmitOrReuse_AResultWithoutItsTreeServesOnlyAKeptOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		entryKey string
		wantErr  error
	}{
		{name: "a kept page needs no tree", entryKey: "entry-index"},
		{name: "a page to emit fails without its tree", entryKey: "entry-index-edited", wantErr: errReleasedTreeAtJoin},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := newReuseFixture(t)
			first := fixture.reuse.begin(t.Context(), productionScope())
			fixture.commit(t, first, fixture.emittedArtefact(t, first, "index", "package index"))
			session := fixture.reuse.begin(t.Context(), productionScope())
			s := newTestService()

			artefact, err := s.emitOrReuse(t.Context(), session, pageComponent("index"), &annotator_dto.AnnotationResult{TreeReleased: true}, tc.entryKey)

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.True(t, artefact.ReusedOutput)
		})
	}
}
