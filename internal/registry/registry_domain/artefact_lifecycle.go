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
	// sourceData holds the raw artefact content to store; nil means no blob update.
	sourceData io.Reader

	// artefactID is the unique identifier of the artefact to upsert.
	artefactID string

	// sourcePath is the file path from which the source data was read.
	sourcePath string

	// storageBackendID specifies which storage backend to use for blob operations.
	storageBackendID string

	// desiredProfiles is the list of profiles to create or update.
	desiredProfiles []registry_dto.NamedProfile
}

// resolveVariantsForUpsert finds the final variants based on whether source data is
// available.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes input (upsertInput) which contains the source data and metadata.
// Takes isNewArtefact (bool) which indicates if this is a new artefact.
// Takes existingArtefact (*registry_dto.ArtefactMeta) which provides the current artefact
// state for updates.
//
// Returns []registry_dto.Variant which contains the resolved variants.
// Returns error when blob processing fails.
func (s *registryService) resolveVariantsForUpsert(
	ctx context.Context,
	store MetadataStore,
	input upsertInput,
	isNewArtefact bool,
	existingArtefact *registry_dto.ArtefactMeta,
) ([]registry_dto.Variant, error) {
	ctx, l := logger_domain.From(ctx, log)
	if input.sourceData != nil {
		l.Trace(ctx, "Source data provided, processing blob update")
		return s.processBlobUpdate(ctx, store, input.sourceData, input.sourcePath,
			input.storageBackendID, isNewArtefact, existingArtefact)
	}

	l.Trace(ctx, "No source data provided, performing metadata-only update")
	if isNewArtefact {
		l.Trace(ctx, "Metadata-only update for a new artefact; creating a placeholder record")
		return []registry_dto.Variant{}, nil
	}

	l.Trace(ctx, "Preserving existing variants for metadata-only update",
		logger_domain.Int("variantCount", len(existingArtefact.ActualVariants)))
	return existingArtefact.ActualVariants, nil
}

// UpsertArtefact creates or updates an artefact and optionally uploads its source data.
//
// Nil sourceData updates metadata only. Desired profiles replace existing profiles unless
// WithProfileMerge is set. Unchanged metadata-only updates skip writes and event
// publication.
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
// Returns error when the input is invalid or the operation fails.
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

	existingArtefact, err := s.getArtefactForUpsert(ctx, artefactID)
	isNewArtefact := errors.Is(err, ErrArtefactNotFound)
	if err != nil && !isNewArtefact {
		l.ReportError(ctx, span, err, "Failed to get existing artefact")
		registryServiceUpsertArtefactErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("failed to get existing artefact '%s': %w", artefactID, err)
	}

	if !isNewArtefact && resolveUpsertOptions(opts).mergeProfiles {
		desiredProfiles = mergeDesiredProfiles(existingArtefact.DesiredProfiles, desiredProfiles)
	}

	if !isNewArtefact && sourceData == nil && profilesMatch(existingArtefact.DesiredProfiles, desiredProfiles) {
		l.Trace(ctx, "Skipping upsert, artefact unchanged",
			logger_domain.Int("profileCount", len(desiredProfiles)))
		registryServiceUpsertArtefactSkippedCount.Add(ctx, 1)
		return existingArtefact, nil
	}

	input := upsertInput{
		desiredProfiles:  desiredProfiles,
		sourceData:       sourceData,
		artefactID:       artefactID,
		sourcePath:       sourcePath,
		storageBackendID: storageBackendID,
	}

	finalArtefact, err := s.runUpsertTransaction(ctx, input, isNewArtefact, existingArtefact)
	if err != nil {
		registryServiceUpsertArtefactErrorCount.Add(ctx, 1)
		return nil, err
	}

	return finalArtefact, nil
}

// runUpsertTransaction resolves an upsert's variants, builds the artefact metadata and
// persists it, all within one metadata store transaction.
//
// Takes input (upsertInput) which holds the artefact identity, source data and desired
// profiles.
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
		finalVariants, resolveErr := s.resolveVariantsForUpsert(ctx, transactionStore, input, isNewArtefact, existingArtefact)
		if resolveErr != nil {
			return fmt.Errorf("resolving variants for upsert of %q: %w", input.artefactID, resolveErr)
		}

		finalArtefact = buildArtefactMeta(input.artefactID, input.sourcePath, finalVariants, input.desiredProfiles,
			isNewArtefact, existingArtefact)

		return s.persistAndFinaliseUpsert(ctx, transactionStore, finalArtefact, isNewArtefact)
	})
	if err != nil {
		return nil, err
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

// persistAndFinaliseUpsert saves the artefact to the store, updates cache, and publishes
// events.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact to save.
// Takes isNewArtefact (bool) which indicates if this is a new artefact or an update to an
// existing one.
//
// Returns error when the atomic update of metadata fails.
func (s *registryService) persistAndFinaliseUpsert(
	ctx context.Context,
	store MetadataStore,
	artefact *registry_dto.ArtefactMeta,
	isNewArtefact bool,
) error {
	actions := []registry_dto.AtomicAction{{
		Type:       registry_dto.ActionTypeUpsertArtefact,
		ArtefactID: artefact.ID,
		Artefact:   artefact,
		GCHints:    nil,
	}}

	if err := store.AtomicUpdate(ctx, actions); err != nil {
		return fmt.Errorf("atomic update of metadata failed: %w", err)
	}

	if s.cache != nil {
		s.cache.Set(ctx, artefact)
	}

	eventType := EventArtefactUpdated
	if isNewArtefact {
		eventType = EventArtefactCreated
	}
	s.publishEvent(ctx, eventType, artefact.ID)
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
		l.Error(ctx, "Failed to increment blob ref count",
			logger_domain.Error(err), logger_domain.String(logKeyStorageKey, upload.finalKey))
		return fmt.Errorf("failed to increment blob ref count for %s: %w", upload.finalKey, err)
	}
	l.Trace(ctx, "Incremented blob ref count",
		logger_domain.String(logKeyStorageKey, upload.finalKey),
		logger_domain.Int(logKeyNewRefCount, newRefCount))
	registryServiceBlobRefCountIncrementCount.Add(ctx, 1)
	return nil
}

// decrementOldBlobRefCount lowers the reference count for a replaced blob.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes oldStorageKey (string) which identifies the blob being replaced.
// Takes newStorageKey (string) which identifies the replacement blob.
//
// Returns error when the reference count cannot be decremented.
func (*registryService) decrementOldBlobRefCount(
	ctx context.Context,
	store MetadataStore,
	oldStorageKey, newStorageKey string,
) error {
	ctx, l := logger_domain.From(ctx, log)
	if oldStorageKey == "" || oldStorageKey == newStorageKey {
		return nil
	}
	newRefCount, shouldDelete, err := store.DecrementBlobRefCount(ctx, oldStorageKey)
	if errors.Is(err, ErrBlobReferenceNotFound) {
		l.Trace(ctx, "Old blob reference not found, skipping decrement",
			logger_domain.String(logKeyOldStorageKey, oldStorageKey))
		return nil
	}
	if err != nil {
		return fmt.Errorf("decrementing old blob ref count for %q: %w", oldStorageKey, err)
	}
	l.Trace(ctx, "Decremented old blob ref count",
		logger_domain.String(logKeyOldStorageKey, oldStorageKey),
		logger_domain.Int(logKeyNewRefCount, newRefCount),
		logger_domain.Bool(logKeyShouldDelete, shouldDelete))
	registryServiceBlobRefCountDecrementCount.Add(ctx, 1)
	return nil
}

// processBlobUpdate handles blob storage when source data is provided. It creates a new
// source variant and removes any variants that depend on the old source.
//
// Takes store (MetadataStore) which provides metadata access within the current operation
// or transaction.
// Takes sourceData (io.Reader) which provides the blob content to store.
// Takes sourcePath (string) which specifies the original file path for MIME type
// detection.
// Takes storageBackendID (string) which identifies which blob storage to use.
// Takes isNewArtefact (bool) which indicates whether this is a new artefact.
// Takes existingArtefact (*registry_dto.ArtefactMeta) which provides the current artefact
// metadata for updates.
//
// Returns []registry_dto.Variant which contains the updated variant list.
// Returns error when blob storage fails or reference count update fails.
func (s *registryService) processBlobUpdate(
	ctx context.Context,
	store MetadataStore,
	sourceData io.Reader,
	sourcePath string,
	storageBackendID string,
	isNewArtefact bool,
	existingArtefact *registry_dto.ArtefactMeta,
) ([]registry_dto.Variant, error) {
	ctx, l := logger_domain.From(ctx, log)
	mimeType := detectMimeType(sourcePath)
	l.Trace(ctx, "Detected MIME type for asset",
		logger_domain.String("sourcePath", sourcePath), logger_domain.String("mimeType", mimeType))

	blobStore, err := s.GetBlobStore(storageBackendID)
	if err != nil {
		l.Error(ctx, "Failed to get blob store", logger_domain.Error(err))
		return nil, fmt.Errorf("getting blob store %q: %w", storageBackendID, err)
	}

	upload, err := uploadTempBlob(ctx, blobStore, sourceData, sourcePath, mimeType)
	if err != nil {
		l.Error(ctx, "Failed to upload temp blob", logger_domain.Error(err))
		return nil, fmt.Errorf("uploading temp blob for %q: %w", sourcePath, err)
	}

	oldStorageKey := getOldSourceStorageKey(existingArtefact, isNewArtefact)
	if oldStorageKey == upload.finalKey {
		l.Trace(ctx, "Source content unchanged (hash is identical), skipping blob update.",
			logger_domain.String(logKeyStorageKey, upload.finalKey))
		if !upload.reused {
			_ = blobStore.Delete(ctx, upload.tempKey)
		}
		return existingArtefact.ActualVariants, nil
	}

	if !upload.reused {
		if err := finaliseBlobStorage(ctx, blobStore, upload.tempKey, upload.finalKey); err != nil {
			l.Error(ctx, "Failed to finalise blob storage", logger_domain.Error(err))
			_ = blobStore.Delete(ctx, upload.tempKey)
			return nil, fmt.Errorf("finalising blob storage for %q: %w", sourcePath, err)
		}
	}

	if err := s.incrementBlobRefCount(ctx, store, upload, storageBackendID); err != nil {
		l.Error(ctx, "Failed to increment blob ref count", logger_domain.Error(err))
		return nil, fmt.Errorf("failed to register blob in ref count table: %w", err)
	}
	if err := s.decrementOldBlobRefCount(ctx, store, oldStorageKey, upload.finalKey); err != nil {
		return nil, fmt.Errorf("decrementing old blob ref count: %w", err)
	}

	newSourceVariant := buildSourceVariant(upload, storageBackendID, s.defaultVariantOrigin)
	s.stampBuildProvenance(&newSourceVariant)
	if isNewArtefact {
		return []registry_dto.Variant{newSourceVariant}, nil
	}
	return applyVariantInvalidation(ctx, existingArtefact, &newSourceVariant), nil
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
// Takes artefactID (string) which identifies the artefact to modify.
// Takes newVariant (*registry_dto.Variant) which specifies the variant to add.
//
// Returns *registry_dto.ArtefactMeta which contains the updated artefact.
// Returns error when the artefact cannot be found or the update fails.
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

	var artefact *registry_dto.ArtefactMeta
	var variantCount int
	err := s.metaStore.RunAtomic(ctx, func(ctx context.Context, transactionStore MetadataStore) error {
		updated, count, applyErr := s.applyVariantAddition(ctx, transactionStore, artefactID, newVariant)
		if applyErr != nil {
			return applyErr
		}
		artefact = updated
		variantCount = count
		return nil
	})
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to add variant")
		registryServiceAddVariantErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("adding variant to %q: %w", artefactID, err)
	}

	l.Trace(ctx, "Variant added successfully", logger_domain.Int("totalVariants", variantCount))
	s.publishEvent(ctx, EventArtefactUpdated, artefact.ID)
	return artefact, nil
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
// The source variant fingerprints to its own content.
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
	for i := range artefact.ActualVariants {
		if artefact.ActualVariants[i].VariantID == sourceVariantID {
			sourceContentHash = artefact.ActualVariants[i].ContentHash
			break
		}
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

// applyVariantInvalidation checks existing variants and marks stale ones.
//
// Takes existingArtefact (*registry_dto.ArtefactMeta) which holds the variants to check.
// Takes newSourceVariant (*registry_dto.Variant) which is the new source variant that
// starts the check.
//
// Returns []registry_dto.Variant which contains the new source variant followed by all
// existing variants, with stale ones marked.
func applyVariantInvalidation(
	ctx context.Context,
	existingArtefact *registry_dto.ArtefactMeta,
	newSourceVariant *registry_dto.Variant,
) []registry_dto.Variant {
	ctx, l := logger_domain.From(ctx, log)
	finalVariants := []registry_dto.Variant{*newSourceVariant}
	dependencyMap := BuildDependencyMap(existingArtefact.DesiredProfiles)
	invalidatedIDs := getInvalidatedVariants(dependencyMap, map[string]struct{}{"source": {}})

	var invalidatedCount int64
	for i := range existingArtefact.ActualVariants {
		oldVariant := &existingArtefact.ActualVariants[i]
		if oldVariant.VariantID == "source" {
			continue
		}
		if _, isInvalidated := invalidatedIDs[oldVariant.VariantID]; isInvalidated {
			l.Trace(ctx, "Marking variant as STALE", logger_domain.String(logKeyVariantID, oldVariant.VariantID))
			oldVariant.Status = registry_dto.VariantStatusStale
			invalidatedCount++
		}
		finalVariants = append(finalVariants, *oldVariant)
	}

	if invalidatedCount > 0 {
		registryServiceVariantInvalidationCount.Add(ctx, invalidatedCount)
		l.Trace(ctx, "Cascading invalidation complete", logger_domain.Int64("invalidatedCount", invalidatedCount))
	}
	return finalVariants
}

// getOldSourceStorageKey returns the storage key of the existing source variant if one
// exists.
//
// Takes existingArtefact (*registry_dto.ArtefactMeta) which holds the artefact metadata
// to search for a source variant.
// Takes isNewArtefact (bool) which indicates whether this is a new artefact.
//
// Returns string which is the storage key of the source variant, or an empty string if
// not found or if this is a new artefact.
func getOldSourceStorageKey(existingArtefact *registry_dto.ArtefactMeta, isNewArtefact bool) string {
	if isNewArtefact || existingArtefact == nil {
		return ""
	}
	oldSourceVariant := findVariantByID(existingArtefact.ActualVariants, "source")
	if oldSourceVariant == nil {
		return ""
	}
	return oldSourceVariant.StorageKey
}

// prepareVariantList builds a new variant list and finds any existing variant that will
// be replaced.
//
// Takes existingVariants ([]registry_dto.Variant) which contains the current list of
// variants.
// Takes newVariant (*registry_dto.Variant) which is the variant to add or replace.
//
// Returns []registry_dto.Variant which is the updated list with the new variant added.
// Returns variantReplacementInfo which holds details of any replaced variant.
func prepareVariantList(
	ctx context.Context,
	existingVariants []registry_dto.Variant,
	newVariant *registry_dto.Variant,
) ([]registry_dto.Variant, variantReplacementInfo) {
	ctx, l := logger_domain.From(ctx, log)
	var info variantReplacementInfo
	finalVariants := make([]registry_dto.Variant, 0, len(existingVariants)+1)

	for i := range existingVariants {
		v := &existingVariants[i]
		if v.VariantID == newVariant.VariantID {
			l.Trace(ctx, "Found existing variant with same ID, will replace it",
				logger_domain.String("existingStorageKey", v.StorageKey),
				logger_domain.String("newStorageKey", newVariant.StorageKey))
			info.found = true
			info.oldStorageKey = v.StorageKey
			info.oldChunks = v.Chunks
			info.backendID = v.StorageBackendID
		} else {
			finalVariants = append(finalVariants, *v)
		}
	}

	newVariant.Status = registry_dto.VariantStatusReady
	finalVariants = append(finalVariants, *newVariant)
	return finalVariants, info
}

// getInvalidatedVariants finds all variants that depend on invalid variants using a
// breadth-first search.
//
// Takes dependencyMap (map[string]string) which maps variant names to the identifiers
// they depend on.
// Takes initiallyInvalidated (map[string]struct{}) which contains variants that are
// already known to be invalid.
//
// Returns map[string]struct{} which contains all invalid variants, including both the
// initial set and any that depend on them.
func getInvalidatedVariants(dependencyMap map[string]string, initiallyInvalidated map[string]struct{}) map[string]struct{} {
	invalidatedSet := make(map[string]struct{})
	queue := make([]string, 0, len(initiallyInvalidated))

	for id := range initiallyInvalidated {
		if _, exists := invalidatedSet[id]; !exists {
			invalidatedSet[id] = struct{}{}
			queue = append(queue, id)
		}
	}

	for i := 0; i < len(queue); i++ {
		invalidatedDep := queue[i]

		for profileName, depID := range dependencyMap {
			if depID == invalidatedDep {
				if _, alreadyInvalidated := invalidatedSet[profileName]; !alreadyInvalidated {
					invalidatedSet[profileName] = struct{}{}
					queue = append(queue, profileName)
				}
			}
		}
	}

	return invalidatedSet
}

// findVariantByID finds a variant by its ID in the given slice.
//
// Takes variants ([]registry_dto.Variant) which is the slice to search.
// Takes id (string) which is the ID to match.
//
// Returns *registry_dto.Variant which is the matching variant, or nil if not found.
func findVariantByID(variants []registry_dto.Variant, id string) *registry_dto.Variant {
	for i := range variants {
		if variants[i].VariantID == id {
			return &variants[i]
		}
	}
	return nil
}
