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
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type targetWatchingFileStore struct {
	*memoryFileStore
	t       *testing.T
	targets []string
}

func (w *targetWatchingFileStore) checkTargets(operation string) {
	w.t.Helper()
	for _, target := range w.targets {
		_, present := w.files[target]
		assert.True(w.t, present, "%s is missing after %s", target, operation)
	}
}

func (w *targetWatchingFileStore) Rename(from, to string) error {
	err := w.memoryFileStore.Rename(from, to)
	w.checkTargets("rename " + from + " -> " + to)
	return err
}

func (w *targetWatchingFileStore) KeepCopy(from, to string) error {
	err := w.memoryFileStore.KeepCopy(from, to)
	w.checkTargets("keep " + from + " -> " + to)
	return err
}

func (w *targetWatchingFileStore) Remove(target string) error {
	err := w.memoryFileStore.Remove(target)
	w.checkTargets("remove " + target)
	return err
}

func TestFileTransaction_ATargetIsNeverMissingWhileItIsReplaced(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	staged, manifest := secondGeneration()
	watching := &targetWatchingFileStore{
		memoryFileStore: fixture.files,
		t:               t,
		targets:         []string{"dist/manifest.bin", "dist/pages/index_1/generated.go", "dist/piko_register.go", "dist/ts/actions.gen.ts"},
	}
	files := append(append([]StagedFile{}, staged.Files...), manifest)

	require.NoError(t, replaceThroughCommitter(t, watching, staged.Generation, "t", files))

	assert.Equal(t, "manifest v2", fixture.files.files["dist/manifest.bin"])
}

func TestFileTransaction_ARollbackRestoresEveryTargetWithoutItGoingMissing(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	before := fixture.files.snapshot()
	staged, manifest := secondGeneration()
	watching := &targetWatchingFileStore{
		memoryFileStore: fixture.files,
		t:               t,
		targets:         []string{"dist/manifest.bin", "dist/pages/index_1/generated.go", "dist/piko_register.go"},
	}
	files := append(append([]StagedFile{}, staged.Files...), manifest)
	fixture.faults.failAt = len(files) + 11

	err := replaceThroughCommitter(t, watching, staged.Generation, "t", files)

	require.ErrorIs(t, err, errCommitFault)
	assert.Equal(t, before, fixture.files.snapshot())
}

func TestFileTransaction_NamesItsCopiesAfterTheGenerationAndToken(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)

	require.NoError(t, replaceThroughCommitter(t, fixture.files, 9, "a1b2", []StagedFile{{Path: "dist/i18n.bin", Content: []byte("i18n")}}))

	assert.Contains(t, fixture.faults.log, "write dist/i18n.bin.piko-gen-9-a1b2.tmp")
}

func TestRandomTransactionToken_IsUniquePerCall(t *testing.T) {
	t.Parallel()

	first, err := randomTransactionToken()
	require.NoError(t, err)
	second, err := randomTransactionToken()
	require.NoError(t, err)

	assert.Len(t, first, 2*transactionTokenBytes)
	assert.NotEqual(t, first, second)
}

func TestFileTransaction_AStagedNameAlreadyTakenFailsWithoutTouchingIt(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	fixture.files.seed(map[string]string{"dist/i18n.bin.piko-gen-2-t.tmp": "another process"})

	err := replaceThroughCommitter(t, fixture.files, 2, "t", []StagedFile{{Path: "dist/i18n.bin", Content: []byte("i18n")}})

	require.ErrorIs(t, err, fs.ErrExist)
	assert.Equal(t, "another process", fixture.files.files["dist/i18n.bin.piko-gen-2-t.tmp"])
	assert.NotContains(t, fixture.files.files, "dist/i18n.bin")
}

func TestFileTransaction_SyncsEveryDirectoryItRenamedInto(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	files := []StagedFile{
		{Path: "dist/pages/index_1/generated.go", Content: []byte("index v2")},
		{Path: "dist/pages/fresh_1/generated.go", Content: []byte("fresh")},
	}

	require.NoError(t, replaceThroughCommitter(t, fixture.files, 2, "t", files))

	var synced []string
	for _, operation := range fixture.faults.log {
		if directory, ok := strings.CutPrefix(operation, "sync "); ok {
			synced = append(synced, directory)
		}
	}
	assert.Equal(t, []string{"dist", "dist/pages", "dist/pages/fresh_1", "dist/pages/index_1", "dist"}, synced,
		"the journal's directory is synced before the replace and after its removal")
	assert.Greater(t, operationIndex(t, fixture.faults.log, "sync dist/pages/index_1"),
		operationIndex(t, fixture.faults.log, "rename dist/pages/index_1/generated.go.piko-gen-2-t.tmp -> dist/pages/index_1/generated.go"))
}

func TestFileTransaction_ARollbackRemovesADistItCreated(t *testing.T) {
	t.Parallel()

	faults := &commitFaults{failAt: 2}
	files := newMemoryFileStore(faults)
	delete(files.dirs, "dist")

	err := replaceThroughCommitter(t, files, 1, "t", []StagedFile{
		{Path: "dist/pages/a/generated.go", Content: []byte("a")},
		{Path: "dist/pages/b/generated.go", Content: []byte("b")},
	})

	require.ErrorIs(t, err, errCommitFault)
	assert.Empty(t, files.snapshot(), "every directory the transaction created is removed")
}

func TestIsTransactionLeftover(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		path string
		want bool
	}{
		{path: "dist/pages/a/generated.go.piko-gen-3-ab12.tmp", want: true},
		{path: "dist/manifest.bin.piko-gen-3-ab12.bak", want: true},
		{path: "dist/manifest.bin.piko-gen-3.tmp", want: true},
		{path: "dist/manifest.bin", want: false},
		{path: "dist/notes.piko-gen-.txt", want: false},
		{path: "dist/.piko-generation.lock", want: false},
	}
	for _, tc := range testCases {
		assert.Equal(t, tc.want, isTransactionLeftover(tc.path), tc.path)
	}
}

func TestRemoveIfPresent_TreatsAMissingEntryAsRemoved(t *testing.T) {
	t.Parallel()

	require.NoError(t, removeIfPresent(missingEntryFileStore{newMemoryFileStore(&commitFaults{})}, "dist/gone"))
}

type missingEntryFileStore struct {
	*memoryFileStore
}

func (missingEntryFileStore) Remove(string) error {
	return errors.Join(errors.New("gone"), fs.ErrNotExist)
}

func replaceThroughCommitter(t *testing.T, files GenerationFileStorePort, generation uint64, token string, staged []StagedFile) error {
	t.Helper()
	committer, err := NewGenerationCommitter(GenerationCommitPorts{
		Files:   files,
		Scripts: newMemoryScriptStore(&commitFaults{}),
		SEO:     DisabledSEOService(),
	})
	require.NoError(t, err)
	committer.nameToken = func() (string, error) { return token, nil }
	_, err = committer.replaceFiles(t.Context(), generation, staged)
	return err
}
