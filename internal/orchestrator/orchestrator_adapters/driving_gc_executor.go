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

package orchestrator_adapters

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	clockpkg "piko.sh/piko/wdk/clock"
)

var (
	_ orchestrator_domain.TaskExecutor = (*gcExecutor)(nil)
)

const (
	// ExecutorNameBlobGC is the executor name for blob garbage collection tasks.
	ExecutorNameBlobGC = "blob.gc"
)

const (
	// gcModeHints processes queued GC hints produced by variant replacement and artefact
	// deletion.
	gcModeHints = "hints"

	// gcModeOrphans scans blob storage for keys not referenced by any artefact and removes
	// them.
	gcModeOrphans = "orphans"

	// orphanKeySeparator joins a backend ID and a storage key into one orphan tracker key.
	orphanKeySeparator = "|"

	// gcPayloadKeyMode is the payload key for the GC execution mode.
	gcPayloadKeyMode = "mode"

	// gcPayloadKeyBatchSize is the payload key for the maximum number of items to process
	// per GC run.
	gcPayloadKeyBatchSize = "batch_size"

	// gcPayloadKeyRescheduleSeconds is the payload key for the delay in seconds before the
	// next GC run is scheduled.
	gcPayloadKeyRescheduleSeconds = "reschedule_seconds"

	// gcDefaultBatchSize is the default maximum number of items to process per GC run when
	// no batch size is specified in the payload.
	gcDefaultBatchSize = 100

	// gcDefaultRescheduleSeconds is the default delay in seconds before the next GC run when
	// no reschedule interval is specified in the payload.
	gcDefaultRescheduleSeconds = 30

	// gcMinRescheduleSeconds is the smallest reschedule delay honoured, so a payload with a
	// zero or negative reschedule_seconds cannot make the executor busy-reschedule itself.
	gcMinRescheduleSeconds = 1

	// gcMaxBatchSize caps the batch size a payload may request, so a large or malformed
	// value cannot make one GC run unbounded.
	gcMaxBatchSize = 10_000

	// gcMaxHintsPerRun mirrors the DAL's PopGCHints page cap: a single hint pop returns at
	// most this many hints regardless of the requested batch size.
	gcMaxHintsPerRun = 999

	// orphanMinimumAge is how old an orphan candidate must be before the repair sweep may
	// delete it, sparing blobs whose bytes landed before their metadata commit (a concurrent
	// upload or publish).
	orphanMinimumAge = time.Hour

	// logKeyBackendID is the logging field for blob store backend identifiers.
	logKeyBackendID = "backend_id"

	// logKeyStorageKey is the logging field for blob storage keys.
	logKeyStorageKey = "storage_key"

	// logKeyMode is the logging field for the GC execution mode.
	logKeyMode = "mode"
)

// gcExecutor processes blob garbage collection tasks. It supports two modes: hint-based
// GC (fast, frequent) and orphan scanning (slower, infrequent).
type gcExecutor struct {
	// registryService provides access to GC hints, artefact metadata, and blob stores.
	registryService registry_domain.RegistryService

	// orchestratorService is used to self-reschedule the next GC run.
	orchestratorService orchestrator_domain.OrchestratorService

	// clock supplies the time for rescheduling and the orphan grace window.
	clock clockpkg.Clock

	// orphanFirstSeen records when a key was first seen orphaned, keyed backend|key, for the
	// two-scan grace applied when a store exposes no modification times.
	orphanFirstSeen map[string]time.Time

	// orphanFirstSeenMu guards orphanFirstSeen.
	orphanFirstSeenMu sync.Mutex
}

// blobGCHoldChecker is an optional RegistryService capability that reports whether blob
// garbage collection must pause, for example while releases republish after a destructive
// migration.
type blobGCHoldChecker interface {
	// BlobGCHeld reports whether garbage collection must pause.
	//
	// Returns bool which is true while no blob may be deleted.
	// Returns error when the hold cannot be read.
	BlobGCHeld(ctx context.Context) (bool, error)
}

// GCExecutorOption configures a garbage collection executor.
type GCExecutorOption func(*gcExecutor)

// WithGCExecutorClock sets the clock the executor uses to schedule its next run and to
// age orphan candidates, so it follows the same clock as the orchestrator.
//
// Takes c (clockpkg.Clock) which provides the time; nil keeps the real clock.
//
// Returns GCExecutorOption which applies the clock.
func WithGCExecutorClock(c clockpkg.Clock) GCExecutorOption {
	return func(e *gcExecutor) {
		if c != nil {
			e.clock = c
		}
	}
}

// NewGCExecutor creates a new garbage collection executor.
//
// Takes registry (registry_domain.RegistryService) which provides access to GC hints,
// artefact metadata, and blob stores.
// Takes orchestrator (orchestrator_domain.OrchestratorService) which is used to
// self-reschedule the next GC run.
// Takes opts (...GCExecutorOption) which customise the executor, such as its clock.
//
// Returns orchestrator_domain.TaskExecutor which executes GC tasks.
func NewGCExecutor(
	registry registry_domain.RegistryService,
	orchestrator orchestrator_domain.OrchestratorService,
	opts ...GCExecutorOption,
) orchestrator_domain.TaskExecutor {
	executor := &gcExecutor{
		registryService:     registry,
		orchestratorService: orchestrator,
		clock:               clockpkg.RealClock(),
		orphanFirstSeen:     nil,
		orphanFirstSeenMu:   sync.Mutex{},
	}
	for _, opt := range opts {
		opt(executor)
	}
	return executor
}

// Execute collects blobs from queued hints or scans for orphaned blobs.
//
// While collection is on hold, the executor reschedules the task and reports zero
// deletions without checking the mode.
//
// Takes payload (map[string]any) which selects "hints" by default or "orphans".
// The batch_size field defaults to 100 hints and reschedule_seconds defaults to 30.
//
// Returns map[string]any which records the mode and deleted_count.
// Returns error when collection fails or a fatal error for an unknown mode.
func (e *gcExecutor) Execute(ctx context.Context, payload map[string]any) (map[string]any, error) {
	ctx, l := logger_domain.From(ctx, log)

	mode := gcPayloadString(payload, gcPayloadKeyMode, gcModeHints)
	batchSize := min(max(gcPayloadInt(payload, gcPayloadKeyBatchSize, gcDefaultBatchSize), 1), gcMaxBatchSize)
	rescheduleSeconds := max(gcPayloadInt(payload, gcPayloadKeyRescheduleSeconds, gcDefaultRescheduleSeconds), gcMinRescheduleSeconds)

	l.Trace(ctx, "Starting GC task",
		logger_domain.String(logKeyMode, mode),
		logger_domain.Int("batch_size", batchSize),
		logger_domain.Int("reschedule_seconds", rescheduleSeconds))

	if e.collectionHeld(ctx) {
		e.reschedule(ctx, payload, time.Duration(rescheduleSeconds)*time.Second)
		return map[string]any{
			"mode":          mode,
			"deleted_count": 0,
		}, nil
	}

	var deletedCount int
	var err error

	switch mode {
	case gcModeHints:
		deletedCount, err = e.processHints(ctx, batchSize, rescheduleSeconds, payload)
	case gcModeOrphans:
		deletedCount, err = e.processOrphans(ctx, rescheduleSeconds, payload)
	default:
		return nil, orchestrator_domain.NewFatalError(fmt.Errorf("unknown GC mode: %q", mode))
	}

	if err != nil {
		return nil, err
	}

	l.Trace(ctx, "GC task complete",
		logger_domain.String(logKeyMode, mode),
		logger_domain.Int("deleted_count", deletedCount))

	return map[string]any{
		"mode":          mode,
		"deleted_count": deletedCount,
	}, nil
}

// SchedulesSuccessor requests transactional recurrence support from the task runner.
//
// Returns bool which is always true so successful garbage collection can schedule its
// successor.
func (*gcExecutor) SchedulesSuccessor() bool { return true }

// processHints pops GC hints, deletes the corresponding blobs, and reschedules the next
// run (immediately when a full batch is returned, otherwise after the configured delay).
//
// Takes batchSize (int) which is the maximum number of hints to pop.
// Takes rescheduleSeconds (int) which is the delay before the next run when fewer than
// batchSize hints are returned.
// Takes payload (map[string]any) which is forwarded to the rescheduled task.
//
// Returns int which is the number of blobs successfully deleted.
// Returns error when popping GC hints fails.
func (e *gcExecutor) processHints(
	ctx context.Context,
	batchSize int,
	rescheduleSeconds int,
	payload map[string]any,
) (int, error) {
	ctx, l := logger_domain.From(ctx, log)

	hints, err := e.registryService.PopGCHints(ctx, batchSize)
	if err != nil {
		return 0, fmt.Errorf("popping GC hints: %w", err)
	}

	deletedCount := 0
	for _, hint := range hints {
		store, storeErr := e.registryService.GetBlobStore(hint.BackendID)
		if storeErr != nil {
			l.Warn(ctx, "Blob store not found for GC hint, skipping",
				logger_domain.String(logKeyBackendID, hint.BackendID),
				logger_domain.String(logKeyStorageKey, hint.StorageKey),
				logger_domain.Error(storeErr))
			continue
		}

		if e.blobStillReferenced(ctx, hint.StorageKey) {
			continue
		}

		if deleteErr := store.Delete(ctx, hint.StorageKey); deleteErr != nil {
			l.Warn(ctx, "Failed to delete blob for GC hint, skipping",
				logger_domain.String(logKeyBackendID, hint.BackendID),
				logger_domain.String(logKeyStorageKey, hint.StorageKey),
				logger_domain.Error(deleteErr))
			continue
		}

		deletedCount++
		l.Trace(ctx, "Deleted blob via GC hint",
			logger_domain.String(logKeyBackendID, hint.BackendID),
			logger_domain.String(logKeyStorageKey, hint.StorageKey))
	}

	delay := time.Duration(rescheduleSeconds) * time.Second
	if len(hints) >= min(batchSize, gcMaxHintsPerRun) {
		delay = 0
	}

	e.reschedule(ctx, payload, delay)

	return deletedCount, nil
}

// collectionHeld reports whether a blob GC hold pauses this run.
//
// A hold that cannot be read pauses the run, since deleting a live blob cannot be undone.
//
// Returns bool which is true when the run must not delete any blob.
func (e *gcExecutor) collectionHeld(ctx context.Context) bool {
	checker, ok := e.registryService.(blobGCHoldChecker)
	if !ok {
		return false
	}
	held, err := checker.BlobGCHeld(ctx)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Could not read the blob GC hold, skipping this run", logger_domain.Error(err))
		return true
	}
	if held {
		_, l := logger_domain.From(ctx, log)
		l.Internal(ctx, "Blob GC is on hold while releases republish, skipping this run")
	}
	return held
}

// blobStillReferenced re-checks a hinted blob's reference count just before deletion.
//
// Takes storageKey (string) which identifies the blob about to be deleted.
//
// Returns bool reporting whether the blob is still referenced and must not be deleted.
func (e *gcExecutor) blobStillReferenced(ctx context.Context, storageKey string) bool {
	ctx, l := logger_domain.From(ctx, log)
	refCount, err := e.registryService.GetBlobRefCount(ctx, storageKey)
	if err != nil {
		l.Warn(ctx, "Could not confirm blob reference count before GC delete, keeping the blob",
			logger_domain.String(logKeyStorageKey, storageKey),
			logger_domain.Error(err))
		return true
	}
	if refCount > 0 {
		l.Trace(ctx, "Blob referenced again since its GC hint, skipping delete",
			logger_domain.String(logKeyStorageKey, storageKey),
			logger_domain.Int("ref_count", refCount))
		return true
	}
	return false
}

// processOrphans scans all blob stores for keys not referenced by any artefact and
// deletes them.
//
// Takes rescheduleSeconds (int) which is the delay before the next orphan scan is
// scheduled.
// Takes payload (map[string]any) which is forwarded to the rescheduled task.
//
// Returns int which is the total number of orphaned blobs deleted.
// Returns error when collecting referenced keys fails.
func (e *gcExecutor) processOrphans(
	ctx context.Context,
	rescheduleSeconds int,
	payload map[string]any,
) (int, error) {
	ctx, l := logger_domain.From(ctx, log)

	referencedKeys, err := e.collectReferencedKeys(ctx)
	if err != nil {
		return 0, fmt.Errorf("collecting referenced keys: %w", err)
	}

	l.Trace(ctx, "Collected referenced storage keys",
		logger_domain.Int("referenced_key_count", len(referencedKeys)))

	deletedCount := 0
	for _, backendID := range e.registryService.ListBlobStoreIDs() {
		deleted := e.scanBlobStore(ctx, backendID, referencedKeys)
		deletedCount += deleted
	}

	delay := time.Duration(rescheduleSeconds) * time.Second
	e.reschedule(ctx, payload, delay)

	return deletedCount, nil
}

// scanBlobStore scans a single blob store for orphaned keys and deletes them.
//
// Takes backendID (string) which identifies the blob store to scan.
// Takes referencedKeys (map[string]struct{}) which holds the set of storage keys still
// referenced by artefact variants.
//
// Returns int which is the number of orphaned blobs deleted from this store.
func (e *gcExecutor) scanBlobStore(
	ctx context.Context,
	backendID string,
	referencedKeys map[string]struct{},
) int {
	ctx, l := logger_domain.From(ctx, log)
	store, storeErr := e.registryService.GetBlobStore(backendID)
	if storeErr != nil {
		l.Warn(ctx, "Failed to get blob store for orphan scan",
			logger_domain.String(logKeyBackendID, backendID),
			logger_domain.Error(storeErr))
		return 0
	}

	keys, listErr := store.ListKeys(ctx)
	if listErr != nil {
		if errors.Is(listErr, registry_domain.ErrKeyListingUnsupported) {
			l.Trace(ctx, "Blob store does not support key listing, skipping orphan scan",
				logger_domain.String(logKeyBackendID, backendID))
			return 0
		}
		l.Warn(ctx, "Listing blob keys for orphan scan failed, skipping this backend",
			logger_domain.String(logKeyBackendID, backendID),
			logger_domain.Error(listErr))
		return 0
	}

	deletedCount := 0
	observedOrphans := make(map[string]struct{})
	for _, key := range keys {
		if strings.HasPrefix(key, "tmp/") {
			continue
		}
		if _, referenced := referencedKeys[key]; referenced {
			continue
		}
		observedOrphans[backendID+orphanKeySeparator+key] = struct{}{}
		if e.orphanTooYoungToDelete(ctx, store, backendID, key) {
			continue
		}

		if deleteErr := store.Delete(ctx, key); deleteErr != nil {
			l.Warn(ctx, "Failed to delete orphaned blob",
				logger_domain.String(logKeyBackendID, backendID),
				logger_domain.String(logKeyStorageKey, key),
				logger_domain.Error(deleteErr))
			continue
		}

		deletedCount++
		e.forgetOrphan(backendID, key)
		l.Trace(ctx, "Deleted orphaned blob",
			logger_domain.String(logKeyBackendID, backendID),
			logger_domain.String(logKeyStorageKey, key))
	}
	e.pruneOrphanTracker(backendID, observedOrphans)
	return deletedCount
}

// pruneOrphanTracker drops two-scan-grace entries for a backend whose key is no longer an
// orphan candidate, so a key that became referenced again or was removed by another node
// does not leak a tracker entry forever.
//
// Takes backendID (string) which scopes the entries considered for pruning.
// Takes observedOrphans (map[string]struct{}) which holds the backend|key entries still
// orphaned after this scan.
//
// Concurrency: acquires orphanFirstSeenMu while pruning stale tracker entries.
func (e *gcExecutor) pruneOrphanTracker(backendID string, observedOrphans map[string]struct{}) {
	e.orphanFirstSeenMu.Lock()
	defer e.orphanFirstSeenMu.Unlock()
	prefix := backendID + orphanKeySeparator
	for seenKey := range e.orphanFirstSeen {
		if !strings.HasPrefix(seenKey, prefix) {
			continue
		}
		if _, stillOrphan := observedOrphans[seenKey]; !stillOrphan {
			delete(e.orphanFirstSeen, seenKey)
		}
	}
}

// blobAger is an optional BlobStore capability exposing a blob's last modification time,
// so the orphan sweep can spare blobs written moments ago.
type blobAger interface {
	// StatKey returns when the blob at the given key was last modified.
	//
	// Takes key (string) which identifies the blob to inspect.
	//
	// Returns time.Time which is the last modification time of the blob.
	// Returns error when the blob cannot be inspected.
	StatKey(ctx context.Context, key string) (time.Time, error)
}

// orphanTooYoungToDelete reports whether an orphan candidate must be spared because it
// may be a blob whose registry row has not been written: bytes land in storage before the
// registry row that references them, so a scan racing an upload or a publish would
// otherwise delete live bytes.
//
// Takes store (registry_domain.BlobStore) which holds the candidate.
// Takes backendID (string) which identifies the blob store holding the candidate.
// Takes key (string) which is the candidate's storage key.
//
// Returns bool which is true when the candidate must be spared this scan.
//
// Concurrency: acquires orphanFirstSeenMu when the store lacks modification times, while
// consulting the two-scan grace tracker.
func (e *gcExecutor) orphanTooYoungToDelete(
	ctx context.Context,
	store registry_domain.BlobStore,
	backendID, key string,
) bool {
	ctx, l := logger_domain.From(ctx, log)
	if ager, ok := store.(blobAger); ok {
		modifiedAt, err := ager.StatKey(ctx, key)
		if err != nil {
			l.Warn(ctx, "Could not stat orphan candidate, sparing it",
				logger_domain.String(logKeyBackendID, backendID),
				logger_domain.String(logKeyStorageKey, key),
				logger_domain.Error(err))
			return true
		}
		if time.Since(modifiedAt) < orphanMinimumAge {
			l.Trace(ctx, "Sparing young orphan candidate",
				logger_domain.String(logKeyBackendID, backendID),
				logger_domain.String(logKeyStorageKey, key))
			return true
		}
		return false
	}

	e.orphanFirstSeenMu.Lock()
	defer e.orphanFirstSeenMu.Unlock()
	if e.orphanFirstSeen == nil {
		e.orphanFirstSeen = make(map[string]time.Time)
	}
	seenKey := backendID + orphanKeySeparator + key
	firstSeen, seen := e.orphanFirstSeen[seenKey]
	now := e.clock.Now()
	if !seen {
		e.orphanFirstSeen[seenKey] = now
		return true
	}
	return now.Sub(firstSeen) < orphanMinimumAge
}

// forgetOrphan clears a deleted key from the two-scan grace tracker so the map does not
// grow with keys that no longer exist.
//
// Takes backendID (string) which identifies the blob store the key was deleted from.
// Takes key (string) which is the deleted blob's storage key.
//
// Concurrency: acquires orphanFirstSeenMu while removing the deleted key.
func (e *gcExecutor) forgetOrphan(backendID, key string) {
	e.orphanFirstSeenMu.Lock()
	defer e.orphanFirstSeenMu.Unlock()
	delete(e.orphanFirstSeen, backendID+orphanKeySeparator+key)
}

// collectReferencedKeys builds a set of all storage keys that are currently referenced by
// artefact variants and their chunks.
//
// Returns map[string]struct{} which is the set of referenced storage keys.
// Returns error when listing or fetching artefacts fails.
func (e *gcExecutor) collectReferencedKeys(ctx context.Context) (map[string]struct{}, error) {
	ids, err := e.registryService.ListAllArtefactIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing artefact IDs: %w", err)
	}

	artefacts, err := e.registryService.GetMultipleArtefacts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("fetching artefacts: %w", err)
	}

	referenced := make(map[string]struct{}, len(artefacts)*2)
	for _, artefact := range artefacts {
		if artefact == nil {
			continue
		}
		collectArtefactKeys(artefact, referenced)
	}

	return referenced, nil
}

// collectArtefactKeys adds all storage keys from an artefact's variants and chunks to the
// referenced set.
//
// Takes artefact (*registry_dto.ArtefactMeta) which provides the variants and chunks
// whose storage keys should be collected.
// Takes referenced (map[string]struct{}) which is the set to add the storage keys to.
func collectArtefactKeys(artefact *registry_dto.ArtefactMeta, referenced map[string]struct{}) {
	for i := range artefact.ActualVariants {
		v := &artefact.ActualVariants[i]
		if v.StorageKey != "" {
			referenced[v.StorageKey] = struct{}{}
		}
		for j := range v.Chunks {
			if v.Chunks[j].StorageKey != "" {
				referenced[v.Chunks[j].StorageKey] = struct{}{}
			}
		}
	}
}

// reschedule creates and schedules the next GC task with the same payload.
//
// Takes payload (map[string]any) which is forwarded as the rescheduled task's payload.
// Takes delay (time.Duration) which is the delay before the rescheduled task executes.
func (e *gcExecutor) reschedule(ctx context.Context, payload map[string]any, delay time.Duration) {
	ctx, l := logger_domain.From(ctx, log)

	mode := gcPayloadString(payload, gcPayloadKeyMode, gcModeHints)

	task := orchestrator_domain.NewTask(ExecutorNameBlobGC, payload)
	task.DeduplicationKey = "blob.gc." + mode
	task.Config.Priority = orchestrator_domain.PriorityLow

	executeAt := e.clock.Now().Add(delay)
	if orchestrator_domain.ScheduleSuccessor(ctx, task, executeAt) {
		return
	}
	if _, err := e.orchestratorService.Schedule(ctx, task, executeAt); err != nil {
		l.Warn(ctx, "Failed to reschedule GC task",
			logger_domain.String(logKeyMode, mode),
			logger_domain.Error(err))
	}
}

// gcPayloadString extracts a string value from the payload with a fallback.
//
// Takes payload (map[string]any) which holds the raw task data.
// Takes key (string) which is the payload key to look up.
// Takes fallback (string) which is returned when the key is missing or not a string.
//
// Returns string which is the extracted value or the fallback.
func gcPayloadString(payload map[string]any, key string, fallback string) string {
	if v, ok := payload[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return fallback
}

// gcPayloadInt extracts an integer value from the payload with a fallback. Handles both
// int and the int64 a stored payload decodes to.
//
// Takes payload (map[string]any) which holds the raw task data.
// Takes key (string) which is the payload key to look up.
// Takes fallback (int) which is returned when the key is missing or has an unsupported
// type.
//
// Returns int which is the extracted value or the fallback.
func gcPayloadInt(payload map[string]any, key string, fallback int) int {
	if value, ok := payloadInt(payload, key); ok {
		return value
	}
	return fallback
}
