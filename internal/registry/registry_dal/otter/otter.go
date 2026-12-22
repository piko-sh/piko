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

package otter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"
	"sync"
	"time"

	"piko.sh/piko/internal/cache/cache_adapters/provider_otter"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/limitutil"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dal"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// defaultCacheCapacity is the default number of items the cache can store.
	defaultCacheCapacity = 100_000

	// defaultPendingHints bounds outstanding garbage collection work.
	defaultPendingHints = 1_000_000

	// maxTransactionTimeout is the maximum duration a RunAtomic transaction may hold the
	// mutex before the context is cancelled.
	maxTransactionTimeout = 30 * time.Second

	// tagKeySeparator joins tag keys and values in the tag index (e.g. "category:blog").
	tagKeySeparator = ":"
)

var (
	errInvalidRecovery = errors.New("invalid recovered registry")

	errHintCapacity  = errors.New("registry garbage collection queue full")
	errInvalidAction = errors.New("invalid registry action")

	// log is the package-level logger for the otter package.
	log = logger_domain.GetLogger("piko/internal/registry/registry_dal/otter")

	_ registry_dal.RegistryDALWithTx = (*DAL)(nil)

	_ registry_domain.RegistryInspector = (*DAL)(nil)
)

// DAL provides in-memory storage for registry artefacts using otter cache. It implements
// RegistryDALWithTx and RegistryInspector.
type DAL struct {
	// artefacts stores artefact metadata by artefact ID. Uses the cache hexagon's
	// ProviderPort for optional WAL persistence.
	artefacts cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta]

	// tagIndex maps "tagKey:tagValue" strings to sets of artefact IDs for tag-based search.
	// Uses the cache hexagon's TagIndex for fast exact-match lookups.
	tagIndex *provider_otter.TagIndex[string]

	// variantKeyIndex maps variant and chunk storage keys to their parent artefact ID.
	variantKeyIndex map[string]string

	// sharedVariants stores additional owners only for keys with more than one owner.
	sharedVariants map[string]map[string]struct{}

	// blobRefs maps storage keys to their reference counts for content deduplication.
	blobRefs map[string]int

	// gcHints holds garbage collection hints for orphaned blobs queued for removal.
	gcHints []registry_dto.GCHint

	// maxPendingHints is the maximum queue size.
	maxPendingHints int

	// ownsCache indicates whether this DAL is responsible for closing the cache.
	ownsCache bool

	// mu guards access to indexes, blobRefs, and gcHints.
	mu sync.RWMutex
}

// Config holds settings for the otter-based registry DAL.
type Config struct {
	// Capacity is the maximum number of items to store. Defaults to 100,000 if zero or
	// negative.
	Capacity int64

	// MaxPendingHints limits queued garbage collection hints. Zero uses one million.
	MaxPendingHints int
}

// HealthCheck verifies the DAL is operational.
//
// Returns error which is always nil for in-memory storage.
func (*DAL) HealthCheck(_ context.Context) error {
	return nil
}

// OwnsBuildLayers reports that build writes own every layer in this store.
//
// The store lives in one process and its optional WAL is a local file, so no running
// server shares its runtime layers and generation may replace them.
//
// Returns bool which is always true.
func (*DAL) OwnsBuildLayers() bool {
	return true
}

// Close releases resources held by the DAL.
//
// Returns error which is always nil for in-memory storage.
func (d *DAL) Close() error {
	if d.ownsCache {
		return d.artefacts.Close(context.Background())
	}
	return nil
}

// RunAtomic executes fn within a transaction with rollback support.
//
// All cache mutations are journalled so they can be undone if fn returns an error.
// Indexes follow the cache. Reference counts and pending cleanup hints roll back with it.
//
// Takes fn (func) which receives a transactional MetadataStore scoped to this
// transaction.
//
// Returns error when fn returns an error (after rolling back all mutations) or when the
// transaction context is cancelled before commit.
//
// Panics if fn panics; the transaction is rolled back before the panic is re-raised.
//
// Concurrency: safe for concurrent use; acquires a write lock for the entire duration.
//
// IMPORTANT: fn MUST NOT block on I/O, network, or any external resource. The DAL holds
// an exclusive write lock for the entire duration of fn, so any blocking work inside the
// callback stalls every other reader and writer of this DAL. The provided ctx carries a
// maxTransactionTimeout deadline (see the constant) which fn should respect by checking
// ctx.Err() at decision points; on timeout the transaction is rolled back at the goto
// cancel/commit path. The lock-wide model is intentional for the in-memory otter DAL
// where cross-key journalling and tag-index integrity demand consistent reads of
// non-cache state during the callback. A sharded or per-key locking refactor would
// require redesigning the snapshot/rollback protocol and is tracked outside this fix.
func (d *DAL) RunAtomic(ctx context.Context, fn func(ctx context.Context, transactionStore registry_domain.MetadataStore) error) (err error) {
	ctx, cancel := context.WithTimeoutCause(ctx, maxTransactionTimeout,
		fmt.Errorf("transaction exceeded maximum duration of %s", maxTransactionTimeout))
	defer cancel()

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("transaction context cancelled before lock acquisition: %w", context.Cause(ctx))
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("transaction context cancelled after lock acquisition: %w", context.Cause(ctx))
	}

	transactionCache := cache_domain.BeginTransaction(ctx, d.artefacts)
	tx := &otterTransactionDAL{
		artefactReader:   artefactReader{cache: transactionCache, parent: d},
		blobRefSnapshots: make(map[string]int),
		hints:            d.gcHints,
	}

	committed := false
	defer func() {
		if !committed {
			rollbackCtx := context.WithoutCancel(ctx)
			if rollbackErr := transactionCache.Rollback(rollbackCtx); rollbackErr != nil {
				if err == nil {
					rollbackCtx, l := logger_domain.From(rollbackCtx, log)
					l.Warn(rollbackCtx, "Rolling back registry transaction", logger_domain.Error(rollbackErr))
				} else {
					err = errors.Join(err, fmt.Errorf("rolling back registry transaction: %w", rollbackErr))
				}
			}
			tx.rollback()
		}
	}()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if cause := context.Cause(ctx); cause != nil {
		return fmt.Errorf("transaction context cancelled before commit: %w", cause)
	}
	if err := transactionCache.Commit(ctx); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}
	committed = true
	d.gcHints = discardHints(tx.hints, tx.consumed)
	return nil
}

// otterTransactionDAL is a transaction-scoped MetadataStore that wraps the parent DAL.
//
// Its reader participates in the journal and the parent already holds the lock.
type otterTransactionDAL struct {
	artefactReader

	// blobRefSnapshots records the pre-transaction count on the first mutation of a key.
	blobRefSnapshots map[string]int

	// hints borrows the parent's queue until commit. Popping moves a cursor so
	// an unrelated artefact update never copies all pending hints.
	hints          []registry_dto.GCHint
	consumed       int
	indexesChanged bool
}

func (tx *otterTransactionDAL) PopGCHints(ctx context.Context, limit int) ([]registry_dto.GCHint, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	page := hintPage(tx.hints[tx.consumed:], limit)
	tx.consumed += len(page)
	return page, nil
}

// AtomicUpdate runs a batch of actions using the transaction cache.
//
// Takes actions ([]registry_dto.AtomicAction) which lists the operations to perform.
//
// Returns error when any action fails.
func (tx *otterTransactionDAL) AtomicUpdate(ctx context.Context, actions []registry_dto.AtomicAction) error {
	for _, action := range actions {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		switch action.Type {
		case registry_dto.ActionTypeUpsertArtefact:
			if action.Artefact == nil || action.Artefact.ID == "" {
				return fmt.Errorf("%w: upsert requires an artefact and ID", errInvalidAction)
			}
			if err := tx.upsert(ctx, action.Artefact); err != nil {
				return err
			}
		case registry_dto.ActionTypeDeleteArtefact:
			if action.ArtefactID == "" {
				return fmt.Errorf("%w: delete requires an artefact ID", errInvalidAction)
			}
			if err := tx.remove(ctx, action.ArtefactID); err != nil {
				return err
			}
		case registry_dto.ActionTypeAddGCHints:
			if len(action.GCHints) > tx.parent.maxPendingHints-len(tx.hints) {
				return fmt.Errorf("%w: maximum %d hints", errHintCapacity, tx.parent.maxPendingHints)
			}
			tx.hints = append(tx.hints, action.GCHints...)
		default:
			return fmt.Errorf("%w: unknown action type %q", errInvalidAction, action.Type)
		}
	}
	return nil
}

// IncrementBlobRefCount increments the reference count, snapshotting first.
//
// Takes blob (registry_domain.BlobReference) which identifies the blob.
//
// Returns int which is the count after the increment.
// Returns error which is always nil.
func (tx *otterTransactionDAL) IncrementBlobRefCount(_ context.Context, blob registry_domain.BlobReference) (int, error) {
	tx.snapshotBlobRef(blob.StorageKey)
	return tx.parent.incrementBlobRef(blob.StorageKey), nil
}

// DecrementBlobRefCount decrements the reference count, snapshotting first.
//
// Takes storageKey (string) which identifies the blob.
//
// Returns int which is the updated reference count.
// Returns bool which is true when the count reaches zero.
// Returns error when the blob does not exist.
func (tx *otterTransactionDAL) DecrementBlobRefCount(_ context.Context, storageKey string) (int, bool, error) {
	tx.snapshotBlobRef(storageKey)
	return tx.parent.decrementBlobRef(storageKey)
}

// GetBlobRefCount returns the current reference count for a blob.
//
// Takes storageKey (string) which identifies the blob.
//
// Returns int which is the current count (0 if absent).
// Returns error which is always nil.
func (tx *otterTransactionDAL) GetBlobRefCount(_ context.Context, storageKey string) (int, error) {
	return tx.parent.blobRefs[storageKey], nil
}

// RunAtomic is not supported within an existing transaction.
//
// Returns error which is always ErrNestedTransactionUnsupported.
func (*otterTransactionDAL) RunAtomic(_ context.Context, _ func(ctx context.Context, transactionStore registry_domain.MetadataStore) error) error {
	return cache_domain.ErrNestedTransactionUnsupported
}

// Close is a no-op for the transaction DAL.
//
// Returns error which is always nil.
func (*otterTransactionDAL) Close() error {
	return nil
}

// snapshotBlobRef records the old value for a blob ref key before mutation.
//
// Takes key (string) which identifies the blob ref to snapshot.
func (tx *otterTransactionDAL) snapshotBlobRef(key string) {
	if _, already := tx.blobRefSnapshots[key]; already {
		return
	}
	tx.blobRefSnapshots[key] = tx.parent.blobRefs[key]
}

// rollback restores reference counts and discards additions to the borrowed queue.
func (tx *otterTransactionDAL) rollback() {
	for key, count := range tx.blobRefSnapshots {
		if count == 0 {
			delete(tx.parent.blobRefs, key)
		} else {
			tx.parent.blobRefs[key] = count
		}
	}
	original := tx.parent.gcHints
	clear(original[len(original):min(cap(original), len(tx.hints))])
	if !tx.indexesChanged {
		return
	}
	tx.parent.tagIndex = provider_otter.NewTagIndex[string]()
	clear(tx.parent.variantKeyIndex)
	clear(tx.parent.sharedVariants)
	for _, artefact := range tx.parent.artefacts.All() {
		tx.parent.addArtefactIndexesLocked(artefact)
	}
}

func (tx *otterTransactionDAL) upsert(ctx context.Context, artefact *registry_dto.ArtefactMeta) error {
	old, found, err := tx.lookup(ctx, artefact.ID)
	if err != nil {
		return err
	}
	meta := artefact.Clone()
	if err := tx.cache.Set(ctx, meta.ID, meta); err != nil {
		return fmt.Errorf("storing artefact %q: %w", meta.ID, err)
	}
	tx.indexesChanged = true
	if found {
		tx.parent.removeArtefactIndexesLocked(old)
	}
	tx.parent.addArtefactIndexesLocked(meta)
	return nil
}

func (tx *otterTransactionDAL) remove(ctx context.Context, id string) error {
	meta, found, err := tx.lookup(ctx, id)
	if err != nil || !found {
		return err
	}
	if err := tx.cache.Invalidate(ctx, id); err != nil {
		return fmt.Errorf("removing artefact %q: %w", id, err)
	}
	tx.indexesChanged = true
	tx.parent.removeArtefactIndexesLocked(meta)
	return nil
}

// GetArtefact retrieves a single artefact by ID.
//
// Takes artefactID (string) which identifies the artefact to retrieve.
//
// Returns *ArtefactMeta which contains the artefact metadata.
// Returns error when the artefact is not found.
func (d *DAL) GetArtefact(ctx context.Context, artefactID string) (*registry_dto.ArtefactMeta, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return artefactReader{cache: d.artefacts, parent: d}.GetArtefact(ctx, artefactID)
}

// GetMultipleArtefacts fetches several artefacts by their IDs.
//
// Takes artefactIDs ([]string) which lists the IDs to fetch.
//
// Returns []*ArtefactMeta which contains the found artefacts.
// Returns error when an artefact cannot be found.
func (d *DAL) GetMultipleArtefacts(ctx context.Context, artefactIDs []string) ([]*registry_dto.ArtefactMeta, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return artefactReader{cache: d.artefacts, parent: d}.GetMultipleArtefacts(ctx, artefactIDs)
}

// ListAllArtefactIDs returns all artefact IDs in the store.
//
// Returns []string which contains all artefact IDs.
// Returns an error if the operation is cancelled.
//
// Safe for concurrent use.
func (d *DAL) ListAllArtefactIDs(ctx context.Context) ([]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return artefactReader{cache: d.artefacts, parent: d}.ListAllArtefactIDs(ctx)
}

// SearchArtefacts finds artefacts that match the given tag query.
//
// Takes query (registry_domain.SearchQuery) which specifies the search terms.
//
// Returns []*ArtefactMeta which contains the matching artefacts.
// Returns error when the search fails.
//
// Safe for concurrent use. Uses a read lock to protect access to the tag index and
// artefacts cache.
func (d *DAL) SearchArtefacts(ctx context.Context, query registry_domain.SearchQuery) ([]*registry_dto.ArtefactMeta, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return artefactReader{cache: d.artefacts, parent: d}.SearchArtefacts(ctx, query)
}

// SearchArtefactsByTagValues searches for artefacts with a specific tag key and any of
// the given values.
//
// Takes tagKey (string) which specifies the tag key to match.
// Takes tagValues ([]string) which lists the acceptable values.
//
// Returns []*ArtefactMeta which contains the matching artefacts.
// Returns an error if the operation is cancelled.
//
// Safe for concurrent use; holds a read lock during the search.
func (d *DAL) SearchArtefactsByTagValues(ctx context.Context, tagKey string, tagValues []string) ([]*registry_dto.ArtefactMeta, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return artefactReader{cache: d.artefacts, parent: d}.SearchArtefactsByTagValues(ctx, tagKey, tagValues)
}

// FindArtefactByVariantStorageKey finds an artefact by a variant's storage key.
//
// Takes storageKey (string) which identifies the variant to search for.
//
// Returns *ArtefactMeta which contains the artefact metadata.
// Returns error when no artefact has a variant with that storage key.
//
// Safe for concurrent use. Uses a read lock to access the variant key index.
func (d *DAL) FindArtefactByVariantStorageKey(ctx context.Context, storageKey string) (*registry_dto.ArtefactMeta, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return artefactReader{cache: d.artefacts, parent: d}.FindArtefactByVariantStorageKey(ctx, storageKey)
}

// PopGCHints retrieves and removes garbage collection hints from the store.
//
// Takes limit (int) which sets the maximum number of hints to return.
//
// Returns []GCHint which contains the removed hints.
// Returns an error if the operation is cancelled.
//
// Safe for concurrent use. Protected by a mutex lock.
func (d *DAL) PopGCHints(ctx context.Context, limit int) ([]registry_dto.GCHint, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	page := hintPage(d.gcHints, limit)
	d.gcHints = discardHints(d.gcHints, len(page))
	return page, nil
}

// AtomicUpdate runs a batch of actions within a single lock.
//
// Takes actions ([]registry_dto.AtomicAction) which lists the operations.
//
// Returns error when any action fails, after rolling the whole batch back.
func (d *DAL) AtomicUpdate(ctx context.Context, actions []registry_dto.AtomicAction) error {
	return d.RunAtomic(ctx, func(ctx context.Context, transactionStore registry_domain.MetadataStore) error {
		return transactionStore.AtomicUpdate(ctx, actions)
	})
}

// IncrementBlobRefCount atomically increments the reference count for a blob.
//
// Takes blob (registry_domain.BlobReference) which identifies the blob.
//
// Returns int which is the reference count after the increment.
// Returns error which is always nil.
//
// Safe for concurrent use; protected by a mutex.
func (d *DAL) IncrementBlobRefCount(_ context.Context, blob registry_domain.BlobReference) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.incrementBlobRef(blob.StorageKey), nil
}

// DecrementBlobRefCount atomically decrements the reference count for a blob.
//
// Takes storageKey (string) which identifies the blob.
//
// Returns int which is the updated reference count.
// Returns bool which is true when the count reaches zero.
// Returns error when the blob does not exist.
//
// Safe for concurrent use; protected by a mutex.
func (d *DAL) DecrementBlobRefCount(_ context.Context, storageKey string) (int, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.decrementBlobRef(storageKey)
}

// GetBlobRefCount returns the current reference count for a blob.
//
// Takes storageKey (string) which identifies the blob.
//
// Returns int which is the current count (0 if blob doesn't exist).
// Returns error which is always nil.
//
// Safe for concurrent use.
func (d *DAL) GetBlobRefCount(_ context.Context, storageKey string) (int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	return d.blobRefs[storageKey], nil
}

// ListArtefactSummary returns artefact counts grouped by status.
//
// Returns []registry_domain.ArtefactSummary which contains counts per status.
// Returns an error if the operation is cancelled.
//
// Safe for concurrent use. Uses a read lock to access the artefact data.
func (d *DAL) ListArtefactSummary(ctx context.Context) ([]registry_domain.ArtefactSummary, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	statusCounts := make(map[string]int64)
	for _, artefact := range d.artefacts.All() {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		statusCounts[string(artefact.Status)]++
	}

	results := make([]registry_domain.ArtefactSummary, 0, len(statusCounts))
	for status, count := range statusCounts {
		results = append(results, registry_domain.ArtefactSummary{
			Status: status,
			Count:  count,
		})
	}

	return results, nil
}

// ListVariantSummary returns variant counts grouped by status.
//
// Returns []registry_domain.VariantSummary which contains counts per status.
// Returns an error if the operation is cancelled.
//
// Safe for concurrent use. Uses a read lock on the internal data store.
func (d *DAL) ListVariantSummary(ctx context.Context) ([]registry_domain.VariantSummary, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	statusCounts := make(map[string]int64)
	for _, artefact := range d.artefacts.All() {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		for i := range artefact.ActualVariants {
			if err := context.Cause(ctx); err != nil {
				return nil, err
			}
			statusCounts[string(artefact.ActualVariants[i].Status)]++
		}
	}

	results := make([]registry_domain.VariantSummary, 0, len(statusCounts))
	for status, count := range statusCounts {
		results = append(results, registry_domain.VariantSummary{
			Status: status,
			Count:  count,
		})
	}

	return results, nil
}

// ListRecentArtefacts returns the most recently updated artefacts.
//
// Takes limit (int) which specifies the maximum number to return.
//
// Returns []registry_domain.ArtefactListItem which contains the artefact data.
// Returns an error on cancellation or when a variant size is invalid.
func (d *DAL) ListRecentArtefacts(ctx context.Context, limit int) ([]registry_domain.ArtefactListItem, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return []registry_domain.ArtefactListItem{}, nil
	}
	d.mu.RLock()
	items := make([]*registry_dto.ArtefactMeta, 0, d.artefacts.EstimatedSize())
	for _, meta := range d.artefacts.All() {
		if err := context.Cause(ctx); err != nil {
			d.mu.RUnlock()
			return nil, err
		}
		items = append(items, meta)
	}
	d.mu.RUnlock()

	slices.SortFunc(items, func(left, right *registry_dto.ArtefactMeta) int {
		if order := right.UpdatedAt.Compare(left.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(left.ID, right.ID)
	})
	count := min(limit, len(items))
	results := make([]registry_domain.ArtefactListItem, count)
	for i := range count {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		artefact := items[i]
		totalSize, err := variantSize(ctx, artefact)
		if err != nil {
			return nil, err
		}
		results[i] = registry_domain.ArtefactListItem{
			ID:           artefact.ID,
			SourcePath:   artefact.SourcePath,
			Status:       string(artefact.Status),
			VariantCount: int64(len(artefact.ActualVariants)),
			TotalSize:    totalSize,
			CreatedAt:    artefact.CreatedAt.Unix(),
			UpdatedAt:    artefact.UpdatedAt.Unix(),
		}
	}

	return results, nil
}

func (d *DAL) incrementBlobRef(key string) int {
	d.blobRefs[key]++
	return d.blobRefs[key]
}

func (d *DAL) decrementBlobRef(key string) (int, bool, error) {
	count := d.blobRefs[key]
	if count == 0 {
		return 0, false, registry_domain.ErrBlobReferenceNotFound
	}
	if count == 1 {
		delete(d.blobRefs, key)
		return 0, true, nil
	}
	d.blobRefs[key] = count - 1
	return count - 1, false, nil
}

// addArtefactIndexesLocked updates indexes for an artefact. Caller must hold mu.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact to index.
func (d *DAL) addArtefactIndexesLocked(artefact *registry_dto.ArtefactMeta) {
	for key := range storageKeys(artefact) {
		d.indexVariant(key, artefact.ID)
	}
	d.addTags(artefact)
}

func (d *DAL) addTags(artefact *registry_dto.ArtefactMeta) {
	for i := range artefact.DesiredProfiles {
		for tagKey, tagValue := range artefact.DesiredProfiles[i].Profile.ResultingTags.All() {
			indexKey := tagKey + tagKeySeparator + tagValue
			d.tagIndex.AddSingle(indexKey, artefact.ID)
		}
	}

	for i := range artefact.ActualVariants {
		for tagKey, tagValue := range artefact.ActualVariants[i].MetadataTags.All() {
			indexKey := tagKey + tagKeySeparator + tagValue
			d.tagIndex.AddSingle(indexKey, artefact.ID)
		}
	}
}

// removeArtefactIndexesLocked removes indexes for an artefact. Caller must hold mu.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact whose indexes should
// be removed.
func (d *DAL) removeArtefactIndexesLocked(artefact *registry_dto.ArtefactMeta) {
	for key := range storageKeys(artefact) {
		d.removeVariant(key, artefact.ID)
	}

	for i := range artefact.DesiredProfiles {
		for tagKey, tagValue := range artefact.DesiredProfiles[i].Profile.ResultingTags.All() {
			indexKey := tagKey + tagKeySeparator + tagValue
			d.tagIndex.RemoveSingle(indexKey, artefact.ID)
		}
	}

	for i := range artefact.ActualVariants {
		for tagKey, tagValue := range artefact.ActualVariants[i].MetadataTags.All() {
			indexKey := tagKey + tagKeySeparator + tagValue
			d.tagIndex.RemoveSingle(indexKey, artefact.ID)
		}
	}
}

func variantSize(ctx context.Context, artefact *registry_dto.ArtefactMeta) (int64, error) {
	var total int64
	for index := range artefact.ActualVariants {
		if err := context.Cause(ctx); err != nil {
			return 0, err
		}
		size := artefact.ActualVariants[index].SizeBytes
		if size < 0 || size > math.MaxInt64-total {
			return 0, fmt.Errorf("%w: invalid variant sizes for %q", errInvalidRecovery, artefact.ID)
		}
		total += size
	}
	return total, nil
}

func hintPage(queue []registry_dto.GCHint, limit int) []registry_dto.GCHint {
	count := min(limitutil.PositiveOr(limit, registry_dto.DefaultGCBatchSize), registry_dto.MaxGCHintPageSize, len(queue))
	return slices.Clone(queue[:count])
}

func discardHints(queue []registry_dto.GCHint, count int) []registry_dto.GCHint {
	clear(queue[:count])
	if len(queue) == count {
		return nil
	}
	return queue[count:]
}

// storageKeys visits each reference, including repeated chunks. Variants
// awaiting materialisation can have no backing file yet.
func storageKeys(artefact *registry_dto.ArtefactMeta) iter.Seq[string] {
	return func(yield func(string) bool) {
		for index := range artefact.ActualVariants {
			variant := &artefact.ActualVariants[index]
			if variant.StorageKey != "" && !yield(variant.StorageKey) {
				return
			}
			for chunk := range variant.Chunks {
				if key := variant.Chunks[chunk].StorageKey; key != "" && !yield(key) {
					return
				}
			}
		}
	}
}

// NewOtterDAL creates an empty registry and owns its cache.
func NewOtterDAL(config Config) (registry_dal.RegistryDALWithTx, error) {
	capacity := config.Capacity
	if capacity <= 0 {
		capacity = defaultCacheCapacity
	}
	if capacity > math.MaxInt {
		return nil, fmt.Errorf("registry capacity %d does not fit an entry count", capacity)
	}
	options := cache_dto.Options[string, *registry_dto.ArtefactMeta]{}
	options.MaximumEntries = int(capacity)
	cache, err := provider_otter.OtterProviderFactory(options)
	if err != nil {
		return nil, fmt.Errorf("creating otter cache: %w", err)
	}
	dal := newDAL(cache, config.MaxPendingHints)
	dal.ownsCache = true
	return dal, nil
}

// Restore derives the indexes from a recovered cache before making the
// registry available. The caller retains ownership of the cache.
func Restore(ctx context.Context, cache cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta], maxPendingHints int) (*DAL, error) {
	if cache == nil {
		return nil, fmt.Errorf("%w: missing cache", errInvalidRecovery)
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}

	dal := newDAL(cache, maxPendingHints)
	for id, artefact := range cache.All() {
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		if artefact == nil || id == "" || id != artefact.ID {
			return nil, fmt.Errorf("%w: inconsistent artefact identity for %q", errInvalidRecovery, id)
		}
		// A replacement releases its previous layer after registering the
		// next one. Count all references, even identical chunks and layers.
		for key := range storageKeys(artefact) {
			if err := context.Cause(ctx); err != nil {
				return nil, err
			}
			dal.indexVariant(key, id)
			dal.incrementBlobRef(key)
		}
		dal.addTags(artefact)
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Registry indexes restored from cache",
		logger_domain.Int("artefact_count", cache.EstimatedSize()))
	return dal, nil
}

func newDAL(cache cache_domain.ProviderPort[string, *registry_dto.ArtefactMeta], maxPendingHints int) *DAL {
	return &DAL{
		artefacts:       cache,
		tagIndex:        provider_otter.NewTagIndex[string](),
		variantKeyIndex: make(map[string]string),
		sharedVariants:  make(map[string]map[string]struct{}),
		maxPendingHints: limitutil.PositiveOr(maxPendingHints, defaultPendingHints),
		blobRefs:        make(map[string]int),
		gcHints:         nil,
		ownsCache:       false,
		mu:              sync.RWMutex{},
	}
}
