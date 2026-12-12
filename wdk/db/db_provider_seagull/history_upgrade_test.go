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
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"piko.sh/piko/internal/sqldb/sqldb_dto"
	"piko.sh/piko/wdk/db"

	"seagull.sh/seagull/sdk/dialect/dialect_engine_sqlite"
)

func openOldHistoryFixture(t *testing.T) *sql.DB {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("testdata", "old_history_schema.db"))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "old.db")
	require.NoError(t, os.WriteFile(path, fixture, 0o600))
	database, err := sql.Open("sqlite", "file:"+path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	return database
}

func historyColumnNames(t *testing.T, database *sql.DB) map[string]bool {
	t.Helper()
	rows, err := database.QueryContext(t.Context(), "SELECT name FROM pragma_table_info('piko_migrations')")
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	names := make(map[string]bool)
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names[name] = true
	}
	require.NoError(t, rows.Err())
	return names
}

func TestMigrationService_UpgradesAnOldHistoryTableInPlace(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	require.False(t, historyColumnNames(t, database)["splitter_version"], "the fixture starts from the old schema")
	migrations := fstest.MapFS{
		"migrations/001_users.up.sql":    {Data: []byte("CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL);\n")},
		"migrations/001_users.down.sql":  {Data: []byte("DROP TABLE users;\n")},
		"migrations/002_orders.up.sql":   {Data: []byte("CREATE TABLE orders (id INTEGER PRIMARY KEY);\n")},
		"migrations/002_orders.down.sql": {Data: []byte("DROP TABLE orders;\n")},
	}

	migrator, err := NewToolchain(dialect_engine_sqlite.New()).NewMigrationService(database, db.SQLiteDialect(), migrations, "migrations", sqldb_dto.MigrationServiceConfig{})
	require.NoError(t, err)
	applied, err := migrator.Up(t.Context())

	require.NoError(t, err)
	assert.Equal(t, 1, applied, "only the new migration runs; the recorded one is kept")
	columns := historyColumnNames(t, database)
	for _, column := range upgradableHistoryColumns {
		assert.True(t, columns[column.name], "column %s was added", column.name)
	}
	var email string
	require.NoError(t, database.QueryRowContext(t.Context(), "SELECT email FROM users").Scan(&email))
	assert.Equal(t, "ada@example.com", email)
	statuses, err := migrator.Status(t.Context())
	require.NoError(t, err)
	require.Len(t, statuses, 2)
	assert.True(t, statuses[0].Applied)
	assert.True(t, statuses[0].ChecksumMatch)
}

func TestHistoryUpgrade_LeavesAMissingTableToTheMigrator(t *testing.T) {
	t.Parallel()

	database, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "fresh.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.Close()) })

	upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations")
	require.NoError(t, upgrade.ensure(t.Context()))
	assert.Empty(t, historyColumnNames(t, database))
}

func TestHistoryUpgrade_IsIdempotent(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	for range 2 {
		upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations")
		require.NoError(t, upgrade.ensure(t.Context()))
		require.NoError(t, upgrade.ensure(t.Context()))
	}
	assert.True(t, historyColumnNames(t, database)["rolling_back"])
}

func TestHistoryUpgrade_RejectsAnUnsafeTableName(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations; DROP TABLE users")

	require.ErrorIs(t, upgrade.ensure(t.Context()), errUnsafeHistoryTableName)
}

func TestNewHistoryUpgrade_SkipsUnsupportedDialectsAndMissingDatabases(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	assert.Nil(t, newHistoryUpgrade(database, sqldb_dto.DialectFamilyClickHouse, "piko_migrations"))
	assert.Nil(t, newHistoryUpgrade(nil, sqldb_dto.DialectFamilySQLite, "piko_migrations"))
	var nilUpgrade *historyUpgrade
	assert.NoError(t, nilUpgrade.ensure(context.Background()))
}

func TestHistoryUpgrade_DialectStatements(t *testing.T) {
	t.Parallel()

	mysql := &historyUpgrade{family: sqldb_dto.DialectFamilyMySQL, table: "piko_migrations"}
	assert.Equal(t, []string{"ALTER TABLE piko_migrations ADD COLUMN splitter_version INTEGER, ADD COLUMN rolling_back BOOLEAN"},
		mysql.addColumnStatements([]historyColumn{upgradableHistoryColumns[0], upgradableHistoryColumns[2]}))
	query, arguments := mysql.columnsQuery()
	assert.Contains(t, query, "DATABASE()")
	assert.Equal(t, []any{"piko_migrations"}, arguments)

	qualifiedMySQL := &historyUpgrade{family: sqldb_dto.DialectFamilyMySQL, table: "app.piko_migrations"}
	_, arguments = qualifiedMySQL.columnsQuery()
	assert.Equal(t, []any{"app", "piko_migrations"}, arguments)

	postgres := &historyUpgrade{family: sqldb_dto.DialectFamilyPostgres, table: "piko_migrations"}
	query, _ = postgres.columnsQuery()
	assert.Contains(t, query, "current_schema()")
	assert.Equal(t, []string{"ALTER TABLE piko_migrations ADD COLUMN IF NOT EXISTS statements_hash VARCHAR(64)"},
		postgres.addColumnStatements([]historyColumn{upgradableHistoryColumns[1]}))

	cockroach := &historyUpgrade{family: sqldb_dto.DialectFamilyCockroachDB, table: "piko_migrations"}
	assert.Equal(t, []string{"ALTER TABLE piko_migrations ADD COLUMN IF NOT EXISTS rolling_back BOOLEAN"},
		cockroach.addColumnStatements([]historyColumn{upgradableHistoryColumns[2]}))

	sqlite := &historyUpgrade{family: sqldb_dto.DialectFamilySQLite, table: "piko_migrations"}
	assert.Equal(t, []string{"ALTER TABLE piko_migrations ADD COLUMN rolling_back BOOLEAN"},
		sqlite.addColumnStatements([]historyColumn{upgradableHistoryColumns[2]}))
	query, arguments = sqlite.columnsQuery()
	assert.Equal(t, "SELECT name FROM pragma_table_info(?)", query)
	assert.Equal(t, []any{"piko_migrations"}, arguments)

	qualifiedSQLite := &historyUpgrade{family: sqldb_dto.DialectFamilySQLite, table: "main.piko_migrations"}
	query, arguments = qualifiedSQLite.columnsQuery()
	assert.Equal(t, "SELECT name FROM pragma_table_info(?, ?)", query)
	assert.Equal(t, []any{"piko_migrations", "main"}, arguments)

	qualifiedPostgres := &historyUpgrade{family: sqldb_dto.DialectFamilyPostgres, table: "app.piko_migrations"}
	_, arguments = qualifiedPostgres.columnsQuery()
	assert.Equal(t, []any{"app", "piko_migrations"}, arguments)
}

func TestHistoryUpgrade_UpgradesASchemaQualifiedSQLiteTable(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "main.piko_migrations")

	require.NoError(t, upgrade.ensure(t.Context()))

	columns := historyColumnNames(t, database)
	for _, column := range upgradableHistoryColumns {
		assert.True(t, columns[column.name], "column %s was added", column.name)
	}
}

func TestHistoryUpgrade_RetriesAfterAFailedAttempt(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	require.Error(t, upgrade.ensure(cancelled))
	assert.False(t, upgrade.done)

	require.NoError(t, upgrade.ensure(t.Context()))
	assert.True(t, upgrade.done)
	assert.True(t, historyColumnNames(t, database)["splitter_version"])
}

func TestHistoryUpgrade_ToleratePresentColumns(t *testing.T) {
	t.Parallel()

	upgradeErr := errors.New("duplicate column name: splitter_version")

	t.Run("hides the failure when every column is present", func(t *testing.T) {
		t.Parallel()

		database := openOldHistoryFixture(t)
		upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations")
		require.NoError(t, upgrade.ensure(t.Context()))

		assert.NoError(t, upgrade.toleratePresentColumns(t.Context(), upgradeErr))
	})

	t.Run("keeps the failure when a column is still missing", func(t *testing.T) {
		t.Parallel()

		database := openOldHistoryFixture(t)
		upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations")

		assert.ErrorIs(t, upgrade.toleratePresentColumns(t.Context(), upgradeErr), upgradeErr)
	})

	t.Run("keeps the failure when the table is missing", func(t *testing.T) {
		t.Parallel()

		database := openOldHistoryFixture(t)
		upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "absent_history")

		assert.ErrorIs(t, upgrade.toleratePresentColumns(t.Context(), upgradeErr), upgradeErr)
	})

	t.Run("joins a failure to read the columns again", func(t *testing.T) {
		t.Parallel()

		database := openOldHistoryFixture(t)
		upgrade := newHistoryUpgrade(database, sqldb_dto.DialectFamilySQLite, "piko_migrations")
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()

		err := upgrade.toleratePresentColumns(cancelled, upgradeErr)

		require.ErrorIs(t, err, upgradeErr)
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestMigrationService_ReadersDoNotUpgradeTheHistoryTable(t *testing.T) {
	t.Parallel()

	database := openOldHistoryFixture(t)
	migrations := fstest.MapFS{
		"migrations/001_users.up.sql":   {Data: []byte("CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL);\n")},
		"migrations/001_users.down.sql": {Data: []byte("DROP TABLE users;\n")},
	}
	migrator, err := NewToolchain(dialect_engine_sqlite.New()).NewMigrationService(database, db.SQLiteDialect(), migrations, "migrations", sqldb_dto.MigrationServiceConfig{})
	require.NoError(t, err)

	_, statusErr := migrator.Status(t.Context())
	validateErr := migrator.Validate(t.Context())

	require.Error(t, statusErr)
	assert.Contains(t, statusErr.Error(), historyColumnsDocs)
	require.Error(t, validateErr)
	assert.False(t, historyColumnNames(t, database)["splitter_version"], "a read must not change the table")
}
