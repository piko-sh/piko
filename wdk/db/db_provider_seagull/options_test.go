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

package db_provider_seagull_test

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"seagull.sh/seagull/sdk/dialect/dialect_registry"
	"seagull.sh/seagull/sdk/emit"
	"seagull.sh/seagull/sdk/migrate"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"
	"piko.sh/piko/wdk/db/db_provider_seagull"
)

var (
	errUnavailable = errors.New("unavailable")
)

type recordingEmitter struct {
	queries []string
}

func (e *recordingEmitter) Emit(_ context.Context, request *emit.Request) ([]emit.GeneratedFile, error) {
	for _, query := range request.Queries {
		e.queries = append(e.queries, query.Name)
	}
	return []emit.GeneratedFile{{Name: "client.go", Content: []byte(request.Style.Header + "\n\npackage " + request.Package + "\n")}}, nil
}

type memoryExecutor struct {
	migrations map[int64]migrate.AppliedMigration
	seeds      map[int64]migrate.AppliedSeed
	settings   []db.DialectConfig
	ran        []string
	mu         sync.Mutex
}

func newMemoryExecutor() *memoryExecutor {
	return &memoryExecutor{migrations: map[int64]migrate.AppliedMigration{}, seeds: map[int64]migrate.AppliedSeed{}, settings: nil, ran: nil, mu: sync.Mutex{}}
}

func (*memoryExecutor) EnsureMigrationTable(context.Context) error { return nil }

func (*memoryExecutor) AcquireLock(context.Context) error { return nil }

func (*memoryExecutor) TryAcquireLock(context.Context) error { return nil }

func (*memoryExecutor) ReleaseLock(context.Context) error { return nil }

func (e *memoryExecutor) AppliedVersions(context.Context) ([]migrate.AppliedMigration, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	applied := slices.Collect(maps.Values(e.migrations))
	slices.SortFunc(applied, func(left, right migrate.AppliedMigration) int { return cmp.Compare(left.Version, right.Version) })
	return applied, nil
}

func (e *memoryExecutor) ExecuteMigration(_ context.Context, migration migrate.MigrationRecord, direction migrate.MigrationDirection, _ bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ran = append(e.ran, string(migration.Content))
	if direction == migrate.MigrationDirectionDown {
		delete(e.migrations, migration.Version)
		return nil
	}
	applied := migrate.AppliedMigration{}
	applied.Version = migration.Version
	applied.Name = migration.Name
	applied.Checksum = migration.Checksum
	applied.DownChecksum = migration.DownChecksum
	e.migrations[migration.Version] = applied
	return nil
}

func (*memoryExecutor) EnsureSeedTable(context.Context) error { return nil }

func (*memoryExecutor) AcquireSeedLock(context.Context) error { return nil }

func (*memoryExecutor) ReleaseSeedLock(context.Context) error { return nil }

func (e *memoryExecutor) AppliedSeeds(context.Context) ([]migrate.AppliedSeed, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Collect(maps.Values(e.seeds)), nil
}

func (e *memoryExecutor) ExecuteSeed(_ context.Context, seed migrate.SeedRecord) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ran = append(e.ran, string(seed.Content))
	e.seeds[seed.Version] = migrate.AppliedSeed{Name: seed.Name, Checksum: seed.Checksum, Version: seed.Version}
	return nil
}

func (e *memoryExecutor) ClearSeedHistory(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	clear(e.seeds)
	return nil
}

func (e *memoryExecutor) migrationFactory(settings db.DialectConfig) (migrate.ExecutorPort, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.settings = append(e.settings, settings)
	return e, nil
}

func (e *memoryExecutor) seedFactory(settings db.DialectConfig) (migrate.SeedExecutorPort, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.settings = append(e.settings, settings)
	return e, nil
}

func project() fstest.MapFS {
	return fstest.MapFS{
		"migrations/001_users.up.sql":   {Data: []byte("CREATE TABLE users (id INTEGER NOT NULL PRIMARY KEY, name TEXT NOT NULL);\n")},
		"migrations/001_users.down.sql": {Data: []byte("DROP TABLE users;\n")},
		"queries/users.sql":             {Data: []byte("-- piko.query(ListUsers, many)\nSELECT id, name FROM users;\n")},
		"seeds/001_users.sql":           {Data: []byte("INSERT INTO users (id, name) VALUES (1, 'Ada');\n")},
	}
}

func customEngine(t *testing.T, options ...db_provider_seagull.Option) db.EngineConfig {
	t.Helper()
	chosen, err := dialect_registry.New("sqlite", dialect_registry.Options{})
	require.NoError(t, err)
	return db_provider_seagull.NewEngine(chosen, "", db.DialectConfig{}, options...)
}

func TestAnInstalledEmitterGeneratesForEveryDriver(t *testing.T) {
	t.Parallel()

	for _, driver := range []db.GeneratedDriver{db.DriverDatabaseSQL, db.DriverPgx, db.GeneratedDriver(99)} {
		emitter := &recordingEmitter{queries: nil}
		engine := customEngine(t, db_provider_seagull.WithEmitter(emitter), nil)

		result, err := db.Generate(t.Context(), engine, db.GenerateRequest{
			Files: project(), PackageName: "store", MigrationDirectory: "migrations", QueryDirectory: "queries",
			TypeOverrides: nil, CustomFunctions: nil, Driver: driver,
		})

		require.NoError(t, err)
		require.Len(t, result.Files, 1)
		assert.Equal(t, "client.go", result.Files[0].Name)
		assert.Equal(t, []string{"ListUsers"}, emitter.queries)
	}
}

func TestPikoGeneratesSQLForARegistrationWithoutAConnection(t *testing.T) {
	directory := t.TempDir()
	output := filepath.Join(directory, "store")
	emitter := &recordingEmitter{queries: nil}
	server := piko.New(
		piko.WithBaseDir(directory),
		piko.WithDatabase("analytics", &db.DatabaseRegistration{
			QueryFS:                  project(),
			GeneratedOutputDirectory: output,
			GeneratedPackageName:     "store",
			EngineConfig:             customEngine(t, db_provider_seagull.WithEmitter(emitter)),
		}),
	)

	require.NoError(t, server.Generate(t.Context(), piko.GenerateModeSQL))

	generated, err := os.ReadFile(filepath.Join(output, "client.go"))
	require.NoError(t, err)
	assert.Equal(t, "// Code generated by Piko. DO NOT EDIT.\n\npackage store\n", string(generated))
	assert.Equal(t, []string{"ListUsers"}, emitter.queries)
}

func TestMigrationsAndSeedsRunOnAnInstalledExecutorWithoutADatabase(t *testing.T) {
	t.Parallel()

	executor := newMemoryExecutor()
	engine := customEngine(t,
		db_provider_seagull.WithMigrationExecutor(executor.migrationFactory),
		db_provider_seagull.WithSeedExecutor(executor.seedFactory),
	)

	migrator, err := db.NewMigrator(engine, nil, project(), "migrations")
	require.NoError(t, err)
	applied, err := migrator.Up(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, applied)
	status, err := migrator.Status(t.Context())
	require.NoError(t, err)
	require.Len(t, status, 1)
	assert.True(t, status[0].Applied)
	reverted, err := migrator.Down(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, 1, reverted)

	seeder, err := db.NewSeeder(engine, nil, project(), "seeds")
	require.NoError(t, err)
	seeded, err := seeder.Apply(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, seeded)

	assert.Len(t, executor.ran, 3)
	assert.Len(t, executor.settings, 2)
}

func TestAnExecutorThatCannotBeBuiltFailsTheService(t *testing.T) {
	t.Parallel()

	engine := customEngine(t,
		db_provider_seagull.WithMigrationExecutor(func(db.DialectConfig) (migrate.ExecutorPort, error) { return nil, errUnavailable }),
		db_provider_seagull.WithSeedExecutor(func(db.DialectConfig) (migrate.SeedExecutorPort, error) { return nil, errUnavailable }),
	)

	_, migratorErr := db.NewMigrator(engine, nil, project(), "migrations")
	_, seederErr := db.NewSeeder(engine, nil, project(), "seeds")

	require.ErrorIs(t, migratorErr, errUnavailable)
	require.ErrorIs(t, seederErr, errUnavailable)
}

func TestAnExecutorSeagullRefusesFailsTheService(t *testing.T) {
	t.Parallel()

	engine := customEngine(t,
		db_provider_seagull.WithMigrationExecutor(func(db.DialectConfig) (migrate.ExecutorPort, error) { return nil, nil }),
		db_provider_seagull.WithSeedExecutor(func(db.DialectConfig) (migrate.SeedExecutorPort, error) { return nil, nil }),
	)

	_, migratorErr := db.NewMigrator(engine, nil, project(), "migrations")
	_, seederErr := db.NewSeeder(engine, nil, project(), "seeds")

	require.Error(t, migratorErr)
	require.Error(t, seederErr)
}

func TestADatabaseSQLBackendStillNeedsADatabase(t *testing.T) {
	t.Parallel()

	chosen, err := dialect_registry.New("sqlite", dialect_registry.Options{})
	require.NoError(t, err)
	engine := db_provider_seagull.NewEngine(chosen, "sqlite", db.SQLiteDialect())

	_, migratorErr := db.NewMigrator(engine, nil, project(), "migrations")
	_, seederErr := db.NewSeeder(engine, nil, project(), "seeds")

	require.Error(t, migratorErr)
	require.Error(t, seederErr)
}

type panickingExecutor struct {
	*memoryExecutor
}

func (panickingExecutor) AppliedVersions(context.Context) ([]migrate.AppliedMigration, error) {
	panic("history unavailable")
}

func (panickingExecutor) AppliedSeeds(context.Context) ([]migrate.AppliedSeed, error) {
	panic("history unavailable")
}

type panickingEmitter struct{}

func (panickingEmitter) Emit(context.Context, *emit.Request) ([]emit.GeneratedFile, error) {
	panic("emitter broke")
}

func TestAPanickingFactoryFailsTheService(t *testing.T) {
	t.Parallel()

	engine := customEngine(t,
		db_provider_seagull.WithMigrationExecutor(func(db.DialectConfig) (migrate.ExecutorPort, error) { panic("no client") }),
		db_provider_seagull.WithSeedExecutor(func(db.DialectConfig) (migrate.SeedExecutorPort, error) { panic("no client") }),
	)

	_, migratorErr := db.NewMigrator(engine, nil, project(), "migrations")
	_, seederErr := db.NewSeeder(engine, nil, project(), "seeds")

	require.ErrorContains(t, migratorErr, "no client")
	require.ErrorContains(t, seederErr, "no client")
}

func TestAPanickingExecutorFailsTheRun(t *testing.T) {
	t.Parallel()

	executor := panickingExecutor{memoryExecutor: newMemoryExecutor()}
	engine := customEngine(t,
		db_provider_seagull.WithMigrationExecutor(func(db.DialectConfig) (migrate.ExecutorPort, error) { return executor, nil }),
		db_provider_seagull.WithSeedExecutor(func(db.DialectConfig) (migrate.SeedExecutorPort, error) { return executor, nil }),
	)
	migrator, err := db.NewMigrator(engine, nil, project(), "migrations")
	require.NoError(t, err)
	seeder, err := db.NewSeeder(engine, nil, project(), "seeds")
	require.NoError(t, err)

	_, upErr := migrator.Up(t.Context())
	_, downErr := migrator.Down(t.Context(), 1)
	_, upToErr := migrator.UpTo(t.Context(), 1)
	_, downToErr := migrator.DownTo(t.Context(), 0)
	_, statusErr := migrator.Status(t.Context())
	forcer, isForcer := migrator.(interface {
		Force(ctx context.Context, version int64) error
	})
	require.True(t, isForcer)
	forceErr := forcer.Force(t.Context(), 1)
	validateErr := migrator.Validate(t.Context())
	_, applyErr := seeder.Apply(t.Context())
	_, seedStatusErr := seeder.Status(t.Context())
	_, reseedErr := seeder.Reseed(t.Context())

	require.Error(t, forceErr)
	for _, err := range []error{upErr, downErr, upToErr, downToErr, statusErr, validateErr, applyErr, seedStatusErr, reseedErr} {
		require.ErrorContains(t, err, "history unavailable")
	}
}

func TestAPanickingEmitterFailsTheGeneration(t *testing.T) {
	t.Parallel()

	engine := customEngine(t, db_provider_seagull.WithEmitter(panickingEmitter{}))

	_, err := db.Generate(t.Context(), engine, db.GenerateRequest{
		Files: project(), PackageName: "store", MigrationDirectory: "migrations", QueryDirectory: "queries",
		TypeOverrides: nil, CustomFunctions: nil, Driver: db.DriverDatabaseSQL,
	})

	require.ErrorContains(t, err, "emitter broke")
}

func TestANilEmitterKeepsTheBuiltinEmitter(t *testing.T) {
	t.Parallel()

	engine := customEngine(t, db_provider_seagull.WithEmitter(nil))

	result, err := db.Generate(t.Context(), engine, db.GenerateRequest{
		Files: project(), PackageName: "store", MigrationDirectory: "migrations", QueryDirectory: "queries",
		TypeOverrides: nil, CustomFunctions: nil, Driver: db.DriverDatabaseSQL,
	})

	require.NoError(t, err)
	assert.NotEmpty(t, result.Files)
}
