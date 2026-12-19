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
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (m *memoryFileStore) restartedProcess() *memoryFileStore {
	return &memoryFileStore{faults: &commitFaults{}, files: maps.Clone(m.files), dirs: maps.Clone(m.dirs)}
}

func newRecoveringCommitter(t *testing.T, files *memoryFileStore) *GenerationCommitter {
	t.Helper()
	committer, err := NewGenerationCommitter(GenerationCommitPorts{
		Files:   files,
		Scripts: newMemoryScriptStore(files.faults),
		SEO:     &recordingCommitSEO{faults: files.faults},
	})
	require.NoError(t, err)
	committer.nameToken = func() (string, error) { return "t", nil }
	return committer
}

func committedGenerationFiles(state map[string]string, staged *StagedGeneration, manifest StagedFile) map[string]string {
	projection := map[string]string{}
	paths := []string{manifest.Path, generationRecordPath}
	for _, file := range staged.Files {
		paths = append(paths, file.Path)
	}
	for _, filePath := range paths {
		if content, ok := state[filePath]; ok {
			projection[filePath] = content
		}
	}
	return projection
}

func assertRecoveredToOneGeneration(t *testing.T, files *memoryFileStore, previous, committed map[string]string, label string) {
	t.Helper()
	staged, manifest := secondGeneration()
	state := committedGenerationFiles(files.files, staged, manifest)
	matchesPrevious := assert.ObjectsAreEqual(committedGenerationFiles(previous, staged, manifest), state)
	matchesCommitted := assert.ObjectsAreEqual(committedGenerationFiles(committed, staged, manifest), state)
	assert.True(t, matchesPrevious || matchesCommitted, "%s: dist holds a mix of generations: %v", label, state)
	for filePath := range files.files {
		assert.False(t, isTransactionLeftover(filePath), "%s: %s is left behind", label, filePath)
		assert.NotEqual(t, commitJournalPath, filePath, "%s: the journal is left behind", label)
	}
	assert.Equal(t, previous["dist/collections/blog/search_fast.bin"], files.files["dist/collections/blog/search_fast.bin"],
		"%s: a file the generation did not stage is untouched", label)
}

func recoverAfterRestart(t *testing.T, files *memoryFileStore) error {
	t.Helper()
	committer := newRecoveringCommitter(t, files)
	if err := committer.recoverInterruptedCommit(t.Context()); err != nil {
		return err
	}
	committer.sweepLeftovers(t.Context())
	return nil
}

func TestGenerationCommitter_ACrashAtAnyPointLeavesThePreviousOrTheNewGeneration(t *testing.T) {
	t.Parallel()

	dryRun := newCommitFixture(t)
	previous := maps.Clone(dryRun.files.files)
	staged, manifest := secondGeneration()
	require.NoError(t, dryRun.commit.Commit(t.Context(), staged, manifest))
	committed := maps.Clone(dryRun.files.files)
	totalWrites := dryRun.faults.writes

	for position := 1; position <= totalWrites; position++ {
		t.Run(fmt.Sprintf("crash at %d %s", position, dryRun.faults.log[position-1]), func(t *testing.T) {
			t.Parallel()
			fixture := newCommitFixture(t)
			fixture.faults.crashAt = position
			staged, manifest := secondGeneration()

			_ = fixture.commit.Commit(t.Context(), staged, manifest)

			restarted := fixture.files.restartedProcess()
			require.NoError(t, recoverAfterRestart(t, restarted))
			assertRecoveredToOneGeneration(t, restarted, previous, committed, "after recovery")
		})
	}
}

func TestGenerationCommitter_ACrashDuringRecoveryIsFinishedByTheNextRecovery(t *testing.T) {
	t.Parallel()

	dryRun := newCommitFixture(t)
	previous := maps.Clone(dryRun.files.files)
	staged, manifest := secondGeneration()
	require.NoError(t, dryRun.commit.Commit(t.Context(), staged, manifest))
	committed := maps.Clone(dryRun.files.files)
	journalWritten := operationIndex(t, dryRun.faults.log, "write "+commitJournalPath) + 1
	journalRemoved := operationIndex(t, dryRun.faults.log, "remove "+commitJournalPath) + 1

	for position := journalWritten + 1; position <= journalRemoved; position++ {
		crashed := newCommitFixture(t)
		crashed.faults.crashAt = position
		crashedStaged, crashedManifest := secondGeneration()
		_ = crashed.commit.Commit(t.Context(), crashedStaged, crashedManifest)
		require.Contains(t, crashed.files.files, commitJournalPath, "a crash at %d leaves the journal", position)

		counting := crashed.files.restartedProcess()
		require.NoError(t, recoverAfterRestart(t, counting))
		recoveryWrites := counting.faults.writes

		for recoveryPosition := 1; recoveryPosition <= recoveryWrites; recoveryPosition++ {
			interrupted := crashed.files.restartedProcess()
			interrupted.faults.crashAt = recoveryPosition
			assert.Error(t, recoverAfterRestart(t, interrupted), "recovery crashed at %d", recoveryPosition)

			finished := interrupted.restartedProcess()
			require.NoError(t, recoverAfterRestart(t, finished))
			assertRecoveredToOneGeneration(t, finished, previous, committed,
				fmt.Sprintf("commit crash %d, recovery crash %d", position, recoveryPosition))
		}
	}
}

func TestGenerationCommitter_TheNextCommitRollsBackAnInterruptedOne(t *testing.T) {
	t.Parallel()

	crashed := newCommitFixture(t)
	previous := maps.Clone(crashed.files.files)
	crashed.faults.crashAt = operationIndexInDryRun(t, "rename dist/manifest.bin.piko-gen-2-t.tmp -> dist/manifest.bin")
	staged, manifest := secondGeneration()
	_ = crashed.commit.Commit(t.Context(), staged, manifest)
	require.Equal(t, "index v2", crashed.files.files["dist/pages/index_1/generated.go"], "the crash left a mixed dist")

	restarted := crashed.files.restartedProcess()
	committer := newRecoveringCommitter(t, restarted)
	third, thirdManifest := secondGeneration()
	third.Generation = 3
	third.Files = third.Files[:1]
	third.OrphanDirs = nil
	require.NoError(t, committer.Commit(t.Context(), third, thirdManifest))

	assert.Equal(t, previous["dist/pages/index_1/generated.go"], restarted.files["dist/pages/index_1/generated.go"])
	assert.NotContains(t, restarted.files, "dist/pages/contact_1/generated.go")
	assert.Equal(t, "blog v2", restarted.files["dist/collections/blog/data.bin"])
	assert.Equal(t, "manifest v2", restarted.files["dist/manifest.bin"])
	assert.NotContains(t, restarted.files, commitJournalPath)
}

func operationIndexInDryRun(t *testing.T, operation string) int {
	t.Helper()
	dryRun := newCommitFixture(t)
	staged, manifest := secondGeneration()
	require.NoError(t, dryRun.commit.Commit(t.Context(), staged, manifest))
	return operationIndex(t, dryRun.faults.log, operation) + 1
}

func TestGenerationCommitter_AnInvalidJournalIsDiscarded(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	fixture.files.seed(map[string]string{commitJournalPath: "torn journal"})
	staged, manifest := secondGeneration()

	require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))

	assert.NotContains(t, fixture.files.files, commitJournalPath)
	assert.Equal(t, "manifest v2", fixture.files.files["dist/manifest.bin"])
}

func TestGenerationCommitter_RefusesMoreFilesThanTheJournalAllows(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	before := fixture.files.snapshot()
	committer, err := NewGenerationCommitter(
		GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo},
		WithMaxJournalEntries(2),
	)
	require.NoError(t, err)
	staged, manifest := secondGeneration()

	err = committer.Commit(t.Context(), staged, manifest)

	require.ErrorIs(t, err, errTooManyCommitFiles)
	assert.Equal(t, before, fixture.files.snapshot())

	_, err = NewGenerationCommitter(GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo}, WithMaxJournalEntries(0))
	require.ErrorIs(t, err, errInvalidJournalLimit)
}

func TestGenerationCommitter_RefusesAJournalLargerThanRecoveryReads(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	before := fixture.files.snapshot()
	committer, err := NewGenerationCommitter(
		GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo},
		WithMaxJournalBytes(64),
	)
	require.NoError(t, err)
	staged, manifest := secondGeneration()

	err = committer.Commit(t.Context(), staged, manifest)

	require.ErrorIs(t, err, errCommitJournalTooLarge)
	assert.Equal(t, before, fixture.files.snapshot())

	_, err = NewGenerationCommitter(GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo}, WithMaxJournalBytes(0))
	require.ErrorIs(t, err, errInvalidJournalLimit)
}

func TestDecodeCommitJournal(t *testing.T) {
	t.Parallel()

	valid := commitJournal{
		token:      "a1b2",
		entries:    []commitJournalEntry{{target: "dist/pages/a/generated.go", hadPrevious: true}, {target: "dist/manifest.bin", hadPrevious: false}},
		generation: 7,
	}
	encode := func(journal commitJournal) []byte {
		t.Helper()
		data, err := encodeCommitJournal(journal, 10, DefaultMaxJournalBytes)
		require.NoError(t, err)
		return data
	}
	encoded := encode(valid)
	flipped := func(index int) []byte {
		data := append([]byte{}, encoded...)
		data[index] ^= 0xff
		return data
	}

	tests := []struct {
		name    string
		data    []byte
		want    commitJournal
		wantErr bool
	}{
		{name: "a valid journal round-trips", data: encoded, want: valid},
		{name: "a flipped byte fails the checksum", data: flipped(len(encoded) - 2), wantErr: true},
		{name: "another magic is refused", data: flipped(0), wantErr: true},
		{name: "a truncated journal is refused", data: encoded[:len(encoded)-3], wantErr: true},
		{name: "a journal in the previous format is refused", data: []byte("PKGENJNL\x01\x00\x00\x00\x07\x00\x00"), wantErr: true},
		{name: "another frame is refused", data: func() []byte {
			record, err := encodeGenerationRecord(7)
			require.NoError(t, err)
			return record
		}(), wantErr: true},
		{name: "generation zero is refused", data: encode(commitJournal{token: "a", entries: nil, generation: 0}), wantErr: true},
		{name: "a token that could leave the directory is refused", data: encode(commitJournal{token: "../x", entries: nil, generation: 1}), wantErr: true},
		{name: "an overlong token is refused", data: encode(commitJournal{token: strings.Repeat("a", maxJournalTokenLength+1), entries: nil, generation: 1}), wantErr: true},
		{name: "a target outside dist is refused", data: encode(commitJournal{
			token: "a", entries: []commitJournalEntry{{target: "go.mod", hadPrevious: true}}, generation: 1,
		}), wantErr: true},
		{name: "a repeated target is refused", data: encode(commitJournal{
			token: "a", entries: []commitJournalEntry{{target: "dist/a", hadPrevious: true}, {target: "dist/a", hadPrevious: false}}, generation: 1,
		}), wantErr: true},
		{name: "more entries than the limit are refused", data: encode(commitJournal{
			token: "a", entries: []commitJournalEntry{{target: "dist/a"}, {target: "dist/b"}, {target: "dist/c"}}, generation: 1,
		}), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			journal, err := decodeCommitJournal(tc.data, 2, DefaultMaxJournalBytes)
			if tc.wantErr {
				require.ErrorIs(t, err, errCommitJournalInvalid)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, journal)
		})
	}
}

func TestEncodeCommitJournalLimits(t *testing.T) {
	t.Parallel()

	journal := commitJournal{
		token:      "a",
		entries:    []commitJournalEntry{{target: "dist/a"}, {target: "dist/b"}},
		generation: 1,
	}
	_, err := encodeCommitJournal(journal, 1, DefaultMaxJournalBytes)
	require.ErrorIs(t, err, errCommitJournalTooLarge)

	_, err = encodeCommitJournal(journal, 10, 64)
	require.ErrorIs(t, err, errCommitJournalTooLarge)

	_, err = encodeCommitJournal(commitJournal{token: "a", entries: []commitJournalEntry{{target: "dist/\xff"}}, generation: 1}, 10, DefaultMaxJournalBytes)
	require.Error(t, err)
	require.NotErrorIs(t, err, errCommitJournalTooLarge)
}

func TestDecideRecovery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		entry commitJournalEntry
		state journalFileState
		want  recoveryAction
	}{
		{name: "a staged copy means the target was never replaced", entry: commitJournalEntry{hadPrevious: true}, state: journalFileState{staged: true, backup: true, target: true}, want: recoveryDiscardCopies},
		{name: "a backup without its staged copy is restored", entry: commitJournalEntry{hadPrevious: true}, state: journalFileState{backup: true, target: true}, want: recoveryRestoreBackup},
		{name: "a target the commit created is removed", entry: commitJournalEntry{hadPrevious: false}, state: journalFileState{target: true}, want: recoveryRemoveTarget},
		{name: "a created target already removed is left", entry: commitJournalEntry{hadPrevious: false}, state: journalFileState{}, want: recoveryNone},
		{name: "a restored target is left", entry: commitJournalEntry{hadPrevious: true}, state: journalFileState{target: true}, want: recoveryNone},
		{name: "a previous target gone without a backup is impossible", entry: commitJournalEntry{hadPrevious: true}, state: journalFileState{}, want: recoveryImpossible},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, decideRecovery(tc.entry, tc.state))
		})
	}
}

func TestValidTransactionToken(t *testing.T) {
	t.Parallel()

	for token, want := range map[string]bool{
		"a1b2":                  true,
		"t":                     true,
		"":                      false,
		"../x":                  false,
		"a/b":                   false,
		strings.Repeat("a", 65): false,
		strings.Repeat("a", 64): true,
	} {
		assert.Equal(t, want, validTransactionToken(token), token)
	}
}
