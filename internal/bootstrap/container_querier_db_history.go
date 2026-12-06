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
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sqldb/sqldb_domain"
	"piko.sh/piko/internal/sqldb/sqldb_dto"
)

const (
	// sharedMigrationHistoryTable is the application's history table, which may also hold
	// rows for Piko's registry and orchestrator migrations.
	sharedMigrationHistoryTable = "piko_migrations"

	// maxSharedMigrationRows caps how many rows of the shared history table are read, so an
	// unexpectedly large table cannot exhaust memory during start-up.
	maxSharedMigrationRows = 100_000

	// sharedMigrationHistoryQuery reads the columns every history table has from the shared
	// table.
	sharedMigrationHistoryQuery = "SELECT version, checksum, dirty FROM " + sharedMigrationHistoryTable
)

var (
	// errNoSharedHistoryLookup is returned when a dialect family has no catalogue query for
	// finding the shared piko_migrations table.
	errNoSharedHistoryLookup = errors.New("no lookup for the shared migration history table")

	// errSharedHistoryTooLarge is returned when the shared history table holds more rows
	// than adoption reads.
	errSharedHistoryTooLarge = errors.New("shared migration history table is too large")

	// sharedHistoryExistsQueries maps each dialect family to a catalogue query that counts
	// the piko_migrations tables an unqualified table name resolves to.
	sharedHistoryExistsQueries = map[sqldb_dto.DialectFamily]string{
		sqldb_dto.DialectFamilySQLite: "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = '" +
			sharedMigrationHistoryTable + "'",
		sqldb_dto.DialectFamilyPostgres: "SELECT COUNT(*) FROM (SELECT to_regclass('" +
			sharedMigrationHistoryTable + "') AS found) AS lookup WHERE found IS NOT NULL",
		sqldb_dto.DialectFamilyCockroachDB: "SELECT COUNT(*) FROM (SELECT to_regclass('" +
			sharedMigrationHistoryTable + "') AS found) AS lookup WHERE found IS NOT NULL",
		sqldb_dto.DialectFamilyMySQL: "SELECT COUNT(*) FROM information_schema.tables " +
			"WHERE table_schema = DATABASE() AND table_name = '" + sharedMigrationHistoryTable + "'",
		sqldb_dto.DialectFamilyClickHouse: "SELECT count() FROM system.tables " +
			"WHERE database = currentDatabase() AND name = '" + sharedMigrationHistoryTable + "'",
	}
)

// sharedMigrationRow is one row of the shared piko_migrations history table.
type sharedMigrationRow struct {
	// checksum is the recorded SHA-256 checksum of the up migration file.
	checksum string

	// version is the migration version.
	version int64

	// dirty is true when the migration did not finish or its row lacks a checksum or a dirty
	// flag.
	dirty bool
}

// adoptSharedMigrationHistory copies the history of one of Piko's own migration sets from
// the shared piko_migrations table into the set's own history table.
//
// When piko_migrations records the set's migrations as applied, an empty own table would
// otherwise make every migration run again, which fails for migrations that are not
// idempotent. The adoption runs only for Piko's reserved databases and only when Piko
// chose the history table itself. It adopts the longest run of the set's migrations, from
// the first, whose shared rows are clean and match the files' checksums, so an
// application migration with the same version number in a shared database is never
// mistaken for one of Piko's. It resumes an adoption that stopped part-way, leaves a
// history that records anything else untouched, and treats versions another replica
// adopted at the same time as adopted.
//
// Takes database (*sql.DB) which is the open database connection.
// Takes name (string) which is the registered database name.
// Takes reg (*DatabaseRegistration) which provides the engine and migration files.
// Takes directory (string) which is the resolved migration directory.
// Takes migrator (sqldb_domain.MigrationService) which records into the new table.
//
// Returns error when either history or the migration files cannot be read, or a version
// cannot be recorded.
func adoptSharedMigrationHistory(
	ctx context.Context,
	database *sql.DB,
	name string,
	reg *DatabaseRegistration,
	directory string,
	migrator sqldb_domain.MigrationService,
) error {
	if name != DatabaseNameRegistry && name != DatabaseNameOrchestrator {
		return nil
	}
	dialect := resolveMigrationDialect(reg)
	if dialect.HistoryTable != "" {
		return nil
	}

	ctx, l := logger_domain.From(ctx, log)
	forcer, ok := migrator.(sqldb_domain.MigrationForcer)
	if !ok {
		l.Warn(ctx, "The migration service cannot record a migration without running it, so "+
			"history in the shared piko_migrations table is not adopted",
			logger_domain.String(logFieldDatabaseName, name))
		return nil
	}

	current, err := migrator.Status(ctx)
	if err != nil {
		return fmt.Errorf("reading migration history: %w", err)
	}
	if len(current) == 0 || !slices.ContainsFunc(current, isPendingMigration) {
		return nil
	}

	versions, err := adoptableSharedVersions(ctx, database, dialect.Family, reg.MigrationFS, directory, current)
	if err != nil {
		return err
	}
	pending, ok := pendingAdoption(current, versions)
	if !ok || len(pending) == 0 {
		return nil
	}

	adopted, err := forceAdoptedVersions(ctx, migrator, forcer, pending)
	if err != nil {
		return err
	}
	if adopted > 0 {
		l.Notice(ctx, "Adopted migration history from the shared piko_migrations table",
			logger_domain.String(logFieldDatabaseName, name),
			logger_domain.Int("adopted_versions", adopted))
	}
	return nil
}

// adoptableSharedVersions returns the versions of the shared history that one of Piko's
// migration sets may adopt.
//
// The versions form the longest run of the set's migrations, from the first, whose shared
// rows are clean and match the files' checksums. Shared rows for later migrations of the
// set that fall outside that run are logged and left alone.
//
// Takes database (*sql.DB) which is the open database connection.
// Takes family (sqldb_dto.DialectFamily) which selects how to look for the shared table.
// Takes fsys (fs.FS) which is the migration filesystem.
// Takes directory (string) which is the resolved migration directory.
// Takes current ([]sqldb_dto.MigrationStatus) which lists the set's migrations in version
// order.
//
// Returns []int64 which holds the adoptable versions in ascending order, or nil when the
// database has no shared table.
// Returns error when the shared table or a migration file cannot be read.
func adoptableSharedVersions(
	ctx context.Context,
	database *sql.DB,
	family sqldb_dto.DialectFamily,
	fsys fs.FS,
	directory string,
	current []sqldb_dto.MigrationStatus,
) ([]int64, error) {
	ctx, l := logger_domain.From(ctx, log)

	exists, err := sharedMigrationHistoryExists(ctx, database, family)
	if err != nil {
		return nil, fmt.Errorf("looking for %s: %w", sharedMigrationHistoryTable, err)
	}
	if !exists {
		l.Internal(ctx, "No shared migration history to adopt")
		return nil, nil
	}

	fileVersions := make([]int64, len(current))
	for index := range current {
		fileVersions[index] = current[index].Version
	}
	rows, err := readSharedMigrationHistory(ctx, database, fileVersions)
	if err != nil {
		return nil, err
	}

	adoptable := make([]int64, 0, len(current))
	var skipped []int64
	contiguous := true
	for index := range current {
		row, found := rows[current[index].Version]
		if !found {
			contiguous = false
			continue
		}
		matches, err := sharedRowMatchesFile(fsys, directory, current[index].Filename, row)
		if err != nil {
			return nil, err
		}
		if matches && contiguous {
			adoptable = append(adoptable, row.version)
			continue
		}
		contiguous = false
		skipped = append(skipped, row.version)
	}

	if len(skipped) > 0 {
		l.Warn(ctx, "Shared migration history rows were not adopted because they are dirty, do not "+
			"match the migration files, or follow a migration the shared history does not record",
			logger_domain.String("skipped_versions", formatVersions(skipped)),
			logger_domain.Int("adoptable_versions", len(adoptable)))
	}
	return adoptable, nil
}

// pendingAdoption returns the adoptable versions the set's own history does not yet
// record.
//
// Adoption continues only while the own history records nothing but a leading part of the
// adoptable versions, so a history written by migrations that ran, or one with a dirty
// migration, is never extended.
//
// Takes current ([]sqldb_dto.MigrationStatus) which lists the set's migrations in version
// order.
// Takes adoptable ([]int64) which holds the adoptable versions in ascending order.
//
// Returns []int64 which holds the versions still to record.
// Returns bool which is false when the own history must be left as it is.
func pendingAdoption(current []sqldb_dto.MigrationStatus, adoptable []int64) ([]int64, bool) {
	recorded := 0
	for index := range current {
		if !current[index].Applied {
			continue
		}
		if current[index].Dirty || recorded >= len(adoptable) || adoptable[recorded] != current[index].Version {
			return nil, false
		}
		recorded++
	}
	return adoptable[recorded:], true
}

// forceAdoptedVersions records each version as applied without running it.
//
// When recording fails because another replica adopted the same history at the same time,
// the history it recorded is kept and the adoption stops without an error.
//
// Takes migrator (sqldb_domain.MigrationService) which reads the own history.
// Takes forcer (sqldb_domain.MigrationForcer) which records the versions.
// Takes versions ([]int64) which holds the versions to record in ascending order.
//
// Returns int which is the number of versions this call recorded.
// Returns error when the context ends or a version cannot be recorded.
func forceAdoptedVersions(
	ctx context.Context,
	migrator sqldb_domain.MigrationService,
	forcer sqldb_domain.MigrationForcer,
	versions []int64,
) (int, error) {
	ctx, l := logger_domain.From(ctx, log)
	for index, version := range versions {
		forceErr := forcer.Force(ctx, version)
		if forceErr == nil {
			continue
		}
		if ctx.Err() != nil {
			return index, fmt.Errorf("recording migration %d: %w", version, context.Cause(ctx))
		}
		adoptedElsewhere, statusErr := recordsVersionOrLater(ctx, migrator, version)
		if statusErr != nil {
			return index, fmt.Errorf("recording migration %d: %w", version, errors.Join(forceErr, statusErr))
		}
		if !adoptedElsewhere {
			return index, fmt.Errorf("recording migration %d: %w", version, forceErr)
		}
		l.Internal(ctx, "Another process adopted the shared migration history at the same time",
			logger_domain.Int64("version", version), logger_domain.Error(forceErr))
		return index, nil
	}
	return len(versions), nil
}

// recordsVersionOrLater reports whether the own history records version or a later one.
//
// Takes migrator (sqldb_domain.MigrationService) which reads the own history.
// Takes version (int64) which is the version to look for.
//
// Returns bool which is true when version or a later version is recorded.
// Returns error when the history cannot be read.
func recordsVersionOrLater(ctx context.Context, migrator sqldb_domain.MigrationService, version int64) (bool, error) {
	current, err := migrator.Status(ctx)
	if err != nil {
		return false, fmt.Errorf("reading migration history: %w", err)
	}
	return slices.ContainsFunc(current, func(status sqldb_dto.MigrationStatus) bool {
		return status.Applied && status.Version >= version
	}), nil
}

// isPendingMigration reports whether a migration has not been applied.
//
// Takes status (sqldb_dto.MigrationStatus) which is the migration to inspect.
//
// Returns bool which is true when the migration is pending.
func isPendingMigration(status sqldb_dto.MigrationStatus) bool {
	return !status.Applied
}

// sharedMigrationHistoryExists reports whether the database has the shared
// piko_migrations table, asking the database's catalogue so that only a missing table
// counts as having nothing to adopt.
//
// Takes database (*sql.DB) which is the open database connection.
// Takes family (sqldb_dto.DialectFamily) which selects the catalogue query.
//
// Returns bool which is true when the table exists.
// Returns error when the family has no catalogue query or the query fails.
func sharedMigrationHistoryExists(ctx context.Context, database *sql.DB, family sqldb_dto.DialectFamily) (bool, error) {
	query, ok := sharedHistoryExistsQueries[family]
	if !ok {
		return false, fmt.Errorf("%w: %q", errNoSharedHistoryLookup, family)
	}
	var count int64
	if err := database.QueryRowContext(ctx, query).Scan(&count); err != nil {
		return false, fmt.Errorf("querying the catalogue: %w", err)
	}
	return count > 0, nil
}

// readSharedMigrationHistory reads the checksum and dirty flag of the given versions'
// rows in the shared piko_migrations table, selecting only columns that every history
// table has.
//
// Takes database (*sql.DB) which is the open database connection.
// Takes versions ([]int64) which limits the rows kept to these versions.
//
// Returns map[int64]sharedMigrationRow which maps each recorded version to its row.
// Returns error when the table cannot be read or holds more than maxSharedMigrationRows
// rows.
func readSharedMigrationHistory(
	ctx context.Context,
	database *sql.DB,
	versions []int64,
) (_ map[int64]sharedMigrationRow, err error) {
	result := make(map[int64]sharedMigrationRow, len(versions))
	if len(versions) == 0 {
		return result, nil
	}

	rows, err := database.QueryContext(ctx, sharedMigrationHistoryQuery)
	if err != nil {
		return nil, fmt.Errorf("querying %s: %w", sharedMigrationHistoryTable, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	wanted := make(map[int64]struct{}, len(versions))
	for _, version := range versions {
		wanted[version] = struct{}{}
	}

	read := 0
	for rows.Next() {
		read++
		if read > maxSharedMigrationRows {
			return nil, fmt.Errorf("%w: more than %d rows in %s",
				errSharedHistoryTooLarge, maxSharedMigrationRows, sharedMigrationHistoryTable)
		}
		var (
			version  int64
			checksum sql.NullString
			dirty    sql.NullBool
		)
		if err := rows.Scan(&version, &checksum, &dirty); err != nil {
			return nil, fmt.Errorf("scanning %s: %w", sharedMigrationHistoryTable, err)
		}
		if _, found := wanted[version]; !found {
			continue
		}
		result[version] = sharedMigrationRow{
			checksum: checksum.String,
			version:  version,
			dirty:    !checksum.Valid || !dirty.Valid || dirty.Bool,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", sharedMigrationHistoryTable, err)
	}
	return result, nil
}

// sharedRowMatchesFile reports whether a clean shared row records the given up migration
// file.
//
// The file matches when the row's checksum is the SHA-256 checksum of its content with a
// leading byte order mark removed and CRLF line endings read as LF, or the checksum of
// its original bytes, the two forms a history may record.
//
// Takes fsys (fs.FS) which is the migration filesystem.
// Takes directory (string) which is the directory within fsys.
// Takes filename (string) which is the up file the migration service reported.
// Takes row (sharedMigrationRow) which is the shared row to compare.
//
// Returns bool which is true when the row is clean and records the file.
// Returns error when the file cannot be read.
func sharedRowMatchesFile(fsys fs.FS, directory, filename string, row sharedMigrationRow) (bool, error) {
	if row.dirty {
		return false, nil
	}
	filePath := path.Join(directory, path.Base(filename))
	raw, err := fs.ReadFile(fsys, filePath)
	if err != nil {
		return false, fmt.Errorf("reading %q: %w", filePath, err)
	}
	if row.checksum == sha256Hex(raw) {
		return true, nil
	}
	content := bytes.TrimPrefix(raw, []byte("\uFEFF"))
	return row.checksum == sha256Hex(bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))), nil
}

// sha256Hex returns the hex-encoded SHA-256 digest of content.
//
// Takes content ([]byte) which is the data to hash.
//
// Returns string which is the hex digest.
func sha256Hex(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

// formatVersions joins migration versions with commas.
//
// Takes versions ([]int64) which holds the versions to join.
//
// Returns string which is the comma-separated list.
func formatVersions(versions []int64) string {
	var builder strings.Builder
	for index, version := range versions {
		if index > 0 {
			builder.WriteByte(',')
		}
		builder.WriteString(strconv.FormatInt(version, 10))
	}
	return builder.String()
}
