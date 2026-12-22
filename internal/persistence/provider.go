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

package persistence

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sync"

	cache_adapters_otter "piko.sh/piko/internal/cache/cache_adapters/provider_otter"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/limitutil"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_dal"
	orchestrator_otter "piko.sh/piko/internal/orchestrator/orchestrator_dal/otter"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_dal"
	registry_otter "piko.sh/piko/internal/registry/registry_dal/otter"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/wal/wal_adapters/driven_disk"
	"piko.sh/piko/internal/wal/wal_domain"
	clockpkg "piko.sh/piko/wdk/clock"
)

const (
	// defaultRegistryCapacity is the default capacity for the registry cache.
	defaultRegistryCapacity = 100_000

	// defaultOrchestratorCapacity is the default capacity for the orchestrator.
	defaultOrchestratorCapacity = 100_000

	// defaultSnapshotThreshold is the default number of operations before a cache snapshot
	// is triggered.
	defaultSnapshotThreshold = 10_000
)

var (
	// errProviderNotConnected is returned when an operation is attempted on an otter
	// persistence provider that has not been connected.
	errProviderNotConnected = errors.New("otter provider not connected")

	// log is the package-level logger for the persistence package.
	log = logger_domain.GetLogger("piko/internal/persistence")
)

// Config holds settings for the otter persistence provider.
type Config struct {
	// Persistence sets up optional WAL-based persistence. When nil or Enabled is false, the
	// cache works only in memory.
	Persistence *PersistenceProviderConfig

	// Clock supplies store timestamps and time comparisons; nil uses the real clock.
	Clock clockpkg.Clock

	// RegistryCapacity is the maximum number of registry artefacts to store. Defaults to
	// 100,000 if zero or negative.
	RegistryCapacity int64

	// MaxPendingHints limits queued garbage collection hints. Zero uses the registry default.
	MaxPendingHints int

	// OrchestratorCapacity is the maximum number of orchestrator tasks to store. Defaults to
	// 100,000 if zero or negative.
	OrchestratorCapacity int64
}

// PersistenceProviderConfig configures WAL-based persistence for the provider.
type PersistenceProviderConfig struct {
	// WALDir is the folder path for write-ahead log and snapshot files. Defaults to
	// ".piko/wal/persistence" if empty.
	WALDir string

	// SnapshotThreshold is the number of WAL entries before triggering a snapshot. Defaults
	// to 10,000 if zero.
	SnapshotThreshold int

	// Enabled controls whether persistence is active. When false, the caches operate purely
	// in memory.
	Enabled bool

	// SyncMode controls how writes are saved to disk. Defaults to SyncModeBatched for good
	// speed with data safety.
	SyncMode wal_domain.SyncMode

	// TaskData limits the nesting depth and value count of each payload and result.
	//
	// The zero value uses the defaults. ConfigureFrameLimits sets the record size limit.
	TaskData orchestrator_domain.TaskDataCodec
}

// Provider implements the persistence port using an in-memory otter cache.
type Provider struct {
	*connection
	changing chan struct{}
	config   Config
	mu       sync.RWMutex
}

// connection owns the handles of one successful recovery. A failed attempt
// closes its own handles and never publishes either factory.
type connection struct {
	registry         *otterRegistryDALFactory
	orchestrator     *otterOrchestratorDALFactory
	ownerLock        *ownerLock
	persistentCaches []interface{ Close(context.Context) error }
	ownerPID         int
	secondary        bool
}

// NewProvider creates a new Otter persistence provider.
//
// Takes config (Config) which specifies cache settings.
//
// Returns *Provider which is the uninitialised provider. Call Connect to establish the
// caches.
func NewProvider(config Config) *Provider {
	if config.Persistence != nil {
		config.Persistence = new(*config.Persistence)
	}
	provider := &Provider{}
	provider.config = config
	return provider
}

// Connect opens the registry and task caches unless the provider is already connected.
//
// Returns error when the cache cannot be created.
//
// Concurrency: The provider serialises connection attempts.
func (p *Provider) Connect(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	if err := p.beginChange(ctx); err != nil {
		return err
	}
	defer p.finishChange()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if p.connection != nil {
		return nil
	}

	registryCapacity := limitutil.PositiveOr(p.config.RegistryCapacity, defaultRegistryCapacity)
	orchestratorCapacity := limitutil.PositiveOr(p.config.OrchestratorCapacity, defaultOrchestratorCapacity)
	if registryCapacity > math.MaxInt || orchestratorCapacity > math.MaxInt {
		return errors.New("cache capacity exceeds the platform entry limit")
	}

	next := &connection{}
	if err := p.open(ctx, next, registryCapacity, orchestratorCapacity); err != nil {
		return errors.Join(err, next.close(context.WithoutCancel(ctx)))
	}

	p.mu.Lock()
	p.connection = next
	p.mu.Unlock()

	l.Internal(ctx, "Otter persistence provider connected",
		logger_domain.Int64("registry_capacity", registryCapacity),
		logger_domain.Int64("orchestrator_capacity", orchestratorCapacity),
		logger_domain.Bool("persistence_enabled", p.persistenceEnabled()))
	return nil
}

// Close detaches the factories together before releasing their resources.
func (p *Provider) Close(ctx context.Context) error {
	if err := p.beginChange(ctx); err != nil {
		return err
	}
	defer p.finishChange()
	p.mu.Lock()
	old := p.connection
	p.connection = nil
	p.mu.Unlock()
	if old == nil {
		return nil
	}
	return old.close(context.WithoutCancel(ctx))
}

func (c *connection) close(ctx context.Context) error {
	var errs []error
	if c.orchestrator != nil {
		if err := c.orchestrator.dal.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing orchestrator DAL: %w", err))
		}
	}
	if c.registry != nil {
		if err := c.registry.dal.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing registry DAL: %w", err))
		}
	}
	for _, cache := range c.persistentCaches {
		if err := cache.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("closing persistent cache: %w", err))
		}
	}
	if err := c.ownerLock.release(); err != nil {
		errs = append(errs, fmt.Errorf("releasing persistence directory: %w", err))
	}
	return errors.Join(errs...)
}

// Checkpoint flushes a durable snapshot of every persistent cache.
//
// Returns the joined error of every cache that failed to flush, so a failed generation
// seed surfaces loudly instead of silently producing an empty binary.
//
// Checkpoints finish before a concurrent shutdown closes the caches.
func (p *Provider) Checkpoint(ctx context.Context) error {
	if err := p.beginChange(ctx); err != nil {
		return err
	}
	defer p.finishChange()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if p.connection == nil {
		return nil
	}

	var errs []error
	for _, cache := range p.persistentCaches {
		if err := context.Cause(ctx); err != nil {
			errs = append(errs, err)
			break
		}
		if checkpointer, ok := cache.(interface{ Checkpoint(context.Context) error }); ok {
			if err := checkpointer.Checkpoint(ctx); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// GetDatabaseType returns the type of database backend in use.
//
// Returns DatabaseType which is always DatabaseTypeOtter for this provider.
func (*Provider) GetDatabaseType() DatabaseType {
	return DatabaseTypeOtter
}

// HealthCheck verifies the provider is operational.
//
// Returns error which is always nil for in-memory storage.
//
// Safe for concurrent use.
func (p *Provider) HealthCheck(_ context.Context) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.connection == nil {
		return errProviderNotConnected
	}
	return nil
}

// GetHealthDetails returns provider-specific health metrics.
//
// Returns map[string]any which contains health information including provider name,
// connection state, and cache capacities.
//
// Safe for concurrent use. Protected by a read lock on the provider mutex.
func (p *Provider) GetHealthDetails(_ context.Context) map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return map[string]any{
		"provider":              "otter",
		"connected":             p.connection != nil,
		"registry_capacity":     p.config.RegistryCapacity,
		"orchestrator_capacity": p.config.OrchestratorCapacity,
	}
}

// RunMigrations does nothing for in-memory storage.
//
// Returns error which is always nil.
func (*Provider) RunMigrations(_ context.Context) error {
	return nil
}

// RegistryDALFactory returns a factory for creating Registry data access layers.
//
// Returns RegistryDALFactory which provides registry DAL instances.
// Returns error when called before Connect has been called.
//
// Safe for concurrent use.
func (p *Provider) RegistryDALFactory() (RegistryDALFactory, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.connection == nil {
		return nil, errProviderNotConnected
	}
	return p.registry, nil
}

// OrchestratorDALFactory returns a factory for creating Orchestrator data access layers.
//
// Returns OrchestratorDALFactory which provides orchestrator DAL instances.
// Returns error when called before Connect has been called.
//
// Safe for concurrent use.
func (p *Provider) OrchestratorDALFactory() (OrchestratorDALFactory, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.connection == nil {
		return nil, errProviderNotConnected
	}
	return p.orchestrator, nil
}

// IsSecondary reports whether another process owns the persistence directory, so this
// process runs from an in-memory copy of it and writes nothing there.
//
// Returns bool which is true for a secondary.
//
// Safe for concurrent use.
func (p *Provider) IsSecondary() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.connection != nil && p.secondary
}

// WriteRegistrySnapshot saves the current registry under dir in the persistence format.
//
// A secondary can export a build's registry for the embedded runtime without writing
// to the active persistence directory.
//
// Takes dir (string) which names the destination directory.
//
// Returns error when persistence is not active or the snapshot cannot be written.
//
// Shutdown waits for an active snapshot to finish.
func (p *Provider) WriteRegistrySnapshot(ctx context.Context, dir string) error {
	if err := p.beginChange(ctx); err != nil {
		return err
	}
	defer p.finishChange()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if p.connection == nil || len(p.persistentCaches) == 0 {
		return errProviderNotConnected
	}
	cache, ok := p.persistentCaches[0].(interface {
		SnapshotEntries() []wal_domain.Entry[string, *registry_dto.ArtefactMeta]
	})
	if !ok {
		return errors.New("registry cache cannot export a snapshot")
	}
	config := p.config.Persistence
	walConfig := buildWALConfig(dir, "registry", config.SyncMode, limitutil.PositiveOr(config.SnapshotThreshold, defaultSnapshotThreshold))
	snapshot, err := driven_disk.NewDiskSnapshot(ctx, walConfig,
		driven_disk.NewBinaryCodec[string, *registry_dto.ArtefactMeta](StringKeyCodec{}, config.artefactCodec()))
	if err != nil {
		return fmt.Errorf("creating registry snapshot under %s: %w", dir, err)
	}
	var saveErr, closeErr error
	if err := snapshot.Save(ctx, cache.SnapshotEntries()); err != nil {
		saveErr = fmt.Errorf("writing registry snapshot under %s: %w", dir, err)
	}
	if err := snapshot.Close(); err != nil {
		closeErr = fmt.Errorf("closing registry snapshot under %s: %w", dir, err)
	}
	return errors.Join(saveErr, closeErr)
}

// beginChange serialises recovery, snapshots and shutdown. Readers see the
// published connection while the next operation waits for disk I/O.
func (p *Provider) beginChange(ctx context.Context) error {
	for {
		p.mu.Lock()
		done := p.changing
		if done == nil {
			p.changing = make(chan struct{})
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

func (p *Provider) finishChange() {
	p.mu.Lock()
	close(p.changing)
	p.changing = nil
	p.mu.Unlock()
}

// electOwner claims the persistence directory or loads a read-only copy when another
// process owns it.
//
// Returns error when the directory's lock cannot be taken for any other reason.
//
// The candidate connection has yet to be published.
func (p *Provider) electOwner(ctx context.Context, next *connection) error {
	lock, ownerPID, err := acquireOwnerLock(p.walDir())
	switch {
	case err == nil:
		next.ownerLock = lock
		next.secondary = false
		return nil
	case errors.Is(err, errOwnerLockHeld):
		next.secondary = true
		next.ownerPID = ownerPID
		ctx, l := logger_domain.From(ctx, log)
		l.Notice(ctx, "Another piko instance owns .piko; running with an in-memory copy and writing nothing to it",
			logger_domain.Int("owner_pid", ownerPID),
			logger_domain.String("dir", p.walDir()))
		return nil
	default:
		return fmt.Errorf("electing the persistence directory's owner: %w", err)
	}
}

func (p *Provider) open(ctx context.Context, next *connection, registryCapacity, orchestratorCapacity int64) error {
	orchestratorOpts := []orchestrator_otter.Option{orchestrator_otter.WithClock(p.config.Clock)}
	if p.persistenceEnabled() {
		if err := p.electOwner(ctx, next); err != nil {
			return err
		}
		registry, tasks, err := p.createPersistentCaches(ctx, registryCapacity, next)
		if err != nil {
			return fmt.Errorf("creating persistent caches: %w", err)
		}
		next.persistentCaches = append(next.persistentCaches, registry)
		if tasks != nil {
			next.persistentCaches = append(next.persistentCaches, tasks)
			orchestratorOpts = append(orchestratorOpts, orchestrator_otter.WithCache(tasks))
		}
		recovered, restoreErr := registry_otter.Restore(ctx, registry, p.config.MaxPendingHints)
		if restoreErr != nil {
			return fmt.Errorf("restoring registry: %w", restoreErr)
		}
		next.registry = &otterRegistryDALFactory{dal: recovered}
	} else {
		registry, err := registry_otter.NewOtterDAL(registry_otter.Config{Capacity: registryCapacity, MaxPendingHints: p.config.MaxPendingHints})
		if err != nil {
			return fmt.Errorf("creating registry DAL: %w", err)
		}
		next.registry = &otterRegistryDALFactory{dal: registry}
	}
	orchestrator, err := orchestrator_otter.NewOtterDAL(orchestrator_otter.Config{
		Capacity: orchestratorCapacity,
	}, orchestratorOpts...)
	if err != nil {
		return fmt.Errorf("creating orchestrator DAL: %w", err)
	}
	next.orchestrator = &otterOrchestratorDALFactory{dal: orchestrator}
	if p.persistenceEnabled() && !next.secondary {
		rebuildIndexes(ctx, orchestrator)
	}
	return context.Cause(ctx)
}

// walDir returns the persistence directory.
//
// Returns string which is the configured directory, or the default.
func (p *Provider) walDir() string {
	if p.config.Persistence != nil && p.config.Persistence.WALDir != "" {
		return p.config.Persistence.WALDir
	}
	return ".piko/wal/persistence"
}

// persistenceEnabled reports whether WAL-based persistence is configured and active.
//
// Returns bool which is true when persistence is both configured and enabled.
func (p *Provider) persistenceEnabled() bool {
	return p.config.Persistence != nil && p.config.Persistence.Enabled
}

// createPersistentCaches creates caches with WAL persistence enabled.
//
// Takes registryCapacity (int64) which sets the maximum registry cache size. The task
// cache is unbounded, so the orchestrator capacity does not apply to it.
//
// Returns cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta] which is the
// WAL-backed artefact metadata cache.
// Returns cache_domain.ProviderPort[string, *orchestrator_domain.Task] which is the
// WAL-backed task cache, or nil on a secondary, whose queue lives only in memory.
// Returns error when cache creation fails.
func (p *Provider) createPersistentCaches(ctx context.Context, registryCapacity int64, next *connection) (
	registryCache cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta],
	orchCache cache_domain.ProviderPort[string, *orchestrator_domain.Task],
	err error,
) {
	config := p.config.Persistence
	walDir := p.walDir()

	syncMode := config.SyncMode
	if syncMode == wal_domain.SyncModeDefault {
		syncMode = wal_domain.SyncModeBatched
	}

	snapshotThreshold := limitutil.PositiveOr(config.SnapshotThreshold, defaultSnapshotThreshold)

	registryOpts := newOtterCacheOptions[string, *registry_dto.ArtefactMeta](
		int(registryCapacity),
		cache_adapters_otter.PersistenceConfig[string, *registry_dto.ArtefactMeta]{
			Enabled:    true,
			WALConfig:  buildWALConfig(walDir, "registry", syncMode, snapshotThreshold),
			KeyCodec:   StringKeyCodec{},
			ValueCodec: config.artefactCodec(),
			ReadOnly:   next.secondary,

			QuarantineCorrupt: false,
		},
	)

	registryCache, err = cache_adapters_otter.OtterProviderFactory(registryOpts)
	if err != nil {
		registryDir := filepath.Join(walDir, "registry")
		return nil, nil, fmt.Errorf("opening the artefact registry in %s: %w; "+
			"if it is damaged or was written by a newer piko, move that directory aside and "+
			"run `piko build` to rebuild it", registryDir, err)
	}

	if next.secondary {
		return registryCache, nil, nil
	}

	orchestratorOpts := newOtterCacheOptions[string, *orchestrator_domain.Task](
		0,
		cache_adapters_otter.PersistenceConfig[string, *orchestrator_domain.Task]{
			Enabled:    true,
			WALConfig:  buildWALConfig(walDir, "orchestrator", syncMode, snapshotThreshold),
			KeyCodec:   StringKeyCodec{},
			ValueCodec: config.taskCodec(),
			ReadOnly:   next.secondary,

			QuarantineCorrupt: true,
		},
	)

	orchCache, err = cache_adapters_otter.OtterProviderFactory(orchestratorOpts)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("creating orchestrator cache with WAL: %w", err),
			registryCache.Close(context.WithoutCancel(ctx)))
	}

	return registryCache, orchCache, nil
}

// otterRegistryDALFactory creates registry data access layers from a shared otter DAL. It
// implements the RegistryDALFactory interface.
type otterRegistryDALFactory struct {
	// dal holds the registry data access layer instance.
	dal registry_dal.RegistryDALWithTx
}

// NewRegistryDAL returns the shared otter registry DAL.
//
// Returns any which is the otter registry DAL.
// Returns error which is always nil.
func (f *otterRegistryDALFactory) NewRegistryDAL() (any, error) {
	return f.dal, nil
}

// otterOrchestratorDALFactory creates orchestrator DALs from a shared otter DAL. It
// implements OrchestratorDALFactory.
type otterOrchestratorDALFactory struct {
	// dal holds the cached OrchestratorDAL instance.
	dal orchestrator_dal.OrchestratorDALWithTx
}

// NewOrchestratorDAL returns the shared otter orchestrator DAL.
//
// Returns any which is the otter orchestrator DAL instance.
// Returns error which is always nil.
func (f *otterOrchestratorDALFactory) NewOrchestratorDAL() (any, error) {
	return f.dal, nil
}

// rebuildIndexes calls RebuildIndexes on the given DAL if it implements the method.
//
// Takes dal (any) which is checked for a RebuildIndexes method.
func rebuildIndexes(ctx context.Context, dal any) {
	if rebuilder, ok := dal.(interface{ RebuildIndexes(context.Context) }); ok {
		rebuilder.RebuildIndexes(ctx)
	}
}

// buildWALConfig creates a WAL configuration for a given subdirectory.
//
// Takes walDir (string) which is the base directory for WAL files.
// Takes subDir (string) which is the subdirectory name within walDir.
// Takes syncMode (wal_domain.SyncMode) which controls how writes are synced.
// Takes snapshotThreshold (int) which sets when snapshots are triggered.
//
// Returns wal_domain.Config which is the complete configuration with defaults applied.
func buildWALConfig(walDir, subDir string, syncMode wal_domain.SyncMode, snapshotThreshold int) wal_domain.Config {
	return wal_domain.Config{
		Dir:                  filepath.Join(walDir, subDir),
		SyncMode:             syncMode,
		SnapshotThreshold:    snapshotThreshold,
		WALFileName:          "",
		SnapshotFileName:     "",
		BatchSyncInterval:    0,
		BatchSyncCount:       0,
		MaxWALSize:           0,
		CompressionLevel:     0,
		EnableCompression:    false,
		DisableAlignedWrites: false,
		QueueTimeout:         wal_domain.DefaultQueueTimeout,
	}.WithDefaults()
}

// newOtterCacheOptions creates otter cache options with the given entry limit and
// provider-specific settings, leaving every other option at its default.
//
// Takes maximumEntries (int) which caps the number of cached entries.
// Takes providerSpecific (any) which carries provider-specific configuration such as WAL
// persistence, or nil for none.
//
// Returns cache_dto.Options[K, V] which is the assembled cache configuration.
func newOtterCacheOptions[K comparable, V any](maximumEntries int, providerSpecific any) cache_dto.Options[K, V] {
	options := cache_dto.Options[K, V]{}
	options.MaximumEntries = maximumEntries
	options.ProviderSpecific = providerSpecific
	return options
}

// artefactCodec returns the codec for stored artefacts.
//
// Returns ArtefactMetaCodec which encodes and decodes artefacts.
func (*PersistenceProviderConfig) artefactCodec() ArtefactMetaCodec {
	return ArtefactMetaCodec{}
}

// taskCodec returns the codec for stored tasks with the configured limits.
//
// Returns TaskCodec which encodes and decodes tasks.
func (c *PersistenceProviderConfig) taskCodec() TaskCodec {
	return TaskCodec{Data: c.TaskData}
}
