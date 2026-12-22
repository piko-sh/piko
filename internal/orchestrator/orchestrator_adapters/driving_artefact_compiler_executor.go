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
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"piko.sh/piko/internal/capabilities/capabilities_domain"
	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// payloadKeyArtefactID is the payload key for artefact identifiers.
	payloadKeyArtefactID = "artefactID"

	// compilationStatusSkipped is the result status of a task whose desired profile the
	// artefact no longer wants.
	compilationStatusSkipped = "SKIPPED"

	// shortHashBytes is the number of leading hash bytes used in short content hashes for
	// logs and storage keys.
	shortHashBytes = 8
	// tempBlobCleanupTimeout bounds the removal of a temporary blob after a failed write
	// or rename. The removal runs even when the task's context has already ended.
	tempBlobCleanupTimeout = 30 * time.Second
)

var (
	_ orchestrator_domain.TaskExecutor = (*compilerExecutor)(nil)

	// compilerSHA256Pool reuses SHA-256 hash.Hash instances to reduce allocation pressure.
	compilerSHA256Pool = sync.Pool{New: func() any { return sha256.New() }}

	// compilerSHA384Pool reuses SHA-384 hash.Hash instances to reduce allocation pressure.
	compilerSHA384Pool = sync.Pool{New: func() any { return sha512.New384() }}

	// errDesiredProfileNoLongerWanted reports that a task's desired profile is no longer
	// among the artefact's desired profiles, so the task is obsolete.
	errDesiredProfileNoLongerWanted = errors.New("desired profile is no longer wanted by the artefact")
)

const (
	// ExecutorNameArtefactCompiler is the executor name for artefact compilation tasks.
	ExecutorNameArtefactCompiler = "artefact.compiler"
)

// readCounter wraps an io.Reader to track the number of bytes read.
type readCounter struct {
	io.Reader

	// Count is the total number of bytes read so far.
	Count int64
}

// Read reads up to len(p) bytes into p and updates the byte count.
//
// Takes p ([]byte) which is the buffer to read data into.
//
// Returns int which is the number of bytes read.
// Returns error when the underlying reader fails.
func (rc *readCounter) Read(p []byte) (int, error) {
	n, err := rc.Reader.Read(p)
	rc.Count += int64(n)
	return n, err
}

// compilerPayload holds the parsed message data for a compilation task.
type compilerPayload struct {
	// ArtefactID is the unique identifier of the artefact to compile.
	ArtefactID string

	// SourceVariantID is the unique identifier of the source variant to compile.
	SourceVariantID string

	// DesiredProfileName is the name of the target profile to compile.
	DesiredProfileName string

	// CapabilityToRun is the name of the capability to execute.
	CapabilityToRun string

	// CapabilityParams holds the parameters passed to the capability when it runs.
	CapabilityParams map[string]string

	// TaskID is the unique identifier for this compilation task.
	TaskID string
}

// compilerExecutor runs artefact compilation tasks. It implements the
// orchestrator_domain.TaskExecutor interface.
type compilerExecutor struct {
	// executionContext, when set, adds values to the context each task runs with; nil
	// leaves the worker's context as it is.
	executionContext func(context.Context) context.Context

	// registryService provides access to artefact data and blob storage.
	registryService registry_domain.RegistryService

	// capabilityService runs capability actions on artefact streams.
	capabilityService capabilities_domain.CapabilityService

	// emptyOutputs records the profiles whose capability produced no output; nil when
	// nothing reads the record.
	emptyOutputs *EmptyOutputs
}

// CompilerExecutorOption configures a compiler executor.
type CompilerExecutorOption func(*compilerExecutor)

// WithEmptyOutputs makes the compiler record each profile whose capability produces no
// output, so the bridge reading the same record counts the profile as built.
//
// Takes emptyOutputs (*EmptyOutputs) which receives the record.
//
// Returns CompilerExecutorOption which applies the setting.
func WithEmptyOutputs(emptyOutputs *EmptyOutputs) CompilerExecutorOption {
	return func(e *compilerExecutor) {
		e.emptyOutputs = emptyOutputs
	}
}

// Execute runs the artefact compilation task with the given payload.
//
// Takes payload (map[string]any) which contains the task configuration including artefact
// ID, source variant, and capability to run.
//
// Returns map[string]any which contains the compilation result with the new variant
// details.
// Returns error when the payload is invalid, task metadata cannot be fetched, source data
// is unavailable, capability execution fails, or variant registration fails.
func (e *compilerExecutor) Execute(ctx context.Context, payload map[string]any) (map[string]any, error) {
	if e.executionContext != nil {
		if enriched := e.executionContext(ctx); enriched != nil {
			ctx = enriched
		}
	}
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "compilerExecutor.Execute",
		logger_domain.String("executor", ExecutorNameArtefactCompiler),
	)
	defer span.End()

	startTime := time.Now()

	p, err := e.parsePayload(ctx, payload)
	if err != nil {
		l.ReportError(ctx, span, err, "Invalid payload for compilerExecutor")
		ExecutorCompilationErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("invalid payload for compilerExecutor: %w", err)
	}

	ctx = e.enrichContext(ctx, p)

	return e.runCompilation(ctx, span, startTime, p)
}

// enrichContext attaches task-specific fields to the context's logger and returns the
// enriched context.
//
// Takes p (*compilerPayload) which provides the task fields to attach.
//
// Returns context.Context which carries the enriched logger.
func (*compilerExecutor) enrichContext(ctx context.Context, p *compilerPayload) context.Context {
	ctx, l := logger_domain.From(ctx, log)
	l = l.With(
		logger_domain.String(payloadKeyArtefactID, p.ArtefactID),
		logger_domain.String("capability", p.CapabilityToRun),
		logger_domain.String("profile", p.DesiredProfileName),
		logger_domain.String("sourceVariantID", p.SourceVariantID),
		logger_domain.String("taskID", p.TaskID),
	)
	return logger_domain.WithLogger(ctx, l)
}

// runCompilation executes the full compilation pipeline: fetch metadata, read source, run
// capability, store output, and register the variant.
//
// Takes span (trace.Span) which is the parent tracing span.
// Takes startTime (time.Time) which marks when compilation started.
// Takes p (*compilerPayload) which holds the compilation task details.
//
// Returns map[string]any which contains the compilation result.
// Returns error when any pipeline step fails.
func (e *compilerExecutor) runCompilation(ctx context.Context, span trace.Span, startTime time.Time, p *compilerPayload) (map[string]any, error) {
	ctx, l := logger_domain.From(ctx, log)

	artefact, sourceVariant, desiredProfile, err := e.fetchTaskMetadata(ctx, p)
	if errors.Is(err, errDesiredProfileNoLongerWanted) {
		return skipObsoleteCompilation(ctx, p), nil
	}
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to get task metadata")
		ExecutorCompilationErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("fetching task metadata for artefact %q: %w", p.ArtefactID, err)
	}

	sourceStream, err := e.fetchSourceStream(ctx, sourceVariant)
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to get source variant stream")
		ExecutorCompilationErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("failed to get source data for variant '%s': %w", sourceVariant.VariantID, err)
	}
	defer func() { _ = sourceStream.Close() }()

	outputStream, err := e.executeCapability(ctx, p, sourceStream)
	if err != nil {
		return nil, e.handleCapabilityError(ctx, span, p, err)
	}

	if closer, ok := outputStream.(io.ReadCloser); ok {
		defer func() { _ = closer.Close() }()
	}

	newVariant, err := e.storeAndCreateVariant(ctx, p, artefact, sourceVariant, desiredProfile, outputStream)
	if err != nil {
		return nil, wrapFatalIfNeeded(err, fmt.Errorf("storing and creating variant for artefact %q: %w", p.ArtefactID, err))
	}

	if newVariant.SizeBytes <= 0 {
		l.Trace(ctx, "Skipping variant registration: capability produced empty output",
			logger_domain.String(payloadKeyArtefactID, artefact.ID),
			logger_domain.String("variantID", newVariant.VariantID),
		)
		e.emptyOutputs.Record(artefact.ID, p.DesiredProfileName, sourceVariant.ContentHash)
		return recordCompilationSuccess(ctx, startTime, &newVariant)
	}

	if err = e.registerVariant(ctx, artefact.ID, &newVariant); err != nil {
		l.ReportError(ctx, span, err, "Failed to add new variant to registry")
		return nil, fmt.Errorf("failed to add variant '%s': %w", newVariant.VariantID, err)
	}

	return recordCompilationSuccess(ctx, startTime, &newVariant)
}

// skipObsoleteCompilation answers a task whose desired profile the artefact no longer
// wants.
//
// The profile set an artefact holds is authoritative: a later registration that leaves
// the profile out (a rebuild that no longer uses it, say) makes tasks already queued for
// it obsolete. Such a task can never succeed, so it completes as skipped instead of
// failing and being retried, and it is logged at debug level only.
//
// Takes p (*compilerPayload) which names the artefact and the dropped profile.
//
// Returns map[string]any which is the skipped result.
func skipObsoleteCompilation(ctx context.Context, p *compilerPayload) map[string]any {
	_, l := logger_domain.From(ctx, log)
	l.Debug(ctx, "Skipping compilation for a profile the artefact no longer wants",
		logger_domain.String(payloadKeyArtefactID, p.ArtefactID),
		logger_domain.String("desiredProfileName", p.DesiredProfileName))
	return map[string]any{
		"status": compilationStatusSkipped,
		"reason": errDesiredProfileNoLongerWanted.Error(),
	}
}

// handleCapabilityError records the capability error metric and wraps the error, marking
// it as fatal when appropriate.
//
// Takes span (trace.Span) which is the parent tracing span.
// Takes p (*compilerPayload) which provides the capability name for the error message.
// Takes err (error) which is the original capability error.
//
// Returns error which is the wrapped (and optionally fatal) error.
func (*compilerExecutor) handleCapabilityError(ctx context.Context, span trace.Span, p *compilerPayload, err error) error {
	ctx, l := logger_domain.From(ctx, log)
	l.ReportError(ctx, span, err, "Capability execution failed")
	ExecutorCompilationErrorCount.Add(ctx, 1)
	capErr := fmt.Errorf("capability '%s' failed: %w", p.CapabilityToRun, err)
	return wrapFatalIfNeeded(err, capErr)
}

// parsePayload parses and validates the compiler payload.
//
// Takes payload (map[string]any) which contains the raw payload data to parse.
//
// Returns *compilerPayload which is the parsed and validated payload.
// Returns error when parsing fails.
func (*compilerExecutor) parsePayload(
	ctx context.Context,
	payload map[string]any,
) (*compilerPayload, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Parsing compiler payload")

	var p *compilerPayload
	err := l.RunInSpan(ctx, "ParseCompilerPayload", func(_ context.Context) error {
		var parseErr error
		p, parseErr = parseCompilerPayload(payload)
		return parseErr
	})

	return p, err
}

// fetchTaskMetadata gets the artefact, source variant, and desired profile for a task.
//
// Takes p (*compilerPayload) which holds the task details to look up.
//
// Returns *registry_dto.ArtefactMeta which is the artefact metadata.
// Returns *registry_dto.Variant which is the source variant.
// Returns *registry_dto.DesiredProfile which is the target profile.
// Returns error when the metadata lookup fails.
func (e *compilerExecutor) fetchTaskMetadata(
	ctx context.Context,
	p *compilerPayload,
) (*registry_dto.ArtefactMeta, *registry_dto.Variant, *registry_dto.DesiredProfile, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Fetching artefact metadata and source stream")

	var artefact *registry_dto.ArtefactMeta
	var sourceVariant *registry_dto.Variant
	var desiredProfile *registry_dto.DesiredProfile

	err := l.RunInSpan(ctx, "GetTaskMetadata", func(ctx context.Context) error {
		var metaErr error
		artefact, sourceVariant, desiredProfile, metaErr = e.getTaskMetadata(ctx, p)
		return metaErr
	})

	return artefact, sourceVariant, desiredProfile, err
}

// fetchSourceStream retrieves the source data stream for a variant.
//
// Takes sourceVariant (*registry_dto.Variant) which identifies the variant to fetch.
//
// Returns io.ReadCloser which provides the source data stream.
// Returns error when the variant data cannot be retrieved.
func (e *compilerExecutor) fetchSourceStream(
	ctx context.Context,
	sourceVariant *registry_dto.Variant,
) (io.ReadCloser, error) {
	ctx, l := logger_domain.From(ctx, log)
	var sourceStream io.ReadCloser

	err := l.RunInSpan(ctx, "GetVariantData", func(ctx context.Context) error {
		var streamErr error
		sourceStream, streamErr = e.registryService.GetVariantData(ctx, sourceVariant)
		return streamErr
	})

	return sourceStream, err
}

// executeCapability runs the capability transformation on the source stream.
//
// Takes p (*compilerPayload) which contains the capability and its parameters.
// Takes sourceStream (io.Reader) which provides the input data to transform.
//
// Returns io.Reader which provides the transformed output stream.
// Returns error when the capability execution fails.
func (e *compilerExecutor) executeCapability(
	ctx context.Context,
	p *compilerPayload,
	sourceStream io.Reader,
) (io.Reader, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Executing capability in streaming mode",
		logger_domain.Int("paramCount", len(p.CapabilityParams)))

	var outputStream io.Reader
	capabilityStartTime := time.Now()

	err := l.RunInSpan(ctx, "ExecuteCapability", func(ctx context.Context) error {
		var execErr error
		outputStream, execErr = e.capabilityService.Execute(ctx, p.CapabilityToRun, sourceStream, p.CapabilityParams)
		return execErr
	})

	ExecutorCapabilityExecutionDuration.Record(ctx, float64(time.Since(capabilityStartTime).Milliseconds()))

	return outputStream, err
}

// storeAndCreateVariant stores the output stream and creates a variant record.
//
// Takes p (*compilerPayload) which contains the compilation request details.
// Takes artefact (*registry_dto.ArtefactMeta) which provides artefact metadata.
// Takes sourceVariant (*registry_dto.Variant) which is the parent variant used as input
// to the capability.
// Takes desiredProfile (*registry_dto.DesiredProfile) which specifies the target profile
// and resulting tags.
// Takes outputStream (io.Reader) which provides the compiled output to store.
//
// Returns registry_dto.Variant which contains the created variant record with storage
// details and metadata.
// Returns error when the blob store cannot be retrieved or storage fails.
func (e *compilerExecutor) storeAndCreateVariant(
	ctx context.Context,
	p *compilerPayload,
	artefact *registry_dto.ArtefactMeta,
	sourceVariant *registry_dto.Variant,
	desiredProfile *registry_dto.DesiredProfile,
	outputStream io.Reader,
) (registry_dto.Variant, error) {
	ctx, l := logger_domain.From(ctx, log)
	storageBackendID, _ := desiredProfile.ResultingTags.GetByName("storageBackendId")
	blobStore, err := e.getBlobStore(ctx, storageBackendID)
	if err != nil {
		l.ReportError(ctx, nil, err, "Failed to get blob store")
		return registry_dto.Variant{}, fmt.Errorf("getting blob store for backend %q: %w", storageBackendID, err)
	}

	result, err := e.streamToStorage(ctx, p, artefact, desiredProfile, blobStore, outputStream)
	if err != nil {
		return registry_dto.Variant{}, fmt.Errorf("streaming output to storage: %w", err)
	}

	if desiredProfile.ResultingTags.Get(registry_dto.TagContentEncoding) != "" && sourceVariant.SRIHash != "" {
		result.sriHash = sourceVariant.SRIHash
	}

	var tags registry_dto.Tags
	for k, v := range desiredProfile.ResultingTags.All() {
		tags.SetByName(k, v)
	}
	tags.Set(registry_dto.TagEtag, fmt.Sprintf(`"%x"`, result.hash))

	mimeType, _ := desiredProfile.ResultingTags.GetByName("mimeType")
	transform := buildCompilerTransform(p, sourceVariant)
	inputFingerprint, fpErr := transform.Fingerprint()
	if fpErr != nil {
		return registry_dto.Variant{}, fmt.Errorf("fingerprinting build variant %q: %w", p.DesiredProfileName, fpErr)
	}
	return registry_dto.Variant{
		VariantID:        p.DesiredProfileName,
		StorageBackendID: storageBackendID,
		StorageKey:       result.storageKey,
		MimeType:         mimeType,
		SizeBytes:        result.size,
		ContentHash:      fmt.Sprintf("%x", result.hash),
		SRIHash:          result.sriHash,
		MetadataTags:     tags,
		CreatedAt:        time.Now().UTC(),
		Status:           registry_dto.VariantStatusReady,
		Chunks:           nil,
		Kind:             registry_dto.KindDerived,
		Transform:        transform,
		InputFingerprint: inputFingerprint,
		Origin:           "",
		BuildRelease:     "",
		BuildHash:        "",
		Producer:         0,
	}, nil
}

// buildCompilerTransform describes how a compiled build variant was derived, so its
// validity can be checked at read time against the current source.
//
// The parameters are the capability parameters actually executed, fingerprinted with the
// source content hash and the capability's output version.
//
// Takes p (*compilerPayload) which carries the source variant ID, capability and its
// parameters.
// Takes sourceVariant (*registry_dto.Variant) which supplies the parent content hash.
//
// Returns registry_dto.VariantTransform which is the derivation recipe.
func buildCompilerTransform(p *compilerPayload, sourceVariant *registry_dto.Variant) registry_dto.VariantTransform {
	var params registry_dto.ProfileParams
	for key, value := range p.CapabilityParams {
		params.SetByName(key, value)
	}
	return registry_dto.VariantTransform{
		ParentVariantID:   p.SourceVariantID,
		ParentContentHash: sourceVariant.ContentHash,
		CapabilityName:    p.CapabilityToRun,
		CapabilityVersion: capabilities_dto.Version(capabilities_dto.Capability(p.CapabilityToRun)),
		Params:            params,
	}
}

// getBlobStore gets the blob store for a given storage backend.
//
// Takes storageBackendID (string) which identifies the storage backend.
//
// Returns registry_domain.BlobStore which gives access to blob storage.
// Returns error when the blob store cannot be found.
func (e *compilerExecutor) getBlobStore(
	ctx context.Context,
	storageBackendID string,
) (registry_domain.BlobStore, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Streaming capability output to temporary storage while hashing")

	var blobStore registry_domain.BlobStore
	err := l.RunInSpan(ctx, "GetBlobStore", func(_ context.Context) error {
		var blobErr error
		blobStore, blobErr = e.registryService.GetBlobStore(storageBackendID)
		return blobErr
	})

	return blobStore, err
}

// streamToStorageResult holds the output of streaming processed content to blob storage.
type streamToStorageResult struct {
	// sriHash is the SRI integrity hash in "sha384-<base64>" format.
	sriHash string

	// storageKey is the final blob storage path for the written content.
	storageKey string

	// hash is the raw SHA-256 digest of the stored content.
	hash []byte

	// size is the number of bytes written to storage.
	size int64
}

// acquireCompilerHashers retrieves and resets SHA-256 and SHA-384 hashers from their
// respective pools.
//
// Returns hash.Hash which is the reset SHA-256 hasher.
// Returns hash.Hash which is the reset SHA-384 hasher.
// Returns error when a pool returns an unexpected type.
func acquireCompilerHashers() (sha256Hasher hash.Hash, sha384Hasher hash.Hash, err error) {
	var ok bool
	sha256Hasher, ok = compilerSHA256Pool.Get().(hash.Hash)
	if !ok {
		return nil, nil, errors.New("compilerSHA256Pool returned unexpected type")
	}
	sha384Hasher, ok = compilerSHA384Pool.Get().(hash.Hash)
	if !ok {
		compilerSHA256Pool.Put(sha256Hasher)
		return nil, nil, errors.New("compilerSHA384Pool returned unexpected type")
	}
	sha256Hasher.Reset()
	sha384Hasher.Reset()
	return sha256Hasher, sha384Hasher, nil
}

// streamToStorage writes the output stream to blob storage and returns the hash, size,
// and final storage key.
//
// Takes p (*compilerPayload) which contains the task ID for temporary storage.
// Takes artefact (*registry_dto.ArtefactMeta) which provides the source path for building
// the final key.
// Takes desiredProfile (*registry_dto.DesiredProfile) which specifies the output file
// extension.
// Takes blobStore (registry_domain.BlobStore) which is the storage backend.
// Takes outputStream (io.Reader) which provides the data to store.
//
// Returns streamToStorageResult which holds the hash, SRI hash, size, and storage key of
// the stored content.
// Returns error when the blob cannot be written or renamed.
func (*compilerExecutor) streamToStorage(
	ctx context.Context,
	p *compilerPayload,
	artefact *registry_dto.ArtefactMeta,
	desiredProfile *registry_dto.DesiredProfile,
	blobStore registry_domain.BlobStore,
	outputStream io.Reader,
) (streamToStorageResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	tempStorageKey := path.Join("tmp", p.TaskID)

	sha256Hasher, sha384Hasher, err := acquireCompilerHashers()
	if err != nil {
		return streamToStorageResult{}, err
	}

	hashingReader := io.TeeReader(outputStream, io.MultiWriter(sha256Hasher, sha384Hasher))
	counter := &readCounter{Reader: hashingReader, Count: 0}

	err = l.RunInSpan(ctx, "PutBlob", func(ctx context.Context) error {
		return blobStore.Put(ctx, tempStorageKey, counter)
	})

	if err != nil {
		compilerSHA256Pool.Put(sha256Hasher)
		compilerSHA384Pool.Put(sha384Hasher)
		removeTempBlob(ctx, blobStore, tempStorageKey)
		l.ReportError(ctx, nil, err, "Failed to write temporary blob")
		return streamToStorageResult{}, fmt.Errorf("failed to write temporary blob: %w", err)
	}

	finalHash := sha256Hasher.Sum(nil)
	sriHash := "sha384-" + base64.StdEncoding.EncodeToString(sha384Hasher.Sum(nil))
	compilerSHA256Pool.Put(sha256Hasher)
	compilerSHA384Pool.Put(sha384Hasher)

	finalSize := counter.Count
	l.Trace(ctx, "Finalised stream processing",
		logger_domain.Int64("size", finalSize),
		logger_domain.String("hash", fmt.Sprintf("%x", finalHash[:shortHashBytes])))

	outputExtension, _ := desiredProfile.ResultingTags.GetByName("fileExtension")
	shortHash := fmt.Sprintf("%x", finalHash[:shortHashBytes])
	basePath := strings.TrimSuffix(artefact.SourcePath, path.Ext(artefact.SourcePath))
	finalStorageKey := path.Join("generated", fmt.Sprintf("%s_%s%s", basePath, shortHash, outputExtension))

	l.Trace(ctx, "Renaming temporary blob to final destination",
		logger_domain.String("from", tempStorageKey),
		logger_domain.String("to", finalStorageKey))

	err = l.RunInSpan(ctx, "RenameBlob", func(ctx context.Context) error {
		return blobStore.Rename(ctx, tempStorageKey, finalStorageKey)
	})

	if err != nil {
		removeTempBlob(ctx, blobStore, tempStorageKey)
		l.ReportError(ctx, nil, err, "Failed to rename blob")
		return streamToStorageResult{}, fmt.Errorf("failed to rename blob: %w", err)
	}

	return streamToStorageResult{
		hash:       finalHash,
		sriHash:    sriHash,
		size:       finalSize,
		storageKey: finalStorageKey,
	}, nil
}

// registerVariant adds a new variant to an artefact in the registry.
//
// Takes artefactID (string) which identifies the target artefact.
// Takes newVariant (registry_dto.Variant) which specifies the variant to add.
//
// Returns error when the registry service fails to add the variant.
func (e *compilerExecutor) registerVariant(
	ctx context.Context,
	artefactID string,
	newVariant *registry_dto.Variant,
) error {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Adding new variant to artefact",
		logger_domain.String("variantID", newVariant.VariantID),
		logger_domain.Int64("sizeBytes", newVariant.SizeBytes))

	return l.RunInSpan(ctx, "AddVariant", func(ctx context.Context) error {
		_, addErr := e.registryService.AddVariant(ctx, artefactID, newVariant)
		return addErr
	})
}

// getTaskMetadata fetches the artefact, source variant, and desired profile for a
// compilation task.
//
// Takes p (*compilerPayload) which holds the artefact ID, source variant ID, and desired
// profile name to look up.
//
// Returns *registry_dto.ArtefactMeta which is the full artefact metadata.
// Returns *registry_dto.Variant which is the source variant to compile from.
// Returns *registry_dto.DesiredProfile which is the target profile for output.
// Returns error when the artefact cannot be found or the source variant does not exist,
// and errDesiredProfileNoLongerWanted when the artefact no longer lists the desired
// profile.
func (e *compilerExecutor) getTaskMetadata(ctx context.Context, p *compilerPayload) (*registry_dto.ArtefactMeta, *registry_dto.Variant, *registry_dto.DesiredProfile, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "compilerExecutor.getTaskMetadata",
		logger_domain.String(payloadKeyArtefactID, p.ArtefactID),
		logger_domain.String("sourceVariantID", p.SourceVariantID),
		logger_domain.String("desiredProfileName", p.DesiredProfileName),
	)
	defer span.End()

	var artefact *registry_dto.ArtefactMeta
	var err error

	err = l.RunInSpan(ctx, "GetArtefact", func(ctx context.Context) error {
		var getErr error
		artefact, getErr = e.registryService.GetArtefact(ctx, p.ArtefactID)
		return getErr
	})

	if err != nil {
		l.ReportError(ctx, span, err, "Failed to get artefact")
		return nil, nil, nil, fmt.Errorf("failed to get artefact '%s': %w", p.ArtefactID, err)
	}

	sourceVariant := registry_dto.ActiveVariantByID(artefact.ActualVariants, p.SourceVariantID)
	if sourceVariant == nil {
		err = fmt.Errorf("source variant '%s' not found for artefact '%s'", p.SourceVariantID, p.ArtefactID)
		l.ReportError(ctx, span, err, "Source variant not found")
		return nil, nil, nil, err
	}

	desiredProfile, ok := artefact.GetProfile(p.DesiredProfileName)
	if !ok {
		return nil, nil, nil, fmt.Errorf("desired profile '%s' of artefact '%s': %w",
			p.DesiredProfileName, p.ArtefactID, errDesiredProfileNoLongerWanted)
	}

	l.Trace(ctx, "Metadata retrieved successfully")
	return artefact, sourceVariant, &desiredProfile, nil
}

// NewCompilerExecutor creates a new compilerExecutor with the given registry and
// capability services.
//
// Takes registry (registry_domain.RegistryService) which provides access to the registry
// for compiler lookup.
// Takes capabilities (capabilities_domain.CapabilityService) which provides capability
// checking for compilation tasks.
//
// Takes opts (...CompilerExecutorOption) which configure optional behaviour.
//
// Returns orchestrator_domain.TaskExecutor which executes compilation tasks.
func NewCompilerExecutor(
	registry registry_domain.RegistryService,
	capabilities capabilities_domain.CapabilityService,
	opts ...CompilerExecutorOption,
) orchestrator_domain.TaskExecutor {
	executor := &compilerExecutor{
		executionContext:  nil,
		registryService:   registry,
		capabilityService: capabilities,
		emptyOutputs:      nil,
	}
	for _, opt := range opts {
		opt(executor)
	}
	return executor
}

// wrapFatalIfNeeded wraps the given error as a fatal orchestrator error when the cause is
// a fatal capability error.
//
// Takes cause (error) which is the original error to check for fatality.
// Takes wrapped (error) which is the contextual error to wrap.
//
// Returns error which is either a fatal orchestrator error or the wrapped error
// unchanged.
func wrapFatalIfNeeded(cause, wrapped error) error {
	if capabilities_domain.IsFatalError(cause) {
		return orchestrator_domain.NewFatalError(wrapped)
	}
	return wrapped
}

// recordCompilationSuccess logs a successful compilation and returns the result.
//
// Takes startTime (time.Time) which marks when compilation started.
// Takes newVariant (registry_dto.Variant) which holds the compiled output.
//
// Returns map[string]any which contains the success status and variant details.
// Returns error when recording fails.
func recordCompilationSuccess(
	ctx context.Context,
	startTime time.Time,
	newVariant *registry_dto.Variant,
) (map[string]any, error) {
	ctx, l := logger_domain.From(ctx, log)
	duration := time.Since(startTime)
	ExecutorCompilationDuration.Record(ctx, float64(duration.Milliseconds()))

	l.Trace(ctx, "Compilation successful",
		logger_domain.Int64("durationMs", duration.Milliseconds()),
		logger_domain.Int64("outputSizeBytes", newVariant.SizeBytes),
		logger_domain.String("status", "SUCCESS"))

	return map[string]any{
		"status":     "SUCCESS",
		"variantId":  newVariant.VariantID,
		"storageKey": newVariant.StorageKey,
		"sizeBytes":  newVariant.SizeBytes,
	}, nil
}

// parseCompilerPayload extracts and validates compiler task fields from a map.
//
// Takes payload (map[string]any) which contains the raw compiler task data.
//
// Returns *compilerPayload which holds the validated compiler task fields.
// Returns error when a required field is missing or has the wrong type.
func parseCompilerPayload(payload map[string]any) (*compilerPayload, error) {
	var p compilerPayload
	var err error

	p.ArtefactID, err = getString(payload, payloadKeyArtefactID)
	if err != nil {
		return nil, fmt.Errorf("parsing artefactID: %w", err)
	}
	p.SourceVariantID, err = getString(payload, "sourceVariantID")
	if err != nil {
		return nil, fmt.Errorf("parsing sourceVariantID: %w", err)
	}
	p.DesiredProfileName, err = getString(payload, "desiredProfileName")
	if err != nil {
		return nil, fmt.Errorf("parsing desiredProfileName: %w", err)
	}
	p.CapabilityToRun, err = getString(payload, "capabilityToRun")
	if err != nil {
		return nil, fmt.Errorf("parsing capabilityToRun: %w", err)
	}
	p.TaskID, err = getString(payload, "taskID")
	if err != nil {
		return nil, fmt.Errorf("parsing taskID: %w", err)
	}

	p.CapabilityParams, err = parseCapabilityParams(payload)
	if err != nil {
		return nil, fmt.Errorf("parsing capability parameters: %w", err)
	}

	return &p, nil
}

// parseCapabilityParams extracts and converts capability parameters from a payload map.
//
// When the payload lacks a capabilityParams key or the value is nil, returns an empty
// map. Non-string values within a map[string]any are skipped without warning.
//
// Takes payload (map[string]any) which contains the raw payload to parse.
//
// Returns map[string]string which contains the extracted string parameters.
// Returns error when capabilityParams has an invalid type.
func parseCapabilityParams(payload map[string]any) (map[string]string, error) {
	rawParams, exists := payload["capabilityParams"]
	if !exists || rawParams == nil {
		return make(map[string]string), nil
	}

	if params, ok := rawParams.(map[string]string); ok {
		return params, nil
	}

	interfaceMap, ok := rawParams.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("payload 'capabilityParams' has invalid type; expected map[string]string or map[string]any, got %T with value %+v", rawParams, rawParams)
	}

	result := make(map[string]string)
	for k, v := range interfaceMap {
		if vString, isString := v.(string); isString {
			result[k] = vString
		}
	}
	return result, nil
}

// getString retrieves a string value from a map by its key.
//
// Takes payload (map[string]any) which holds the data to search.
// Takes key (string) which is the map key to look up.
//
// Returns string which is the value found at the given key.
// Returns error when the key is missing, the value is not a string, or the value is
// empty.
func getString(payload map[string]any, key string) (string, error) {
	value, ok := payload[key]
	if !ok {
		return "", fmt.Errorf("payload missing required key '%s'", key)
	}
	stringValue, ok := value.(string)
	if !ok || stringValue == "" {
		return "", fmt.Errorf("payload key '%s' is invalid or empty", key)
	}
	return stringValue, nil
}

// findVariantByID searches for a variant with the given ID in a slice.
//
// Takes variants ([]registry_dto.Variant) which is the slice to search.
// Takes id (string) which is the variant ID to find.
//
// Returns *registry_dto.Variant which points to the matching variant, or nil if not
// found.
func findVariantByID(variants []registry_dto.Variant, id string) *registry_dto.Variant {
	for i := range variants {
		if variants[i].VariantID == id {
			return &variants[i]
		}
	}
	return nil
}

// removeTempBlob deletes a temporary blob left by a failed write or rename. It runs on a
// context that is detached from ctx's cancellation and bounded by tempBlobCleanupTimeout,
// so a cancelled task still cleans up after itself. A failure is logged, because the
// caller is already returning the original error.
//
// Takes blobStore (registry_domain.BlobStore) which holds the blob.
// Takes key (string) which is the temporary blob's storage key.
func removeTempBlob(ctx context.Context, blobStore registry_domain.BlobStore, key string) {
	cleanupCtx, cancel := context.WithTimeoutCause(context.WithoutCancel(ctx), tempBlobCleanupTimeout,
		errors.New("removing a temporary blob exceeded its timeout"))
	defer cancel()

	if err := blobStore.Delete(cleanupCtx, key); err != nil {
		_, l := logger_domain.From(cleanupCtx, log)
		l.Warn(cleanupCtx, "Failed to remove temporary blob",
			logger_domain.String("key", key),
			logger_domain.Error(err))
	}
}

// WithCompilerExecutionContext adds values, such as where to write local build
// diagnostics, to the context each compile task runs with.
//
// The callback must derive its result from the context it is given, so cancellation and
// trace context are kept. A nil result leaves the context unchanged. Context values are not
// put on the message bus, so the callback runs on the worker that executes the task.
//
// Takes enrich (func(context.Context) context.Context) which returns the context to run
// the task with.
//
// Returns CompilerExecutorOption which sets the callback.
func WithCompilerExecutionContext(enrich func(context.Context) context.Context) CompilerExecutorOption {
	return func(e *compilerExecutor) { e.executionContext = enrich }
}
