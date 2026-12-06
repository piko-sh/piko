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

package bootstrap

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sqldb/sqldb_domain"
	"piko.sh/piko/internal/sqldb/sqldb_dto"
)

type forcingMigrationService struct {
	sqldb_domain.MigrationService
	statusErr       error
	forceErrs       map[int64]error
	statuses        []sqldb_dto.MigrationStatus
	forced          []int64
	recordOnFailure []int64
	statusCalls     int
}

func newForcingMigrationService(versions ...int64) *forcingMigrationService {
	statuses := make([]sqldb_dto.MigrationStatus, len(versions))
	for index, version := range versions {
		statuses[index] = sqldb_dto.MigrationStatus{Version: version, Filename: migrationFilename(version)}
	}
	return &forcingMigrationService{statuses: statuses}
}

func (m *forcingMigrationService) Status(context.Context) ([]sqldb_dto.MigrationStatus, error) {
	m.statusCalls++
	if m.statusErr != nil {
		return nil, m.statusErr
	}
	return slices.Clone(m.statuses), nil
}

func (m *forcingMigrationService) Force(_ context.Context, version int64) error {
	if err := m.forceErrs[version]; err != nil {
		for _, recorded := range m.recordOnFailure {
			m.markApplied(recorded, false)
		}
		return err
	}
	m.forced = append(m.forced, version)
	m.markApplied(version, false)
	return nil
}

func (m *forcingMigrationService) markApplied(version int64, dirty bool) {
	for index := range m.statuses {
		if m.statuses[index].Version == version {
			m.statuses[index].Applied = true
			m.statuses[index].Dirty = dirty
		}
	}
}

type sharedHistoryDatabase struct {
	catalogueErr error
	queryErr     error
	rows         [][]driver.Value
	tableCount   int64
}

func (h *sharedHistoryDatabase) open(t *testing.T) *sql.DB {
	t.Helper()
	database := sql.OpenDB(h)
	t.Cleanup(func() { assert.NoError(t, database.Close()) })
	return database
}

func (h *sharedHistoryDatabase) Connect(context.Context) (driver.Conn, error) {
	return &sharedHistoryConn{database: h}, nil
}

func (h *sharedHistoryDatabase) Driver() driver.Driver { return sharedHistoryDriver{} }

type sharedHistoryDriver struct{}

func (sharedHistoryDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("open through the connector")
}

type sharedHistoryConn struct {
	database *sharedHistoryDatabase
}

func (*sharedHistoryConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statements are not supported")
}

func (*sharedHistoryConn) Close() error { return nil }

func (*sharedHistoryConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are not supported")
}

func (c *sharedHistoryConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "sqlite_master") {
		if c.database.catalogueErr != nil {
			return nil, c.database.catalogueErr
		}
		return &sharedHistoryRows{columns: []string{"count"}, values: [][]driver.Value{{c.database.tableCount}}}, nil
	}
	if c.database.queryErr != nil {
		return nil, c.database.queryErr
	}
	return &sharedHistoryRows{columns: []string{"version", "checksum", "dirty"}, values: c.database.rows}, nil
}

type sharedHistoryRows struct {
	columns []string
	values  [][]driver.Value
	next    int
}

func (r *sharedHistoryRows) Columns() []string { return r.columns }

func (*sharedHistoryRows) Close() error { return nil }

func (r *sharedHistoryRows) Next(destination []driver.Value) error {
	if r.next >= len(r.values) {
		return io.EOF
	}
	copy(destination, r.values[r.next])
	r.next++
	return nil
}

func migrationFilename(version int64) string {
	return fmt.Sprintf("%03d_step.up.sql", version)
}

func migrationContent(version int64) string {
	return fmt.Sprintf("CREATE TABLE step_%d (id INTEGER);\n", version)
}

func adoptionMigrations(versions ...int64) fstest.MapFS {
	fsys := fstest.MapFS{}
	for _, version := range versions {
		fsys["migrations/"+migrationFilename(version)] = &fstest.MapFile{Data: []byte(migrationContent(version))}
	}
	return fsys
}

func cleanSharedRow(version int64) []driver.Value {
	return []driver.Value{version, hexDigest(migrationContent(version)), false}
}

func hexDigest(content string) string {
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}

func sqliteRegistration(fsys fs.FS) *DatabaseRegistration {
	return &DatabaseRegistration{
		MigrationFS:      fsys,
		MigrationDialect: sqldb_dto.DialectConfig{Family: sqldb_dto.DialectFamilySQLite},
	}
}

func TestSharedRowMatchesFile_AcceptsBothRecordedChecksumForms(t *testing.T) {
	t.Parallel()

	raw := "\xef\xbb\xbfALTER TABLE tasks ADD x INTEGER;\r\n"
	fsys := fstest.MapFS{"migrations/002_crlf.up.sql": {Data: []byte(raw)}}

	testCases := []struct {
		name string
		row  sharedMigrationRow
		want bool
	}{
		{
			name: "the normalised checksum drops the byte order mark and reads CRLF as LF",
			row:  sharedMigrationRow{checksum: hexDigest("ALTER TABLE tasks ADD x INTEGER;\n"), version: 2},
			want: true,
		},
		{
			name: "the raw checksum covers the original bytes",
			row:  sharedMigrationRow{checksum: hexDigest(raw), version: 2},
			want: true,
		},
		{
			name: "another checksum does not match",
			row:  sharedMigrationRow{checksum: hexDigest("SELECT 1;"), version: 2},
			want: false,
		},
		{
			name: "a dirty row never matches",
			row:  sharedMigrationRow{checksum: hexDigest(raw), version: 2, dirty: true},
			want: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			matches, err := sharedRowMatchesFile(fsys, "migrations", "002_crlf.up.sql", testCase.row)

			require.NoError(t, err)
			assert.Equal(t, testCase.want, matches)
		})
	}
}

func TestSharedRowMatchesFile_ReportsAMissingFile(t *testing.T) {
	t.Parallel()

	_, err := sharedRowMatchesFile(fstest.MapFS{}, "migrations", "001_step.up.sql", sharedMigrationRow{version: 1})

	require.Error(t, err)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestAdoptSharedMigrationHistory_SkipsWhenAdoptionDoesNotApply(t *testing.T) {
	t.Parallel()

	explicitTable := sqliteRegistration(adoptionMigrations(1))
	explicitTable.MigrationDialect.HistoryTable = "custom_history"

	fullyApplied := newForcingMigrationService(1, 2)
	fullyApplied.markApplied(1, false)
	fullyApplied.markApplied(2, false)

	testCases := []struct {
		migrator         sqldb_domain.MigrationService
		registration     *DatabaseRegistration
		name             string
		databaseName     string
		wantStatusCalled bool
	}{
		{
			name:         "an application database keeps its own history",
			databaseName: "app",
			registration: sqliteRegistration(adoptionMigrations(1)),
			migrator:     newForcingMigrationService(1),
		},
		{
			name:         "an explicit history table is left alone",
			databaseName: DatabaseNameOrchestrator,
			registration: explicitTable,
			migrator:     newForcingMigrationService(1),
		},
		{
			name:         "a migration service that cannot force is skipped with a warning",
			databaseName: DatabaseNameOrchestrator,
			registration: sqliteRegistration(adoptionMigrations(1)),
			migrator:     &fakeMigrationService{},
		},
		{
			name:             "a history that records every migration is not touched",
			databaseName:     DatabaseNameRegistry,
			registration:     sqliteRegistration(adoptionMigrations(1, 2)),
			migrator:         fullyApplied,
			wantStatusCalled: true,
		},
		{
			name:             "a set without migrations has nothing to adopt",
			databaseName:     DatabaseNameRegistry,
			registration:     sqliteRegistration(adoptionMigrations()),
			migrator:         newForcingMigrationService(),
			wantStatusCalled: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := adoptSharedMigrationHistory(t.Context(), nil, testCase.databaseName, testCase.registration,
				"migrations", testCase.migrator)

			require.NoError(t, err)
			if forcing, ok := testCase.migrator.(*forcingMigrationService); ok {
				assert.Empty(t, forcing.forced)
				assert.Equal(t, testCase.wantStatusCalled, forcing.statusCalls > 0)
			}
		})
	}
}

func TestAdoptSharedMigrationHistory_AdoptsTheMatchingPrefix(t *testing.T) {
	t.Parallel()

	mismatched := []driver.Value{int64(3), hexDigest("an application migration"), false}
	nullChecksum := []driver.Value{int64(2), nil, false}
	dirty := []driver.Value{int64(2), hexDigest(migrationContent(2)), true}

	testCases := []struct {
		name       string
		appliedOwn []int64
		rows       [][]driver.Value
		wantForced []int64
		tableCount int64
	}{
		{
			name:       "every matching row is adopted",
			rows:       [][]driver.Value{cleanSharedRow(1), cleanSharedRow(2), cleanSharedRow(3), cleanSharedRow(4)},
			wantForced: []int64{1, 2, 3, 4},
			tableCount: 1,
		},
		{
			name:       "adoption stops at a row whose checksum does not match",
			rows:       [][]driver.Value{cleanSharedRow(1), cleanSharedRow(2), mismatched, cleanSharedRow(4)},
			wantForced: []int64{1, 2},
			tableCount: 1,
		},
		{
			name:       "adoption stops at a version the shared history does not record",
			rows:       [][]driver.Value{cleanSharedRow(1), cleanSharedRow(3), cleanSharedRow(4)},
			wantForced: []int64{1},
			tableCount: 1,
		},
		{
			name:       "a dirty row ends the prefix",
			rows:       [][]driver.Value{cleanSharedRow(1), dirty, cleanSharedRow(3)},
			wantForced: []int64{1},
			tableCount: 1,
		},
		{
			name:       "a row without a checksum ends the prefix",
			rows:       [][]driver.Value{cleanSharedRow(1), nullChecksum, cleanSharedRow(3)},
			wantForced: []int64{1},
			tableCount: 1,
		},
		{
			name:       "a missing first version adopts nothing",
			rows:       [][]driver.Value{cleanSharedRow(2), cleanSharedRow(3)},
			wantForced: nil,
			tableCount: 1,
		},
		{
			name:       "a database without the shared table has nothing to adopt",
			wantForced: nil,
			tableCount: 0,
		},
		{
			name:       "an adoption that stopped part-way resumes",
			appliedOwn: []int64{1, 2},
			rows:       [][]driver.Value{cleanSharedRow(1), cleanSharedRow(2), cleanSharedRow(3), cleanSharedRow(4)},
			wantForced: []int64{3, 4},
			tableCount: 1,
		},
		{
			name:       "a history that records a migration outside the prefix is left alone",
			appliedOwn: []int64{1},
			rows:       [][]driver.Value{cleanSharedRow(2), cleanSharedRow(3)},
			wantForced: nil,
			tableCount: 1,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			database := (&sharedHistoryDatabase{rows: testCase.rows, tableCount: testCase.tableCount}).open(t)
			migrator := newForcingMigrationService(1, 2, 3, 4)
			for _, version := range testCase.appliedOwn {
				migrator.markApplied(version, false)
			}

			err := adoptSharedMigrationHistory(t.Context(), database, DatabaseNameOrchestrator,
				sqliteRegistration(adoptionMigrations(1, 2, 3, 4)), "migrations", migrator)

			require.NoError(t, err)
			assert.Equal(t, testCase.wantForced, migrator.forced)
		})
	}
}

func TestAdoptSharedMigrationHistory_LeavesADirtyHistoryAlone(t *testing.T) {
	t.Parallel()

	database := (&sharedHistoryDatabase{
		rows:       [][]driver.Value{cleanSharedRow(1), cleanSharedRow(2)},
		tableCount: 1,
	}).open(t)
	migrator := newForcingMigrationService(1, 2)
	migrator.markApplied(1, true)

	err := adoptSharedMigrationHistory(t.Context(), database, DatabaseNameRegistry,
		sqliteRegistration(adoptionMigrations(1, 2)), "migrations", migrator)

	require.NoError(t, err)
	assert.Empty(t, migrator.forced)
}

func TestAdoptSharedMigrationHistory_TreatsAConcurrentAdopterAsSuccess(t *testing.T) {
	t.Parallel()

	database := (&sharedHistoryDatabase{
		rows:       [][]driver.Value{cleanSharedRow(1), cleanSharedRow(2), cleanSharedRow(3)},
		tableCount: 1,
	}).open(t)
	migrator := newForcingMigrationService(1, 2, 3)
	migrator.forceErrs = map[int64]error{2: errors.New("cannot force migration 2: migration 3 after it is applied")}
	migrator.recordOnFailure = []int64{2, 3}

	err := adoptSharedMigrationHistory(t.Context(), database, DatabaseNameRegistry,
		sqliteRegistration(adoptionMigrations(1, 2, 3)), "migrations", migrator)

	require.NoError(t, err)
	assert.Equal(t, []int64{1}, migrator.forced)
}

func TestAdoptSharedMigrationHistory_ReturnsErrors(t *testing.T) {
	t.Parallel()

	errForce := errors.New("history write failed")
	errStatus := errors.New("history unreadable")
	errCatalogue := errors.New("permission denied for catalogue")
	errQuery := errors.New("permission denied for table piko_migrations")

	testCases := []struct {
		database     *sharedHistoryDatabase
		migrator     func() *forcingMigrationService
		registration *DatabaseRegistration
		wantErr      error
		name         string
	}{
		{
			name:         "the own history cannot be read",
			database:     &sharedHistoryDatabase{tableCount: 1},
			migrator:     func() *forcingMigrationService { m := newForcingMigrationService(1); m.statusErr = errStatus; return m },
			registration: sqliteRegistration(adoptionMigrations(1)),
			wantErr:      errStatus,
		},
		{
			name:         "the catalogue query fails",
			database:     &sharedHistoryDatabase{catalogueErr: errCatalogue},
			migrator:     func() *forcingMigrationService { return newForcingMigrationService(1) },
			registration: sqliteRegistration(adoptionMigrations(1)),
			wantErr:      errCatalogue,
		},
		{
			name:         "the shared table cannot be read",
			database:     &sharedHistoryDatabase{queryErr: errQuery, tableCount: 1},
			migrator:     func() *forcingMigrationService { return newForcingMigrationService(1) },
			registration: sqliteRegistration(adoptionMigrations(1)),
			wantErr:      errQuery,
		},
		{
			name:         "a migration file cannot be read",
			database:     &sharedHistoryDatabase{rows: [][]driver.Value{cleanSharedRow(1)}, tableCount: 1},
			migrator:     func() *forcingMigrationService { return newForcingMigrationService(1) },
			registration: sqliteRegistration(fstest.MapFS{}),
			wantErr:      fs.ErrNotExist,
		},
		{
			name:     "a version cannot be recorded",
			database: &sharedHistoryDatabase{rows: [][]driver.Value{cleanSharedRow(1)}, tableCount: 1},
			migrator: func() *forcingMigrationService {
				m := newForcingMigrationService(1)
				m.forceErrs = map[int64]error{1: errForce}
				return m
			},
			registration: sqliteRegistration(adoptionMigrations(1)),
			wantErr:      errForce,
		},
		{
			name:     "the dialect has no catalogue lookup",
			database: &sharedHistoryDatabase{tableCount: 1},
			migrator: func() *forcingMigrationService { return newForcingMigrationService(1) },
			registration: &DatabaseRegistration{
				MigrationFS:      adoptionMigrations(1),
				MigrationDialect: sqldb_dto.DialectConfig{Family: "unknown"},
			},
			wantErr: errNoSharedHistoryLookup,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := adoptSharedMigrationHistory(t.Context(), testCase.database.open(t), DatabaseNameRegistry,
				testCase.registration, "migrations", testCase.migrator())

			require.Error(t, err)
			assert.ErrorIs(t, err, testCase.wantErr)
		})
	}
}

func TestAdoptSharedMigrationHistory_ReturnsTheContextCauseWhenCancelled(t *testing.T) {
	t.Parallel()

	errStopped := errors.New("startup stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	database := (&sharedHistoryDatabase{rows: [][]driver.Value{cleanSharedRow(1)}, tableCount: 1}).open(t)
	migrator := newForcingMigrationService(1)
	migrator.forceErrs = map[int64]error{1: errors.New("lock wait interrupted")}
	migrator.recordOnFailure = []int64{1}

	adopter := &cancellingForcer{forcingMigrationService: migrator, cancel: func() { cancel(errStopped) }}

	err := adoptSharedMigrationHistory(ctx, database, DatabaseNameRegistry,
		sqliteRegistration(adoptionMigrations(1)), "migrations", adopter)

	require.Error(t, err)
	assert.ErrorIs(t, err, errStopped)
}

type cancellingForcer struct {
	*forcingMigrationService
	cancel func()
}

func (c *cancellingForcer) Force(ctx context.Context, version int64) error {
	c.cancel()
	return c.forcingMigrationService.Force(ctx, version)
}

func TestPendingAdoption(t *testing.T) {
	t.Parallel()

	statuses := func(applied ...int64) []sqldb_dto.MigrationStatus {
		result := []sqldb_dto.MigrationStatus{{Version: 1}, {Version: 2}, {Version: 3}}
		for index := range result {
			result[index].Applied = slices.Contains(applied, result[index].Version)
		}
		return result
	}

	testCases := []struct {
		name        string
		current     []sqldb_dto.MigrationStatus
		adoptable   []int64
		wantPending []int64
		wantOK      bool
	}{
		{name: "an empty history adopts everything", current: statuses(), adoptable: []int64{1, 2}, wantPending: []int64{1, 2}, wantOK: true},
		{name: "a recorded prefix resumes", current: statuses(1), adoptable: []int64{1, 2}, wantPending: []int64{2}, wantOK: true},
		{name: "a complete adoption leaves nothing", current: statuses(1, 2), adoptable: []int64{1, 2}, wantPending: []int64{}, wantOK: true},
		{name: "a version beyond the prefix stops adoption", current: statuses(1, 2, 3), adoptable: []int64{1, 2}, wantOK: false},
		{name: "a gap in the history stops adoption", current: statuses(2), adoptable: []int64{1, 2}, wantOK: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			pending, ok := pendingAdoption(testCase.current, testCase.adoptable)

			assert.Equal(t, testCase.wantOK, ok)
			if testCase.wantOK {
				assert.Equal(t, testCase.wantPending, pending)
			}
		})
	}
}

func TestSharedHistoryExistsQueries_CoverEveryDialectFamily(t *testing.T) {
	t.Parallel()

	for _, family := range []sqldb_dto.DialectFamily{
		sqldb_dto.DialectFamilyPostgres,
		sqldb_dto.DialectFamilyCockroachDB,
		sqldb_dto.DialectFamilyMySQL,
		sqldb_dto.DialectFamilySQLite,
		sqldb_dto.DialectFamilyClickHouse,
	} {
		query, ok := sharedHistoryExistsQueries[family]
		require.True(t, ok, "family %q has a catalogue query", family)
		assert.Contains(t, query, sharedMigrationHistoryTable)
	}
}
