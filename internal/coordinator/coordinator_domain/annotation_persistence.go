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

package coordinator_domain

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/errgroup"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// persistedEntryLoadWorkers bounds the persisted entries loaded or written at once.
	persistedEntryLoadWorkers = 8

	// annotationEntryStoreComponent names the entry store in recovered panics.
	annotationEntryStoreComponent = "coordinator.annotationEntryStore"
)

var (
	// ErrAnnotationEntryNotFound reports that no persisted annotation entry is stored under
	// a key.
	ErrAnnotationEntryNotFound = errors.New("no persisted annotation entry under the key")

	// errNoAnnotationEntryStore reports annotation persistence constructed without a store.
	errNoAnnotationEntryStore = errors.New("annotation persistence needs an entry store")

	// errUnusablePersistedEntry reports a persisted entry that cannot serve a build.
	errUnusablePersistedEntry = errors.New("the persisted entry has no annotated template or carries editor scopes")
)

// persistedEntryLoader reads one persisted entry, with or without its annotated tree.
type persistedEntryLoader func(ctx context.Context, key string) (*PersistedAnnotationEntry, error)

// AnnotationEntryStorePort persists per-entry annotation results across processes.
//
// Stores must bound retained entries and support concurrent calls. On load, verify the
// entry version, Piko build identity and checksum. Treat invalid entries as misses.
type AnnotationEntryStorePort interface {
	// Load returns the entry persisted under key.
	//
	// Takes key (string) which is the entry-result key.
	//
	// Returns *PersistedAnnotationEntry which is the validated entry. Its AST shares the
	// loaded bytes and must not be written.
	// Returns error which wraps ErrAnnotationEntryNotFound when none is stored, or another
	// error when the stored entry is invalid, foreign or unreadable.
	Load(ctx context.Context, key string) (*PersistedAnnotationEntry, error)

	// LoadFacts validates a persisted entry and loads its facts and diagnostics. The result
	// has no tree or invocations and is marked TreeReleased.
	//
	// Takes key (string) which is the entry-result key.
	//
	// Returns *PersistedAnnotationEntry which is the validated entry without its tree.
	// Returns error which wraps ErrAnnotationEntryNotFound when none is stored, or another
	// error when the stored entry is invalid, foreign or unreadable.
	LoadFacts(ctx context.Context, key string) (*PersistedAnnotationEntry, error)

	// Store persists an entry under key, replacing any entry stored before.
	//
	// Takes key (string) which is the entry-result key.
	// Takes entry (*PersistedAnnotationEntry) which is read, never written.
	//
	// Returns error when the entry cannot be encoded or written. The entry is then not
	// persisted.
	Store(ctx context.Context, key string, entry *PersistedAnnotationEntry) error
}

// PersistedAnnotationEntry holds the component facts needed to compose a later build,
// excluding editor scopes and the virtual module.
type PersistedAnnotationEntry struct {
	// Result is the component's annotation result with nil EditorScopes and VirtualModule.
	Result *annotator_dto.AnnotationResult

	// StyleDigests maps each stylesheet the component imported through CSS @import to the
	// content hash it was annotated from.
	StyleDigests map[string]string

	// AssetIdentities maps each static asset file the component's annotation checked to the
	// identity it had then.
	AssetIdentities map[string]string

	// ShortScopeID is the deterministic short scope token assigned to the entry component.
	ShortScopeID string

	// ClosureFingerprint digests the short scope tokens of the entry's import closure.
	ClosureFingerprint string

	// Diagnostics holds the component's own annotation diagnostics.
	Diagnostics []*ast_domain.Diagnostic

	// PureRenderSummary holds a bounded syntactic pure-value expression summary of the
	// component's side-effect-free Render Response fields, or nil when unavailable.
	PureRenderSummary *annotator_dto.PureRenderSummary

	// RenderPurity holds strictly syntactic purity facts for the component's Render
	// function.
	RenderPurity annotator_dto.RenderPurityFacts

	// ClientRuntimeActive reports whether the project activated the client runtime when this
	// entry was annotated.
	ClientRuntimeActive bool
}

// AnnotationPersistenceStats counts what annotation persistence did since it was created.
type AnnotationPersistenceStats struct {
	// Loaded counts entries served from the store.
	Loaded uint64

	// Missed counts lookups that found no persisted entry.
	Missed uint64

	// Rejected counts persisted entries that failed validation and were ignored.
	Rejected uint64

	// Stored counts entries persisted.
	Stored uint64

	// StoreFailed counts entries that could not be persisted.
	StoreFailed uint64

	// Dropped counts builds whose entries were not persisted because the background writer
	// was busy or closed.
	Dropped uint64
}

// AnnotationPersistence controls whether full builds reuse and save component annotations
// across processes.
//
// Production and development builds can share the store concurrently. Editor requests
// build from their own sources.
type AnnotationPersistence struct {
	// store persists the entries, or nil to disable persistence.
	store AnnotationEntryStorePort

	// loaded counts entries served from the store.
	loaded atomic.Uint64

	// missed counts lookups that found no entry.
	missed atomic.Uint64

	// rejected counts invalid entries.
	rejected atomic.Uint64

	// stored counts entries persisted.
	stored atomic.Uint64

	// storeFailed counts entries that could not be persisted.
	storeFailed atomic.Uint64

	// dropped counts builds whose entries the background writer dropped.
	dropped atomic.Uint64
}

// NoPersistedAnnotations disables reading and writing persisted annotation entries.
//
// Returns *AnnotationPersistence which never persists.
func NoPersistedAnnotations() *AnnotationPersistence {
	return &AnnotationPersistence{
		store:       nil,
		loaded:      atomic.Uint64{},
		missed:      atomic.Uint64{},
		rejected:    atomic.Uint64{},
		stored:      atomic.Uint64{},
		storeFailed: atomic.Uint64{},
		dropped:     atomic.Uint64{},
	}
}

// PersistAnnotations enables full builds to load unchanged entries and save newly
// annotated entries.
//
// Takes store (AnnotationEntryStorePort) which persists the entries.
//
// Returns *AnnotationPersistence which persists entries.
// Returns error when the store is nil.
func PersistAnnotations(store AnnotationEntryStorePort) (*AnnotationPersistence, error) {
	if store == nil {
		return nil, errNoAnnotationEntryStore
	}
	persistence := NoPersistedAnnotations()
	persistence.store = store
	return persistence, nil
}

// WithAnnotationPersistence selects the coordinator's annotation persistence. Without it
// the coordinator uses NoPersistedAnnotations.
//
// Takes persistence (*AnnotationPersistence) which is the origin's capability.
//
// Returns CoordinatorOption which sets it.
func WithAnnotationPersistence(persistence *AnnotationPersistence) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.annotationPersistence = persistence
	}
}

// Persists reports whether the capability reads and writes a store.
//
// Returns bool which is false for NoPersistedAnnotations and nil.
func (p *AnnotationPersistence) Persists() bool {
	return p != nil && p.store != nil
}

// Stats reads the persistence counters during concurrent builds.
//
// Returns AnnotationPersistenceStats which holds the counts.
func (p *AnnotationPersistence) Stats() AnnotationPersistenceStats {
	if p == nil {
		return AnnotationPersistenceStats{}
	}
	return AnnotationPersistenceStats{
		Loaded:      p.loaded.Load(),
		Missed:      p.missed.Load(),
		Rejected:    p.rejected.Load(),
		Stored:      p.stored.Load(),
		StoreFailed: p.storeFailed.Load(),
		Dropped:     p.dropped.Load(),
	}
}

// load reads a persisted annotation entry.
//
// A store panic counts as a rejected entry.
//
// Takes key (string) which is a durable entry-result key.
// Takes loader (persistedEntryLoader) which reads the entry with or without its tree.
//
// Returns *entryResult which is the entry on a hit.
// Returns bool which is true when the store supplied a usable entry.
func (p *AnnotationPersistence) load(ctx context.Context, key string, loader persistedEntryLoader) (*entryResult, bool) {
	ctx, l := logger_domain.From(ctx, log)
	if !p.Persists() || key == "" {
		return nil, false
	}
	persisted, err := goroutine.SafeCall1(ctx, annotationEntryStoreComponent, func() (*PersistedAnnotationEntry, error) {
		return loader(ctx, key)
	})
	if errors.Is(err, ErrAnnotationEntryNotFound) {
		p.missed.Add(1)
		return nil, false
	}
	if err == nil && !persistedEntryUsable(persisted) {
		err = errUnusablePersistedEntry
	}
	if err != nil {
		p.rejected.Add(1)
		l.Trace(ctx, "Ignoring a persisted annotation entry", logger_domain.String("key", key), logger_domain.Error(err))
		return nil, false
	}
	p.loaded.Add(1)
	return &entryResult{
		result:              persisted.Result,
		styleDigests:        persisted.StyleDigests,
		assetIdentities:     persisted.AssetIdentities,
		shortScopeID:        persisted.ShortScopeID,
		closureFingerprint:  persisted.ClosureFingerprint,
		diagnostics:         persisted.Diagnostics,
		pureRenderSummary:   persisted.PureRenderSummary,
		renderPurity:        persisted.RenderPurity,
		clientRuntimeActive: persisted.ClientRuntimeActive,
	}, true
}

// loadAll retrieves persisted annotation entries, skipping each tree listed in factsOnly.
//
// A worker panic loses only the affected entry.
//
// Takes keys ([]string) which are durable entry-result keys.
// Takes factsOnly (map[string]struct{}) which holds the keys to load without their trees.
//
// Returns map[string]*entryResult which maps each valid key found to its entry.
//
// Concurrency: A bounded group of workers finishes before return.
func (p *AnnotationPersistence) loadAll(ctx context.Context, keys []string, factsOnly map[string]struct{}) map[string]*entryResult {
	loaded := make(map[string]*entryResult, len(keys))
	if !p.Persists() || len(keys) == 0 {
		return loaded
	}
	var loadedMu sync.Mutex
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(persistedEntryLoadWorkers)
	for _, key := range keys {
		group.Go(func() error {
			loader := p.store.Load
			if _, skipTree := factsOnly[key]; skipTree {
				loader = p.store.LoadFacts
			}
			entry, hit := p.load(groupCtx, key, loader)
			if !hit {
				return nil
			}
			loadedMu.Lock()
			loaded[key] = entry
			loadedMu.Unlock()
			return nil
		})
	}
	_ = group.Wait()
	return loaded
}

// persistAll writes annotation entries and waits for every worker before returning.
//
// A worker panic loses only that entry.
//
// Takes entries (map[string]*entryResult) which maps durable keys to entries that are
// read, never written.
func (p *AnnotationPersistence) persistAll(ctx context.Context, entries map[string]*entryResult) {
	if !p.Persists() || len(entries) == 0 {
		return
	}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(persistedEntryLoadWorkers)
	for key, entry := range entries {
		group.Go(func() error {
			p.persist(groupCtx, key, entry)
			return nil
		})
	}
	_ = group.Wait()
}

// persist writes an annotation entry to the store.
//
// Store errors and recovered panics count as failed writes. The first failure logs a
// warning and later failures log at trace level.
//
// Takes key (string) which is a durable entry-result key.
// Takes entry (*entryResult) which is read, never written.
func (p *AnnotationPersistence) persist(ctx context.Context, key string, entry *entryResult) {
	ctx, l := logger_domain.From(ctx, log)
	if !p.Persists() || key == "" || entry == nil {
		return
	}
	err := goroutine.SafeCall(ctx, annotationEntryStoreComponent, func() error {
		return p.store.Store(ctx, key, &PersistedAnnotationEntry{
			Result:              entry.result,
			StyleDigests:        entry.styleDigests,
			AssetIdentities:     entry.assetIdentities,
			ShortScopeID:        entry.shortScopeID,
			ClosureFingerprint:  entry.closureFingerprint,
			Diagnostics:         entry.diagnostics,
			PureRenderSummary:   entry.pureRenderSummary,
			RenderPurity:        entry.renderPurity,
			ClientRuntimeActive: entry.clientRuntimeActive,
		})
	})
	if err != nil {
		if p.storeFailed.Add(1) == 1 {
			l.Warn(ctx, "Could not persist an annotation entry; later failures are logged at trace level",
				logger_domain.String("key", key), logger_domain.Error(err))
			return
		}
		l.Trace(ctx, "Could not persist an annotation entry", logger_domain.String("key", key), logger_domain.Error(err))
		return
	}
	p.stored.Add(1)
}

// persistedEntryUsable reports whether a loaded entry can serve a build.
//
// Takes entry (*PersistedAnnotationEntry) which is the loaded entry.
//
// Returns bool which is false without a result, with scopes, or without an annotated
// template unless the entry was loaded without one on purpose.
func persistedEntryUsable(entry *PersistedAnnotationEntry) bool {
	return entry != nil && entry.Result != nil && entry.Result.EditorScopes == nil &&
		(entry.Result.AnnotatedAST != nil || entry.Result.TreeReleased)
}
