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
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"piko.sh/piko/internal/sqldb/sqldb_dto"
)

// historyColumn is a nullable migration history column that later Seagull releases added
// to the history table.
type historyColumn struct {
	// name is the column name.
	name string

	// sqlType is the column type every supported dialect accepts.
	sqlType string
}

// historyUpgrade brings a migration history table created by an older Piko up to the
// columns the current migrator reads, once per migration service.
type historyUpgrade struct {
	// database is the connection pool the history table lives in.
	database *sql.DB

	// table is the history table name, optionally qualified by a schema.
	table string

	// family selects the dialect's catalogue query and DDL.
	family sqldb_dto.DialectFamily

	// mutex guards done.
	mutex sync.Mutex

	// done reports that the upgrade has succeeded. A failed upgrade leaves it false, so the
	// next writing call tries again.
	done bool
}

// columnQuerier runs the catalogue query, inside or outside a transaction.
type columnQuerier interface {
	// QueryContext queries the database.
	//
	// Takes query (string) which contains the SQL.
	// Takes arguments (...any) which supply values for the query placeholders.
	//
	// Returns *sql.Rows which the caller must close after reading.
	// Returns error which reports a failed query.
	QueryContext(ctx context.Context, query string, arguments ...any) (*sql.Rows, error)
}

var (
	// upgradableHistoryColumns lists the nullable history columns added after the first Piko
	// releases, with the type Seagull itself creates them with.
	upgradableHistoryColumns = []historyColumn{
		{name: "splitter_version", sqlType: "INTEGER"},
		{name: "statements_hash", sqlType: "VARCHAR(64)"},
		{name: "rolling_back", sqlType: "BOOLEAN"},
	}

	// historyTableNamePattern accepts the plain or schema-qualified identifiers Piko uses
	// for history tables, so the name is safe to place in DDL.
	historyTableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

	// errUnsafeHistoryTableName reports a history table name that cannot be placed in DDL.
	errUnsafeHistoryTableName = errors.New("migration history table name is not a plain identifier")
)

// ensure adds missing migration history columns once per service.
//
// A nil upgrade does nothing. If the table is absent, the migrator creates it later.
// Columns are added in one transaction on dialects that support transactional DDL. MySQL
// adds the columns atomically in one ALTER statement.
//
// Returns error which reports a failed read or alteration.
//
// Concurrency: Holds the lock until the upgrade finishes so the migrator can read the new
// columns after a successful call. A failed upgrade can be retried.
func (u *historyUpgrade) ensure(ctx context.Context) error {
	if u == nil {
		return nil
	}
	u.mutex.Lock()
	defer u.mutex.Unlock()
	if u.done {
		return nil
	}
	if err := u.upgrade(ctx); err != nil {
		return err
	}
	u.done = true
	return nil
}

// upgrade adds the missing columns. When adding them fails, it reads the columns again
// and succeeds if they are all there now, because another process may have added them at
// the same time.
//
// Returns error when the table cannot be read or altered.
func (u *historyUpgrade) upgrade(ctx context.Context) error {
	if !historyTableNamePattern.MatchString(u.table) {
		return fmt.Errorf("%w: %q", errUnsafeHistoryTableName, u.table)
	}
	transaction, err := u.database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("upgrading migration history table %s: %w", u.table, err)
	}
	defer func() { _ = transaction.Rollback() }()

	existing, err := u.existingColumns(ctx, transaction)
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return nil
	}
	missing := missingHistoryColumns(existing)
	if len(missing) == 0 {
		return nil
	}
	if err := u.addColumns(ctx, transaction, missing); err != nil {
		_ = transaction.Rollback()
		return u.toleratePresentColumns(ctx, err)
	}
	if err := transaction.Commit(); err != nil {
		return u.toleratePresentColumns(ctx, fmt.Errorf("committing migration history table upgrade of %s: %w", u.table, err))
	}
	return nil
}

// addColumns runs the DDL that adds columns inside transaction.
//
// Takes transaction (*sql.Tx) which runs the DDL.
// Takes columns ([]historyColumn) which are the columns to add.
//
// Returns error when a statement fails.
func (u *historyUpgrade) addColumns(ctx context.Context, transaction *sql.Tx, columns []historyColumn) error {
	for _, statement := range u.addColumnStatements(columns) {
		if _, err := transaction.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("upgrading migration history table %s: %w", u.table, err)
		}
	}
	return nil
}

// toleratePresentColumns reads the columns again after a failed upgrade, outside the
// failed transaction. It hides the failure when every column is now present, which is
// what a duplicate column error from a concurrent upgrade leaves behind.
//
// Takes upgradeErr (error) which is the failure to report when columns are still missing.
//
// Returns error which is nil when every column is present, or upgradeErr otherwise.
func (u *historyUpgrade) toleratePresentColumns(ctx context.Context, upgradeErr error) error {
	existing, err := u.existingColumns(ctx, u.database)
	if err != nil {
		return errors.Join(upgradeErr, err)
	}
	if len(existing) == 0 || len(missingHistoryColumns(existing)) > 0 {
		return upgradeErr
	}
	return nil
}

// existingColumns lists the history table's columns, lower-cased; an empty set means the
// table does not exist.
//
// Takes querier (columnQuerier) which reads the catalogue.
//
// Returns map[string]struct{} which holds the column names.
// Returns error when the catalogue cannot be read.
func (u *historyUpgrade) existingColumns(ctx context.Context, querier columnQuerier) (map[string]struct{}, error) {
	query, arguments := u.columnsQuery()
	rows, err := querier.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("reading the columns of migration history table %s: %w", u.table, err)
	}
	defer func() { _ = rows.Close() }()
	columns := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("reading the columns of migration history table %s: %w", u.table, err)
		}
		columns[strings.ToLower(name)] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the columns of migration history table %s: %w", u.table, err)
	}
	return columns, nil
}

// columnsQuery returns the dialect's catalogue query for the history table's columns.
//
// Returns string which is the query.
// Returns []any which holds its arguments.
func (u *historyUpgrade) columnsQuery() (string, []any) {
	schema, table, qualified := strings.Cut(u.table, ".")
	switch u.family {
	case sqldb_dto.DialectFamilySQLite:
		if qualified {
			return "SELECT name FROM pragma_table_info(?, ?)", []any{table, schema}
		}
		return "SELECT name FROM pragma_table_info(?)", []any{u.table}
	case sqldb_dto.DialectFamilyMySQL:
		if qualified {
			return "SELECT column_name FROM information_schema.columns WHERE table_schema = ? AND table_name = ?", []any{schema, table}
		}
		return "SELECT column_name FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ?", []any{u.table}
	default:
		if qualified {
			return "SELECT column_name FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2", []any{schema, table}
		}
		return "SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1", []any{u.table}
	}
}

// addColumnStatements returns the DDL that adds columns to the history table: one
// statement per column, or a single statement on MySQL, whose DDL is not transactional.
// PostgreSQL and CockroachDB use ADD COLUMN IF NOT EXISTS, so a column that another
// process has just added does not fail the upgrade.
//
// Takes columns ([]historyColumn) which are the columns to add.
//
// Returns []string which holds the statements in order.
func (u *historyUpgrade) addColumnStatements(columns []historyColumn) []string {
	if u.family == sqldb_dto.DialectFamilyMySQL {
		clauses := make([]string, 0, len(columns))
		for _, column := range columns {
			clauses = append(clauses, "ADD COLUMN "+column.name+" "+column.sqlType)
		}
		return []string{"ALTER TABLE " + u.table + " " + strings.Join(clauses, ", ")}
	}
	addColumn := " ADD COLUMN "
	if u.family == sqldb_dto.DialectFamilyPostgres || u.family == sqldb_dto.DialectFamilyCockroachDB {
		addColumn = " ADD COLUMN IF NOT EXISTS "
	}
	statements := make([]string, 0, len(columns))
	for _, column := range columns {
		statements = append(statements, "ALTER TABLE "+u.table+addColumn+column.name+" "+column.sqlType)
	}
	return statements
}

// newHistoryUpgrade prepares the upgrade of table, or returns nil for a dialect whose
// history table Piko does not upgrade.
//
// Takes database (*sql.DB) which is the connection pool; nil disables the upgrade.
// Takes family (sqldb_dto.DialectFamily) which selects the dialect.
// Takes table (string) which is the history table name.
//
// Returns *historyUpgrade which upgrades the table on first use, or nil.
func newHistoryUpgrade(database *sql.DB, family sqldb_dto.DialectFamily, table string) *historyUpgrade {
	if database == nil || !historyUpgradeSupported(family) {
		return nil
	}
	return &historyUpgrade{database: database, table: table, family: family, mutex: sync.Mutex{}, done: false}
}

// historyUpgradeSupported reports whether Piko upgrades history tables on family.
// ClickHouse is left alone, because its history table has always had every column.
//
// Takes family (sqldb_dto.DialectFamily) which is the dialect family.
//
// Returns bool which is true for SQLite, MySQL and the PostgreSQL family.
func historyUpgradeSupported(family sqldb_dto.DialectFamily) bool {
	switch family {
	case sqldb_dto.DialectFamilySQLite, sqldb_dto.DialectFamilyMySQL,
		sqldb_dto.DialectFamilyPostgres, sqldb_dto.DialectFamilyCockroachDB:
		return true
	default:
		return false
	}
}

// missingHistoryColumns lists the upgradable columns absent from existing.
//
// Takes existing (map[string]struct{}) which holds the table's lower-cased columns.
//
// Returns []historyColumn which holds the columns to add, in a fixed order.
func missingHistoryColumns(existing map[string]struct{}) []historyColumn {
	return slices.DeleteFunc(slices.Clone(upgradableHistoryColumns), func(column historyColumn) bool {
		_, present := existing[column.name]
		return present
	})
}
