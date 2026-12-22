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
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/sqldb/sqldb_domain"
	"piko.sh/piko/internal/sqldb/sqldb_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// DatabaseNameRegistry is the reserved database name for piko's internal registry
	// subsystem. When a database with this name is registered via WithDatabase, the
	// framework uses the querier-based DAL adapter instead of the default otter in-memory
	// backend for the registry.
	DatabaseNameRegistry = "piko_registry"

	// DatabaseNameOrchestrator is the reserved database name for piko's internal
	// orchestrator subsystem. When a database with this name is registered via WithDatabase,
	// the framework uses the querier-based DAL adapter instead of the default otter
	// in-memory backend for the orchestrator.
	DatabaseNameOrchestrator = "piko_orchestrator"

	// databaseServiceName defines the health probe name for the database service.
	databaseServiceName = "DatabaseService"

	// logFieldDatabaseName defines the structured log field key for database names.
	logFieldDatabaseName = "database"

	// errorFormatDatabaseLookup defines the format string for database lookup errors.
	errorFormatDatabaseLookup = "database %q: %w"

	// poolUtilisationDegradedThreshold defines the connection pool utilisation ratio above
	// which the health state is reported as degraded.
	poolUtilisationDegradedThreshold = 0.80

	// poolUtilisationUnhealthyThreshold defines the connection pool utilisation ratio above
	// which the health state is reported as unhealthy.
	poolUtilisationUnhealthyThreshold = 0.95

	// ratioToPercent converts a ratio between zero and one into a percentage.
	ratioToPercent = 100

	// databaseHealthPingTimeout caps each individual liveness/readiness ping so one
	// unresponsive database cannot consume the whole probe's time budget; the remaining
	// connections are still checked within their own deadlines.
	databaseHealthPingTimeout = 2 * time.Second

	// maxConcurrentHealthPings bounds how many database liveness pings run at once so a
	// deployment with many connections does not open an unbounded burst of probe queries.
	maxConcurrentHealthPings = 8

	// defaultMigrationDirectory is the migration directory used when a registration leaves
	// MigrationDirectory empty, matching the layout the db_schema_* packages embed.
	defaultMigrationDirectory = "migrations"

	// defaultQueryDirectory is the query directory code generation uses when a registration
	// leaves QueryDirectory empty.
	defaultQueryDirectory = "queries"

	// registryMigrationHistoryTable is the migration history table Piko's registry
	// migrations record into, kept apart from the application's piko_migrations table.
	registryMigrationHistoryTable = "piko_registry_migrations"

	// orchestratorMigrationHistoryTable is the migration history table Piko's orchestrator
	// migrations record into, kept apart from the application's piko_migrations table.
	orchestratorMigrationHistoryTable = "piko_orchestrator_migrations"
)

var (
	// ErrDatabaseNotRegistered is returned when a requested database name was not registered
	// via AddDatabase.
	ErrDatabaseNotRegistered = errors.New("database not registered")

	// ErrNoDriverConfigured is returned when a database registration has no driver name on
	// either the registration or the engine config.
	ErrNoDriverConfigured = errors.New("no driver name configured")

	// ErrDatabaseGeneratesCodeOnly reports a connection or service lookup for a database
	// registered only for code generation.
	ErrDatabaseGeneratesCodeOnly = errors.New("database is registered only to generate code")

	// ErrNoMigrationFilesystem is returned when GetQuerierMigrationService is called for a
	// database that has no migration filesystem configured.
	ErrNoMigrationFilesystem = errors.New("no migration filesystem configured")

	// ErrNoSeedFilesystem is returned when GetQuerierSeedService is called for a database
	// that has no seed filesystem configured.
	ErrNoSeedFilesystem = errors.New("no seed filesystem configured")

	// errDatabaseHealthPingTimeout is the cause attached to each per-ping deadline so a
	// caller inspecting context.Cause can tell a ping that exceeded
	// databaseHealthPingTimeout apart from an unrelated cancellation of the parent context.
	errDatabaseHealthPingTimeout = errors.New("database health ping timed out")
)

// DatabaseHealthDiagnostic is a single diagnostic measurement from an engine-specific
// health checker. The bootstrap layer translates each diagnostic into a
// healthprobe_dto.Status dependency.
type DatabaseHealthDiagnostic struct {
	// Name identifies the diagnostic (e.g. "database_size", "replication_lag").
	Name string

	// Value is the human-readable formatted value (e.g. "142 MiB", "3.2s").
	Value string

	// State indicates the health state: "HEALTHY", "DEGRADED", or "UNHEALTHY". Empty string
	// defaults to "HEALTHY".
	State string

	// Message provides additional context when the state is not healthy.
	Message string
}

// DatabaseHealthChecker is an optional interface that engine implementations can satisfy
// to provide engine-specific health diagnostics beyond a basic ping. The bootstrap layer
// discovers this via type assertion on EngineConfig.Engine.
type DatabaseHealthChecker interface {
	// CheckHealth performs engine-specific health diagnostics on a database connection.
	//
	// Takes database (*sql.DB) which is the connection to diagnose.
	//
	// Returns []DatabaseHealthDiagnostic which are the diagnostics the engine reported.
	CheckHealth(ctx context.Context, database *sql.DB) []DatabaseHealthDiagnostic
}

// DBTX is the common database interface for read and write operations. It matches the
// interface generated by the querier code generator and is satisfied by *sql.DB and
// *sql.Tx.
type DBTX interface {
	// ExecContext executes a query without returning any rows.
	//
	// Takes query (string) which is the SQL query to execute.
	// Takes args (...any) which are the query parameters.
	//
	// Returns sql.Result which holds the execution result.
	// Returns error when the query fails.
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)

	// QueryContext executes a query that returns rows.
	//
	// Takes query (string) which is the SQL query to execute.
	// Takes args (...any) which are the query parameters.
	//
	// Returns *sql.Rows which holds the query result rows.
	// Returns error when the query fails.
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)

	// QueryRowContext executes a query that returns at most one row.
	//
	// Takes query (string) which is the SQL query to execute.
	// Takes args (...any) which are the query parameters.
	//
	// Returns *sql.Row which holds the single result row.
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// EngineConfig bundles the components needed for a database engine: the codegen parser
// (used at build time), the migration dialect (used at runtime for migration execution),
// and an optional factory for creating live-database catalogue providers.
//
// Engine sub-packages (db_engine_postgres, db_engine_mysql, etc.) provide pre-built
// EngineConfig values via constructor functions like Postgres(), MySQL(), and SQLite().
type EngineConfig struct {
	// DriverName holds the default database/sql driver name for this engine (e.g.
	// "postgres", "mysql"), used as a fallback when DatabaseRegistration.DriverName is
	// empty.
	DriverName string

	// Engine names the SQL dialect and supplies the toolchain that generates code and runs
	// migrations and seeds for it.
	Engine sqldb_domain.EngineToolchainPort

	// MigrationDialect selects the migration backend for this engine's SQL dialect. The zero
	// value marks a codegen-only engine with no migration backend.
	MigrationDialect sqldb_dto.DialectConfig
}

// Replica configures a single read replica connection.
type Replica struct {
	// DSN is the data source name for the replica connection.
	DSN string

	// Weight controls the proportion of read traffic routed to this replica, where zero
	// defaults to 1 and a replica with weight 2 receives twice the traffic of a replica with
	// weight 1.
	Weight int

	// MaxOpenConns overrides the primary's MaxOpenConns for this replica. Zero means use the
	// primary's setting.
	MaxOpenConns int

	// MaxIdleConns overrides the primary's MaxIdleConns for this replica. Zero means use the
	// primary's setting.
	MaxIdleConns int

	// ConnMaxLifetime overrides the primary's ConnMaxLifetime for this replica. Zero means
	// use the primary's setting.
	ConnMaxLifetime time.Duration

	// ConnMaxIdleTime overrides the primary's ConnMaxIdleTime for this replica. Zero means
	// use the primary's setting.
	ConnMaxIdleTime time.Duration
}

// DatabaseRegistration holds the configuration for a named database connection registered
// via AddDatabase.
//
// A registration with QueryFS and an engine serves code generation only when it has no
// DB, DSN, driver, replicas, MigrationFS or SeedFS. Connection and service lookups for
// that database return ErrDatabaseGeneratesCodeOnly.
type DatabaseRegistration struct {
	// MigrationFS is the filesystem containing migration SQL files. When nil, no migration
	// service is created.
	MigrationFS fs.FS

	// SeedFS is the filesystem containing seed SQL files. When nil, no seed service is
	// created.
	SeedFS fs.FS

	// QueryFS is the filesystem that code generation reads, typically os.DirFS("db").
	//
	// It holds the migrations under MigrationDirectory, which build the schema catalogue,
	// and the query files under QueryDirectory. When QueryFS is set alongside EngineConfig,
	// the "generate sql" command produces typed Go query methods. Generation never reads
	// MigrationFS.
	QueryFS fs.FS

	// DB is an optional pre-opened database connection. When set, DSN and DriverName are
	// ignored for the primary connection and pool settings (MaxOpenConns, MaxIdleConns,
	// ConnMaxLifetime, ConnMaxIdleTime) are not applied since the caller is responsible for
	// configuring the connection.
	//
	// This allows driver packages (e.g. db_driver_sqlite_cgo) to open connections with
	// driver-specific configuration (PRAGMAs, pool settings) before handing off to the
	// querier system.
	DB *sql.DB

	// QueryNameResolver maps a SQL query string to a human-readable operation name for
	// OpenTelemetry span and metric attributes. When nil, operations are reported as
	// "UNKNOWN".
	QueryNameResolver func(string) string

	// GeneratedOutputDirectory is the filesystem path where the querier writes generated Go
	// code. Defaults to "db/generated" if empty.
	GeneratedOutputDirectory string

	// SeedDirectory is the directory within SeedFS containing the seed files. Defaults to
	// "." if empty.
	SeedDirectory string

	// DSN is the data source name for opening the database connection. Ignored when DB is
	// set.
	DSN string

	// MigrationDirectory is the directory holding the migration files, and defaults to
	// "migrations".
	//
	// At runtime it is resolved within MigrationFS, and during code generation within
	// QueryFS. When it is empty at runtime and MigrationFS has no "migrations" directory,
	// the root of MigrationFS is used, so an FS rooted at the migrations directory itself
	// also works.
	MigrationDirectory string

	// QueryDirectory is the directory within QueryFS containing the query SQL files.
	// Defaults to "queries" if empty.
	QueryDirectory string

	// GeneratedPackageName is the Go package name for generated code. Defaults to
	// "generated" if empty.
	GeneratedPackageName string

	// DriverName holds the database/sql driver name (e.g. "postgres", "mysql", "sqlite")
	// passed to sql.Open, ignored when DB is set.
	DriverName string

	// MigrationOptions holds optional migration service configuration such as non-blocking
	// locks and lifecycle hooks.
	MigrationOptions []sqldb_domain.MigrationServiceOption

	// Replicas configures read replica connections for this database, where
	// GetDatabaseReader returns a round-robin balancer across replicas when set or the
	// primary connection when empty.
	Replicas []Replica

	// EngineConfig bundles the dialect, codegen engine, and optional catalogue factory. When
	// set, its MigrationDialect takes precedence over the top-level MigrationDialect field.
	EngineConfig EngineConfig

	// MigrationDialect configures the migration executor for this database's SQL dialect.
	MigrationDialect sqldb_dto.DialectConfig

	// ConnMaxLifetime sets the maximum amount of time a connection may be reused. Zero means
	// connections are not closed due to age.
	ConnMaxLifetime time.Duration

	// ConnMaxIdleTime sets the maximum amount of time a connection may be idle. Zero means
	// connections are not closed due to idle time.
	ConnMaxIdleTime time.Duration

	// MaxOpenConns sets the maximum number of open connections to the database. Zero means
	// unlimited.
	MaxOpenConns int

	// MaxIdleConns sets the maximum number of idle connections in the pool. Zero uses the
	// default (2).
	MaxIdleConns int

	// EnableOTel enables OpenTelemetry instrumentation for this database, wrapping all DBTX
	// operations with OTel spans and metrics. When the OTel SDK is not configured, no-op
	// providers ensure zero overhead.
	EnableOTel bool
}

// databaseInstance holds a live database connection and its associated migration service.
type databaseInstance struct {
	// reader holds the DBTX used for read queries, which is either the primary connection or
	// a replica balancer.
	reader DBTX

	// writer holds the DBTX used for write queries. This is the primary connection,
	// optionally wrapped with OTel instrumentation.
	writer DBTX

	// migrator holds the migration service for this database, or nil when no migration
	// filesystem is configured.
	migrator sqldb_domain.MigrationService

	// seeder holds the seed service for this database, or nil when no seed filesystem is
	// configured.
	seeder sqldb_domain.SeedService

	// engineHealthChecker holds the optional engine-specific health checker discovered via
	// type assertion on the engine.
	engineHealthChecker DatabaseHealthChecker

	// db holds the primary database connection.
	db *sql.DB

	// driverName holds the resolved database/sql driver name (e.g. "postgres", "mysql",
	// "sqlite") for provider discovery, set to "pre-opened" when the caller supplies a
	// pre-opened *sql.DB without engine configuration.
	driverName string

	// replicas holds the open replica connections for health checks and cleanup.
	replicas []*sql.DB

	// replicaCount holds the number of configured read replicas for this database instance.
	replicaCount int

	// externallyOwned is true when the primary db was supplied pre-opened by the caller
	// (reg.DB != nil). The container must not close such a connection: neither via the
	// shutdown hook (which is skipped at open time) nor during startup-rollback cleanup.
	externallyOwned bool
}

// replicaBalancer distributes read queries across a pool of connections using lock-free
// weighted round-robin. Weighted replicas are expanded into the flat pool (a replica with
// weight 2 appears twice).
type replicaBalancer struct {
	// pool holds the weighted flat list of DBTX connections for round-robin selection.
	pool []DBTX

	// counter holds the atomic counter used for lock-free round-robin indexing.
	counter atomic.Uint64
}

// ExecContext executes a query on the next replica without returning any rows.
//
// Takes query (string) which is the SQL query to execute.
// Takes args (...any) which are the query parameters.
//
// Returns sql.Result which holds the execution result.
// Returns error when the query fails.
func (balancer *replicaBalancer) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return balancer.next().ExecContext(ctx, query, args...)
}

// QueryContext executes a query on the next replica that returns rows.
//
// Takes query (string) which is the SQL query to execute.
// Takes args (...any) which are the query parameters.
//
// Returns *sql.Rows which holds the query result rows.
// Returns error when the query fails.
func (balancer *replicaBalancer) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return balancer.next().QueryContext(ctx, query, args...)
}

// QueryRowContext executes a query on the next replica that returns at most one row.
//
// Takes query (string) which is the SQL query to execute.
// Takes args (...any) which are the query parameters.
//
// Returns *sql.Row which holds the single result row.
func (balancer *replicaBalancer) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return balancer.next().QueryRowContext(ctx, query, args...)
}

// next selects the next DBTX connection from the pool using lock-free round-robin.
//
// Returns DBTX which is the next connection in the rotation.
func (balancer *replicaBalancer) next() DBTX {
	index := balancer.counter.Add(1) - 1
	return balancer.pool[index%uint64(len(balancer.pool))]
}

// databaseService manages named database connections and their migration services. It
// implements healthprobe_domain.Probe by pinging each connection.
type databaseService struct {
	// instances holds the named database connections keyed by registration name.
	instances map[string]*databaseInstance

	// codeOnly records registrations that have no connection or services.
	codeOnly map[string]bool
}

// Name returns the health probe name.
//
// Returns string which is the probe name for the database service.
func (*databaseService) Name() string {
	return databaseServiceName
}

// Check performs a health check on all registered database connections, where liveness
// checks ping all connections and readiness checks additionally report connection pool
// statistics and engine-specific diagnostics.
//
// Takes checkType (healthprobe_dto.CheckType) which controls the depth of the check:
// liveness is a simple ping; readiness includes pool stats and engine diagnostics.
//
// Returns healthprobe_dto.Status which indicates the health of all database connections.
func (s *databaseService) Check(ctx context.Context, checkType healthprobe_dto.CheckType) healthprobe_dto.Status {
	startTime := time.Now()

	if checkType == healthprobe_dto.CheckTypeLiveness {
		return s.checkLiveness(ctx, startTime)
	}

	return s.checkReadiness(ctx, startTime)
}

// instance finds the open database instance by name.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns *databaseInstance which holds the database's connection and services.
// Returns error which wraps ErrDatabaseGeneratesCodeOnly for code generation only or
// ErrDatabaseNotRegistered for an unknown name.
func (s *databaseService) instance(name string) (*databaseInstance, error) {
	if s.codeOnly[name] {
		return nil, fmt.Errorf(errorFormatDatabaseLookup, name, ErrDatabaseGeneratesCodeOnly)
	}
	instance, exists := s.instances[name]
	if !exists {
		return nil, fmt.Errorf(errorFormatDatabaseLookup, name, ErrDatabaseNotRegistered)
	}
	return instance, nil
}

// checkLiveness pings every primary and replica connection and aggregates their state.
// The pings run concurrently under a bounded worker limit so a deployment with many
// connections is checked in parallel, and each ping carries its own deadline (see
// pingConnection) so one unresponsive database cannot stall the whole probe.
//
// Takes startTime (time.Time) which is when the probe began.
//
// Returns healthprobe_dto.Status which indicates the liveness state of all database
// connections.
func (s *databaseService) checkLiveness(ctx context.Context, startTime time.Time) healthprobe_dto.Status {
	names := make([]string, 0, len(s.instances))
	for name := range s.instances {
		names = append(names, name)
	}
	slices.Sort(names)

	dependencies := make([]*healthprobe_dto.Status, len(names))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(maxConcurrentHealthPings)
	for index, name := range names {
		instance := s.instances[name]
		group.Go(func() error {
			dependencies[index] = s.livenessForInstance(groupCtx, name, instance)
			return nil
		})
	}

	_ = group.Wait()

	if ctxErr := ctx.Err(); ctxErr != nil {
		return healthprobe_dto.Status{
			Name:         databaseServiceName,
			State:        healthprobe_dto.StateUnhealthy,
			Message:      "liveness check cancelled: " + ctxErr.Error(),
			Timestamp:    time.Now(),
			Duration:     time.Since(startTime).String(),
			Dependencies: dependencies,
		}
	}

	overallState := healthprobe_dto.StateHealthy
	for _, dependency := range dependencies {
		overallState = aggregateState(overallState, dependency.State)
	}

	message := "all databases alive"
	if overallState != healthprobe_dto.StateHealthy {
		message = "one or more databases failed ping"
	}

	return healthprobe_dto.Status{
		Name:         databaseServiceName,
		State:        overallState,
		Message:      message,
		Timestamp:    time.Now(),
		Duration:     time.Since(startTime).String(),
		Dependencies: dependencies,
	}
}

// livenessForInstance pings a single database and its replicas, returning the aggregated
// dependency status. Each ping is bounded and panic-isolated via pingConnection.
//
// Takes name (string) which identifies the database instance.
// Takes instance (*databaseInstance) which holds the primary and replica connections.
//
// Returns *healthprobe_dto.Status describing the instance's liveness.
func (*databaseService) livenessForInstance(
	ctx context.Context,
	name string,
	instance *databaseInstance,
) *healthprobe_dto.Status {
	instanceState := healthprobe_dto.StateHealthy
	message := "ping successful"
	if pingError := pingConnection(ctx, instance.db); pingError != nil {
		instanceState = healthprobe_dto.StateUnhealthy
		message = fmt.Sprintf("ping failed: %v", pingError)
	}

	replicaDependencies := make([]*healthprobe_dto.Status, 0, len(instance.replicas))
	for replicaIndex, replica := range instance.replicas {
		replicaState := healthprobe_dto.StateHealthy
		replicaMessage := "ping successful"
		if pingError := pingConnection(ctx, replica); pingError != nil {
			replicaState = healthprobe_dto.StateUnhealthy
			replicaMessage = fmt.Sprintf("ping failed: %v", pingError)
		}
		replicaDependencies = append(replicaDependencies, &healthprobe_dto.Status{
			Name:         fmt.Sprintf("replica-%d", replicaIndex),
			State:        replicaState,
			Message:      replicaMessage,
			Timestamp:    time.Time{},
			Duration:     "",
			Dependencies: nil,
		})
		instanceState = aggregateState(instanceState, replicaState)
	}

	return &healthprobe_dto.Status{
		Name:         fmt.Sprintf("Database:%s", name),
		State:        instanceState,
		Message:      message,
		Dependencies: replicaDependencies,
		Timestamp:    time.Time{},
		Duration:     "",
	}
}

// pingConnection verifies a single database connection is reachable.
//
// The ping carries its own deadline so one unresponsive database cannot consume the whole
// probe's budget, and it runs under goroutine.SafeCall so a driver panic becomes an error
// rather than crashing the health endpoint. The deadline's cause is
// errDatabaseHealthPingTimeout for diagnostics.
//
// Takes database (*sql.DB) which is the connection to ping.
//
// Returns error when the ping fails, times out, or panics.
func pingConnection(ctx context.Context, database *sql.DB) error {
	pingCtx, cancel := context.WithTimeoutCause(ctx, databaseHealthPingTimeout, errDatabaseHealthPingTimeout)
	defer cancel()
	return goroutine.SafeCall(pingCtx, "database health ping", func() error {
		return database.PingContext(pingCtx)
	})
}

// checkReadiness builds a full hierarchical status with pool stats and engine-specific
// diagnostics for each connection.
//
// Takes startTime (time.Time) which is when the probe began.
//
// Returns healthprobe_dto.Status which indicates the readiness state of all database
// connections.
func (s *databaseService) checkReadiness(ctx context.Context, startTime time.Time) healthprobe_dto.Status {
	overallState := healthprobe_dto.StateHealthy
	dependencies := make([]*healthprobe_dto.Status, 0, len(s.instances))

	for name, instance := range s.instances {
		instanceStatus := s.buildInstanceReadiness(ctx, name, instance)
		dependencies = append(dependencies, instanceStatus)
		overallState = aggregateState(overallState, instanceStatus.State)
	}

	slices.SortFunc(dependencies, func(a, b *healthprobe_dto.Status) int {
		return cmp.Compare(a.Name, b.Name)
	})

	message := "all databases ready"
	if overallState != healthprobe_dto.StateHealthy {
		message = "one or more databases have issues"
	}

	return healthprobe_dto.Status{
		Name:         databaseServiceName,
		State:        overallState,
		Message:      message,
		Timestamp:    time.Now(),
		Duration:     time.Since(startTime).String(),
		Dependencies: dependencies,
	}
}

// buildInstanceReadiness builds the readiness status for a single named database,
// including its primary and all replicas.
//
// Takes name (string) which identifies the database instance.
// Takes instance (*databaseInstance) which provides the database connections whose
// readiness is checked.
//
// Returns *healthprobe_dto.Status which indicates the readiness state of the database
// instance.
func (*databaseService) buildInstanceReadiness(
	ctx context.Context,
	name string,
	instance *databaseInstance,
) *healthprobe_dto.Status {
	overallState := healthprobe_dto.StateHealthy
	dependencies := make([]*healthprobe_dto.Status, 0, 1+len(instance.replicas))

	primaryStatus := buildConnectionReadiness(ctx, "primary", instance.db, instance.engineHealthChecker)
	dependencies = append(dependencies, primaryStatus)
	overallState = aggregateState(overallState, primaryStatus.State)

	for replicaIndex, replica := range instance.replicas {
		replicaName := fmt.Sprintf("replica-%d", replicaIndex)
		replicaStatus := buildConnectionReadiness(ctx, replicaName, replica, nil)
		dependencies = append(dependencies, replicaStatus)
		overallState = aggregateState(overallState, replicaStatus.State)
	}

	message := "database ready"
	if overallState != healthprobe_dto.StateHealthy {
		message = "database has issues"
	}

	return &healthprobe_dto.Status{
		Name:         fmt.Sprintf("Database:%s", name),
		State:        overallState,
		Message:      message,
		Dependencies: dependencies,
		Timestamp:    time.Time{},
		Duration:     "",
	}
}

// buildConnectionReadiness builds the readiness status for a single database connection,
// including ping, pool stats, and optional engine diagnostics.
//
// Takes name (string) which identifies the connection.
// Takes database (*sql.DB) which is the database connection to check.
// Takes checker (DatabaseHealthChecker) which provides database health checks and
// diagnostic information.
//
// Returns *healthprobe_dto.Status which indicates the readiness state of the connection.
func buildConnectionReadiness(
	ctx context.Context,
	name string,
	database *sql.DB,
	checker DatabaseHealthChecker,
) *healthprobe_dto.Status {
	connectionState := healthprobe_dto.StateHealthy
	message := "ping successful"

	if pingError := pingConnection(ctx, database); pingError != nil {
		return &healthprobe_dto.Status{
			Name:         name,
			State:        healthprobe_dto.StateUnhealthy,
			Message:      fmt.Sprintf("ping failed: %v", pingError),
			Timestamp:    time.Time{},
			Duration:     "",
			Dependencies: nil,
		}
	}

	var dependencies []*healthprobe_dto.Status

	poolStatus := buildPoolStatus(database)
	dependencies = append(dependencies, poolStatus)
	connectionState = aggregateState(connectionState, poolStatus.State)

	if checker != nil {
		engineDependencies := translateDiagnostics(ctx, database, checker)
		dependencies = append(dependencies, engineDependencies...)
		for _, dependency := range engineDependencies {
			connectionState = aggregateState(connectionState, dependency.State)
		}
	}

	return &healthprobe_dto.Status{
		Name:         name,
		State:        connectionState,
		Message:      message,
		Dependencies: dependencies,
		Timestamp:    time.Time{},
		Duration:     "",
	}
}

// buildPoolStatus creates a health status from the connection pool statistics.
//
// Takes database (*sql.DB) which is the database connection to inspect.
//
// Returns *healthprobe_dto.Status which indicates the pool health state.
func buildPoolStatus(database *sql.DB) *healthprobe_dto.Status {
	stats := database.Stats()
	state, stateMessage := poolUtilisationState(stats)

	message := fmt.Sprintf("open=%d in_use=%d idle=%d max_open=%d wait_count=%d wait_duration=%s",
		stats.OpenConnections, stats.InUse, stats.Idle,
		stats.MaxOpenConnections, stats.WaitCount, stats.WaitDuration)

	if stateMessage != "" {
		message = stateMessage + "; " + message
	}

	return &healthprobe_dto.Status{
		Name:         "ConnectionPool",
		State:        state,
		Message:      message,
		Timestamp:    time.Time{},
		Duration:     "",
		Dependencies: nil,
	}
}

// poolUtilisationState determines the health state based on connection pool utilisation,
// returning HEALTHY when unlimited (MaxOpenConnections == 0).
//
// Takes stats (sql.DBStats) which holds the current pool statistics.
//
// Returns healthprobe_dto.State which is the computed health state.
// Returns string which is a human-readable message describing the utilisation, or empty
// when healthy.
func poolUtilisationState(stats sql.DBStats) (healthprobe_dto.State, string) {
	if stats.MaxOpenConnections <= 0 {
		return healthprobe_dto.StateHealthy, ""
	}

	utilisation := float64(stats.InUse) / float64(stats.MaxOpenConnections)

	if utilisation >= poolUtilisationUnhealthyThreshold {
		return healthprobe_dto.StateUnhealthy,
			fmt.Sprintf("pool %.0f%% utilised (>%.0f%%)", utilisation*ratioToPercent, poolUtilisationUnhealthyThreshold*ratioToPercent)
	}

	if utilisation >= poolUtilisationDegradedThreshold {
		return healthprobe_dto.StateDegraded,
			fmt.Sprintf("pool %.0f%% utilised (>%.0f%%)", utilisation*ratioToPercent, poolUtilisationDegradedThreshold*ratioToPercent)
	}

	return healthprobe_dto.StateHealthy, ""
}

// translateDiagnostics calls the engine health checker and converts each
// DatabaseHealthDiagnostic into a healthprobe_dto.Status.
//
// Takes database (*sql.DB) which is the database connection to diagnose.
// Takes checker (DatabaseHealthChecker) which provides database health checks and
// diagnostic information.
//
// Returns []*healthprobe_dto.Status which holds the translated diagnostic results.
func translateDiagnostics(
	ctx context.Context,
	database *sql.DB,
	checker DatabaseHealthChecker,
) []*healthprobe_dto.Status {
	diagnostics := checker.CheckHealth(ctx, database)
	statuses := make([]*healthprobe_dto.Status, 0, len(diagnostics))

	for _, diagnostic := range diagnostics {
		state := diagnosticStateToProbeState(diagnostic.State)
		message := diagnostic.Value
		if diagnostic.Message != "" {
			message = diagnostic.Message + ": " + diagnostic.Value
		}

		statuses = append(statuses, &healthprobe_dto.Status{
			Name:         diagnostic.Name,
			State:        state,
			Message:      message,
			Timestamp:    time.Time{},
			Duration:     "",
			Dependencies: nil,
		})
	}

	return statuses
}

// diagnosticStateToProbeState converts a string state from DatabaseHealthDiagnostic to a
// healthprobe_dto.State.
//
// Takes state (string) which is the diagnostic state string to convert.
//
// Returns healthprobe_dto.State which is the corresponding probe state.
func diagnosticStateToProbeState(state string) healthprobe_dto.State {
	switch healthprobe_dto.State(state) {
	case healthprobe_dto.StateDegraded:
		return healthprobe_dto.StateDegraded
	case healthprobe_dto.StateUnhealthy:
		return healthprobe_dto.StateUnhealthy
	default:
		return healthprobe_dto.StateHealthy
	}
}

// aggregateState returns the worse of two health states.
//
// Takes current (healthprobe_dto.State) which is the existing state.
// Takes incoming (healthprobe_dto.State) which is the new state to compare.
//
// Returns healthprobe_dto.State which is the worse of the two states.
func aggregateState(current, incoming healthprobe_dto.State) healthprobe_dto.State {
	if incoming == healthprobe_dto.StateUnhealthy {
		return healthprobe_dto.StateUnhealthy
	}
	if incoming == healthprobe_dto.StateDegraded && current == healthprobe_dto.StateHealthy {
		return healthprobe_dto.StateDegraded
	}
	return current
}

// AddDatabase registers a named database connection configuration. The actual connection
// is opened lazily when GetDatabaseService is first called.
//
// If the provider implements a shutdown interface (Close, Shutdown, or Stop), it will be
// automatically registered for graceful shutdown.
//
// Takes name (string) which identifies the database for later retrieval via
// GetDatabaseConnection and GetMigrationService.
// Takes registration (*DatabaseRegistration) which provides connection and migration
// configuration.
func (c *Container) AddDatabase(name string, registration *DatabaseRegistration) {
	if c.dbRegistrations == nil {
		c.dbRegistrations = make(map[string]*DatabaseRegistration)
	}
	c.dbRegistrations[name] = registration
}

// GetDatabaseService returns the database service, creating it and opening all registered
// database connections if needed.
//
// Returns *databaseService which manages all named database connections.
// Returns error when a database connection cannot be opened or migrations fail.
//
//nolint:revive // package-internal
func (c *Container) GetDatabaseService() (*databaseService, error) {
	c.querierDBOnce.Do(func() {
		c.createDatabaseService()
	})
	return c.querierDBService, c.querierDBErr
}

// GetDatabaseConnection returns the *sql.DB for a named database.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns *sql.DB which is the open database connection.
// Returns error when the service cannot start, the name is unknown or the database is
// registered only for code generation.
func (c *Container) GetDatabaseConnection(name string) (*sql.DB, error) {
	svc, err := c.GetDatabaseService()
	if err != nil {
		return nil, fmt.Errorf("get database connection %q: %w", name, err)
	}

	inst, err := svc.instance(name)
	if err != nil {
		return nil, err
	}
	return inst.db, nil
}

// GetDatabaseDriver returns the resolved database/sql driver name for a named database
// (for example "postgres" or "sqlite"), used to select the dialect-specific DAL adapter.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns string which is the resolved driver name.
// Returns error when the service cannot start, the name is unknown or the database is
// registered only for code generation.
func (c *Container) GetDatabaseDriver(name string) (string, error) {
	svc, err := c.GetDatabaseService()
	if err != nil {
		return "", fmt.Errorf("get database driver %q: %w", name, err)
	}

	inst, err := svc.instance(name)
	if err != nil {
		return "", err
	}
	return inst.driverName, nil
}

// isPostgresDriver reports whether the given database/sql driver name selects the
// postgres dialect DAL adapter. Both "postgres" and "pgx" map to postgres.
//
// Takes driver (string) which is the resolved database/sql driver name.
//
// Returns bool which is true when the driver is a postgres driver name.
func isPostgresDriver(driver string) bool {
	return driver == "postgres" || driver == "pgx"
}

// preparedStatements runs queries and releases the connection's prepared statements.
type preparedStatements interface {
	DBTX

	// Close releases every prepared statement.
	//
	// Returns error which reports failures to close statements.
	Close() error
}

// prepareQuerierStatements prepares a subsystem's static SQL statements.
//
// Register the database for shutdown and run migrations before preparing statements.
// Shutdown then closes the statements before the database.
//
// Takes subsystem (string) which names the subsystem in errors and shutdown.
// Takes database (*sql.DB) which owns the connections used to prepare statements.
// Takes observed (DBTX) which supplies any instrumentation to retain.
// Takes prepare (func(context.Context, *sql.DB) (P, error)) which prepares the SQL.
//
// Returns DBTX which runs the prepared queries with any compatible wrapper applied.
// Returns error which wraps a preparation failure.
func prepareQuerierStatements[P preparedStatements](
	ctx context.Context,
	subsystem string,
	database *sql.DB,
	observed DBTX,
	prepare func(context.Context, *sql.DB) (P, error),
) (DBTX, error) {
	prepared, err := prepare(ctx, database)
	if err != nil {
		return nil, fmt.Errorf("preparing the %s database statements: %w", subsystem, err)
	}
	shutdown.Register(ctx, "PreparedStatements-"+subsystem, func(context.Context) error {
		return prepared.Close()
	})

	wrapper, isWrapper := observed.(dbtxWrapper)
	if !isWrapper {
		return prepared, nil
	}
	layered, ok := wrapper.WrapDBTX(prepared).(DBTX)
	if !ok {
		return prepared, nil
	}
	return layered, nil
}

// resolveQuerierDatabase runs any configured migrations for a querier-managed database
// and returns its connection and resolved driver name, ready for a per-subsystem DAL to
// be constructed.
//
// Takes name (string) which identifies the database registered via AddDatabase.
// Takes subsystem (string) which names the owning subsystem for error messages.
//
// Returns *sql.DB which is the raw connection, for transactions and health checks.
// Returns DBTX which executes non-transactional statements, instrumented when enabled.
// Returns string which is the resolved database/sql driver name.
// Returns error when migration, connection, or driver resolution fails.
func (c *Container) resolveQuerierDatabase(name, subsystem string) (*sql.DB, DBTX, string, error) {
	if err := c.runMigrationsIfConfigured(name); err != nil {
		return nil, nil, "", fmt.Errorf("failed to migrate %s database: %w", subsystem, err)
	}

	database, err := c.GetDatabaseConnection(name)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to get %s database connection: %w", subsystem, err)
	}

	observed, err := c.GetDatabaseWriter(name)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to resolve %s database writer: %w", subsystem, err)
	}

	driver, err := c.GetDatabaseDriver(name)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to resolve %s database driver: %w", subsystem, err)
	}

	return database, observed, driver, nil
}

// GetDatabaseReader returns the DBTX for reading from a named database, where replicas
// are balanced via round-robin when configured or the primary connection is returned
// otherwise.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns DBTX which can execute read queries.
// Returns error when the service cannot start, the name is unknown or the database is
// registered only for code generation.
func (c *Container) GetDatabaseReader(name string) (DBTX, error) {
	service, serviceError := c.GetDatabaseService()
	if serviceError != nil {
		return nil, fmt.Errorf("get database reader %q: %w", name, serviceError)
	}

	instance, err := service.instance(name)
	if err != nil {
		return nil, err
	}
	return instance.reader, nil
}

// GetDatabaseWriter returns the DBTX for writing to a named database. When EnableOTel is
// set on the registration, the returned DBTX is wrapped with OpenTelemetry spans and
// metrics.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns DBTX which can execute write queries.
// Returns error when the service cannot start, the name is unknown or the database is
// registered only for code generation.
func (c *Container) GetDatabaseWriter(name string) (DBTX, error) {
	service, serviceError := c.GetDatabaseService()
	if serviceError != nil {
		return nil, fmt.Errorf("get database writer %q: %w", name, serviceError)
	}

	instance, err := service.instance(name)
	if err != nil {
		return nil, err
	}
	return instance.writer, nil
}

// GetQuerierMigrationService returns the migration service for a named database.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns sqldb_domain.MigrationService which can apply and roll back migrations.
// Returns error when the service cannot start, the name is unknown, the registration
// serves code generation only or no migration filesystem is configured.
func (c *Container) GetQuerierMigrationService(name string) (sqldb_domain.MigrationService, error) {
	svc, err := c.GetDatabaseService()
	if err != nil {
		return nil, fmt.Errorf("get migration service %q: %w", name, err)
	}

	inst, err := svc.instance(name)
	if err != nil {
		return nil, err
	}
	if inst.migrator == nil {
		return nil, fmt.Errorf(errorFormatDatabaseLookup, name, ErrNoMigrationFilesystem)
	}
	return inst.migrator, nil
}

// runMigrationsIfConfigured applies all pending migrations for a named database when a
// migration filesystem is configured. This is used by built-in subsystems (registry,
// orchestrator) to ensure their schema exists before the DAL is used.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns error when the migration service cannot be obtained or a migration fails to
// apply.
// Returns nil when no migration filesystem is configured.
func (c *Container) runMigrationsIfConfigured(name string) error {
	migrator, err := c.GetQuerierMigrationService(name)
	if errors.Is(err, ErrNoMigrationFilesystem) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get migration service for %q: %w", name, err)
	}

	if _, err := migrator.Up(c.GetAppContext()); err != nil {
		return fmt.Errorf("running migrations for %q: %w", name, err)
	}

	return nil
}

// GetQuerierSeedService returns the seed service for a named database.
//
// Takes name (string) which identifies the database registered via AddDatabase.
//
// Returns sqldb_domain.SeedService which can apply and inspect seeds.
// Returns error when the service cannot start, the name is unknown, the registration
// serves code generation only or no seed filesystem is configured.
func (c *Container) GetQuerierSeedService(name string) (sqldb_domain.SeedService, error) {
	svc, err := c.GetDatabaseService()
	if err != nil {
		return nil, fmt.Errorf("get seed service %q: %w", name, err)
	}

	inst, err := svc.instance(name)
	if err != nil {
		return nil, err
	}
	if inst.seeder == nil {
		return nil, fmt.Errorf(errorFormatDatabaseLookup, name, ErrNoSeedFilesystem)
	}
	return inst.seeder, nil
}

// createDatabaseService opens all registered database connections and builds migration
// services. Errors are stored in c.querierDBErr.
func (c *Container) createDatabaseService() {
	ctx := c.GetAppContext()
	ctx, l := logger_domain.From(ctx, log)

	if len(c.dbRegistrations) == 0 {
		l.Internal(ctx, "No databases registered, skipping database service creation")
		c.querierDBService = &databaseService{
			instances: make(map[string]*databaseInstance),
			codeOnly:  nil,
		}
		return
	}

	l.Internal(ctx, "Creating database service...",
		logger_domain.Int("count", len(c.dbRegistrations)))

	instances := make(map[string]*databaseInstance, len(c.dbRegistrations))
	codeOnly := make(map[string]bool)

	for name, reg := range c.dbRegistrations {
		if ctx.Err() != nil {
			c.querierDBErr = ctx.Err()
			return
		}
		if generatesCodeOnly(reg) {
			l.Internal(ctx, "Database is registered only to generate code, so no connection is opened",
				logger_domain.String(logFieldDatabaseName, name))
			codeOnly[name] = true
			continue
		}

		inst, err := c.openDatabaseInstance(ctx, name, reg)
		if err != nil {
			c.querierDBErr = fmt.Errorf(errorFormatDatabaseLookup, name, err)
			closeAllInstances(ctx, instances)
			return
		}
		instances[name] = inst
	}

	c.querierDBService = &databaseService{instances: instances, codeOnly: codeOnly}
	l.Internal(ctx, "Database service created successfully",
		logger_domain.Int("connections", len(instances)))
}

// openDatabaseInstance opens a single database connection and optionally creates a
// migration service.
//
// Takes name (string) which identifies the database.
// Takes reg (DatabaseRegistration) which provides connection configuration.
//
// Returns *databaseInstance which holds the open connection and migration service.
// Returns error when the connection cannot be opened or the ping fails.
func (c *Container) openDatabaseInstance(
	ctx context.Context,
	name string,
	reg *DatabaseRegistration,
) (*databaseInstance, error) {
	database, err := c.acquireConnection(ctx, name, reg)
	if err != nil {
		return nil, err
	}

	if reg.DB == nil {
		shutdown.Register(ctx, "Database-"+name, func(_ context.Context) error {
			return database.Close()
		})
	}

	instance := &databaseInstance{
		db:                  database,
		reader:              database,
		writer:              database,
		driverName:          resolveDriverName(reg),
		replicaCount:        len(reg.Replicas),
		externallyOwned:     reg.DB != nil,
		migrator:            nil,
		seeder:              nil,
		engineHealthChecker: nil,
		replicas:            nil,
	}

	if checker, ok := reg.EngineConfig.Engine.(DatabaseHealthChecker); ok {
		instance.engineHealthChecker = checker
	}

	if err := c.attachReplicas(ctx, name, reg, database, instance); err != nil {
		return nil, err
	}

	if reg.EnableOTel {
		databaseSystem := resolveDBSystem(reg)
		observer := c.GetQueryObserver()
		instance.writer = newOTelDBTX(instance.writer, databaseSystem, name, reg.QueryNameResolver, observer)
		instance.reader = newOTelDBTX(instance.reader, databaseSystem, name, reg.QueryNameResolver, observer)
	}

	instance.migrator, err = c.createMigrationServiceForInstance(ctx, database, name, reg)
	if err != nil {
		return nil, err
	}
	instance.seeder, err = c.createSeedServiceForInstance(ctx, database, name, reg)
	if err != nil {
		return nil, err
	}

	return instance, nil
}

// acquireConnection returns a live *sql.DB for the registration, either reusing a
// pre-opened connection or opening a new one with pool settings.
//
// Takes name (string) which identifies the database for logging.
// Takes reg (*DatabaseRegistration) which provides connection configuration.
//
// Returns *sql.DB which is the verified database connection.
// Returns error when the connection cannot be opened or the ping fails.
func (*Container) acquireConnection(
	ctx context.Context,
	name string,
	reg *DatabaseRegistration,
) (*sql.DB, error) {
	if reg.DB != nil {
		return verifyPreOpenedConnection(ctx, name, reg.DB)
	}
	return openNewConnection(ctx, name, reg)
}

// verifyPreOpenedConnection pings a caller-supplied *sql.DB and returns it when
// reachable.
//
// Takes name (string) which identifies the database for logging.
// Takes database (*sql.DB) which is the pre-opened connection to verify.
//
// Returns *sql.DB which is the verified connection.
// Returns error when the ping fails.
func verifyPreOpenedConnection(ctx context.Context, name string, database *sql.DB) (*sql.DB, error) {
	if pingError := database.PingContext(ctx); pingError != nil {
		return nil, fmt.Errorf("ping pre-opened connection: %w", pingError)
	}

	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Using pre-opened database connection",
		logger_domain.String(logFieldDatabaseName, name))

	return database, nil
}

// openNewConnection opens a fresh database connection using the registration's DSN and
// driver, applies pool settings, and verifies reachability with a ping.
//
// Takes name (string) which identifies the database for logging.
// Takes reg (*DatabaseRegistration) which provides DSN, driver, and pool settings.
//
// Returns *sql.DB which is the opened and verified connection.
// Returns error when no driver is configured, the connection cannot be opened, or the
// ping fails.
func openNewConnection(ctx context.Context, name string, reg *DatabaseRegistration) (*sql.DB, error) {
	driverName := cmp.Or(reg.DriverName, reg.EngineConfig.DriverName)
	if driverName == "" {
		return nil, ErrNoDriverConfigured
	}

	database, openError := sql.Open(driverName, reg.DSN)
	if openError != nil {
		return nil, fmt.Errorf("open: %w", openError)
	}

	applyPoolSettings(database, reg)

	if pingError := database.PingContext(ctx); pingError != nil {
		_ = database.Close()
		return nil, fmt.Errorf("ping: %w", pingError)
	}

	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Database connection opened",
		logger_domain.String(logFieldDatabaseName, name),
		logger_domain.String("driver", driverName))

	return database, nil
}

// applyPoolSettings configures connection pool limits on the database when the
// registration specifies non-zero values.
//
// Takes database (*sql.DB) which is the connection to configure.
// Takes reg (*DatabaseRegistration) which provides pool settings.
func applyPoolSettings(database *sql.DB, reg *DatabaseRegistration) {
	if reg.MaxOpenConns > 0 {
		database.SetMaxOpenConns(reg.MaxOpenConns)
	}
	if reg.MaxIdleConns > 0 {
		database.SetMaxIdleConns(reg.MaxIdleConns)
	}
	if reg.ConnMaxLifetime > 0 {
		database.SetConnMaxLifetime(reg.ConnMaxLifetime)
	}
	if reg.ConnMaxIdleTime > 0 {
		database.SetConnMaxIdleTime(reg.ConnMaxIdleTime)
	}
}

// resolveDBSystem returns the OpenTelemetry db.system attribute value for the
// registration's driver, normalising common names to semantic convention values (e.g.
// "pgx" becomes "postgresql").
//
// Takes reg (*DatabaseRegistration) which provides driver configuration.
//
// Returns string which is the OTel db.system value.
func resolveDBSystem(reg *DatabaseRegistration) string {
	driver := cmp.Or(reg.DriverName, reg.EngineConfig.DriverName)

	if driver == "" && reg.EngineConfig.Engine != nil {
		driver = reg.EngineConfig.Engine.Dialect()
	}
	switch driver {
	case "postgres", "pgx":
		return "postgresql"
	case "mysql":
		return "mysql"
	case "sqlite", "sqlite3":
		return "sqlite"
	case "duckdb":
		return "duckdb"
	default:
		return driver
	}
}

// generatesCodeOnly checks whether a registration configures code generation only.
//
// Takes reg (*DatabaseRegistration) which supplies the query files, engine and optional
// connection and service settings.
//
// Returns bool which is true when the registration has query files and an engine and
// leaves DB, DSN, both driver names, replicas, MigrationFS and SeedFS unset.
func generatesCodeOnly(reg *DatabaseRegistration) bool {
	if reg.QueryFS == nil || reg.EngineConfig.Engine == nil {
		return false
	}
	if reg.DB != nil || reg.DSN != "" || resolveDriverName(reg) != "" || len(reg.Replicas) > 0 {
		return false
	}
	return reg.MigrationFS == nil && reg.SeedFS == nil
}

// resolveDriverName returns the raw database/sql driver name for the registration. Unlike
// resolveDBSystem, this preserves the original driver name without normalising to OTel
// semantic conventions.
//
// Takes reg (*DatabaseRegistration) which provides driver configuration.
//
// Returns string which is the driver name, or "pre-opened" when the caller supplies a
// pre-opened *sql.DB without engine configuration.
func resolveDriverName(reg *DatabaseRegistration) string {
	if reg.DB != nil {
		if reg.EngineConfig.DriverName != "" {
			return reg.EngineConfig.DriverName
		}
		return "pre-opened"
	}
	if reg.DriverName != "" {
		return reg.DriverName
	}
	return reg.EngineConfig.DriverName
}

// attachReplicas opens replica connections when configured and attaches them to the
// instance. Closes the primary connection on failure unless the caller supplied it.
//
// Takes name (string) which identifies the database for logging.
// Takes reg (*DatabaseRegistration) which provides replica configuration.
// Takes database (*sql.DB) which is the primary connection, closed on error when the
// container opened it.
// Takes instance (*databaseInstance) which receives the replica connections and balancer.
//
// Returns error when a replica connection cannot be opened or pinged.
func (c *Container) attachReplicas(
	ctx context.Context,
	name string,
	reg *DatabaseRegistration,
	database *sql.DB,
	instance *databaseInstance,
) error {
	if len(reg.Replicas) == 0 {
		return nil
	}

	replicaDriverName := cmp.Or(reg.DriverName, reg.EngineConfig.DriverName)

	replicaConnections, balancerPool, replicaError := c.openReplicas(ctx, name, replicaDriverName, reg)
	if replicaError != nil {
		if reg.DB == nil {
			_ = database.Close()
		}
		return fmt.Errorf("replicas: %w", replicaError)
	}

	instance.replicas = replicaConnections
	instance.reader = &replicaBalancer{pool: balancerPool, counter: atomic.Uint64{}}

	return nil
}

// createMigrationServiceForInstance creates a migration service for a database instance
// if a migration filesystem is configured.
//
// Takes database (*sql.DB) which is the database connection for migrations.
// Takes name (string) which identifies the database for logging.
// Takes reg (*DatabaseRegistration) which provides the database registration and
// migration configuration.
//
// Returns sqldb_domain.MigrationService which is the migration service, or nil when no
// migration filesystem is configured.
// Returns error when the registration has no engine or its dialect has no migration
// backend.
func (*Container) createMigrationServiceForInstance(
	ctx context.Context,
	database *sql.DB,
	name string,
	reg *DatabaseRegistration,
) (sqldb_domain.MigrationService, error) {
	if reg.MigrationFS == nil {
		return nil, nil
	}
	if reg.EngineConfig.Engine == nil {
		return nil, fmt.Errorf("creating migration service for %q: %w", name, sqldb_domain.ErrNoSQLToolchain)
	}

	ctx, l := logger_domain.From(ctx, log)

	directory := resolveMigrationDirectory(reg.MigrationFS, reg.MigrationDirectory)
	if !hasSQLFiles(reg.MigrationFS, directory) {
		l.Warn(ctx, "No migration files found, so no migrations will be applied for this database. "+
			"Check that MigrationDirectory names the directory within MigrationFS that holds the .sql files",
			logger_domain.String(logFieldDatabaseName, name),
			logger_domain.String("directory", directory))
	}

	migrator, err := reg.EngineConfig.Engine.Toolchain().NewMigrationService(
		database,
		migrationDialectFor(name, reg),
		reg.MigrationFS,
		directory,
		sqldb_domain.BuildMigrationServiceConfig(reg.MigrationOptions...),
	)
	if err != nil {
		return nil, fmt.Errorf("creating migration service for %q: %w", name, err)
	}

	if err := adoptSharedMigrationHistory(ctx, database, name, reg, directory, migrator); err != nil {
		return nil, fmt.Errorf("adopting shared migration history for %q: %w", name, err)
	}

	l.Internal(ctx, "Migration service created",
		logger_domain.String(logFieldDatabaseName, name),
		logger_domain.String("directory", directory))

	return migrator, nil
}

// createSeedServiceForInstance creates a seed service from the registration's SeedFS, or
// returns nil when no seed filesystem is configured.
//
// Takes database (*sql.DB) which is the open database connection.
// Takes name (string) which identifies the database for logging.
// Takes reg (*DatabaseRegistration) which provides seed configuration.
//
// Returns sqldb_domain.SeedService which runs seeds, or nil when SeedFS is not set.
// Returns error when the registration has no engine or its dialect has no seed backend.
func (*Container) createSeedServiceForInstance(
	ctx context.Context,
	database *sql.DB,
	name string,
	reg *DatabaseRegistration,
) (sqldb_domain.SeedService, error) {
	if reg.SeedFS == nil {
		return nil, nil
	}
	if reg.EngineConfig.Engine == nil {
		return nil, fmt.Errorf("creating seed service for %q: %w", name, sqldb_domain.ErrNoSQLToolchain)
	}

	_, l := logger_domain.From(ctx, log)

	directory := cmp.Or(reg.SeedDirectory, ".")
	seeder, err := reg.EngineConfig.Engine.Toolchain().NewSeedService(database, resolveMigrationDialect(reg), reg.SeedFS, directory)
	if err != nil {
		return nil, fmt.Errorf("creating seed service for %q: %w", name, err)
	}

	l.Internal(ctx, "Seed service created",
		logger_domain.String(logFieldDatabaseName, name),
		logger_domain.String("directory", directory))

	return seeder, nil
}

// resolveMigrationDirectory returns the directory within fsys to read migrations from.
//
// An explicit directory is returned unchanged. Otherwise "migrations" is used when fsys
// has such a directory, and the root of fsys when it does not.
//
// Takes fsys (fs.FS) which is the migration filesystem.
// Takes configured (string) which is the registration's MigrationDirectory.
//
// Returns string which is the directory to read migrations from.
func resolveMigrationDirectory(fsys fs.FS, configured string) string {
	if configured != "" {
		return configured
	}
	if info, err := fs.Stat(fsys, defaultMigrationDirectory); err == nil && info.IsDir() {
		return defaultMigrationDirectory
	}
	return "."
}

// hasSQLFiles reports whether directory within fsys holds at least one .sql file.
//
// Takes fsys (fs.FS) which is the filesystem to inspect.
// Takes directory (string) which is the directory within fsys.
//
// Returns bool which is true when a .sql file is present.
func hasSQLFiles(fsys fs.FS, directory string) bool {
	matches, err := fs.Glob(fsys, path.Join(directory, "*.sql"))
	return err == nil && len(matches) > 0
}

// migrationDialectFor returns the dialect a database's migration service uses.
//
// Piko's own registry and orchestrator migration sets each record into their own history
// table, so they never collide with each other or with the application's migrations when
// they share one database. An explicit HistoryTable on the dialect always wins.
//
// Takes name (string) which is the registered database name.
// Takes reg (*DatabaseRegistration) which provides the dialect candidates.
//
// Returns sqldb_dto.DialectConfig which selects the backend and history table.
func migrationDialectFor(name string, reg *DatabaseRegistration) sqldb_dto.DialectConfig {
	dialect := resolveMigrationDialect(reg)
	if dialect.HistoryTable != "" {
		return dialect
	}
	switch name {
	case DatabaseNameRegistry:
		dialect.HistoryTable = registryMigrationHistoryTable
	case DatabaseNameOrchestrator:
		dialect.HistoryTable = orchestratorMigrationHistoryTable
	}
	return dialect
}

// resolveMigrationDialect selects the engine's dialect when available, otherwise the
// registration's dialect.
//
// Takes reg (*DatabaseRegistration) which provides both candidates.
//
// Returns sqldb_dto.DialectConfig which selects the backend.
func resolveMigrationDialect(reg *DatabaseRegistration) sqldb_dto.DialectConfig {
	if reg.EngineConfig.MigrationDialect.IsConfigured() {
		return reg.EngineConfig.MigrationDialect
	}
	return reg.MigrationDialect
}

// openReplicas opens all replica connections for a database registration and returns them
// as both a flat slice of *sql.DB (for health checks and cleanup) and a weighted pool of
// DBTX (for the balancer).
//
// Takes name (string) which identifies the database for logging.
// Takes driverName (string) which is the database/sql driver name.
// Takes registration (*DatabaseRegistration) which provides the replica connection
// configuration.
//
// Returns []*sql.DB which holds the opened replica connections.
// Returns []DBTX which holds the weighted pool for the balancer.
// Returns error when a replica connection cannot be opened or pinged.
func (*Container) openReplicas(
	ctx context.Context,
	name string,
	driverName string,
	registration *DatabaseRegistration,
) ([]*sql.DB, []DBTX, error) {
	_, l := logger_domain.From(ctx, log)

	var replicaConnections []*sql.DB
	var balancerPool []DBTX

	for replicaIndex, replica := range registration.Replicas {
		if ctx.Err() != nil {
			closeAllConnections(replicaConnections)
			return nil, nil, ctx.Err()
		}

		replicaDB, openError := sql.Open(driverName, replica.DSN)
		if openError != nil {
			closeAllConnections(replicaConnections)
			return nil, nil, fmt.Errorf("replica %d open: %w", replicaIndex, openError)
		}

		configureReplicaPool(replicaDB, registration, &replica)

		if pingError := replicaDB.PingContext(ctx); pingError != nil {
			_ = replicaDB.Close()
			closeAllConnections(replicaConnections)
			return nil, nil, fmt.Errorf("replica %d ping: %w", replicaIndex, pingError)
		}

		shutdown.Register(ctx, fmt.Sprintf("Database-%s-replica-%d", name, replicaIndex), func(_ context.Context) error {
			return replicaDB.Close()
		})

		replicaConnections = append(replicaConnections, replicaDB)

		weight := replica.Weight
		if weight <= 0 {
			weight = 1
		}
		for range weight {
			balancerPool = append(balancerPool, replicaDB)
		}

		l.Internal(ctx, "Replica connection opened",
			logger_domain.String(logFieldDatabaseName, name),
			logger_domain.Int("replica", replicaIndex),
			logger_domain.Int("weight", weight))
	}

	return replicaConnections, balancerPool, nil
}

// closeAllInstances closes every database instance (primary + replicas), logging errors
// for primaries.
//
// Takes instances (map[string]*databaseInstance) which holds the instances to close.
func closeAllInstances(ctx context.Context, instances map[string]*databaseInstance) {
	_, l := logger_domain.From(ctx, log)
	for name, instance := range instances {
		closeAllConnections(instance.replicas)
		if instance.externallyOwned {
			continue
		}
		if closeError := instance.db.Close(); closeError != nil {
			l.Error(ctx, "Failed to close database during rollback",
				logger_domain.String(logFieldDatabaseName, name),
				logger_domain.Error(closeError))
		}
	}
}

// closeAllConnections closes every connection in the slice, ignoring errors.
//
// Takes connections ([]*sql.DB) which holds the connections to close.
func closeAllConnections(connections []*sql.DB) {
	for _, connection := range connections {
		_ = connection.Close()
	}
}

// configureReplicaPool applies pool settings to a replica connection, using the replica's
// own values when non-zero and falling back to the primary's settings from the
// registration.
//
// Takes replicaDB (*sql.DB) which is the replica connection to configure.
// Takes registration (*DatabaseRegistration) which provides fallback pool settings from
// the primary.
// Takes replica (*Replica) which provides replica-specific pool overrides.
func configureReplicaPool(replicaDB *sql.DB, registration *DatabaseRegistration, replica *Replica) {
	maxOpenConnections := registration.MaxOpenConns
	if replica.MaxOpenConns > 0 {
		maxOpenConnections = replica.MaxOpenConns
	}
	if maxOpenConnections > 0 {
		replicaDB.SetMaxOpenConns(maxOpenConnections)
	}

	maxIdleConnections := registration.MaxIdleConns
	if replica.MaxIdleConns > 0 {
		maxIdleConnections = replica.MaxIdleConns
	}
	if maxIdleConnections > 0 {
		replicaDB.SetMaxIdleConns(maxIdleConnections)
	}

	connectionMaxLifetime := registration.ConnMaxLifetime
	if replica.ConnMaxLifetime > 0 {
		connectionMaxLifetime = replica.ConnMaxLifetime
	}
	if connectionMaxLifetime > 0 {
		replicaDB.SetConnMaxLifetime(connectionMaxLifetime)
	}

	connectionMaxIdleTime := registration.ConnMaxIdleTime
	if replica.ConnMaxIdleTime > 0 {
		connectionMaxIdleTime = replica.ConnMaxIdleTime
	}
	if connectionMaxIdleTime > 0 {
		replicaDB.SetConnMaxIdleTime(connectionMaxIdleTime)
	}
}
