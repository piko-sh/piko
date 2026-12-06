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

package db_provider_seagull

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sqldb/sqldb_domain"
	"piko.sh/piko/internal/sqldb/sqldb_dto"

	"seagull.sh/seagull"
	"seagull.sh/seagull/sdk/migrate"
)

func TestTranslateErrorSentinels(t *testing.T) {
	t.Parallel()

	require.NoError(t, translateError(nil))

	unrelated := errors.New("unrelated")
	require.Same(t, unrelated, translateError(unrelated))

	for _, pair := range sentinelPairs {
		wrapped := fmt.Errorf("context: %w", pair.seagull)
		translated := translateError(wrapped)
		require.ErrorIs(t, translated, pair.piko)
		require.ErrorIs(t, translated, pair.seagull)
		require.Equal(t, wrapped.Error(), translated.Error())
	}
	require.ErrorIs(t, translateError(seagull.ErrMalformedSQL), sqldb_domain.ErrMalformedSQLStatement)
	require.ErrorIs(t, translateError(migrate.ErrInvalidIdentifier), sqldb_domain.ErrInvalidIdentifier)
}

func TestTranslateErrorTypedErrors(t *testing.T) {
	t.Parallel()

	cause := errors.New("boom")
	cases := []struct {
		seagull error
		check   func(t *testing.T, translated error)
	}{
		{seagull: &migrate.ChecksumMismatchError{AppliedChecksum: "a", FileChecksum: "b", Name: "n", Version: 1}, check: func(t *testing.T, translated error) {
			target, ok := errors.AsType[*sqldb_domain.ChecksumMismatchError](translated)
			require.True(t, ok)
			require.Equal(t, "b", target.FileChecksum)
		}},
		{seagull: &migrate.DownChecksumMismatchError{RecordedChecksum: "a", FileChecksum: "b", Name: "n", Version: 1}, check: func(t *testing.T, translated error) {
			_, ok := errors.AsType[*sqldb_domain.DownChecksumMismatchError](translated)
			require.True(t, ok)
		}},
		{seagull: &migrate.MigrationExecutionError{Cause: cause, Name: "n", Version: 2, Direction: migrate.MigrationDirectionDown}, check: func(t *testing.T, translated error) {
			target, ok := errors.AsType[*sqldb_domain.MigrationExecutionError](translated)
			require.True(t, ok)
			require.Equal(t, sqldb_dto.DirectionDown, target.Direction)
			require.ErrorIs(t, translated, cause)
		}},
		{seagull: &migrate.LockAcquisitionError{Cause: cause}, check: func(t *testing.T, translated error) {
			_, ok := errors.AsType[*sqldb_domain.LockAcquisitionError](translated)
			require.True(t, ok)
		}},
		{seagull: &migrate.MissingMigrationFileError{Name: "n", Version: 3}, check: func(t *testing.T, translated error) {
			_, ok := errors.AsType[*sqldb_domain.MissingMigrationFileError](translated)
			require.True(t, ok)
		}},
		{seagull: &migrate.NoDownMigrationError{Version: 4}, check: func(t *testing.T, translated error) {
			require.ErrorIs(t, translated, sqldb_domain.ErrNoDownMigration)
		}},
		{seagull: &migrate.DuplicateMigrationVersionError{FirstFilename: "a", SecondFilename: "b", Version: 5, Direction: migrate.MigrationDirectionUp}, check: func(t *testing.T, translated error) {
			_, ok := errors.AsType[*sqldb_domain.DuplicateMigrationVersionError](translated)
			require.True(t, ok)
		}},
		{seagull: &migrate.DirtyMigrationError{Version: 6, LastStatement: 2}, check: func(t *testing.T, translated error) {
			target, ok := errors.AsType[*sqldb_domain.DirtyMigrationError](translated)
			require.True(t, ok)
			require.Equal(t, 2, target.LastStatement)
		}},
		{seagull: &migrate.ResumeMismatchError{Name: "n", Version: 9, LastStatement: 3, RecordedSplitterVersion: 0, SplitterVersion: 1, StatementCount: 5}, check: func(t *testing.T, translated error) {
			target, ok := errors.AsType[*sqldb_domain.DirtyMigrationError](translated)
			require.True(t, ok)
			require.Equal(t, int64(9), target.Version)
			require.Equal(t, 3, target.LastStatement)
		}},
		{seagull: &migrate.DuplicateSeedVersionError{FirstFilename: "a", SecondFilename: "b", Version: 7}, check: func(t *testing.T, translated error) {
			_, ok := errors.AsType[*sqldb_domain.DuplicateSeedVersionError](translated)
			require.True(t, ok)
		}},
		{seagull: &migrate.SeedExecutionError{Cause: cause, Name: "s", Version: 8}, check: func(t *testing.T, translated error) {
			_, ok := errors.AsType[*sqldb_domain.SeedExecutionError](translated)
			require.True(t, ok)
		}},
	}

	for _, testCase := range cases {
		translated := translateError(fmt.Errorf("wrapped: %w", testCase.seagull))
		require.ErrorIs(t, translated, testCase.seagull)
		testCase.check(t, translated)
	}
}

func TestTranslateErrorPassesThroughErrorsPikoHasNoEquivalentFor(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		err  error
		name string
	}{
		{name: "unknown migration", err: &migrate.UnknownMigrationError{Version: 4}},
		{name: "later migration", err: &migrate.LaterMigrationError{Version: 4, Later: 5, LaterDirty: false}},
		{name: "repair out of date", err: migrate.ErrRepairOutOfDate},
		{name: "history editing unsupported", err: fmt.Errorf("the executor cannot rewrite the migration history: %w", seagull.ErrInvalidConfig)},
		{name: "hook panic", err: &migrate.HookPanicError{Value: "boom", Hook: "before migration"}},
		{name: "unsupported lock", err: migrate.ErrUnsupportedLock},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			require.Same(t, testCase.err, translateError(testCase.err))
		})
	}
}

func TestTranslateErrorKeepsALockTimeoutMatchable(t *testing.T) {
	t.Parallel()

	timedOut := &migrate.LockAcquisitionError{Cause: fmt.Errorf("%w: the migration lock was still held", migrate.ErrLockTimeout)}

	translated := translateError(timedOut)

	_, isPikoLockError := errors.AsType[*sqldb_domain.LockAcquisitionError](translated)
	require.True(t, isPikoLockError)
	require.ErrorIs(t, translated, migrate.ErrLockTimeout)
}

func TestTranslateErrorPointsAMissingHistoryColumnAtTheDocs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		err      error
		name     string
		wantHint bool
	}{
		{
			name:     "sqlite missing rolling_back",
			err:      errors.New("reading applied versions: querying applied versions: no such column: rolling_back"),
			wantHint: true,
		},
		{
			name:     "postgres missing splitter_version",
			err:      errors.New(`ERROR: column "splitter_version" does not exist (SQLSTATE 42703)`),
			wantHint: true,
		},
		{
			name:     "mysql missing statements_hash",
			err:      errors.New("Error 1054 (42S22): Unknown column 'statements_hash' in 'field list'"),
			wantHint: true,
		},
		{
			name: "a missing application column is left alone",
			err:  errors.New("no such column: customer_name"),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			translated := translateError(testCase.err)

			require.ErrorIs(t, translated, testCase.err)
			if testCase.wantHint {
				require.Contains(t, translated.Error(), historyColumnsDocs)
				return
			}
			require.Same(t, testCase.err, translated)
		})
	}
}
