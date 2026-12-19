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
package db_seagull_sqlite_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/wdk/db"
	"piko.sh/piko/wdk/db/db_engine_sqlite"
	"piko.sh/piko/wdk/db/db_schema_registry_sqlite"
)

const (
	registryHistoryFixtures   = "testdata/registry_history"
	registryMigrationFile     = "001_registry_metadata.up.sql"
	registryMigrationDownFile = "001_registry_metadata.down.sql"
	registryShutdownTimeout   = 10 * time.Second
	sharedHistoryTable        = "piko_migrations"
	registryHistoryTable      = "piko_registry_migrations"
)

var (
	registryMigrationsApplied = []string{"1:clean", "2:clean"}
)

type registryHistoryRow struct {
	table   string
	name    string
	upFile  string
	version int64
}

type registryHistoryEra struct {
	name                  string
	bookkeeping           []string
	registrySchema        string
	applicationSchema     string
	applicationMigrations fstest.MapFS
	applicationApplied    int
	rows                  []registryHistoryRow
}

var (
	registryHistoryEras = []registryHistoryEra{
		{
			name: "an empty database",
		},
		{
			name:           "July to November 2026 (f0d3cba4e to seagull alpha.4): shared pre-splitter history",
			bookkeeping:    []string{"piko_migrations_pre_seagull.sql"},
			registrySchema: "2026-07-19_f0d3cba4e.up.sql",
			rows:           []registryHistoryRow{{table: sharedHistoryTable, version: 1, name: "registry_metadata", upFile: "registry_schemas/2026-07-19_f0d3cba4e.up.sql"}},
		},
		{
			name:           "December 2026 shared history upgraded by an application on seagull alpha.5",
			bookkeeping:    []string{"piko_migrations_seagull_alpha5.sql"},
			registrySchema: "2026-07-19_f0d3cba4e.up.sql",
			rows:           []registryHistoryRow{{table: sharedHistoryTable, version: 1, name: "registry_metadata", upFile: "registry_schemas/2026-07-19_f0d3cba4e.up.sql"}},
		},
		{
			name:              "a shared pre-splitter history that records only an application migration of the same version",
			bookkeeping:       []string{"piko_migrations_pre_seagull.sql"},
			applicationSchema: "CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL);",
			rows:              []registryHistoryRow{{table: sharedHistoryTable, version: 1, name: "users", upFile: ""}},
			applicationMigrations: fstest.MapFS{
				"migrations/001_users.up.sql":    {Data: []byte("CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL);")},
				"migrations/001_users.down.sql":  {Data: []byte("DROP TABLE users;")},
				"migrations/002_orders.up.sql":   {Data: []byte("CREATE TABLE orders (id INTEGER PRIMARY KEY);")},
				"migrations/002_orders.down.sql": {Data: []byte("DROP TABLE orders;")},
			},
			applicationApplied: 1,
		},
		{
			name:           "December 2026 onwards (46a14a686): the registry's own history table",
			bookkeeping:    []string{"piko_registry_migrations_seagull_alpha5.sql"},
			registrySchema: "2026-07-19_f0d3cba4e.up.sql",
			rows:           []registryHistoryRow{{table: registryHistoryTable, version: 1, name: "registry_metadata", upFile: "registry_schemas/2026-07-19_f0d3cba4e.up.sql"}},
		},
	}
)

func TestRegistryBoot_ReachesTheCurrentSchemaFromEveryHistoricalShape(t *testing.T) {
	want := migratedRegistryColumns(t)

	for _, era := range registryHistoryEras {
		t.Run(era.name, func(t *testing.T) {
			database := openBusyTolerantDatabase(t)
			buildRegistryHistoryEra(t, database, era)
			applicationRowsBefore := historyRows(t, database, sharedHistoryTable)

			bootRegistry(t, database)

			assert.Equal(t, want, registryColumns(t, database), "the registry tables reach the current schema")
			recorded := historyRows(t, database, registryHistoryTable)
			assert.Equal(t, registryMigrationsApplied, recorded, "the registry history records every migration as applied and clean")
			assert.Equal(t, applicationRowsBefore, historyRows(t, database, sharedHistoryTable),
				"the shared history keeps every row it had")
			assertHistoryTableHasCurrentColumns(t, database, registryHistoryTable)
			if era.applicationMigrations != nil {
				migrateApplication(t, database, era)
			}
		})
	}
}

func migrateApplication(t *testing.T, database *sql.DB, era registryHistoryEra) {
	t.Helper()
	migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, era.applicationMigrations, "migrations")
	require.NoError(t, err)
	applied, err := migrator.Up(t.Context())
	require.NoError(t, err, "the application migrator must run over the old shared history")
	assert.Equal(t, era.applicationApplied, applied)
	assertHistoryTableHasCurrentColumns(t, database, sharedHistoryTable)
	statuses, err := migrator.Status(t.Context())
	require.NoError(t, err)
	for _, status := range statuses {
		assert.True(t, status.Applied, "application migration %s is applied", status.Name)
		assert.True(t, status.ChecksumMatch, "application migration %s keeps its checksum", status.Name)
	}
}

func openBusyTolerantDatabase(t *testing.T) *sql.DB {
	t.Helper()
	database, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "registry.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	return database
}

func buildRegistryHistoryEra(t *testing.T, database *sql.DB, era registryHistoryEra) {
	t.Helper()
	for _, bookkeeping := range era.bookkeeping {
		execFixture(t, database, filepath.Join("bookkeeping", bookkeeping))
	}
	if era.registrySchema != "" {
		execFixture(t, database, filepath.Join("registry_schemas", era.registrySchema))
	}
	if era.applicationSchema != "" {
		_, err := database.ExecContext(t.Context(), era.applicationSchema)
		require.NoError(t, err)
	}
	downChecksum := checksumOf(t, readSchemaFile(t, registryMigrationDownFile))
	for _, row := range era.rows {
		checksum := checksumOf(t, []byte(era.applicationSchema))
		if row.upFile != "" {
			checksum = checksumOf(t, readFixture(t, row.upFile))
		}
		_, err := database.ExecContext(t.Context(),
			"INSERT INTO "+row.table+" (version, name, checksum, duration_ms, down_checksum, dirty) VALUES (?, ?, ?, 3, ?, 0)",
			row.version, row.name, checksum, downChecksum)
		require.NoError(t, err)
	}
}

func bootRegistry(t *testing.T, database *sql.DB) {
	t.Helper()
	container := bootstrap.NewContainer(bootstrap.WithDatabase(db.DatabaseNameRegistry, &db.DatabaseRegistration{
		DB:           database,
		EngineConfig: db_engine_sqlite.SQLite(),
		MigrationFS:  db_schema_registry_sqlite.Migrations,
	}))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), registryShutdownTimeout)
		defer cancel()
		shutdown.Cleanup(ctx, registryShutdownTimeout)
		shutdown.Reset()
		_ = container
	})
	registry, err := container.GetRegistryService()
	require.NoError(t, err, "the registry must boot")
	ids, err := registry.ListAllArtefactIDs(t.Context())
	require.NoError(t, err, "the booted registry must query its tables")
	assert.Empty(t, ids)
}

func migratedRegistryColumns(t *testing.T) map[string][]string {
	t.Helper()
	database := openDatabase(t)
	migrator, err := db.NewMigrator(db_engine_sqlite.SQLite(), database, db_schema_registry_sqlite.Migrations, "migrations")
	require.NoError(t, err)
	_, err = migrator.Up(t.Context())
	require.NoError(t, err)
	return registryColumns(t, database)
}

func registryColumns(t *testing.T, database *sql.DB) map[string][]string {
	t.Helper()
	tables := queryStrings(t, database,
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'piko_%' AND name NOT LIKE 'sqlite_%' AND name != 'users'")
	columns := make(map[string][]string, len(tables))
	for _, table := range tables {
		names := queryStrings(t, database, "SELECT name FROM pragma_table_info(?)", table)
		slices.Sort(names)
		columns[table] = names
	}
	return columns
}

func historyRows(t *testing.T, database *sql.DB, table string) []string {
	t.Helper()
	if len(queryStrings(t, database, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table)) == 0 {
		return nil
	}
	return queryStrings(t, database, "SELECT version || ':' || CASE WHEN dirty THEN 'dirty' ELSE 'clean' END FROM "+table+" ORDER BY version")
}

func assertHistoryTableHasCurrentColumns(t *testing.T, database *sql.DB, table string) {
	t.Helper()
	columns := queryStrings(t, database, "SELECT name FROM pragma_table_info(?)", table)
	for _, column := range []string{"splitter_version", "statements_hash", "rolling_back", "last_statement", "dirty"} {
		assert.Contains(t, columns, column, "history table %s has column %s", table, column)
	}
}

func queryStrings(t *testing.T, database *sql.DB, query string, arguments ...any) []string {
	t.Helper()
	rows, err := database.QueryContext(t.Context(), query, arguments...)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var values []string
	for rows.Next() {
		var value string
		require.NoError(t, rows.Scan(&value))
		values = append(values, value)
	}
	require.NoError(t, rows.Err())
	return values
}

func execFixture(t *testing.T, database *sql.DB, name string) {
	t.Helper()
	_, err := database.ExecContext(t.Context(), string(readFixture(t, name)))
	require.NoError(t, err, "applying fixture %s", name)
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(registryHistoryFixtures, name))
	require.NoError(t, err)
	return content
}

func readSchemaFile(t *testing.T, name string) []byte {
	t.Helper()
	content, err := fs.ReadFile(db_schema_registry_sqlite.Migrations, "migrations/"+name)
	require.NoError(t, err)
	return content
}

func checksumOf(t *testing.T, content []byte) string {
	t.Helper()
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func TestRegistryBoot_PeriwinkleHardCutDiscardsFlatBuffersRows(t *testing.T) {
	database := openBusyTolerantDatabase(t)
	era := registryHistoryEras[len(registryHistoryEras)-1]
	buildRegistryHistoryEra(t, database, era)
	execFixture(t, database, filepath.Join("registry_data", "2026-07-19_f0d3cba4e_flatbuffers_rows.sql"))
	require.Equal(t, "1", queryStrings(t, database, "SELECT COUNT(*) FROM artefact")[0], "the fixture holds a FlatBuffers row")

	bootRegistry(t, database)

	for _, table := range []string{"artefact", "variant", "variant_tag", "variant_chunk", "desired_profile"} {
		assert.Equal(t, "0", queryStrings(t, database, "SELECT COUNT(*) FROM "+table)[0], "the hard cut empties %s", table)
	}
	assert.Empty(t, queryStrings(t, database, "SELECT release_id FROM release_lease WHERE release_id = 'rel-1'"),
		"the hard cut drops the FlatBuffers-era lease, so its release can be republished")
	assert.Equal(t, []string{"blobs/hero:0"},
		queryStrings(t, database, "SELECT storage_key || ':' || ref_count FROM blob_reference"),
		"the blob stays known with its references reset")
	columns := queryStrings(t, database, "SELECT name FROM pragma_table_info('artefact')")
	assert.Contains(t, columns, "data_pwk")
	assert.NotContains(t, columns, "data_fbs")
}
