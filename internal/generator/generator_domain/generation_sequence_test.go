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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessGenerationSequence_IssuesIncreasingNumbersFromOne(t *testing.T) {
	t.Parallel()

	sequence := processGenerationSequence()

	for want := uint64(1); want <= 3; want++ {
		got, err := sequence.Issue(t.Context())
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestPersistedGenerationSequence_IssuesAboveTheCommittedGeneration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		record    string
		issued    int
		want      uint64
		hasRecord bool
	}{
		{name: "a project never committed starts at one", want: 1},
		{name: "a committed generation is passed", record: string(mustEncodeGenerationRecord(t, 41)), hasRecord: true, want: 42},
		{name: "numbers this sequence issued are passed too", record: string(mustEncodeGenerationRecord(t, 2)), hasRecord: true, issued: 5, want: 8},
		{name: "an invalid record reads as zero", record: "not a record", hasRecord: true, want: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := newMemoryFileStore(&commitFaults{})
			if tc.hasRecord {
				files.seed(map[string]string{generationRecordPath: tc.record})
			}
			sequence, err := PersistedGenerationSequence(files)
			require.NoError(t, err)
			for range tc.issued {
				_, err := sequence.Issue(t.Context())
				require.NoError(t, err)
			}

			got, err := sequence.Issue(t.Context())

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Contains(t, files.faults.log, "lock dist", "the committed number is read under the commit lock")
		})
	}
}

func TestPersistedGenerationSequence_RequiresAFileStore(t *testing.T) {
	t.Parallel()

	_, err := PersistedGenerationSequence(nil)

	require.ErrorIs(t, err, errNoGenerationStore)
}

func TestPersistedGenerationSequence_ALockThatCannotBeTakenIssuesNothing(t *testing.T) {
	t.Parallel()

	files := newMemoryFileStore(&commitFaults{failAt: 1})
	sequence, err := PersistedGenerationSequence(files)
	require.NoError(t, err)

	_, err = sequence.Issue(t.Context())

	require.ErrorIs(t, err, errCommitFault)
}

func TestGenerationSequence_TwoCommittersOnOneProjectNeverGoBackwards(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	other, err := NewGenerationCommitter(GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo})
	require.NoError(t, err)
	other.nameToken = func() (string, error) { return "o", nil }
	newer, newerManifest := secondGeneration()
	newer.Generation = 5
	require.NoError(t, other.Commit(t.Context(), newer, newerManifest))

	older, olderManifest := secondGeneration()
	older.Generation = 4
	err = fixture.commit.Commit(t.Context(), older, olderManifest)

	require.ErrorIs(t, err, ErrStaleGeneration)
	sequence, err := PersistedGenerationSequence(fixture.files)
	require.NoError(t, err)
	next, err := sequence.Issue(t.Context())
	require.NoError(t, err)
	assert.Equal(t, uint64(6), next)
}

func TestGenerationSequence_ARecreatedCommitterStillStoresScripts(t *testing.T) {
	t.Parallel()

	fixture := newCommitFixture(t)
	sequence, err := PersistedGenerationSequence(fixture.files)
	require.NoError(t, err)
	for range 3 {
		generation, err := sequence.Issue(t.Context())
		require.NoError(t, err)
		staged, manifest := secondGeneration()
		staged.Generation = generation
		staged.OrphanDirs = nil
		require.NoError(t, fixture.commit.Commit(t.Context(), staged, manifest))
	}

	recreated, err := NewGenerationCommitter(GenerationCommitPorts{Files: fixture.files, Scripts: fixture.scripts, SEO: fixture.seo})
	require.NoError(t, err)
	generation, err := sequence.Issue(t.Context())
	require.NoError(t, err)
	staged, manifest := secondGeneration()
	staged.Generation = generation
	staged.OrphanDirs = nil
	staged.Scripts = []CompiledScript{{ID: "pk-js/pages/index.js", Code: []byte("index script v3")}}
	require.NoError(t, recreated.Commit(t.Context(), staged, manifest))

	assert.Equal(t, "index script v3", fixture.scripts.scripts["pk-js/pages/index.js"],
		"the stamps of the previous committer's generations do not hide a newer script")
}

func TestGenerationRecord_RoundTrips(t *testing.T) {
	t.Parallel()

	for _, generation := range []uint64{1, 300, 1 << 62} {
		decoded, err := decodeGenerationRecord(mustEncodeGenerationRecord(t, generation))
		require.NoError(t, err)
		assert.Equal(t, generation, decoded)
	}
	_, err := decodeGenerationRecord(append(mustEncodeGenerationRecord(t, 3), 0))
	require.ErrorIs(t, err, errGenerationRecordInvalid)
	_, err = decodeGenerationRecord([]byte("PKGENSEQ\x01\x00\x00\x00\x03"))
	require.ErrorIs(t, err, errGenerationRecordInvalid, "a record in the previous format reads as invalid")
}

func mustEncodeGenerationRecord(t *testing.T, generation uint64) []byte {
	t.Helper()

	record, err := encodeGenerationRecord(generation)
	require.NoError(t, err)
	return record
}
