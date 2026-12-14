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

package inspector_domain

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"sync"
	"time"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/quickpackages"
	"piko.sh/piko/internal/workbudget"
)

const (
	// defaultMaxTypeSessions bounds how many modules keep a resident session.
	defaultMaxTypeSessions = 4

	// memoryPressureNumerator over memoryPressureDenominator is the share of the process
	// memory limit past which resident sessions are dropped.
	memoryPressureNumerator = 9

	// memoryPressureDenominator is the denominator of the memory pressure share.
	memoryPressureDenominator = 10

	// liveHeapMetric is the runtime metric for the heap the last garbage collection found
	// live. Unswept garbage is left out, so a heap that the soft limit keeps collecting near
	// the limit is not mistaken for pressure.
	liveHeapMetric = "/gc/heap/live:bytes"
)

// loadOrigin names which kind of origin a type build serves, which decides whether it may
// reuse a long-lived session.
type loadOrigin uint8

const (
	// loadForOneShot selects a full package load for a one-shot build.
	loadForOneShot loadOrigin = iota

	// loadForLongLived allows a language server or development daemon to reload a valid
	// module session.
	loadForLongLived
)

// TypeSessionStats counts the quickpackages sessions a builder kept.
type TypeSessionStats struct {
	// Seeds counts full loads that seeded a session.
	Seeds int

	// Reloads counts incremental session reloads.
	Reloads int

	// Rebuilds counts the reloads that loaded the session's graph again from its listing,
	// because a root imported a package the session did not hold complete or a budget was
	// exceeded. Each is also counted in Reloads.
	Rebuilds int

	// ChangeSetReloads counts the reloads that read only the files the file watcher reported
	// changed. Each is also counted in Reloads.
	ChangeSetReloads int

	// Fallbacks counts reloads refused as stale, each followed by a full load.
	Fallbacks int

	// Dropped counts sessions evicted from the LRU or dropped under memory pressure.
	Dropped int

	// Resident is the number of sessions currently kept.
	Resident int
}

// typeSessionCache retains one session per module root and evicts sessions by recency or
// under memory pressure. Different modules may load concurrently, but builds of one
// module share its session serially.
type typeSessionCache struct {
	// sessions maps module roots to their sessions, under mu.
	sessions map[string]*quickpackages.Session

	// memoryPressure reports whether the process is close to its memory limit.
	memoryPressure func() bool

	// moduleLocks serialises loads per module root under mu. A lock is retained only while a
	// load holds or awaits it.
	moduleLocks map[string]*moduleLock

	// changeBases maps module roots to the file watcher version their session reflects,
	// under mu, for sessions seeded or reloaded while a watcher named changed files.
	changeBases map[string]uint64

	// order lists module roots from least to most recently used.
	order []string

	// stats counts the cache's work.
	stats TypeSessionStats

	// maxSessions bounds the resident sessions.
	maxSessions int

	// releaseGeneration counts releases of every session, under mu. A seed that started
	// before a release does not keep its session.
	releaseGeneration uint64

	// mu guards sessions, moduleLocks, order, stats and releaseGeneration.
	mu sync.Mutex
}

// watchedChanges reports whether a file watcher covers directories and names the files it
// reported changed since a version.
type watchedChanges interface {
	ReplaceTargetVersionsPort

	SourceChangeJournalPort
}

// moduleLock serialises one module root's loads and counts the loads holding or waiting
// for it.
type moduleLock struct {
	// slot serialises loads for one module and lets a waiter stop when its context ends.
	slot chan struct{}

	// users counts the loads holding or waiting for the lock, under the cache's mu.
	users int
}

// newTypeSessionCache creates an empty session cache.
//
// Returns *typeSessionCache which keeps at most defaultMaxTypeSessions sessions.
func newTypeSessionCache() *typeSessionCache {
	return &typeSessionCache{
		sessions:          make(map[string]*quickpackages.Session),
		memoryPressure:    heapNearMemoryLimit,
		moduleLocks:       make(map[string]*moduleLock),
		changeBases:       make(map[string]uint64),
		mu:                sync.Mutex{},
		order:             nil,
		stats:             TypeSessionStats{Seeds: 0, Reloads: 0, Rebuilds: 0, ChangeSetReloads: 0, Fallbacks: 0, Dropped: 0, Resident: 0},
		maxSessions:       defaultMaxTypeSessions,
		releaseGeneration: 0,
	}
}

// WithoutTypeSessions makes the development and editor origins run a full load for every
// build, as one-shot builds do.
//
// Returns TypeBuilderOption which disables sessions.
func WithoutTypeSessions() TypeBuilderOption {
	return func(m *TypeBuilder) {
		m.sessions = nil
	}
}

// WithMaxResidentModules sets the same upper bound on resident module sessions and
// external stores. Values below one leave the bound unchanged.
//
// Takes count (int) which is the number of modules.
//
// Returns TypeBuilderOption which sets the bound.
func WithMaxResidentModules(count int) TypeBuilderOption {
	return func(m *TypeBuilder) {
		if count < 1 {
			return
		}
		m.store.maxShards = count
		if m.sessions != nil {
			m.sessions.maxSessions = count
		}
	}
}

// ReleaseTypeSessions drops resident module sessions. An active load can finish with its
// session, but a load started before release cannot restore a dropped session.
//
// Returns int which is the number of sessions dropped.
//
// Concurrency: Drops the sessions under the session mutex. Active loads may finish.
func (m *TypeBuilder) ReleaseTypeSessions(ctx context.Context) int {
	if m.sessions == nil {
		return 0
	}
	m.sessions.mu.Lock()
	released := len(m.sessions.sessions)
	m.sessions.dropAllLocked()
	m.sessions.releaseGeneration++
	m.sessions.mu.Unlock()
	if released > 0 {
		_, l := logger_domain.From(ctx, log)
		l.Debug(ctx, "[INSPECTOR] Released idle type sessions.", logger_domain.Int("sessions", released))
	}
	return released
}

// SessionStats returns the counters of the builder's sessions.
//
// Returns TypeSessionStats which counts seeds, reloads, fallbacks and drops.
//
// Concurrency: Reads the counters and resident session count under the same lock.
func (m *TypeBuilder) SessionStats() TypeSessionStats {
	if m.sessions == nil {
		return TypeSessionStats{}
	}
	m.sessions.mu.Lock()
	defer m.sessions.mu.Unlock()
	stats := m.sessions.stats
	stats.Resident = len(m.sessions.sessions)
	return stats
}

// loadPackages reuses a valid session for a long-lived build and otherwise loads in full.
//
// Takes origin (loadOrigin) which names the build's origin.
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration,
// universe key and overlay.
//
// Returns packageLoad which holds the admitted packages and counters.
// Returns error when loading fails.
func (m *TypeBuilder) loadPackages(ctx context.Context, origin loadOrigin, request *inspector_dto.TypeBuildRequest) (packageLoad, error) {
	loader, isDefault := m.loader.(*defaultLoader)
	if !isDefault {
		loaded, err := m.loader.Load(ctx, request.Config, request.Overlay)
		stats := quickpackages.LoadStats{
			SourceHashes: nil, GoListInvocations: 1, ListingsRestored: 0, ExportDecodes: 0, PackagesTypeChecked: 0, PackagesListed: 0, PackagesCached: 0,
			PackagesSkipped: 0,
		}
		return packageLoad{packages: loaded, stats: stats, fromSession: false}, err
	}
	var loaded packageLoad
	var err error
	if !m.usesSession(origin, request.Config) || request.Universe.IsZero() {
		loaded, err = loadPackagesCounted(ctx, request.Config, request.Overlay, loader.budget)
	} else {
		loaded, err = m.sessions.load(ctx, request, sessionLoad{universe: request.Universe.String(), budget: loader.budget, changes: m.fingerprinter.sessionChanges()})
	}
	return loaded, err
}

// usesSession checks whether a long-lived build can use an enabled session with the
// default loader.
//
// Takes origin (loadOrigin) which names the build's origin.
// Takes config (inspector_dto.Config) which is the request's configuration.
//
// Returns bool which is true when the build reloads or seeds a session.
func (m *TypeBuilder) usesSession(origin loadOrigin, config inspector_dto.Config) bool {
	_, isDefault := m.loader.(*defaultLoader)
	return origin == loadForLongLived && isDefault && m.sessions != nil && sessionEligible(config)
}

// withSessionUniverse fills in the universe key of a request that will use a session and
// carries none, so the cache key and the session share one computation.
//
// The request keeps its original settings for a full load if key generation fails.
//
// Takes origin (loadOrigin) which names the build's origin.
// Takes request (*inspector_dto.TypeBuildRequest) which is the request to fill in.
func (m *TypeBuilder) withSessionUniverse(ctx context.Context, origin loadOrigin, request *inspector_dto.TypeBuildRequest) {
	if !request.Universe.IsZero() || !m.usesSession(origin, request.Config) {
		return
	}
	universe, err := m.fingerprinter.UniverseKey(ctx, request.Config)
	if err == nil {
		request.Universe = universe
	}
}

// sessionEligible reports whether the configuration selects the quick loader and names a
// module.
//
// Takes config (inspector_dto.Config) which is the request's configuration.
//
// Returns bool which is true when a session can serve it.
func sessionEligible(config inspector_dto.Config) bool {
	return !config.UseStandardLoader && config.ModuleName != ""
}

// sessionLoad carries what a session load needs besides the request.
type sessionLoad struct {
	// budget supplies type-check slots.
	budget *workbudget.Budget

	// changes names the files the file watcher reported changed, or is nil without such a
	// watcher.
	changes watchedChanges

	// universe is the request's universe key.
	universe string
}

// load reuses a module session or creates one if the session is missing or stale.
//
// Under memory pressure, the cache drops all sessions and loads packages without keeping
// a new session.
//
// Takes request (*inspector_dto.TypeBuildRequest) which supplies the configuration and
// overlay.
// Takes settings (sessionLoad) which supplies the universe key, slots and file watcher.
//
// Returns packageLoad which holds the admitted packages and counters.
// Returns error when locking, loading or package admission fails.
//
// Concurrency: The module lock covers the whole operation. The cache lock covers only
// access to shared state.
func (c *typeSessionCache) load(ctx context.Context, request *inspector_dto.TypeBuildRequest, settings sessionLoad) (packageLoad, error) {
	ctx, l := logger_domain.From(ctx, log)
	moduleRoot := request.Config.BaseDir
	unlock, err := c.lockModule(ctx, moduleRoot)
	if err != nil {
		return packageLoad{}, err
	}
	defer unlock()
	if c.memoryPressure() {
		c.mu.Lock()
		l.Debug(ctx, "[INSPECTOR] Dropping type sessions under memory pressure.", logger_domain.Int("sessions", len(c.sessions)))
		c.dropAllLocked()
		c.mu.Unlock()
		return loadPackagesCounted(ctx, request.Config, request.Overlay, settings.budget)
	}
	if session, ok := c.lookup(moduleRoot); ok {
		loaded, err := c.reload(ctx, session, request, settings)
		if err == nil || !errors.Is(err, quickpackages.ErrSessionStale) {
			return loaded, err
		}
		l.Internal(ctx, "[INSPECTOR] Type session is stale; loading in full and seeding a new one.",
			logger_domain.String("reason", err.Error()))
		c.mu.Lock()
		c.stats.Fallbacks++
		c.dropLocked(moduleRoot)
		c.mu.Unlock()
	}
	return c.seed(ctx, request, settings)
}

// diskChanges names the files a module's session must read on its next reload.
//
// Takes moduleRoot (string) which identifies the module.
// Takes session (*quickpackages.Session) which is the module's session.
// Takes changes (watchedChanges) which is the file watcher, or nil.
//
// Returns *quickpackages.DiskChanges which names the files, or is nil when the session
// must compare every file because there is no watcher, it does not cover the session's
// directories, or it cannot name every change since the session's version.
// Returns uint64 which is the watcher version the reload will reflect.
// Returns bool which is true when the version should be recorded after the reload.
//
// Concurrency: Reads the module's version under the cache lock. The caller holds the
// module lock.
func (c *typeSessionCache) diskChanges(moduleRoot string, session *quickpackages.Session, changes watchedChanges) (*quickpackages.DiskChanges, uint64, bool) {
	if changes == nil {
		return nil, 0, false
	}
	c.mu.Lock()
	base, tracked := c.changeBases[moduleRoot]
	c.mu.Unlock()
	if !tracked {
		return nil, changes.Version(), true
	}
	paths, head, known := changes.ChangesSince(base)
	if !known {
		return nil, head, true
	}
	if _, covered := changes.RootsVersion(session.RootDirectories()); !covered {
		return nil, head, true
	}
	return &quickpackages.DiskChanges{Paths: paths}, head, true
}

// recordChangeBase records the watcher version a module's session reflects.
//
// Takes moduleRoot (string) which identifies the module.
// Takes version (uint64) which is the version.
//
// Concurrency: takes mu. A module whose session was dropped meanwhile records nothing.
func (c *typeSessionCache) recordChangeBase(moduleRoot string, version uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, resident := c.sessions[moduleRoot]; resident {
		c.changeBases[moduleRoot] = version
	}
}

// lockModule serialises loads for one module root.
//
// Takes moduleRoot (string) which identifies the module.
//
// Returns func() which the caller must call once to release the lock, or nil on error.
// Returns error when the context ends before the lock is acquired.
//
// Concurrency: Loads for different module roots can proceed concurrently.
func (c *typeSessionCache) lockModule(ctx context.Context, moduleRoot string) (func(), error) {
	c.mu.Lock()
	lock, ok := c.moduleLocks[moduleRoot]
	if !ok {
		lock = &moduleLock{slot: make(chan struct{}, 1), users: 0}
		c.moduleLocks[moduleRoot] = lock
	}
	lock.users++
	c.mu.Unlock()
	select {
	case lock.slot <- struct{}{}:
	case <-ctx.Done():
		c.forgetModuleLockUser(moduleRoot, lock)
		return nil, fmt.Errorf("waiting for the module load lock: %w", context.Cause(ctx))
	}
	return func() {
		<-lock.slot
		c.forgetModuleLockUser(moduleRoot, lock)
	}, nil
}

// forgetModuleLockUser drops a user of the module lock and removes the lock when the last
// user leaves.
//
// Takes moduleRoot (string) which identifies the module.
// Takes lock (*moduleLock) which is the module's lock.
//
// Concurrency: The cache mutex guards the user count and lock table.
func (c *typeSessionCache) forgetModuleLockUser(moduleRoot string, lock *moduleLock) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lock.users--
	if lock.users == 0 {
		delete(c.moduleLocks, moduleRoot)
	}
}

// lookup returns a module's session.
//
// Takes moduleRoot (string) which identifies the module.
//
// Returns *quickpackages.Session which is the module's session.
// Returns bool which is false when the module has none.
//
// Concurrency: The cache lock protects session lookups.
func (c *typeSessionCache) lookup(moduleRoot string) (*quickpackages.Session, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	session, ok := c.sessions[moduleRoot]
	return session, ok
}

// reload brings a session up to date with a request.
//
// Takes session (*quickpackages.Session) which is the module's session.
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration and
// overlay.
// Takes settings (sessionLoad) which carries the universe key, slots and file watcher.
//
// Returns packageLoad which holds the admitted packages and counters.
// Returns error which wraps quickpackages.ErrSessionStale when the session must be
// reseeded, or any other load failure.
//
// Concurrency: Session reloads are serialised. The cache lock protects reload counters.
func (c *typeSessionCache) reload(
	ctx context.Context,
	session *quickpackages.Session,
	request *inspector_dto.TypeBuildRequest,
	settings sessionLoad,
) (packageLoad, error) {
	moduleRoot := request.Config.BaseDir
	startTime := time.Now()
	diskChanges, version, tracked := c.diskChanges(moduleRoot, session, settings.changes)
	roots, result, err := session.Reload(ctx, quickpackages.ReloadRequest{
		Overlay:     request.Overlay,
		DiskChanges: diskChanges,
		Universe:    settings.universe,
		Load:        configLoadOptions(ctx, request.Config, settings.budget),
	})
	if err != nil {
		return packageLoad{}, fmt.Errorf("reloading the type session: %w", err)
	}
	BuilderPackageLoadDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	if tracked {
		c.recordChangeBase(moduleRoot, version)
	}
	c.mu.Lock()
	c.stats.Reloads++
	if result.Rebuilt {
		c.stats.Rebuilds++
	}
	if diskChanges != nil {
		c.stats.ChangeSetReloads++
	}
	c.touchLocked(moduleRoot)
	c.mu.Unlock()
	admitted, err := admitLoadedPackages(ctx, roots, request.Config.TolerateTypeErrors)
	if err != nil {
		return packageLoad{}, err
	}
	return packageLoad{packages: admitted, stats: result.Stats, fromSession: true}, nil
}

// seed loads the module and creates a session for reuse.
//
// A package admission error can leave the new session in the cache.
//
// Takes request (*inspector_dto.TypeBuildRequest) which supplies the configuration and
// overlay.
// Takes settings (sessionLoad) which supplies the universe key, slots and file watcher.
//
// Returns packageLoad which holds the admitted packages and counters.
// Returns error when session creation or package admission fails.
//
// Concurrency: Loading runs outside the cache lock. A release during loading prevents the
// session from being kept.
func (c *typeSessionCache) seed(ctx context.Context, request *inspector_dto.TypeBuildRequest, settings sessionLoad) (packageLoad, error) {
	ctx, span, _ := log.Span(ctx, "seedTypeSession")
	defer span.End()
	c.mu.Lock()
	generation := c.releaseGeneration
	c.mu.Unlock()
	var version uint64
	if settings.changes != nil {
		version = settings.changes.Version()
	}
	BuilderPackageLoadCount.Add(ctx, 1)
	startTime := time.Now()
	session, roots, stats, err := quickpackages.NewSession(
		ctx,
		buildPackagesConfig(request.Config, request.Overlay),
		quickpackages.SessionOptions{
			Universe:           settings.universe,
			Load:               configLoadOptions(ctx, request.Config, settings.budget),
			MaxFileSetGrowth:   0,
			MaxSupersededBytes: 0,
			FullScanInterval:   0,
		},
		getLoadPatterns(request.Config.ModuleName, request.Overlay)...,
	)
	BuilderPackageLoadDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	if err != nil {
		BuilderPackageLoadErrorCount.Add(ctx, 1)
		return packageLoad{}, fmt.Errorf("seeding the type session: %w", err)
	}
	c.keepSeeded(request.Config.BaseDir, session, generation)
	if settings.changes != nil {
		c.recordChangeBase(request.Config.BaseDir, version)
	}
	admitted, err := admitLoadedPackages(ctx, roots, request.Config.TolerateTypeErrors)
	if err != nil {
		return packageLoad{}, err
	}
	return packageLoad{packages: admitted, stats: stats, fromSession: false}, nil
}

// keepSeeded records a seed and keeps its session, unless every session was released
// since the seed started.
//
// Takes moduleRoot (string) which identifies the module.
// Takes session (*quickpackages.Session) which is the new session.
// Takes generation (uint64) which is the release generation the seed started in.
//
// Concurrency: takes mu.
func (c *typeSessionCache) keepSeeded(moduleRoot string, session *quickpackages.Session, generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.Seeds++
	if c.releaseGeneration != generation {
		return
	}
	c.storeLocked(moduleRoot, session)
}

// storeLocked keeps a module's session as the most recently used, evicting the least
// recently used beyond the bound.
//
// Callers must hold mu.
//
// Takes moduleRoot (string) which identifies the module.
// Takes session (*quickpackages.Session) which is its session.
func (c *typeSessionCache) storeLocked(moduleRoot string, session *quickpackages.Session) {
	c.sessions[moduleRoot] = session
	c.touchLocked(moduleRoot)
	for len(c.order) > max(c.maxSessions, 1) {
		c.dropLocked(c.order[0])
	}
}

// touchLocked marks a module's session as the most recently used. A module whose session
// was dropped meanwhile stays dropped.
//
// Callers must hold mu.
//
// Takes moduleRoot (string) which identifies the module.
func (c *typeSessionCache) touchLocked(moduleRoot string) {
	if _, ok := c.sessions[moduleRoot]; !ok {
		return
	}
	if index := slices.Index(c.order, moduleRoot); index >= 0 {
		c.order = slices.Delete(c.order, index, index+1)
	}
	c.order = append(c.order, moduleRoot)
}

// dropLocked forgets a module's session.
//
// Callers must hold mu.
//
// Takes moduleRoot (string) which identifies the module.
func (c *typeSessionCache) dropLocked(moduleRoot string) {
	if _, ok := c.sessions[moduleRoot]; !ok {
		return
	}
	delete(c.sessions, moduleRoot)
	delete(c.changeBases, moduleRoot)
	if index := slices.Index(c.order, moduleRoot); index >= 0 {
		c.order = slices.Delete(c.order, index, index+1)
	}
	c.stats.Dropped++
}

// dropAllLocked forgets every session.
//
// Callers must hold mu.
func (c *typeSessionCache) dropAllLocked() {
	for _, moduleRoot := range slices.Clone(c.order) {
		c.dropLocked(moduleRoot)
	}
}

// heapNearMemoryLimit reports whether the heap the last garbage collection found live
// exceeds nine tenths of the process memory limit. Without a limit there is no pressure.
//
// Returns bool which is true under memory pressure.
func heapNearMemoryLimit() bool {
	limit := debug.SetMemoryLimit(-1)
	if limit <= 0 || limit == math.MaxInt64 {
		return false
	}
	sample := []metrics.Sample{{Name: liveHeapMetric, Value: metrics.Value{}}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return false
	}
	return sample[0].Value.Uint64() > uint64(limit)/memoryPressureDenominator*memoryPressureNumerator
}
