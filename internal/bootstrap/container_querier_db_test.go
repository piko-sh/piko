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
	"database/sql"
	"database/sql/driver"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
	orchestrator_querier_postgres "piko.sh/piko/internal/orchestrator/orchestrator_dal/querier_postgres"
	registry_querier_sqlite "piko.sh/piko/internal/registry/registry_dal/querier_sqlite"
	"piko.sh/piko/internal/sqldb/sqldb_domain"
	"piko.sh/piko/internal/sqldb/sqldb_dto"
)

type fakeMigrationService struct {
	sqldb_domain.MigrationService
	upErr   error
	upCalls int
}

func (m *fakeMigrationService) Up(context.Context) (int, error) {
	m.upCalls++
	return 0, m.upErr
}

type fakeSeedService struct{ sqldb_domain.SeedService }

type fakeSQLToolchain struct {
	sqldb_domain.ToolchainPort
	generateErr        error
	migrationErr       error
	result             *sqldb_dto.GenerationResult
	migrator           *fakeMigrationService
	migrationDirectory string
	migrationDialect   sqldb_dto.DialectConfig
	request            sqldb_dto.GenerateRequest
}

func (f *fakeSQLToolchain) Generate(_ context.Context, request sqldb_dto.GenerateRequest) (*sqldb_dto.GenerationResult, error) {
	f.request = request
	return f.result, f.generateErr
}

func (f *fakeSQLToolchain) NewMigrationService(_ *sql.DB, dialect sqldb_dto.DialectConfig, _ fs.FS, directory string, _ sqldb_dto.MigrationServiceConfig) (sqldb_domain.MigrationService, error) {
	f.migrationDialect = dialect
	f.migrationDirectory = directory
	if f.migrationErr != nil {
		return nil, f.migrationErr
	}
	if f.migrator == nil {
		f.migrator = &fakeMigrationService{}
	}
	return f.migrator, nil
}

func (*fakeSQLToolchain) NewSeedService(*sql.DB, sqldb_dto.DialectConfig, fs.FS, string) (sqldb_domain.SeedService, error) {
	return &fakeSeedService{}, nil
}

type fakeSQLEngine struct {
	toolchain   *fakeSQLToolchain
	diagnostics []DatabaseHealthDiagnostic
}

func (*fakeSQLEngine) Dialect() string { return "sqlite" }

func (e *fakeSQLEngine) Toolchain() sqldb_domain.ToolchainPort { return e.toolchain }

func (e *fakeSQLEngine) CheckHealth(context.Context, *sql.DB) []DatabaseHealthDiagnostic {
	return e.diagnostics
}

func newFakeEngine() *fakeSQLEngine {
	return &fakeSQLEngine{toolchain: &fakeSQLToolchain{}}
}

func newQuerierContainer(t *testing.T) *Container {
	t.Helper()

	fakeDriverDB, err := fakeDB()
	require.NoError(t, err)
	require.NoError(t, fakeDriverDB.Close())
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.serverConfig.Paths.BaseDir = new(t.TempDir())
	return c
}

func TestGetDatabaseService_OpensRegisteredDatabasesWithReplicasAndServices(t *testing.T) {
	c := newQuerierContainer(t)
	engine := newFakeEngine()
	engine.diagnostics = []DatabaseHealthDiagnostic{
		{Name: "wal", Value: "on", State: string(healthprobe_dto.StateHealthy)},
		{Name: "cache", Value: "92%", State: string(healthprobe_dto.StateDegraded), Message: "hit ratio low"},
	}
	migrations := fstest.MapFS{"001_init.up.sql": &fstest.MapFile{Data: []byte("SELECT 1;")}}
	c.AddDatabase("main", &DatabaseRegistration{
		DriverName:      fakeDriverName,
		DSN:             "primary",
		MigrationFS:     migrations,
		SeedFS:          migrations,
		MaxOpenConns:    8,
		MaxIdleConns:    4,
		ConnMaxLifetime: time.Minute,
		ConnMaxIdleTime: time.Second,
		EnableOTel:      true,
		EngineConfig:    EngineConfig{Engine: engine},
		Replicas: []Replica{
			{DSN: "replica-a", Weight: 2},
			{DSN: "replica-b", MaxOpenConns: 2, MaxIdleConns: 1, ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Minute},
		},
	})

	service, err := c.GetDatabaseService()
	require.NoError(t, err)

	connection, err := c.GetDatabaseConnection("main")
	require.NoError(t, err)
	assert.Equal(t, 8, connection.Stats().MaxOpenConnections)

	driverName, err := c.GetDatabaseDriver("main")
	require.NoError(t, err)
	assert.Equal(t, fakeDriverName, driverName)

	reader, err := c.GetDatabaseReader("main")
	require.NoError(t, err)
	_, err = reader.ExecContext(context.Background(), "SELECT 1")
	require.NoError(t, err)

	writer, err := c.GetDatabaseWriter("main")
	require.NoError(t, err)
	assert.NotNil(t, writer)

	migrator, err := c.GetQuerierMigrationService("main")
	require.NoError(t, err)
	assert.Same(t, engine.toolchain.migrator, migrator)

	seeder, err := c.GetQuerierSeedService("main")
	require.NoError(t, err)
	assert.NotNil(t, seeder)

	require.NoError(t, c.runMigrationsIfConfigured("main"))
	assert.Equal(t, 1, engine.toolchain.migrator.upCalls)

	readiness := service.Check(context.Background(), healthprobe_dto.CheckTypeReadiness)
	assert.Equal(t, healthprobe_dto.StateDegraded, readiness.State)
	require.Len(t, readiness.Dependencies, 1)
	assert.Len(t, readiness.Dependencies[0].Dependencies, 3)

	liveness := service.Check(context.Background(), healthprobe_dto.CheckTypeLiveness)
	assert.Equal(t, healthprobe_dto.StateHealthy, liveness.State)
	assert.Equal(t, databaseServiceName, service.Name())
}

func TestGetDatabaseService_ReportsMissingServicesForARegisteredDatabase(t *testing.T) {
	c := newQuerierContainer(t)
	database, err := fakeDB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	c.AddDatabase("external", &DatabaseRegistration{DB: database})

	driverName, err := c.GetDatabaseDriver("external")
	require.NoError(t, err)
	assert.Equal(t, "pre-opened", driverName)

	_, err = c.GetQuerierMigrationService("external")
	require.ErrorIs(t, err, ErrNoMigrationFilesystem)
	_, err = c.GetQuerierSeedService("external")
	require.ErrorIs(t, err, ErrNoSeedFilesystem)
	require.NoError(t, c.runMigrationsIfConfigured("external"))

	_, err = c.GetDatabaseDriver("missing")
	require.ErrorIs(t, err, ErrDatabaseNotRegistered)
	err = c.runMigrationsIfConfigured("missing")
	require.ErrorIs(t, err, ErrDatabaseNotRegistered)
}

func TestRunMigrationsIfConfigured_WrapsMigrationFailures(t *testing.T) {
	c := newQuerierContainer(t)
	engine := newFakeEngine()
	engine.toolchain.migrator = &fakeMigrationService{upErr: errors.New("syntax error")}
	c.AddDatabase("main", &DatabaseRegistration{
		DriverName:   fakeDriverName,
		MigrationFS:  fstest.MapFS{},
		EngineConfig: EngineConfig{Engine: engine},
	})

	err := c.runMigrationsIfConfigured("main")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "syntax error")
}

func TestGetDatabaseService_OpensNothingForADatabaseThatOnlyGeneratesCode(t *testing.T) {
	c := newQuerierContainer(t)
	database, err := fakeDB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	c.AddDatabase("analytics", &DatabaseRegistration{QueryFS: fstest.MapFS{}, EngineConfig: EngineConfig{Engine: newFakeEngine()}})
	c.AddDatabase("main", &DatabaseRegistration{DB: database})

	service, err := c.GetDatabaseService()

	require.NoError(t, err)
	assert.Len(t, service.instances, 1)
	_, err = c.GetDatabaseConnection("analytics")
	require.ErrorIs(t, err, ErrDatabaseGeneratesCodeOnly)
	_, err = c.GetDatabaseDriver("analytics")
	require.ErrorIs(t, err, ErrDatabaseGeneratesCodeOnly)
	_, err = c.GetDatabaseReader("analytics")
	require.ErrorIs(t, err, ErrDatabaseGeneratesCodeOnly)
	_, err = c.GetDatabaseWriter("analytics")
	require.ErrorIs(t, err, ErrDatabaseGeneratesCodeOnly)
	_, err = c.GetQuerierMigrationService("analytics")
	require.ErrorIs(t, err, ErrDatabaseGeneratesCodeOnly)
	_, err = c.GetQuerierSeedService("analytics")
	require.ErrorIs(t, err, ErrDatabaseGeneratesCodeOnly)
	_, err = c.GetDatabaseConnection("main")
	require.NoError(t, err)
}

func TestGeneratesCodeOnly(t *testing.T) {
	t.Parallel()

	engine := EngineConfig{Engine: newFakeEngine()}
	queries := fstest.MapFS{}
	testCases := []struct {
		registration *DatabaseRegistration
		name         string
		expected     bool
	}{
		{name: "queries and an engine", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: engine}, expected: true},
		{name: "no queries", registration: &DatabaseRegistration{EngineConfig: engine}, expected: false},
		{name: "no engine", registration: &DatabaseRegistration{QueryFS: queries}, expected: false},
		{name: "a connection string", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: engine, DSN: "file:app.db"}, expected: false},
		{name: "a driver", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: engine, DriverName: fakeDriverName}, expected: false},
		{name: "an engine driver", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: EngineConfig{Engine: newFakeEngine(), DriverName: fakeDriverName}}, expected: false},
		{name: "replicas", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: engine, Replicas: []Replica{{DSN: "replica"}}}, expected: false},
		{name: "migrations", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: engine, MigrationFS: queries}, expected: false},
		{name: "seeds", registration: &DatabaseRegistration{QueryFS: queries, EngineConfig: engine, SeedFS: queries}, expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, generatesCodeOnly(testCase.registration))
		})
	}
}

func TestGetDatabaseService_FailsForInvalidRegistrations(t *testing.T) {
	unreachable := newPingDB(errors.New("refused"))
	t.Cleanup(func() { _ = unreachable.Close() })
	failingToolchain := newFakeEngine()
	failingToolchain.toolchain.migrationErr = errors.New("bad dialect")

	testCases := []struct {
		registration *DatabaseRegistration
		name         string
		wantErr      string
	}{
		{name: "no driver", registration: &DatabaseRegistration{}, wantErr: ErrNoDriverConfigured.Error()},
		{name: "unknown driver", registration: &DatabaseRegistration{DriverName: "piko-missing-driver"}, wantErr: "open"},
		{name: "replica through the engine driver", registration: &DatabaseRegistration{
			EngineConfig: EngineConfig{DriverName: fakeDriverName},
			Replicas:     []Replica{{DSN: "replica"}},
		}},
		{name: "migrations without toolchain", registration: &DatabaseRegistration{DriverName: fakeDriverName, MigrationFS: fstest.MapFS{}}, wantErr: sqldb_domain.ErrNoSQLToolchain.Error()},
		{name: "seeds without toolchain", registration: &DatabaseRegistration{DriverName: fakeDriverName, SeedFS: fstest.MapFS{}}, wantErr: sqldb_domain.ErrNoSQLToolchain.Error()},
		{name: "migration service failure", registration: &DatabaseRegistration{
			DriverName:   fakeDriverName,
			MigrationFS:  fstest.MapFS{},
			EngineConfig: EngineConfig{Engine: failingToolchain},
		}, wantErr: "bad dialect"},
		{name: "pre-opened ping failure", registration: &DatabaseRegistration{DB: unreachable}, wantErr: "refused"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newQuerierContainer(t)
			c.AddDatabase("main", tc.registration)

			_, err := c.GetDatabaseService()

			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)

			_, err = c.GetDatabaseConnection("main")
			require.Error(t, err)
			_, err = c.GetDatabaseReader("main")
			require.Error(t, err)
			_, err = c.GetDatabaseWriter("main")
			require.Error(t, err)
			_, err = c.GetDatabaseDriver("main")
			require.Error(t, err)
			_, err = c.GetQuerierMigrationService("main")
			require.Error(t, err)
			_, err = c.GetQuerierSeedService("main")
			require.Error(t, err)
		})
	}
}

func TestOpenReplicas_FailsWhenAReplicaCannotBeReached(t *testing.T) {
	c := newQuerierContainer(t)

	_, _, err := c.openReplicas(context.Background(), "main", "piko-missing-driver", &DatabaseRegistration{
		Replicas: []Replica{{DSN: "replica"}},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "replica 0 open")
}

func TestOpenReplicas_StopsWhenTheContextIsCancelled(t *testing.T) {
	c := newQuerierContainer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err := c.openReplicas(ctx, "main", fakeDriverName, &DatabaseRegistration{
		Replicas: []Replica{{DSN: "replica"}},
	})

	require.ErrorIs(t, err, context.Canceled)
}

func TestReadinessReportsUnreachableConnections(t *testing.T) {
	t.Parallel()

	down := newPingDB(errors.New("connection refused"))
	t.Cleanup(func() { _ = down.Close() })
	healthy := newPingDB(nil)
	t.Cleanup(func() { _ = healthy.Close() })

	service := &databaseService{instances: map[string]*databaseInstance{
		"main": {db: healthy, replicas: []*sql.DB{down}},
	}}

	status := service.Check(context.Background(), healthprobe_dto.CheckTypeReadiness)

	assert.Equal(t, healthprobe_dto.StateUnhealthy, status.State)
	assert.Equal(t, "one or more databases have issues", status.Message)
}

func TestPoolUtilisationState_ClassifiesUtilisation(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		want  healthprobe_dto.State
		stats sql.DBStats
	}{
		{stats: sql.DBStats{}, want: healthprobe_dto.StateHealthy},
		{stats: sql.DBStats{MaxOpenConnections: 10, InUse: 1}, want: healthprobe_dto.StateHealthy},
		{stats: sql.DBStats{MaxOpenConnections: 10, InUse: 8}, want: healthprobe_dto.StateDegraded},
		{stats: sql.DBStats{MaxOpenConnections: 10, InUse: 10}, want: healthprobe_dto.StateUnhealthy},
	}

	for _, tc := range testCases {
		state, message := poolUtilisationState(tc.stats)

		assert.Equal(t, tc.want, state)
		assert.Equal(t, tc.want == healthprobe_dto.StateHealthy, message == "")
	}
}

func TestDiagnosticStateToProbeState_MapsEngineStates(t *testing.T) {
	t.Parallel()

	assert.Equal(t, healthprobe_dto.StateDegraded, diagnosticStateToProbeState(string(healthprobe_dto.StateDegraded)))
	assert.Equal(t, healthprobe_dto.StateUnhealthy, diagnosticStateToProbeState(string(healthprobe_dto.StateUnhealthy)))
	assert.Equal(t, healthprobe_dto.StateHealthy, diagnosticStateToProbeState("unknown"))
}

func TestResolveDBSystem_MapsDriversToSemanticConventions(t *testing.T) {
	t.Parallel()

	testCases := map[string]*DatabaseRegistration{
		"postgresql": {DriverName: "pgx"},
		"mysql":      {DriverName: "mysql"},
		"sqlite":     {EngineConfig: EngineConfig{Engine: newFakeEngine()}},
		"duckdb":     {EngineConfig: EngineConfig{DriverName: "duckdb"}},
		"custom":     {DriverName: "custom"},
	}

	for want, registration := range testCases {
		assert.Equal(t, want, resolveDBSystem(registration))
	}
}

func TestResolveDriverName_PrefersExplicitNames(t *testing.T) {
	t.Parallel()

	database := &sql.DB{}
	assert.Equal(t, "pgx", resolveDriverName(&DatabaseRegistration{DB: database, EngineConfig: EngineConfig{DriverName: "pgx"}}))
	assert.Equal(t, "pre-opened", resolveDriverName(&DatabaseRegistration{DB: database}))
	assert.Equal(t, "mysql", resolveDriverName(&DatabaseRegistration{DriverName: "mysql"}))
	assert.Equal(t, "duckdb", resolveDriverName(&DatabaseRegistration{EngineConfig: EngineConfig{DriverName: "duckdb"}}))
}

func TestResolveMigrationDialect_PrefersTheEngineDialect(t *testing.T) {
	t.Parallel()

	registration := &DatabaseRegistration{MigrationDialect: sqldb_dto.DialectConfig{}}
	assert.Equal(t, registration.MigrationDialect, resolveMigrationDialect(registration))
}

func TestBuildProject_SQLModeWritesGeneratedQueryCode(t *testing.T) {
	baseDir := newTestProject(t, nil)
	outputDir := filepath.Join(baseDir, "db", "generated")
	engine := newFakeEngine()
	engine.toolchain.result = &sqldb_dto.GenerationResult{
		Files:      []sqldb_dto.GeneratedFile{{Name: "queries.go", Content: []byte("package generated\n")}},
		QueryCount: 3,
	}
	c := newResolvedContainer(t, baseDir, WithDatabase("main", &DatabaseRegistration{
		QueryFS:                  fstest.MapFS{"queries/users.sql": &fstest.MapFile{Data: []byte("SELECT 1;")}},
		GeneratedOutputDirectory: outputDir,
		EngineConfig:             EngineConfig{Engine: engine},
	}), WithDatabase("skipped", &DatabaseRegistration{}))

	err := BuildProject(context.Background(), GenerateModeSQL, c)

	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(outputDir, "queries.go"))
	require.NoError(t, err)
	assert.Equal(t, "package generated\n", string(content))
	assert.Equal(t, "migrations", engine.toolchain.request.MigrationDirectory)
	assert.Equal(t, "queries", engine.toolchain.request.QueryDirectory)
}

func TestBuildProject_SQLModeReportsGenerationFailures(t *testing.T) {
	baseDir := newTestProject(t, nil)
	engine := newFakeEngine()
	engine.toolchain.generateErr = errors.New("parse failure")
	c := newResolvedContainer(t, baseDir, WithDatabase("main", &DatabaseRegistration{
		QueryFS:      fstest.MapFS{},
		EngineConfig: EngineConfig{Engine: engine},
	}))

	err := BuildProject(context.Background(), GenerateModeSQL, c)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse failure")
}

func TestBuildProject_SQLModeStopsOnErrorDiagnostics(t *testing.T) {
	baseDir := newTestProject(t, nil)
	failure := sqldb_dto.SourceError{}
	failure.Filename = "queries/users.sql"
	failure.Message = "unknown column"
	failure.Severity = sqldb_dto.SeverityError
	engine := newFakeEngine()
	engine.toolchain.result = &sqldb_dto.GenerationResult{Diagnostics: []sqldb_dto.SourceError{failure}}
	c := newResolvedContainer(t, baseDir, WithDatabase("main", &DatabaseRegistration{
		QueryFS:      fstest.MapFS{},
		EngineConfig: EngineConfig{Engine: engine},
	}))

	err := BuildProject(context.Background(), GenerateModeSQL, c)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown column")
}

func TestResolveMigrationDirectory(t *testing.T) {
	t.Parallel()

	sqlFile := &fstest.MapFile{Data: []byte("SELECT 1;")}
	testCases := []struct {
		files      fs.FS
		name       string
		configured string
		expected   string
		hasFiles   bool
	}{
		{name: "explicit directory wins", files: fstest.MapFS{"migrations/001_a.up.sql": sqlFile}, configured: "schema", expected: "schema"},
		{name: "parent of a migrations directory", files: fstest.MapFS{"migrations/001_a.up.sql": sqlFile}, expected: "migrations", hasFiles: true},
		{name: "rooted at the migrations directory", files: fstest.MapFS{"001_a.up.sql": sqlFile}, expected: ".", hasFiles: true},
		{name: "empty filesystem", files: fstest.MapFS{}, expected: "."},
		{name: "bundled registry schema", files: registry_querier_sqlite.Migrations, expected: "migrations", hasFiles: true},
		{name: "bundled orchestrator schema", files: orchestrator_querier_postgres.Migrations, expected: "migrations", hasFiles: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			directory := resolveMigrationDirectory(testCase.files, testCase.configured)

			assert.Equal(t, testCase.expected, directory)
			assert.Equal(t, testCase.hasFiles, hasSQLFiles(testCase.files, directory))
		})
	}
}

func TestHasSQLFiles_ReportsADirectoryWithoutMigrations(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{"migrations/001_a.up.sql": &fstest.MapFile{Data: []byte("SELECT 1;")}}

	assert.False(t, hasSQLFiles(files, "."))
	assert.False(t, hasSQLFiles(files, "missing"))
	assert.True(t, hasSQLFiles(files, "migrations"))
}

func TestMigrationDialectFor_GivesPikoMigrationSetsTheirOwnHistoryTables(t *testing.T) {
	t.Parallel()

	postgres := sqldb_dto.DialectConfig{Family: sqldb_dto.DialectFamilyPostgres}
	renamed := postgres
	renamed.HistoryTable = "custom_history"

	testCases := []struct {
		name     string
		database string
		expected string
		dialect  sqldb_dto.DialectConfig
	}{
		{name: "registry", database: DatabaseNameRegistry, dialect: postgres, expected: "piko_registry_migrations"},
		{name: "orchestrator", database: DatabaseNameOrchestrator, dialect: postgres, expected: "piko_orchestrator_migrations"},
		{name: "application keeps the default", database: "primary", dialect: postgres, expected: ""},
		{name: "explicit history table on a reserved name", database: DatabaseNameRegistry, dialect: renamed, expected: "custom_history"},
		{name: "explicit history table on an application database", database: "primary", dialect: renamed, expected: "custom_history"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			registration := &DatabaseRegistration{EngineConfig: EngineConfig{MigrationDialect: testCase.dialect}}

			dialect := migrationDialectFor(testCase.database, registration)

			assert.Equal(t, testCase.expected, dialect.HistoryTable)
			assert.Equal(t, sqldb_dto.DialectFamilyPostgres, dialect.Family)
			assert.Equal(t, testCase.dialect.HistoryTable, registration.EngineConfig.MigrationDialect.HistoryTable)
		})
	}
}

func TestCreateMigrationServiceForInstance_UsesTheBundledSchemaLayoutAndHistoryTable(t *testing.T) {
	t.Parallel()

	engine := newFakeEngine()
	registration := &DatabaseRegistration{
		MigrationFS:  orchestrator_querier_postgres.Migrations,
		EngineConfig: EngineConfig{Engine: engine, MigrationDialect: sqldb_dto.DialectConfig{Family: sqldb_dto.DialectFamilyPostgres}},
	}

	migrator, err := (&Container{}).createMigrationServiceForInstance(t.Context(), nil, DatabaseNameOrchestrator, registration)

	require.NoError(t, err)
	assert.NotNil(t, migrator)
	assert.Equal(t, "migrations", engine.toolchain.migrationDirectory)
	assert.Equal(t, "piko_orchestrator_migrations", engine.toolchain.migrationDialect.HistoryTable)
}

const (
	querierTestDriverName = "bootstrap-querier-test"
	querierTestHealthyDSN = "healthy"
	querierTestFailingDSN = "unreachable"
)

var (
	registerQuerierTestDriver = sync.OnceFunc(func() {
		sql.Register(querierTestDriverName, querierTestDriver{})
	})
)

type querierTestDriver struct{}

func (querierTestDriver) Open(dsn string) (driver.Conn, error) {
	if dsn == querierTestFailingDSN {
		return pingConn{pingErr: errors.New("connection refused")}, nil
	}
	return pingConn{}, nil
}

type querierTestMigrationService struct {
	sqldb_domain.MigrationService
	upErr   error
	applied int
}

func (m *querierTestMigrationService) Up(context.Context) (int, error) {
	if m.upErr != nil {
		return 0, m.upErr
	}
	m.applied++
	return 1, nil
}

type querierTestSeedService struct{ sqldb_domain.SeedService }

type querierTestToolchain struct {
	sqldb_domain.ToolchainPort
	migrator     *querierTestMigrationService
	migrationErr error
	seedErr      error
}

func (t *querierTestToolchain) NewMigrationService(*sql.DB, sqldb_dto.DialectConfig, fs.FS, string, sqldb_dto.MigrationServiceConfig) (sqldb_domain.MigrationService, error) {
	if t.migrationErr != nil {
		return nil, t.migrationErr
	}
	return t.migrator, nil
}

func (t *querierTestToolchain) NewSeedService(*sql.DB, sqldb_dto.DialectConfig, fs.FS, string) (sqldb_domain.SeedService, error) {
	if t.seedErr != nil {
		return nil, t.seedErr
	}
	return &querierTestSeedService{}, nil
}

type querierTestEngine struct {
	toolchain   *querierTestToolchain
	dialect     string
	diagnostics []DatabaseHealthDiagnostic
}

func (e *querierTestEngine) Dialect() string { return e.dialect }

func (e *querierTestEngine) Toolchain() sqldb_domain.ToolchainPort { return e.toolchain }

func (e *querierTestEngine) CheckHealth(context.Context, *sql.DB) []DatabaseHealthDiagnostic {
	return e.diagnostics
}

func newQuerierTestRegistration(t *testing.T) *DatabaseRegistration {
	t.Helper()
	registerQuerierTestDriver()
	return &DatabaseRegistration{DriverName: querierTestDriverName, DSN: querierTestHealthyDSN}
}

func TestGetDatabaseService_EmptyWithoutRegistrations(t *testing.T) {
	c := newShutdownScopedContainer(t)

	service, err := c.GetDatabaseService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.Empty(t, service.instances)
	assert.Equal(t, databaseServiceName, service.Name())
}

func TestGetDatabaseService_OpensRegisteredDatabases(t *testing.T) {
	c := newShutdownScopedContainer(t)
	migrator := &querierTestMigrationService{}
	registration := newQuerierTestRegistration(t)
	registration.MaxOpenConns = 4
	registration.MaxIdleConns = 2
	registration.ConnMaxLifetime = time.Minute
	registration.ConnMaxIdleTime = time.Second
	registration.EnableOTel = true
	registration.MigrationFS = fstest.MapFS{}
	registration.SeedFS = fstest.MapFS{}
	registration.EngineConfig = EngineConfig{Engine: &querierTestEngine{
		dialect:   "sqlite",
		toolchain: &querierTestToolchain{migrator: migrator},
	}}
	registration.Replicas = []Replica{
		{DSN: querierTestHealthyDSN, Weight: 2, MaxOpenConns: 3, MaxIdleConns: 1, ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Second},
		{DSN: querierTestHealthyDSN},
	}
	c.AddDatabase("main", registration)

	connection, err := c.GetDatabaseConnection("main")
	require.NoError(t, err)
	assert.NotNil(t, connection)

	driverName, err := c.GetDatabaseDriver("main")
	require.NoError(t, err)
	assert.Equal(t, querierTestDriverName, driverName)

	reader, err := c.GetDatabaseReader("main")
	require.NoError(t, err)
	assert.NotNil(t, reader)

	writer, err := c.GetDatabaseWriter("main")
	require.NoError(t, err)
	assert.NotNil(t, writer)

	migrationService, err := c.GetQuerierMigrationService("main")
	require.NoError(t, err)
	assert.Same(t, migrator, migrationService)

	seedService, err := c.GetQuerierSeedService("main")
	require.NoError(t, err)
	assert.NotNil(t, seedService)

	require.NoError(t, c.runMigrationsIfConfigured("main"))
	assert.Equal(t, 1, migrator.applied)

	service, err := c.GetDatabaseService()
	require.NoError(t, err)
	instance := service.instances["main"]
	require.Len(t, instance.replicas, 2)
	observedReader, ok := instance.reader.(*otelDBTX)
	require.True(t, ok)
	balancer, ok := observedReader.inner.(*replicaBalancer)
	require.True(t, ok)
	assert.Len(t, balancer.pool, 3)
}

func TestGetDatabaseService_LookupsFailForUnknownDatabase(t *testing.T) {
	c := newShutdownScopedContainer(t)

	_, connectionErr := c.GetDatabaseConnection("missing")
	_, driverErr := c.GetDatabaseDriver("missing")
	_, readerErr := c.GetDatabaseReader("missing")
	_, writerErr := c.GetDatabaseWriter("missing")
	_, migrationErr := c.GetQuerierMigrationService("missing")
	_, seedErr := c.GetQuerierSeedService("missing")

	for _, err := range []error{connectionErr, driverErr, readerErr, writerErr, migrationErr, seedErr} {
		assert.ErrorIs(t, err, ErrDatabaseNotRegistered)
	}
	require.Error(t, c.runMigrationsIfConfigured("missing"))
}

func TestGetDatabaseService_LookupsFailWhenServiceFails(t *testing.T) {
	c := newShutdownScopedContainer(t)
	serviceErr := errors.New("service unavailable")
	c.querierDBOnce.Do(func() {})
	c.querierDBErr = serviceErr

	_, connectionErr := c.GetDatabaseConnection("main")
	_, driverErr := c.GetDatabaseDriver("main")
	_, readerErr := c.GetDatabaseReader("main")
	_, writerErr := c.GetDatabaseWriter("main")
	_, migrationErr := c.GetQuerierMigrationService("main")
	_, seedErr := c.GetQuerierSeedService("main")

	for _, err := range []error{connectionErr, driverErr, readerErr, writerErr, migrationErr, seedErr} {
		assert.ErrorIs(t, err, serviceErr)
	}
}

func TestGetDatabaseService_ReportsMissingFilesystems(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddDatabase("main", newQuerierTestRegistration(t))

	_, migrationErr := c.GetQuerierMigrationService("main")
	_, seedErr := c.GetQuerierSeedService("main")

	require.ErrorIs(t, migrationErr, ErrNoMigrationFilesystem)
	require.ErrorIs(t, seedErr, ErrNoSeedFilesystem)
	assert.NoError(t, c.runMigrationsIfConfigured("main"))
}

func TestRunMigrationsIfConfigured_ReportsMigrationFailure(t *testing.T) {
	c := newShutdownScopedContainer(t)
	upErr := errors.New("bad migration")
	registration := newQuerierTestRegistration(t)
	registration.MigrationFS = fstest.MapFS{}
	registration.EngineConfig = EngineConfig{Engine: &querierTestEngine{
		toolchain: &querierTestToolchain{migrator: &querierTestMigrationService{upErr: upErr}},
	}}
	c.AddDatabase("main", registration)

	err := c.runMigrationsIfConfigured("main")

	require.ErrorIs(t, err, upErr)
}

func TestGetDatabaseService_UsesPreOpenedConnection(t *testing.T) {
	c := newShutdownScopedContainer(t)
	database := newPingDB(nil)
	t.Cleanup(func() { _ = database.Close() })
	c.AddDatabase("external", &DatabaseRegistration{DB: database, EngineConfig: EngineConfig{DriverName: "pgx"}})

	connection, err := c.GetDatabaseConnection("external")
	require.NoError(t, err)
	assert.Same(t, database, connection)

	driverName, err := c.GetDatabaseDriver("external")
	require.NoError(t, err)
	assert.Equal(t, "pgx", driverName)
	assert.True(t, isPostgresDriver(driverName))
}

func TestGetDatabaseService_FailsToOpenDatabase(t *testing.T) {
	registerQuerierTestDriver()
	toolchainErr := errors.New("toolchain failed")
	unreachablePreOpened := newPingDB(errors.New("down"))
	t.Cleanup(func() { _ = unreachablePreOpened.Close() })

	testCases := []struct {
		registration *DatabaseRegistration
		name         string
		wantIs       error
		wantErr      string
	}{
		{name: "no driver configured", registration: &DatabaseRegistration{DSN: "x"}, wantIs: ErrNoDriverConfigured},
		{name: "unknown driver", registration: &DatabaseRegistration{DriverName: "no-such-driver"}, wantErr: "open:"},
		{name: "primary ping fails", registration: &DatabaseRegistration{DriverName: querierTestDriverName, DSN: querierTestFailingDSN}, wantErr: "ping:"},
		{name: "pre-opened ping fails", registration: &DatabaseRegistration{DB: unreachablePreOpened}, wantErr: "ping pre-opened connection"},
		{
			name: "replica ping fails",
			registration: &DatabaseRegistration{
				DriverName: querierTestDriverName,
				DSN:        querierTestHealthyDSN,
				Replicas:   []Replica{{DSN: querierTestHealthyDSN}, {DSN: querierTestFailingDSN}},
			},
			wantErr: "replica 1 ping",
		},
		{
			name:         "migrations without an engine",
			registration: &DatabaseRegistration{DriverName: querierTestDriverName, MigrationFS: fstest.MapFS{}},
			wantIs:       sqldb_domain.ErrNoSQLToolchain,
		},
		{
			name: "migration service creation fails",
			registration: &DatabaseRegistration{
				DriverName:   querierTestDriverName,
				MigrationFS:  fstest.MapFS{},
				EngineConfig: EngineConfig{Engine: &querierTestEngine{toolchain: &querierTestToolchain{migrationErr: toolchainErr}}},
			},
			wantIs: toolchainErr,
		},
		{
			name:         "seeds without an engine",
			registration: &DatabaseRegistration{DriverName: querierTestDriverName, SeedFS: fstest.MapFS{}},
			wantIs:       sqldb_domain.ErrNoSQLToolchain,
		},
		{
			name: "seed service creation fails",
			registration: &DatabaseRegistration{
				DriverName:   querierTestDriverName,
				SeedFS:       fstest.MapFS{},
				EngineConfig: EngineConfig{Engine: &querierTestEngine{toolchain: &querierTestToolchain{seedErr: toolchainErr}}},
			},
			wantIs: toolchainErr,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.AddDatabase("broken", tc.registration)

			service, err := c.GetDatabaseService()

			require.Error(t, err)
			assert.Nil(t, service)
			if tc.wantIs != nil {
				require.ErrorIs(t, err, tc.wantIs)
			}
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestGetDatabaseService_KeepsPreOpenedConnectionOpenWhenReplicasFail(t *testing.T) {
	c := newShutdownScopedContainer(t)
	database := newPingDB(nil)
	t.Cleanup(func() { _ = database.Close() })
	c.AddDatabase("external", &DatabaseRegistration{DB: database, Replicas: []Replica{{DSN: "x"}}})

	service, err := c.GetDatabaseService()

	require.ErrorContains(t, err, "replica 0 open")
	assert.Nil(t, service)
	assert.NoError(t, database.PingContext(t.Context()))
}

func TestGetDatabaseService_StopsWhenContextCancelled(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddDatabase("main", newQuerierTestRegistration(t))
	c.GetAppContext()
	c.appCancel(errors.New("stopping"))

	service, err := c.GetDatabaseService()

	require.Error(t, err)
	assert.Nil(t, service)
}

func TestCloseAllInstances_SkipsExternallyOwnedConnections(t *testing.T) {
	t.Parallel()

	owned := newPingDB(nil)
	external := newPingDB(nil)
	t.Cleanup(func() { _ = external.Close() })
	replica := newPingDB(nil)

	closeAllInstances(t.Context(), map[string]*databaseInstance{
		"owned":    {db: owned, replicas: []*sql.DB{replica}},
		"external": {db: external, externallyOwned: true},
	})

	require.ErrorContains(t, owned.PingContext(t.Context()), "database is closed")
	require.ErrorContains(t, replica.PingContext(t.Context()), "database is closed")
	assert.NoError(t, external.PingContext(t.Context()))
}

func TestReplicaBalancer_RoundRobinsAcrossPool(t *testing.T) {
	t.Parallel()

	first := &stubDBTXCalls{}
	second := &stubDBTXCalls{}
	balancer := &replicaBalancer{pool: []DBTX{first, second}}

	_, _ = balancer.ExecContext(t.Context(), "UPDATE")
	_, _ = balancer.QueryContext(t.Context(), "SELECT")
	_ = balancer.QueryRowContext(t.Context(), "SELECT")

	assert.Equal(t, 2, first.calls)
	assert.Equal(t, 1, second.calls)
}

type stubDBTXCalls struct{ calls int }

func (s *stubDBTXCalls) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	s.calls++
	return nil, nil
}

func (s *stubDBTXCalls) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	s.calls++
	return nil, nil
}

func (s *stubDBTXCalls) QueryRowContext(context.Context, string, ...any) *sql.Row {
	s.calls++
	return nil
}

func TestDatabaseServiceCheck_Readiness(t *testing.T) {
	t.Parallel()

	healthy := newPingDB(nil)
	t.Cleanup(func() { _ = healthy.Close() })
	down := newPingDB(errors.New("connection refused"))
	t.Cleanup(func() { _ = down.Close() })

	testCases := []struct {
		instances map[string]*databaseInstance
		name      string
		wantState healthprobe_dto.State
	}{
		{
			name:      "healthy primary",
			instances: map[string]*databaseInstance{"main": {db: healthy}},
			wantState: healthprobe_dto.StateHealthy,
		},
		{
			name: "engine diagnostics degrade the database",
			instances: map[string]*databaseInstance{"main": {db: healthy, engineHealthChecker: &querierTestEngine{diagnostics: []DatabaseHealthDiagnostic{
				{Name: "replication", Value: "lagging", State: string(healthprobe_dto.StateDegraded), Message: "replica lag"},
				{Name: "vacuum", Value: "ok", State: "unknown"},
			}}}},
			wantState: healthprobe_dto.StateDegraded,
		},
		{
			name: "engine diagnostics mark the database unhealthy",
			instances: map[string]*databaseInstance{"main": {db: healthy, engineHealthChecker: &querierTestEngine{diagnostics: []DatabaseHealthDiagnostic{
				{Name: "disk", Value: "full", State: string(healthprobe_dto.StateUnhealthy)},
			}}}},
			wantState: healthprobe_dto.StateUnhealthy,
		},
		{
			name:      "unreachable replica",
			instances: map[string]*databaseInstance{"main": {db: healthy, replicas: []*sql.DB{down}}, "other": {db: healthy}},
			wantState: healthprobe_dto.StateUnhealthy,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			service := &databaseService{instances: tc.instances}

			status := service.Check(t.Context(), healthprobe_dto.CheckTypeReadiness)

			assert.Equal(t, tc.wantState, status.State)
			assert.Len(t, status.Dependencies, len(tc.instances))
		})
	}
}

func TestDatabaseServiceCheck_LivenessCancelled(t *testing.T) {
	t.Parallel()

	healthy := newPingDB(nil)
	t.Cleanup(func() { _ = healthy.Close() })
	service := &databaseService{instances: map[string]*databaseInstance{"main": {db: healthy}}}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("liveness check abandoned"))

	status := service.Check(ctx, healthprobe_dto.CheckTypeLiveness)

	assert.Equal(t, healthprobe_dto.StateUnhealthy, status.State)
	assert.Contains(t, status.Message, "liveness check cancelled")
}

func TestPoolUtilisationState(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		want  healthprobe_dto.State
		stats sql.DBStats
	}{
		{name: "unbounded pool", stats: sql.DBStats{InUse: 50}, want: healthprobe_dto.StateHealthy},
		{name: "lightly used", stats: sql.DBStats{MaxOpenConnections: 10, InUse: 2}, want: healthprobe_dto.StateHealthy},
		{name: "busy", stats: sql.DBStats{MaxOpenConnections: 10, InUse: 8}, want: healthprobe_dto.StateDegraded},
		{name: "saturated", stats: sql.DBStats{MaxOpenConnections: 10, InUse: 10}, want: healthprobe_dto.StateUnhealthy},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			state, message := poolUtilisationState(tc.stats)

			assert.Equal(t, tc.want, state)
			assert.Equal(t, tc.want == healthprobe_dto.StateHealthy, message == "")
		})
	}
}

func TestBuildPoolStatus_IncludesUtilisationWarning(t *testing.T) {
	t.Parallel()

	database := newPingDB(nil)
	t.Cleanup(func() { _ = database.Close() })
	database.SetMaxOpenConns(1)
	connection, err := database.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })

	status := buildPoolStatus(database)

	assert.Equal(t, healthprobe_dto.StateUnhealthy, status.State)
	assert.Contains(t, status.Message, "utilised")
}

func TestResolveDriverName(t *testing.T) {
	t.Parallel()

	preOpened := newPingDB(nil)
	t.Cleanup(func() { _ = preOpened.Close() })

	testCases := []struct {
		registration *DatabaseRegistration
		name         string
		want         string
	}{
		{name: "pre-opened without a driver", registration: &DatabaseRegistration{DB: preOpened}, want: "pre-opened"},
		{name: "pre-opened with an engine driver", registration: &DatabaseRegistration{DB: preOpened, EngineConfig: EngineConfig{DriverName: "pgx"}}, want: "pgx"},
		{name: "explicit driver", registration: &DatabaseRegistration{DriverName: "sqlite"}, want: "sqlite"},
		{name: "engine driver", registration: &DatabaseRegistration{EngineConfig: EngineConfig{DriverName: "duckdb"}}, want: "duckdb"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, resolveDriverName(tc.registration))
		})
	}
}

func TestResolveMigrationDialect_PrefersEngineDialect(t *testing.T) {
	t.Parallel()

	engineDialect := sqldb_dto.DialectConfig{Family: "postgres", HistoryTable: "engine_migrations"}
	registrationDialect := sqldb_dto.DialectConfig{HistoryTable: "registration_migrations"}

	assert.Equal(t, registrationDialect, resolveMigrationDialect(&DatabaseRegistration{MigrationDialect: registrationDialect}))
	assert.Equal(t, engineDialect, resolveMigrationDialect(&DatabaseRegistration{
		MigrationDialect: registrationDialect,
		EngineConfig:     EngineConfig{MigrationDialect: engineDialect},
	}))
}
