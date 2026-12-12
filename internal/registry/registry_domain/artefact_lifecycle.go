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

package registry_domain

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// logKeyArtefactID is the logging key for artefact identifiers.
	logKeyArtefactID = "artefactID"

	// logKeyVariantID is the logging key for variant identifiers.
	logKeyVariantID = "variantID"

	// logKeyStorageBackendID is the log field key for the storage backend identifier.
	logKeyStorageBackendID = "storageBackendID"

	// logKeyStorageKey is the logging key for blob storage paths.
	logKeyStorageKey = "storageKey"

	// logKeyOldStorageKey is the log field key for the old storage key.
	logKeyOldStorageKey = "oldStorageKey"

	// logKeyChunkID is the log field key for chunk identifiers.
	logKeyChunkID = "chunkID"

	// logKeyNewRefCount is the log field key for the updated reference count.
	logKeyNewRefCount = "newRefCount"

	// logKeyShouldDelete is the log key that shows whether a blob should be deleted.
	logKeyShouldDelete = "shouldDelete"

	// sourceVariantID identifies an artefact's source variant and is its type tag.
	sourceVariantID = "source"

	// errMessageStorageBackendNotFound is the error message used when a storage backend ID
	// is not found in the configured blob stores.
	errMessageStorageBackendNotFound = "storage backend not found"

	// errStorageBackendNotFound is the error code used when a storage backend ID is not
	// found in the configured blob stores.
	errStorageBackendNotFound = "Storage backend not found"

	// stagedBlobHintTimeout bounds how long a failed upsert spends recording the GC hint for
	// the source blob it stored.
	stagedBlobHintTimeout = 5 * time.Second
)

var (
	// ErrBlobChangedDuringUpload is returned when a source changes while being stored.
	//
	// A seekable source is hashed and written in separate passes. When the write pass sees a
	// different byte count, storing the blob would place content under a key that is not its
	// own hash, so the upload is refused instead. Callers can use errors.Is to detect this
	// condition.
	ErrBlobChangedDuringUpload = errors.New("source blob changed between hashing and storing")

	// sha256Pool reuses SHA-256 hash.Hash instances to reduce allocation pressure.
	sha256Pool = sync.Pool{New: func() any { return sha256.New() }}

	// sha384Pool reuses SHA-384 hash.Hash instances to reduce allocation pressure.
	sha384Pool = sync.Pool{New: func() any { return sha512.New384() }}

	// webMimeTypes maps the file extensions the registry serves directly to browsers to
	// their canonical MIME types.
	//
	// It is consulted before the standard library's mime.TypeByExtension because that
	// function loads the host operating system's MIME database, which is unreliable for
	// these types and notably broken on Windows (golang/go#32350).
	webMimeTypes = map[string]string{
		".js":          "application/javascript",
		".mjs":         "application/javascript",
		".css":         "text/css; charset=utf-8",
		".json":        "application/json; charset=utf-8",
		".svg":         "image/svg+xml",
		".wasm":        "application/wasm",
		".html":        "text/html; charset=utf-8",
		".webmanifest": "application/manifest+json",
		".woff":        "font/woff",
		".woff2":       "font/woff2",
	}

	// errArtefactIDEmpty is returned when an artefact operation is attempted with an empty
	// artefact ID.
	errArtefactIDEmpty = errors.New("artefactID cannot be empty")

	// errSourcePathEmpty is returned when an artefact is ingested with an empty source path.
	errSourcePathEmpty = errors.New("sourcePath cannot be empty")

	// errStagedBlobHintTimeout is the cause given when recording the GC hint for a failed
	// upsert's source blob takes longer than stagedBlobHintTimeout.
	errStagedBlobHintTimeout = errors.New("recording the GC hint for a staged source blob timed out")
)

// writeCounter implements io.Writer to count bytes written during blob upload.
type writeCounter struct {
	// total is the number of bytes written.
	total int64
}

// Write implements io.Writer and counts the total bytes written.
//
// Takes p ([]byte) which contains the bytes to count.
//
// Returns int which is the number of bytes processed, always equal to len(p).
// Returns error which is always nil as counting cannot fail.
func (wc *writeCounter) Write(p []byte) (int, error) {
	n := len(p)
	wc.total += int64(n)
	return n, nil
}

// publishEvent sends an artefact lifecycle event to the event bus.
//
// Events are counted before publication. Failed publications remain owed until delivered,
// and newer events with the same key replace them without increasing the count.
//
// Takes eventType (orchestrator_domain.EventType) which specifies the type of lifecycle
// event to send.
// Takes artefactID (string) which identifies the artefact the event relates to.
//
// Concurrent publication accounting is protected by owedEventsMu.
func (s *registryService) publishEvent(ctx context.Context, eventType orchestrator_domain.EventType, artefactID string) {
	ctx, l := logger_domain.From(ctx, log)
	if s.eventBus == nil {
		l.Warn(ctx, "Event bus is nil, skipping event publication")
		return
	}

	key := owedEventKey(eventType, artefactID)
	s.owedEventsMu.Lock()
	if _, owed := s.owedEvents[key]; owed {
		delete(s.owedEvents, key)
	} else {
		s.artefactEventsIssued.Add(1)
	}
	s.owedEventsMu.Unlock()

	if err := s.sendEvent(ctx, eventType, artefactID); err != nil {
		s.oweEvent(key, eventType)
	}
}

// FlushArtefactEvents publishes artefact events whose earlier publish failed.
//
// Returns int which is the number of events still owed after the attempt.
//
// Safe for concurrent use; owedEventsMu guards the owed events.
func (s *registryService) FlushArtefactEvents(ctx context.Context) int {
	if s.eventBus == nil {
		return 0
	}
	s.owedEventsMu.Lock()
	owed := make(map[string]orchestrator_domain.EventType, len(s.owedEvents))
	maps.Copy(owed, s.owedEvents)
	clear(s.owedEvents)
	s.owedEventsMu.Unlock()

	for key, eventType := range owed {
		if err := s.sendEvent(ctx, eventType, artefactIDFromOwedKey(key)); err != nil {
			s.oweEvent(key, eventType)
		}
	}

	s.owedEventsMu.Lock()
	defer s.owedEventsMu.Unlock()
	return len(s.owedEvents)
}

// oweEvent records an issued event whose publish failed, unless a newer event for the
// same artefact and type is already owed.
//
// Takes key (string) which is the event's owed-event key.
// Takes eventType (orchestrator_domain.EventType) which is the event type.
//
// Safe for concurrent use; guarded by owedEventsMu.
func (s *registryService) oweEvent(key string, eventType orchestrator_domain.EventType) {
	s.owedEventsMu.Lock()
	defer s.owedEventsMu.Unlock()
	if _, owed := s.owedEvents[key]; owed {
		s.artefactEventsIssued.Add(-1)
		return
	}
	s.owedEvents[key] = eventType
}

// sendEvent publishes one artefact lifecycle event.
//
// Takes eventType (orchestrator_domain.EventType) which is the event type and topic.
// Takes artefactID (string) which identifies the artefact.
//
// Returns error when the bus refuses the event.
func (s *registryService) sendEvent(ctx context.Context, eventType orchestrator_domain.EventType, artefactID string) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "RegistryService.publishEvent",
		logger_domain.String("eventType", string(eventType)),
		logger_domain.String("artefactID", artefactID),
	)
	defer span.End()

	payload := getEventPayload()
	payload["artefactID"] = artefactID
	payload["timestamp"] = time.Now().UTC()

	carrier := propagation.MapCarrier{}
	getTextMapPropagator().Inject(ctx, carrier)
	for k, v := range carrier {
		payload[k] = v
	}

	err := s.eventBus.Publish(ctx, string(eventType), orchestrator_domain.Event{
		Type:    eventType,
		Payload: payload,
	})
	putEventPayload(payload)

	if err != nil {
		l.ReportError(ctx, span, err, "Failed to publish artefact event; it stays owed")
		return err
	}
	span.SetStatus(codes.Ok, "Successfully published event")
	registryServiceEventPublishCount.Add(ctx, 1)
	return nil
}

// owedEventKey builds the key an owed event is stored under.
//
// Takes eventType (orchestrator_domain.EventType) which is the event type.
// Takes artefactID (string) which identifies the artefact.
//
// Returns string which is the event type and artefact ID separated by a NUL byte.
func owedEventKey(eventType orchestrator_domain.EventType, artefactID string) string {
	return string(eventType) + "\x00" + artefactID
}

// artefactIDFromOwedKey extracts the artefact ID from an owed-event key.
//
// Takes key (string) which was built by owedEventKey.
//
// Returns string which is the artefact ID.
func artefactIDFromOwedKey(key string) string {
	_, artefactID, _ := strings.Cut(key, "\x00")
	return artefactID
}

// upsertInput holds the checked input data for UpsertArtefact.
type upsertInput struct {
	// upload describes the source blob stored before the lock was taken; nil means no blob
	// update.
	upload *blobUploadResult

	// artefactID is the unique identifier of the artefact to upsert.
	artefactID string

	// sourcePath is the file path from which the source data was read.
	sourcePath string

	// storageBackendID specifies which storage backend to use for blob operations.
	storageBackendID string

	// desiredProfiles is the list of profiles to create or update.
	desiredProfiles []registry_dto.NamedProfile
}

// upsertOutcome is the result of the locked part of an upsert.
type upsertOutcome struct {
	// artefact is the artefact as it stands after the upsert.
	artefact *registry_dto.ArtefactMeta

	// eventType is the lifecycle event to publish once the lock is released, or empty when
	// nothing changed.
	eventType orchestrator_domain.EventType
}

// resolveVariantsForUpsert finds the final variants based on whether source data is
// available.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes input (upsertInput) which contains the stored source blob and metadata.
// Takes isNewArtefact (bool) which indicates if this is a new artefact.
// Takes existingArtefact (*registry_dto.ArtefactMeta) which provides the current artefact
// state for updates.
//
// Returns []registry_dto.Variant which contains the resolved variants.
// Returns []registry_dto.GCHint which holds blobs a source write left unreferenced.
// Returns error when blob processing fails.
func (s *registryService) resolveVariantsForUpsert(
	ctx context.Context,
	store MetadataStore,
	input upsertInput,
	isNewArtefact bool,
	existingArtefact *registry_dto.ArtefactMeta,
) ([]registry_dto.Variant, []registry_dto.GCHint, error) {
	ctx, l := logger_domain.From(ctx, log)
	if input.upload != nil {
		l.Trace(ctx, "Source data provided, processing blob update")
		return s.processBlobUpdate(ctx, store, input.upload, input.storageBackendID, isNewArtefact, existingArtefact)
	}

	l.Trace(ctx, "No source data provided, performing metadata-only update")
	if isNewArtefact {
		l.Trace(ctx, "Metadata-only update for a new artefact; creating a placeholder record")
		return []registry_dto.Variant{}, nil, nil
	}

	l.Trace(ctx, "Preserving existing variants for metadata-only update",
		logger_domain.Int("variantCount", len(existingArtefact.ActualVariants)))
	return existingArtefact.ActualVariants, nil, nil
}

// UpsertArtefact creates or updates an artefact and optionally uploads its source data.
//
// Nil sourceData updates metadata only. Desired profiles replace existing profiles unless
// WithProfileMerge is set, except that a replacement keeps the profiles a render
// registered (see keepRenderRegisteredProfiles). Unchanged metadata-only updates skip
// writes and event publication. Upserts and variant additions of one artefact are
// serialised within the process, so a merge never works from a copy another writer is
// about to replace.
//
// The source blob is stored under its content hash before the artefact's lock is taken,
// and the lifecycle event is published after the lock is released, so neither slow blob
// I/O nor an event subscriber that writes the same artefact can hold up the lock.
//
// Takes artefactID (string) which identifies the artefact to create or update.
// Takes sourcePath (string) which specifies the path to the source file.
// Takes sourceData (io.Reader) which provides the blob data to upload, or nil for
// metadata-only updates.
// Takes storageBackendID (string) which identifies the storage backend to use.
// Takes desiredProfiles ([]registry_dto.NamedProfile) which specifies the profiles to
// associate with the artefact.
// Takes opts (...UpsertOption) which adjust the upsert, such as WithProfileMerge.
//
// Returns *registry_dto.ArtefactMeta which contains the artefact metadata.
// Returns error when the input is invalid, ctx ends while waiting for the artefact's
// lock, or the operation fails.
func (s *registryService) UpsertArtefact(
	ctx context.Context,
	artefactID string,
	sourcePath string,
	sourceData io.Reader,
	storageBackendID string,
	desiredProfiles []registry_dto.NamedProfile,
	opts ...UpsertOption,
) (*registry_dto.ArtefactMeta, error) {
	startTime := time.Now()
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "RegistryService.UpsertArtefact",
		logger_domain.String(logKeyArtefactID, artefactID),
	)
	defer func() {
		span.End()
		registryServiceUpsertArtefactDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	if err := validateUpsertInput(artefactID, sourcePath); err != nil {
		l.ReportError(ctx, span, err, "Invalid input")
		registryServiceUpsertArtefactErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("validating upsert input for %q: %w", artefactID, err)
	}

	input := upsertInput{
		upload:           nil,
		artefactID:       artefactID,
		sourcePath:       sourcePath,
		storageBackendID: storageBackendID,
		desiredProfiles:  desiredProfiles,
	}
	if sourceData != nil {
		upload, err := s.stageSourceBlob(ctx, sourcePath, sourceData, storageBackendID)
		if err != nil {
			l.ReportError(ctx, span, err, "Failed to store source blob")
			registryServiceUpsertArtefactErrorCount.Add(ctx, 1)
			return nil, err
		}
		input.upload = upload
	}

	outcome, err := s.upsertUnderLock(ctx, input, opts)
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to upsert artefact")
		registryServiceUpsertArtefactErrorCount.Add(ctx, 1)
		s.releaseStagedBlob(ctx, input.upload, storageBackendID)
		return nil, err
	}

	if outcome.eventType != "" {
		s.publishEvent(ctx, outcome.eventType, artefactID)
	}
	return outcome.artefact, nil
}

// upsertUnderLock holds the artefact's lock while it reads the current artefact, merges
// the desired profiles and runs the upsert transaction.
//
// Takes input (upsertInput) which holds the artefact identity, the stored source blob and
// the desired profiles.
// Takes opts ([]UpsertOption) which adjust how the profiles are merged.
//
// Returns upsertOutcome which holds the artefact and the event to publish.
// Returns error when ctx ends while waiting for the lock, the read fails or the
// transaction fails.
func (s *registryService) upsertUnderLock(ctx context.Context, input upsertInput, opts []UpsertOption) (upsertOutcome, error) {
	ctx, l := logger_domain.From(ctx, log)
	unlock, err := s.artefactLocks.lock(ctx, input.artefactID)
	if err != nil {
		return upsertOutcome{}, err
	}
	defer unlock()

	existingArtefact, err := s.getArtefactForUpsert(ctx, input.artefactID)
	isNewArtefact := errors.Is(err, ErrArtefactNotFound)
	if err != nil && !isNewArtefact {
		return upsertOutcome{}, fmt.Errorf("failed to get existing artefact '%s': %w", input.artefactID, err)
	}

	if !isNewArtefact {
		if resolveUpsertOptions(opts).mergeProfiles {
			input.desiredProfiles = mergeDesiredProfiles(existingArtefact.DesiredProfiles, input.desiredProfiles)
		} else {
			input.desiredProfiles = keepRenderRegisteredProfiles(existingArtefact.DesiredProfiles, input.desiredProfiles)
		}
	}

	if !isNewArtefact && input.upload == nil && profilesMatch(existingArtefact.DesiredProfiles, input.desiredProfiles) {
		l.Trace(ctx, "Skipping upsert, artefact unchanged",
			logger_domain.Int("profileCount", len(input.desiredProfiles)))
		registryServiceUpsertArtefactSkippedCount.Add(ctx, 1)
		return upsertOutcome{artefact: existingArtefact, eventType: ""}, nil
	}

	finalArtefact, err := s.runUpsertTransaction(ctx, input, isNewArtefact, existingArtefact)
	if err != nil {
		return upsertOutcome{}, err
	}

	eventType := EventArtefactUpdated
	if isNewArtefact {
		eventType = EventArtefactCreated
	}
	return upsertOutcome{artefact: finalArtefact, eventType: eventType}, nil
}

// runUpsertTransaction resolves an upsert's variants, builds the artefact metadata and
// persists it, all within one metadata store transaction, then caches the result once the
// transaction has committed.
//
// Takes input (upsertInput) which holds the artefact identity, the stored source blob and
// the desired profiles.
// Takes isNewArtefact (bool) which indicates if this is a new artefact.
// Takes existingArtefact (*registry_dto.ArtefactMeta) which provides the current artefact
// state for updates.
//
// Returns *registry_dto.ArtefactMeta which is the persisted artefact metadata.
// Returns error when resolving the variants or persisting the artefact fails.
func (s *registryService) runUpsertTransaction(
	ctx context.Context,
	input upsertInput,
	isNewArtefact bool,
	existingArtefact *registry_dto.ArtefactMeta,
) (*registry_dto.ArtefactMeta, error) {
	var finalArtefact *registry_dto.ArtefactMeta
	err := s.metaStore.RunAtomic(ctx, func(ctx context.Context, transactionStore MetadataStore) error {
		finalVariants, gcHints, resolveErr := s.resolveVariantsForUpsert(ctx, transactionStore, input, isNewArtefact, existingArtefact)
		if resolveErr != nil {
			return fmt.Errorf("resolving variants for upsert of %q: %w", input.artefactID, resolveErr)
		}

		finalArtefact = buildArtefactMeta(input.artefactID, input.sourcePath, finalVariants, input.desiredProfiles,
			isNewArtefact, existingArtefact)

		return s.persistUpsert(ctx, transactionStore, finalArtefact, gcHints)
	})
	if err != nil {
		return nil, err
	}

	if s.cache != nil {
		s.cache.Set(ctx, finalArtefact)
	}
	return finalArtefact, nil
}

// getArtefactForUpsert reads the service cache before the metadata store and reports
// ErrArtefactNotFound for missing artefacts.
//
// Takes artefactID (string) which identifies the artefact to retrieve.
//
// Returns *registry_dto.ArtefactMeta which contains the artefact metadata.
// Returns error which is ErrArtefactNotFound when the artefact is absent, or the
// retrieval error when the lookup fails.
func (s *registryService) getArtefactForUpsert(ctx context.Context, artefactID string) (*registry_dto.ArtefactMeta, error) {
	if cached, found := s.tryGetFromCache(ctx, artefactID); found && cached != nil {
		return cached, nil
	}
	artefact, err := s.metaStore.GetArtefact(ctx, artefactID)
	if err == nil && artefact == nil {
		return nil, ErrArtefactNotFound
	}
	return artefact, err
}

// stageSourceBlob stores the source data under its content-addressed key.
//
// It runs before the artefact's lock is taken. The final key is the content hash, so two
// writers of the same content store the same blob, and a blob nothing references yet is
// safe to leave in place until the transaction adds its reference.
//
// Takes sourcePath (string) which gives the file extension and MIME type.
// Takes sourceData (io.Reader) which supplies the blob content.
// Takes storageBackendID (string) which identifies the blob store to write to.
//
// Returns *blobUploadResult which describes the stored blob.
// Returns error when the blob store is unknown or the blob cannot be stored.
func (s *registryService) stageSourceBlob(
	ctx context.Context,
	sourcePath string,
	sourceData io.Reader,
	storageBackendID string,
) (*blobUploadResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	mimeType := detectMimeType(sourcePath)
	l.Trace(ctx, "Detected MIME type for asset",
		logger_domain.String("sourcePath", sourcePath), logger_domain.String("mimeType", mimeType))

	blobStore, err := s.GetBlobStore(storageBackendID)
	if err != nil {
		return nil, fmt.Errorf("getting blob store %q: %w", storageBackendID, err)
	}

	upload, err := uploadTempBlob(ctx, blobStore, sourceData, sourcePath, mimeType)
	if err != nil {
		return nil, fmt.Errorf("uploading temp blob for %q: %w", sourcePath, err)
	}

	if !upload.reused {
		if err := finaliseBlobStorage(ctx, blobStore, upload.tempKey, upload.finalKey); err != nil {
			return nil, fmt.Errorf("finalising blob storage for %q: %w", sourcePath, err)
		}
	}
	return upload, nil
}

// releaseStagedBlob records a GC hint for a source blob stored by an upsert that then
// failed, so the blob does not wait for the orphan sweep.
//
// The collector checks the reference count again before it deletes, so a blob another
// artefact references is kept. The hint is written even when ctx has ended, within
// stagedBlobHintTimeout. A failure is only logged, since the orphan sweep still reclaims
// the blob.
//
// Takes upload (*blobUploadResult) which describes the stored blob, or nil when the
// upsert stored none.
// Takes storageBackendID (string) which identifies the blob store holding it.
func (s *registryService) releaseStagedBlob(ctx context.Context, upload *blobUploadResult, storageBackendID string) {
	if upload == nil || upload.reused {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	hintCtx, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), stagedBlobHintTimeout, errStagedBlobHintTimeout)
	defer cancel()

	err := s.metaStore.AtomicUpdate(hintCtx, []registry_dto.AtomicAction{{
		Type:       registry_dto.ActionTypeAddGCHints,
		ArtefactID: "",
		Artefact:   nil,
		GCHints:    []registry_dto.GCHint{{BackendID: storageBackendID, StorageKey: upload.finalKey}},
	}})
	if err != nil {
		l.Warn(ctx, "Failed to record a GC hint for the source blob of a failed upsert; the orphan sweep will reclaim it",
			logger_domain.Error(err), logger_domain.String(logKeyStorageKey, upload.finalKey))
	}
}

// persistUpsert saves the artefact and the GC hints for the blobs it no longer references
// in one atomic update.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact to save.
// Takes gcHints ([]registry_dto.GCHint) which holds blobs the upsert left unreferenced,
// recorded in the same atomic update.
//
// Returns error when the atomic update of metadata fails.
func (*registryService) persistUpsert(
	ctx context.Context,
	store MetadataStore,
	artefact *registry_dto.ArtefactMeta,
	gcHints []registry_dto.GCHint,
) error {
	actions := []registry_dto.AtomicAction{{
		Type:       registry_dto.ActionTypeUpsertArtefact,
		ArtefactID: artefact.ID,
		Artefact:   artefact,
		GCHints:    nil,
	}}
	if len(gcHints) > 0 {
		actions = append(actions, registry_dto.AtomicAction{
			Type:       registry_dto.ActionTypeAddGCHints,
			ArtefactID: "",
			Artefact:   nil,
			GCHints:    gcHints,
		})
	}

	if err := store.AtomicUpdate(ctx, actions); err != nil {
		return fmt.Errorf("atomic update of metadata failed: %w", err)
	}
	return nil
}

// blobUploadResult holds the outcome of uploading a blob to temporary storage.
type blobUploadResult struct {
	// tempKey is the storage key for the blob while it is being uploaded.
	tempKey string

	// hash is the content hash used for deduplication and integrity checks.
	hash string

	// sriHash is the SHA-384 Subresource Integrity hash in "sha384-<base64>" format,
	// computed alongside the content hash at zero additional cost.
	sriHash string

	// finalKey is the storage key that identifies where the blob is stored.
	finalKey string

	// mimeType is the content type of the uploaded blob (e.g. "image/png").
	mimeType string

	// size is the blob size in bytes.
	size int64

	// reused reports that the blob's content was already present in the store, so no
	// temporary blob was written and there is nothing to finalise.
	reused bool
}

// incrementBlobRefCount increases the reference count for a blob.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes upload (*blobUploadResult) which contains the blob details to track.
// Takes storageBackendID (string) which identifies the storage backend.
//
// Returns error when the reference count update fails.
func (*registryService) incrementBlobRefCount(
	ctx context.Context,
	store MetadataStore,
	upload *blobUploadResult,
	storageBackendID string,
) error {
	ctx, l := logger_domain.From(ctx, log)
	now := time.Now().UTC()
	blobRef := BlobReference{
		CreatedAt:        now,
		LastReferencedAt: now,
		StorageKey:       upload.finalKey,
		StorageBackendID: storageBackendID,
		ContentHash:      upload.hash,
		MimeType:         upload.mimeType,
		SizeBytes:        upload.size,
	}

	newRefCount, err := store.IncrementBlobRefCount(ctx, blobRef)
	if err != nil {
		return fmt.Errorf("failed to increment blob ref count for %s: %w", upload.finalKey, err)
	}
	l.Trace(ctx, "Incremented blob ref count",
		logger_domain.String(logKeyStorageKey, upload.finalKey),
		logger_domain.Int(logKeyNewRefCount, newRefCount))
	registryServiceBlobRefCountIncrementCount.Add(ctx, 1)
	return nil
}

// processBlobUpdate adds a stored source blob to an artefact's variants.
//
// It stamps a new source variant and applies planSourceWrite: the source in the writer's
// layer is replaced and that layer's dependants are marked stale, and a build write into
// a store generation owns also removes every other layer. The blob references of removed
// variants are released and any blob left unreferenced is returned as a GC hint. A write
// that would change nothing (see isSourceWriteNoOp) is skipped.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes upload (*blobUploadResult) which describes the blob stageSourceBlob stored.
// Takes storageBackendID (string) which identifies which blob storage holds the blob.
// Takes isNewArtefact (bool) which indicates whether this is a new artefact.
// Takes existingArtefact (*registry_dto.ArtefactMeta) which provides the current artefact
// metadata for updates.
//
// Returns []registry_dto.Variant which contains the updated variant list.
// Returns []registry_dto.GCHint which holds blobs the removed variants left unreferenced.
// Returns error when the reference count update fails.
func (s *registryService) processBlobUpdate(
	ctx context.Context,
	store MetadataStore,
	upload *blobUploadResult,
	storageBackendID string,
	isNewArtefact bool,
	existingArtefact *registry_dto.ArtefactMeta,
) ([]registry_dto.Variant, []registry_dto.GCHint, error) {
	ctx, l := logger_domain.From(ctx, log)
	newSourceVariant := buildSourceVariant(upload, storageBackendID, s.defaultVariantOrigin)
	s.stampBuildProvenance(&newSourceVariant)
	supersedesOtherLayers := s.supersedesOtherLayers(&newSourceVariant)
	if !isNewArtefact && isSourceWriteNoOp(existingArtefact, &newSourceVariant, supersedesOtherLayers) {
		l.Trace(ctx, "Source content unchanged (hash is identical), skipping blob update.",
			logger_domain.String(logKeyStorageKey, upload.finalKey))
		return existingArtefact.ActualVariants, nil, nil
	}

	if err := s.incrementBlobRefCount(ctx, store, upload, storageBackendID); err != nil {
		return nil, nil, fmt.Errorf("failed to register blob in ref count table: %w", err)
	}

	if isNewArtefact {
		return []registry_dto.Variant{newSourceVariant}, nil, nil
	}
	plan := planSourceWrite(ctx, existingArtefact, &newSourceVariant, supersedesOtherLayers)
	gcHints, err := collectVariantGCHints(ctx, store, plan.superseded)
	if err != nil {
		return nil, nil, fmt.Errorf("releasing superseded variants of %q: %w", existingArtefact.ID, err)
	}
	return plan.variants, gcHints, nil
}

// variantReplacementInfo holds details about a variant being replaced.
type variantReplacementInfo struct {
	// oldStorageKey is the storage key of the variant being replaced.
	oldStorageKey string

	// backendID is the storage backend ID for the replaced variant.
	backendID string

	// oldChunks holds the chunk metadata from the variant being replaced.
	oldChunks []registry_dto.VariantChunk

	// found indicates whether an existing variant was replaced.
	found bool
}

// incrementVariantRefCounts increases the reference counts for a variant's blob and all
// its chunks.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes variant (*registry_dto.Variant) which provides the blob and chunk data.
//
// Returns error when variant fields are missing or invalid, or when any reference count
// update fails.
func incrementVariantRefCounts(
	ctx context.Context,
	store MetadataStore,
	variant *registry_dto.Variant,
) error {
	ctx, l := logger_domain.From(ctx, log)
	if variant.StorageKey == "" {
		return fmt.Errorf("variant %s has empty StorageKey", variant.VariantID)
	}
	if variant.StorageBackendID == "" {
		return fmt.Errorf("variant %s has empty StorageBackendID", variant.VariantID)
	}
	if variant.SizeBytes <= 0 {
		return fmt.Errorf("variant %s has invalid SizeBytes: %d", variant.VariantID, variant.SizeBytes)
	}
	if variant.MimeType == "" {
		return fmt.Errorf("variant %s has empty MimeType", variant.VariantID)
	}

	now := time.Now().UTC()
	blobRef := BlobReference{
		CreatedAt:        now,
		LastReferencedAt: now,
		StorageKey:       variant.StorageKey,
		StorageBackendID: variant.StorageBackendID,
		ContentHash:      variant.ContentHash,
		MimeType:         variant.MimeType,
		SizeBytes:        variant.SizeBytes,
	}

	newRefCount, err := store.IncrementBlobRefCount(ctx, blobRef)
	if err != nil {
		l.Error(ctx, "Failed to increment blob ref count for new variant",
			logger_domain.Error(err), logger_domain.String(logKeyStorageKey, variant.StorageKey))
		return fmt.Errorf("failed to increment blob ref count for variant: %w", err)
	}
	l.Trace(ctx, "Incremented blob ref count for new variant",
		logger_domain.String(logKeyStorageKey, variant.StorageKey),
		logger_domain.Int(logKeyNewRefCount, newRefCount))
	registryServiceBlobRefCountIncrementCount.Add(ctx, 1)

	return incrementChunkRefCounts(ctx, store, variant.Chunks)
}

// incrementChunkRefCounts increases the reference count for all chunk blobs. It stops on
// the first failure to avoid leaving reference counts in a partial state.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes chunks ([]registry_dto.VariantChunk) which contains the chunks to update.
//
// Returns error when a chunk has missing or invalid fields, or when the reference count
// update fails.
func incrementChunkRefCounts(
	ctx context.Context,
	store MetadataStore,
	chunks []registry_dto.VariantChunk,
) error {
	ctx, l := logger_domain.From(ctx, log)
	for i := range chunks {
		chunk := &chunks[i]

		if chunk.StorageKey == "" {
			return fmt.Errorf("chunk %s has empty StorageKey", chunk.ChunkID)
		}
		if chunk.StorageBackendID == "" {
			return fmt.Errorf("chunk %s has empty StorageBackendID", chunk.ChunkID)
		}
		if chunk.SizeBytes <= 0 {
			return fmt.Errorf("chunk %s has invalid SizeBytes: %d", chunk.ChunkID, chunk.SizeBytes)
		}
		if chunk.MimeType == "" {
			return fmt.Errorf("chunk %s has empty MimeType", chunk.ChunkID)
		}

		now := time.Now().UTC()
		chunkBlobRef := BlobReference{
			CreatedAt:        now,
			LastReferencedAt: now,
			StorageKey:       chunk.StorageKey,
			StorageBackendID: chunk.StorageBackendID,
			ContentHash:      chunk.ContentHash,
			MimeType:         chunk.MimeType,
			SizeBytes:        chunk.SizeBytes,
		}

		chunkRefCount, err := store.IncrementBlobRefCount(ctx, chunkBlobRef)
		if err != nil {
			l.Error(ctx, "Failed to increment blob ref count for chunk",
				logger_domain.Error(err), logger_domain.String(logKeyChunkID, chunk.ChunkID),
				logger_domain.String(logKeyStorageKey, chunk.StorageKey))
			return fmt.Errorf("failed to increment blob ref count for chunk %s: %w", chunk.ChunkID, err)
		}
		l.Trace(ctx, "Incremented blob ref count for chunk",
			logger_domain.String(logKeyChunkID, chunk.ChunkID),
			logger_domain.String(logKeyStorageKey, chunk.StorageKey),
			logger_domain.Int(logKeyNewRefCount, chunkRefCount))
		registryServiceBlobRefCountIncrementCount.Add(ctx, 1)
	}
	return nil
}

// decrementOldVariantRefCounts lowers reference counts for a replaced variant and returns
// garbage collection hints.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes info (variantReplacementInfo) which holds details about the replaced variant.
// Takes newStorageKey (string) which identifies the new storage location.
//
// Returns []registry_dto.GCHint which contains hints for garbage collection of blobs that
// are no longer needed.
// Returns error when a reference count update fails.
func (s *registryService) decrementOldVariantRefCounts(
	ctx context.Context,
	store MetadataStore,
	info variantReplacementInfo,
	newStorageKey string,
) ([]registry_dto.GCHint, error) {
	if !info.found {
		return nil, nil
	}

	mainHints, err := s.decrementMainBlobRefCount(ctx, store, info, newStorageKey)
	if err != nil {
		return nil, err
	}

	chunkHints, err := decrementOldChunkRefCounts(ctx, store, info.oldChunks)
	if err != nil {
		return mainHints, err
	}

	return append(mainHints, chunkHints...), nil
}

// decrementMainBlobRefCount lowers the reference count for the old blob and returns a
// garbage collection hint if the blob is no longer in use.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes info (variantReplacementInfo) which contains the old storage key and backend ID.
// Takes newStorageKey (string) which is compared to skip updates where the key has not
// changed.
//
// Returns []registry_dto.GCHint which contains a hint for garbage collection when the old
// blob should be deleted, or nil otherwise.
// Returns error when the blob reference count cannot be decremented.
func (*registryService) decrementMainBlobRefCount(
	ctx context.Context,
	store MetadataStore,
	info variantReplacementInfo,
	newStorageKey string,
) ([]registry_dto.GCHint, error) {
	ctx, l := logger_domain.From(ctx, log)
	if info.oldStorageKey == "" || info.oldStorageKey == newStorageKey {
		return nil, nil
	}

	newRefCount, shouldDelete, err := store.DecrementBlobRefCount(ctx, info.oldStorageKey)
	if errors.Is(err, ErrBlobReferenceNotFound) {
		l.Trace(ctx, "Old blob reference not found, skipping decrement",
			logger_domain.String(logKeyOldStorageKey, info.oldStorageKey))
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("decrementing main blob ref count for %q: %w", info.oldStorageKey, err)
	}

	l.Trace(ctx, "Decremented old blob ref count",
		logger_domain.String(logKeyOldStorageKey, info.oldStorageKey),
		logger_domain.Int(logKeyNewRefCount, newRefCount),
		logger_domain.Bool(logKeyShouldDelete, shouldDelete))
	registryServiceBlobRefCountDecrementCount.Add(ctx, 1)

	if shouldDelete {
		l.Trace(ctx, "Old variant blob no longer referenced, marking for GC",
			logger_domain.String(logKeyStorageKey, info.oldStorageKey))
		return []registry_dto.GCHint{{BackendID: info.backendID, StorageKey: info.oldStorageKey}}, nil
	}
	return nil, nil
}

// decrementOldChunkRefCounts lowers reference counts for old chunk blobs and returns
// hints for garbage collection.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes oldChunks ([]registry_dto.VariantChunk) which contains the chunks to update.
//
// Returns []registry_dto.GCHint which contains hints for blobs that are no longer used
// and may be deleted.
// Returns error when a chunk reference count cannot be decremented.
func decrementOldChunkRefCounts(
	ctx context.Context,
	store MetadataStore,
	oldChunks []registry_dto.VariantChunk,
) ([]registry_dto.GCHint, error) {
	ctx, l := logger_domain.From(ctx, log)
	if len(oldChunks) == 0 {
		return nil, nil
	}

	l.Trace(ctx, "Decrementing blob ref counts for old variant chunks", logger_domain.Int("chunkCount", len(oldChunks)))
	var hints []registry_dto.GCHint

	for i := range oldChunks {
		chunk := &oldChunks[i]
		chunkRefCount, shouldDelete, err := store.DecrementBlobRefCount(ctx, chunk.StorageKey)
		if errors.Is(err, ErrBlobReferenceNotFound) {
			l.Trace(ctx, "Old chunk blob reference not found, skipping decrement",
				logger_domain.String(logKeyChunkID, chunk.ChunkID),
				logger_domain.String(logKeyStorageKey, chunk.StorageKey))
			continue
		}
		if err != nil {
			return hints, fmt.Errorf("decrementing chunk %q ref count: %w", chunk.ChunkID, err)
		}

		l.Trace(ctx, "Decremented old chunk blob ref count",
			logger_domain.String(logKeyChunkID, chunk.ChunkID),
			logger_domain.String(logKeyStorageKey, chunk.StorageKey),
			logger_domain.Int(logKeyNewRefCount, chunkRefCount),
			logger_domain.Bool(logKeyShouldDelete, shouldDelete))
		registryServiceBlobRefCountDecrementCount.Add(ctx, 1)

		if shouldDelete {
			l.Trace(ctx, "Old chunk blob no longer referenced, marking for GC",
				logger_domain.String(logKeyChunkID, chunk.ChunkID),
				logger_domain.String(logKeyStorageKey, chunk.StorageKey))
			hints = append(hints, registry_dto.GCHint{BackendID: chunk.StorageBackendID, StorageKey: chunk.StorageKey})
		}
	}
	return hints, nil
}

// persistVariantUpdate saves the updated artefact to the metadata store with optional GC
// hints.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes artefact (*registry_dto.ArtefactMeta) which contains the artefact metadata to
// persist.
// Takes hintsToAdd ([]registry_dto.GCHint) which specifies garbage collection hints to
// add atomically.
//
// Returns error when the atomic update fails.
func (s *registryService) persistVariantUpdate(
	ctx context.Context,
	store MetadataStore,
	artefact *registry_dto.ArtefactMeta,
	hintsToAdd []registry_dto.GCHint,
) error {
	actions := []registry_dto.AtomicAction{{
		Type:       registry_dto.ActionTypeUpsertArtefact,
		ArtefactID: artefact.ID,
		Artefact:   artefact,
		GCHints:    nil,
	}}

	if len(hintsToAdd) > 0 {
		actions = append(actions, registry_dto.AtomicAction{
			Type:       registry_dto.ActionTypeAddGCHints,
			ArtefactID: "",
			Artefact:   nil,
			GCHints:    hintsToAdd,
		})
	}

	if err := store.AtomicUpdate(ctx, actions); err != nil {
		return fmt.Errorf("failed to add variant via atomic update for artefact '%s': %w", artefact.ID, err)
	}

	if s.cache != nil {
		s.cache.Set(ctx, artefact)
	}
	return nil
}

// AddVariant adds or replaces a variant for an artefact. If a variant with the same ID
// already exists, it replaces it and creates a GC hint for the old blob.
//
// The lifecycle event is published after the artefact's lock is released, so a subscriber
// that writes the same artefact does not wait on this call.
//
// Takes artefactID (string) which identifies the artefact to modify.
// Takes newVariant (*registry_dto.Variant) which specifies the variant to add.
//
// Returns *registry_dto.ArtefactMeta which contains the updated artefact.
// Returns error when ctx ends while waiting for the artefact's lock, the artefact cannot
// be found or the update fails.
func (s *registryService) AddVariant(
	ctx context.Context,
	artefactID string,
	newVariant *registry_dto.Variant,
) (*registry_dto.ArtefactMeta, error) {
	startTime := time.Now()
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "RegistryService.AddVariant",
		logger_domain.String(logKeyArtefactID, artefactID),
		logger_domain.String(logKeyVariantID, newVariant.VariantID),
	)
	defer func() {
		span.End()
		registryServiceAddVariantDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	s.stampBuildProvenance(newVariant)

	artefact, variantCount, err := s.addVariantUnderLock(ctx, artefactID, newVariant)
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to add variant")
		registryServiceAddVariantErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("adding variant to %q: %w", artefactID, err)
	}

	l.Trace(ctx, "Variant added successfully", logger_domain.Int("totalVariants", variantCount))
	s.publishEvent(ctx, EventArtefactUpdated, artefact.ID)
	return artefact, nil
}

// addVariantUnderLock holds the artefact's lock while it runs the variant addition
// transaction.
//
// Takes artefactID (string) which identifies the artefact to modify.
// Takes newVariant (*registry_dto.Variant) which is the variant to add or replace.
//
// Returns *registry_dto.ArtefactMeta which is the updated artefact.
// Returns int which is the final variant count.
// Returns error when ctx ends while waiting for the lock or the transaction fails.
func (s *registryService) addVariantUnderLock(
	ctx context.Context,
	artefactID string,
	newVariant *registry_dto.Variant,
) (*registry_dto.ArtefactMeta, int, error) {
	unlock, err := s.artefactLocks.lock(ctx, artefactID)
	if err != nil {
		return nil, 0, err
	}
	defer unlock()

	var artefact *registry_dto.ArtefactMeta
	var variantCount int
	err = s.metaStore.RunAtomic(ctx, func(ctx context.Context, transactionStore MetadataStore) error {
		updated, count, applyErr := s.applyVariantAddition(ctx, transactionStore, artefactID, newVariant)
		if applyErr != nil {
			return applyErr
		}
		artefact = updated
		variantCount = count
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return artefact, variantCount, nil
}

// applyVariantAddition performs the AddVariant read-modify-write inside an already open
// transaction: it row-locks and reads the artefact, derives the variant's input
// fingerprint when the caller left it unset, merges the variant, adjusts the blob
// reference counts, and persists the result.
//
// Takes transactionStore (MetadataStore) which is the store bound to the open
// transaction.
// Takes artefactID (string) which identifies the artefact to modify.
// Takes newVariant (*registry_dto.Variant) which is the variant to add or replace.
//
// Returns the updated artefact, the final variant count, and an error on failure.
func (s *registryService) applyVariantAddition(
	ctx context.Context,
	transactionStore MetadataStore,
	artefactID string,
	newVariant *registry_dto.Variant,
) (*registry_dto.ArtefactMeta, int, error) {
	original, getErr := ReadArtefactForLockedUpdate(ctx, transactionStore, artefactID)
	if getErr != nil {
		return nil, 0, fmt.Errorf("getting artefact %q for variant addition: %w", artefactID, getErr)
	}

	artefact := new(*original)

	if newVariant.InputFingerprint == "" {
		newVariant.InputFingerprint = variantInputFingerprint(artefact, newVariant)
	}

	finalVariants, replacementInfo := prepareVariantList(ctx, artefact.ActualVariants, newVariant)

	if incrementErr := incrementVariantRefCounts(ctx, transactionStore, newVariant); incrementErr != nil {
		return nil, 0, fmt.Errorf("failed to register variant blobs in ref count table: %w", incrementErr)
	}

	gcHints, decrementErr := s.decrementOldVariantRefCounts(ctx, transactionStore, replacementInfo, newVariant.StorageKey)
	if decrementErr != nil {
		return nil, 0, fmt.Errorf("decrementing old variant ref counts: %w", decrementErr)
	}

	artefact.ActualVariants = finalVariants
	artefact.UpdatedAt = time.Now().UTC()

	if persistErr := s.persistVariantUpdate(ctx, transactionStore, artefact, gcHints); persistErr != nil {
		return nil, 0, persistErr
	}
	return artefact, len(finalVariants), nil
}

// collectVariantGCHints lowers the reference counts for all variants and gathers garbage
// collection hints for blobs that are no longer in use.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes variants ([]registry_dto.Variant) which contains the variants to process.
//
// Returns []registry_dto.GCHint which contains hints for blobs that should be removed.
// Returns error when a variant reference count cannot be decremented.
func collectVariantGCHints(
	ctx context.Context,
	store MetadataStore,
	variants []registry_dto.Variant,
) ([]registry_dto.GCHint, error) {
	ctx, l := logger_domain.From(ctx, log)
	var hints []registry_dto.GCHint
	for i := range variants {
		v := &variants[i]
		newRefCount, shouldDelete, err := store.DecrementBlobRefCount(ctx, v.StorageKey)
		if errors.Is(err, ErrBlobReferenceNotFound) {
			l.Trace(ctx, "Blob reference not found, skipping decrement",
				logger_domain.String(logKeyVariantID, v.VariantID),
				logger_domain.String(logKeyStorageKey, v.StorageKey))
			continue
		}
		if err != nil {
			return hints, fmt.Errorf("decrementing blob ref count for variant %q: %w", v.VariantID, err)
		}

		l.Trace(ctx, "Decremented blob ref count",
			logger_domain.String(logKeyVariantID, v.VariantID),
			logger_domain.String(logKeyStorageKey, v.StorageKey),
			logger_domain.Int(logKeyNewRefCount, newRefCount),
			logger_domain.Bool(logKeyShouldDelete, shouldDelete))
		registryServiceBlobRefCountDecrementCount.Add(ctx, 1)

		if shouldDelete {
			l.Trace(ctx, "Blob no longer referenced, marking for GC",
				logger_domain.String(logKeyStorageKey, v.StorageKey))
			hints = append(hints, registry_dto.GCHint{BackendID: v.StorageBackendID, StorageKey: v.StorageKey})
		}

		chunkHints, chunkErr := decrementOldChunkRefCounts(ctx, store, v.Chunks)
		if chunkErr != nil {
			return hints, chunkErr
		}
		hints = append(hints, chunkHints...)
	}
	return hints, nil
}

// persistArtefactDeletion executes the atomic deletion with optional GC hints.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes artefactID (string) which identifies the artefact to delete.
// Takes gcHints ([]registry_dto.GCHint) which provides optional garbage collection hints
// to include in the atomic update.
//
// Returns error when the atomic update fails.
func (s *registryService) persistArtefactDeletion(
	ctx context.Context,
	store MetadataStore,
	artefactID string,
	gcHints []registry_dto.GCHint,
) error {
	actions := []registry_dto.AtomicAction{{
		Type:       registry_dto.ActionTypeDeleteArtefact,
		ArtefactID: artefactID,
		Artefact:   nil,
		GCHints:    nil,
	}}

	if len(gcHints) > 0 {
		actions = append(actions, registry_dto.AtomicAction{
			Type:       registry_dto.ActionTypeAddGCHints,
			ArtefactID: "",
			Artefact:   nil,
			GCHints:    gcHints,
		})
	}

	if err := store.AtomicUpdate(ctx, actions); err != nil {
		return fmt.Errorf("failed to delete artefact via atomic update for '%s': %w", artefactID, err)
	}

	if s.cache != nil {
		s.cache.Delete(ctx, artefactID)
	}
	return nil
}

// DeleteArtefact removes an artefact and all its variants from the registry. It uses
// reference counting to ensure blobs are only marked for garbage collection when no
// longer referenced.
//
// Takes artefactID (string) which identifies the artefact to remove.
//
// Returns error when fetching or deleting the artefact fails.
func (s *registryService) DeleteArtefact(ctx context.Context, artefactID string) error {
	startTime := time.Now()
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "RegistryService.DeleteArtefact",
		logger_domain.String(logKeyArtefactID, artefactID),
	)
	defer func() {
		span.End()
		registryServiceDeleteArtefactDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	artefact, err := s.metaStore.GetArtefact(ctx, artefactID)
	if err != nil {
		if errors.Is(err, ErrArtefactNotFound) {
			l.Trace(ctx, "Artefact not found, nothing to delete", logger_domain.String(logKeyArtefactID, artefactID))
			return nil
		}
		l.ReportError(ctx, span, err, "Failed to get artefact")
		registryServiceDeleteArtefactErrorCount.Add(ctx, 1)
		return fmt.Errorf("getting artefact %q for deletion: %w", artefactID, err)
	}

	err = s.metaStore.RunAtomic(ctx, func(ctx context.Context, transactionStore MetadataStore) error {
		gcHints, gcErr := collectVariantGCHints(ctx, transactionStore, artefact.ActualVariants)
		if gcErr != nil {
			return fmt.Errorf("collecting GC hints for %q: %w", artefactID, gcErr)
		}
		return s.persistArtefactDeletion(ctx, transactionStore, artefactID, gcHints)
	})
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to delete artefact")
		registryServiceDeleteArtefactErrorCount.Add(ctx, 1)
		return fmt.Errorf("deleting artefact %q: %w", artefactID, err)
	}

	l.Trace(ctx, "Artefact deleted successfully", logger_domain.Int("variantCount", len(artefact.ActualVariants)))
	s.publishEvent(ctx, EventArtefactDeleted, artefactID)
	return nil
}

// BuildDependencyMap creates a map from profile names to their first dependency. Exported
// for testing.
//
// Takes profiles ([]registry_dto.NamedProfile) which contains the named profiles to get
// dependencies from.
//
// Returns map[string]string which maps each profile name to its first dependency.
// Profiles with no dependencies are not in the map.
func BuildDependencyMap(profiles []registry_dto.NamedProfile) map[string]string {
	depMap := make(map[string]string)
	for i := range profiles {
		if profiles[i].Profile.DependsOn.Len() > 0 {
			depMap[profiles[i].Name] = profiles[i].Profile.DependsOn.First()
		}
	}
	return depMap
}

// validateUpsertInput checks the input values for UpsertArtefact.
//
// Takes artefactID (string) which is the artefact to update or insert.
// Takes sourcePath (string) which is the path to the source file.
//
// Returns error when artefactID or sourcePath is empty.
func validateUpsertInput(artefactID, sourcePath string) error {
	if artefactID == "" {
		return errArtefactIDEmpty
	}
	if sourcePath == "" {
		return errSourcePathEmpty
	}
	return nil
}

// buildArtefactMeta builds the final artefact metadata.
//
// Takes artefactID (string) which is the unique identifier for the artefact.
// Takes sourcePath (string) which is the location of the source file.
// Takes variants ([]registry_dto.Variant) which lists the actual variants.
// Takes desiredProfiles ([]registry_dto.NamedProfile) which lists the target profiles.
// Takes isNewArtefact (bool) which is true when creating a new artefact.
// Takes existingArtefact (*registry_dto.ArtefactMeta) which provides the previous
// metadata when updating an existing artefact. When it is nil the artefact is stamped as
// newly created.
//
// Returns *registry_dto.ArtefactMeta which is the built metadata with a computed status.
func buildArtefactMeta(
	artefactID, sourcePath string,
	variants []registry_dto.Variant,
	desiredProfiles []registry_dto.NamedProfile,
	isNewArtefact bool,
	existingArtefact *registry_dto.ArtefactMeta,
) *registry_dto.ArtefactMeta {
	metaNow := time.Now().UTC()
	createdAt := metaNow
	if !isNewArtefact && existingArtefact != nil {
		createdAt = existingArtefact.CreatedAt
	}
	meta := &registry_dto.ArtefactMeta{
		CreatedAt:       createdAt,
		UpdatedAt:       metaNow,
		DesiredProfiles: desiredProfiles,
		ID:              artefactID,
		SourcePath:      sourcePath,
		ActualVariants:  variants,
		Status:          registry_dto.VariantStatusPending,
		ReleaseID:       "",
	}
	meta.Status = meta.ComputeStatus()
	return meta
}

// profilesMatch checks if two slices of NamedProfile contain the same profiles.
//
// Profiles are considered matching if they have the same names. This is sufficient
// because profile parameters are deterministically generated from source attributes.
//
// Takes existing ([]registry_dto.NamedProfile) which contains the current profiles.
// Takes incoming ([]registry_dto.NamedProfile) which contains the new profiles.
//
// Returns bool which is true when both slices contain the same profile names.
func profilesMatch(existing, incoming []registry_dto.NamedProfile) bool {
	if len(existing) != len(incoming) {
		return false
	}

	existingNames := make(map[string]struct{}, len(existing))
	for i := range existing {
		existingNames[existing[i].Name] = struct{}{}
	}

	for i := range incoming {
		if _, found := existingNames[incoming[i].Name]; !found {
			return false
		}
	}

	return true
}

// detectMimeType returns the MIME type for a file path.
//
// Takes sourcePath (string) which is the path to the file.
//
// Returns string which is the MIME type for the file extension, or
// "application/octet-stream" when the extension is not known.
func detectMimeType(sourcePath string) string {
	ext := strings.ToLower(filepath.Ext(sourcePath))
	if mimeType, ok := webMimeTypes[ext]; ok {
		return mimeType
	}
	if mimeType := mime.TypeByExtension(ext); mimeType != "" {
		return mimeType
	}
	return "application/octet-stream"
}

// stampBuildProvenance fills a new variant's origin and, for build-origin variants, the
// producing release identity when the caller left them unset.
//
// An explicit origin (e.g. the on-demand generator's runtime mark) is preserved.
//
// Takes variant (*registry_dto.Variant) which is the variant to stamp in place.
func (s *registryService) stampBuildProvenance(variant *registry_dto.Variant) {
	if variant.Origin == "" {
		variant.Origin = s.defaultVariantOrigin
	}
	if variant.Producer == registry_dto.ProducerUnknown {
		if variant.Origin == registry_dto.VariantOriginBuild {
			variant.Producer = registry_dto.ProducerBuild
		} else {
			variant.Producer = registry_dto.ProducerRuntime
		}
	}
	if variant.Origin == registry_dto.VariantOriginBuild {
		if variant.BuildRelease == "" {
			variant.BuildRelease = s.defaultBuildRelease
		}
		if variant.BuildHash == "" {
			variant.BuildHash = s.defaultBuildHash
		}
	}
}

// variantInputFingerprint derives a variant's input fingerprint from the artefact's
// source content hash and the matching transform profile.
//
// The source variant fingerprints to its own content. Any other variant fingerprints
// against the active source (registry_dto.ActiveVariantByID), the one it is built from.
//
// Takes artefact (*registry_dto.ArtefactMeta) which supplies the source content hash and
// transform profiles.
// Takes variant (*registry_dto.Variant) which is the variant to fingerprint.
//
// Returns the input fingerprint, or an empty string when the inputs are not resolvable
// (no matching profile or no source), leaving the fingerprint unset.
func variantInputFingerprint(artefact *registry_dto.ArtefactMeta, variant *registry_dto.Variant) string {
	if variant.VariantID == sourceVariantID {
		return variant.ContentHash
	}
	profile, ok := artefact.GetProfile(variant.VariantID)
	if !ok {
		return ""
	}
	var sourceContentHash string
	if source := registry_dto.ActiveVariantByID(artefact.ActualVariants, sourceVariantID); source != nil {
		sourceContentHash = source.ContentHash
	}
	return registry_dto.ComputeVariantFingerprint(sourceContentHash, &profile)
}

// buildSourceVariant creates a source variant from blob upload results.
//
// Takes upload (*blobUploadResult) which holds the blob upload details.
// Takes storageBackendID (string) which names the storage backend.
// Takes origin (registry_dto.VariantOrigin) which records whether this variant was
// produced at build time or uploaded at runtime; runtime uploads live in the writable
// overlay of the union store and shadow the base on selection, so the origin keeps their
// provenance distinguishable from build output.
//
// Returns registry_dto.Variant which is the new source variant ready for use.
func buildSourceVariant(upload *blobUploadResult, storageBackendID string, origin registry_dto.VariantOrigin) registry_dto.Variant {
	var tags registry_dto.Tags
	tags.Set(registry_dto.TagType, sourceVariantID)
	tags.Set(registry_dto.TagHash, upload.hash)
	if upload.hash != "" {
		tags.Set(registry_dto.TagEtag, `"`+upload.hash+`"`)
	}

	return registry_dto.Variant{
		CreatedAt:        time.Now().UTC(),
		MetadataTags:     tags,
		VariantID:        sourceVariantID,
		StorageBackendID: storageBackendID,
		StorageKey:       upload.finalKey,
		MimeType:         upload.mimeType,
		Status:           registry_dto.VariantStatusReady,
		SizeBytes:        upload.size,
		ContentHash:      upload.hash,
		SRIHash:          upload.sriHash,
		Chunks:           []registry_dto.VariantChunk{},
		Origin:           origin,
		Kind:             registry_dto.KindSource,
		InputFingerprint: registry_dto.SourceFingerprint(upload.hash),
		BuildRelease:     "",
		BuildHash:        "",
		Transform:        registry_dto.VariantTransform{},
		Producer:         0,
	}
}
