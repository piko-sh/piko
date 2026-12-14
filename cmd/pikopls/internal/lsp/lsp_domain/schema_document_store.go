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

package lsp_domain

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/periwinkle"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

// schemaDocuments tracks open Periwinkle documents separately from templates.
type schemaDocuments struct {
	// entries maps each open schema document to its latest state.
	entries map[protocol.DocumentURI]*schemaDocumentState

	// checks limits how many schema checks run at the same time.
	checks chan struct{}

	// regenerations serialises package writes across saves.
	regenerations chan struct{}

	// parseLimits bounds the parse that serves symbols, hovers and definitions.
	parseLimits schemagen_dto.Limits

	// nextGeneration orders the checks and diagnostics of every schema document.
	nextGeneration uint64

	// totalBytes tracks the combined size of all retained open schema documents.
	totalBytes int64

	// maxTotalBytes caps the combined size of all open schema documents.
	maxTotalBytes int64

	// maxDocuments caps how many open schema documents are tracked at once.
	maxDocuments int

	// maxDocumentBytes caps the size of one open schema document.
	maxDocumentBytes int

	// checkTimeout limits validation and regeneration after a check slot opens.
	checkTimeout time.Duration

	// mu guards entries, nextGeneration and totalBytes. Checks and parsing run
	// without holding the lock.
	mu sync.Mutex
}

// schemaDocumentState is the latest state of one open schema document.
type schemaDocumentState struct {
	// cancel stops the running check, or is nil when none runs.
	cancel context.CancelCauseFunc

	// firstEditAt is when the first delayed edit in the current typing burst arrived.
	firstEditAt time.Time

	// parsed holds the last successful parse, or nil if none succeeded.
	parsed *periwinkle.Schema

	// symbols holds declarations and LSP positions from the last successful parse.
	symbols *schemaSymbolTable

	// imports holds the cleaned absolute paths of the files the last check imported,
	// directly or through other imports.
	imports map[string]struct{}

	// content is the latest text the editor sent.
	content []byte

	// generation identifies the latest edit.
	generation uint64

	// parsedGeneration identifies the last successfully parsed edit.
	parsedGeneration uint64

	// importsGeneration identifies the edit whose imports are stored.
	importsGeneration uint64

	// version is the editor's document version, or zero when unknown.
	version int32

	// pendingRegenerate keeps a save request active while watched files change.
	pendingRegenerate bool

	// rejected blocks checks after a size violation until the editor sends valid text.
	rejected bool
}

// schemaCheck describes one check of a schema document.
type schemaCheck struct {
	// uri identifies the document.
	uri protocol.DocumentURI

	// content is the text to check.
	content []byte

	// generation identifies the edit the check belongs to.
	generation uint64

	// delay is how long to wait for more edits before checking.
	delay time.Duration

	// version is the editor's document version.
	version int32

	// regenerate also writes the package's generated Go code after a clean check.
	regenerate bool
}

// schemaUpdate describes one state update for an open schema document.
type schemaUpdate struct {
	// now is the current time used to bound typing-burst waits.
	now time.Time

	// uri identifies the document.
	uri protocol.DocumentURI

	// content is the new text, or nil to keep the current text.
	content []byte

	// delay is how long to wait for more edits before checking.
	delay time.Duration

	// maxWait bounds how long continuous delayed edits may postpone checking.
	maxWait time.Duration

	// version replaces the editor version only when positive.
	version int32

	// regenerate marks that a save requested package regeneration.
	regenerate bool

	// revalidate preserves any pending save request when replacing a check.
	revalidate bool
}

// update records a document edit and cancels the previous check.
//
// The document and its check share the supplied text. Callers must leave the bytes
// unchanged.
//
// Takes request (schemaUpdate) which describes the document update.
//
// Returns schemaCheck which describes the check to run for the new state.
// Returns bool which reports whether a check can run on the updated document.
// Returns error when retaining the document would breach a memory or count limit.
//
// Concurrency: The lock serialises edits and cancellation of prior checks.
func (d *schemaDocuments) update(request schemaUpdate) (schemaCheck, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, open, err := d.upsertStateLocked(request.uri, request.content)
	if !open || err != nil {
		return schemaCheck{}, false, err
	}
	if state.cancel != nil {
		state.cancel(errSchemaCheckSuperseded)
		state.cancel = nil
	}
	if request.version > 0 {
		state.version = request.version
	}
	switch {
	case request.regenerate:
		state.pendingRegenerate = true
	case !request.revalidate:
		state.pendingRegenerate = false
	}
	delay := boundedSchemaDelay(state, request.now, request.delay, request.maxWait)
	d.nextGeneration++
	state.generation = d.nextGeneration
	return schemaCheck{
		uri:        request.uri,
		content:    state.content,
		generation: state.generation,
		delay:      delay,
		version:    state.version,
		regenerate: state.pendingRegenerate,
	}, true, nil
}

// upsertStateLocked validates buffer limits and updates or creates an entry under mu.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes content ([]byte) which is the new text, or nil to keep the current text.
//
// Returns *schemaDocumentState which is the updated entry.
// Returns bool which is false for a rejected edit or a document with no accepted text.
// Returns error when retaining content would breach a count or byte limit.
func (d *schemaDocuments) upsertStateLocked(uri protocol.DocumentURI, content []byte) (*schemaDocumentState, bool, error) {
	state, exists := d.entries[uri]
	if !exists {
		if content == nil {
			return nil, false, nil
		}
		if err := d.checkLimitsLocked(true, 0, len(content)); err != nil {
			return nil, false, err
		}
		state = &schemaDocumentState{
			cancel:            nil,
			firstEditAt:       time.Time{},
			parsed:            nil,
			symbols:           nil,
			content:           content,
			generation:        0,
			imports:           nil,
			parsedGeneration:  0,
			importsGeneration: 0,
			version:           0,
			pendingRegenerate: false,
			rejected:          false,
		}
		d.entries[uri] = state
		d.totalBytes += int64(len(content))
		return state, true, nil
	}
	if content == nil {
		return state, !state.rejected, nil
	}
	if err := d.checkLimitsLocked(false, len(state.content), len(content)); err != nil {
		d.rejectLocked(state)
		return nil, false, err
	}
	d.totalBytes = d.totalBytes - int64(len(state.content)) + int64(len(content))
	state.content = content
	state.rejected = false
	return state, true, nil
}

// rejectLocked drops a document's text when an edit exceeds a size limit.
//
// The caller must hold d.mu. The new generation prevents a cancelled check from
// publishing stale diagnostics.
//
// Takes state (*schemaDocumentState) which is the rejected document.
func (d *schemaDocuments) rejectLocked(state *schemaDocumentState) {
	if state.cancel != nil {
		state.cancel(errSchemaCheckSuperseded)
		state.cancel = nil
	}
	d.totalBytes -= int64(len(state.content))
	state.content = nil
	state.parsed = nil
	state.symbols = nil
	state.rejected = true
	state.pendingRegenerate = false
	d.nextGeneration++
	state.generation = d.nextGeneration
}

// documentContent returns the latest accepted text of an open schema document.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns []byte which shares the read-only document buffer.
// Returns bool which is false when the document is not open or its text was rejected.
//
// Concurrency: Later edits replace the buffer without modifying the returned text.
func (d *schemaDocuments) documentContent(uri protocol.DocumentURI) ([]byte, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if !exists || state.rejected {
		return nil, false
	}
	return state.content, true
}

// symbols returns the last successful parse's declarations and the current text.
//
// The declarations may describe an earlier edit if the latest text has not parsed.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns *schemaSymbolTable which shares the cached table, or nil before a valid parse.
// Returns []byte which shares the latest read-only document buffer.
// Returns bool which is false when the document is not open or its text was rejected.
//
// Concurrency: Both results come from a single snapshot of the document state.
func (d *schemaDocuments) symbols(uri protocol.DocumentURI) (*schemaSymbolTable, []byte, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if !exists || state.rejected {
		return nil, nil, false
	}
	return state.symbols, state.content, true
}

// storeParsed caches the schema and symbols for a successfully parsed edit.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes generation (uint64) which identifies the edit that was parsed.
// Takes parsed (*periwinkle.Schema) which is the parsed schema.
// Takes table (*schemaSymbolTable) which holds its declarations.
//
// Returns bool which is false when the document is closed, rejected or already holds
// a parse for the same or a newer edit.
//
// Concurrency: Readers see the schema and symbol table change together.
func (d *schemaDocuments) storeParsed(
	uri protocol.DocumentURI,
	generation uint64,
	parsed *periwinkle.Schema,
	table *schemaSymbolTable,
) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if !exists || state.rejected || generation <= state.parsedGeneration {
		return false
	}
	state.parsed = parsed
	state.symbols = table
	state.parsedGeneration = generation
	return true
}

// storeImports records the files imported by a check.
//
// The document retains the map, so callers must leave it unchanged.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes generation (uint64) which identifies the checked edit.
// Takes imports (map[string]struct{}) which holds the cleaned absolute paths.
//
// Concurrency: An older check cannot overwrite imports from a newer edit.
func (d *schemaDocuments) storeImports(uri protocol.DocumentURI, generation uint64, imports map[string]struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if !exists || generation < state.importsGeneration {
		return
	}
	state.imports = imports
	state.importsGeneration = generation
}

// dependantsOf lists open documents whose last recorded imports include a file.
//
// Takes path (string) which is the imported file.
//
// Returns []protocol.DocumentURI which lists the dependants in a stable order.
//
// Concurrency: The returned slice is a snapshot taken under the lock.
func (d *schemaDocuments) dependantsOf(path string) []protocol.DocumentURI {
	cleaned := filepath.Clean(path)
	d.mu.Lock()
	var dependants []protocol.DocumentURI
	for uri, state := range d.entries {
		if _, imported := state.imports[cleaned]; imported {
			dependants = append(dependants, uri)
		}
	}
	d.mu.Unlock()
	slices.Sort(dependants)
	return dependants
}

// contentForPath returns the latest accepted text of the open document at a path.
//
// Takes path (string) which is the absolute file path.
//
// Returns []byte which shares the read-only document buffer.
// Returns bool which is false when no open document has that path or its text was
// rejected.
//
// Concurrency: Later edits replace the buffer without modifying the returned text.
func (d *schemaDocuments) contentForPath(path string) ([]byte, bool) {
	cleaned := filepath.Clean(path)
	d.mu.Lock()
	defer d.mu.Unlock()

	for uri, state := range d.entries {
		if !state.rejected && filepath.Clean(uri.Filename()) == cleaned {
			return state.content, true
		}
	}
	return nil, false
}

// checkLimitsLocked checks the document count, single buffer size and total bytes.
//
// The caller must hold d.mu. The first limit exceeded in that order determines the error.
//
// Takes addingNew (bool) which is true when opening an untracked document.
// Takes previousSize (int) which is the previous buffer length for an existing document.
// Takes nextSize (int) which is the incoming buffer length.
//
// Returns error when any configured cap would be exceeded.
func (d *schemaDocuments) checkLimitsLocked(addingNew bool, previousSize, nextSize int) error {
	if addingNew && d.maxDocuments > 0 && len(d.entries) >= d.maxDocuments {
		return fmt.Errorf("%w (limit %d)", errTooManySchemaDocuments, d.maxDocuments)
	}
	if d.maxDocumentBytes > 0 && nextSize > d.maxDocumentBytes {
		return fmt.Errorf("%w (%d bytes, limit %d)", errSchemaDocumentTooLarge, nextSize, d.maxDocumentBytes)
	}
	newTotal := d.totalBytes - int64(previousSize) + int64(nextSize)
	if d.maxTotalBytes > 0 && newTotal > d.maxTotalBytes {
		return fmt.Errorf("%w (limit %d bytes)", errSchemaDocumentsMemoryLimit, d.maxTotalBytes)
	}
	return nil
}

// attach records the cancel function of the check for a generation.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes generation (uint64) which identifies the check's edit.
// Takes cancel (context.CancelCauseFunc) which stops the check.
//
// Returns bool which is false when a newer edit or a close replaced the generation.
//
// Concurrency: The lock prevents a stale check from replacing a newer cancel function.
func (d *schemaDocuments) attach(uri protocol.DocumentURI, generation uint64, cancel context.CancelCauseFunc) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if !exists || state.generation != generation {
		return false
	}
	state.cancel = cancel
	return true
}

// isCurrent reports whether a generation is still the latest edit of an open document.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes generation (uint64) which identifies the edit.
//
// Returns bool which is true when the generation is current.
//
// Concurrency: The result can change as soon as the lock is released.
func (d *schemaDocuments) isCurrent(uri protocol.DocumentURI, generation uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	return exists && state.generation == generation
}

// finishBurst clears the start time of a series of edits.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes generation (uint64) which identifies the check's edit.
//
// Concurrency: Only the current edit can reset the timer.
func (d *schemaDocuments) finishBurst(uri protocol.DocumentURI, generation uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if exists && state.generation == generation {
		state.firstEditAt = time.Time{}
	}
}

// finishRegeneration clears the pending save request for the checked edit.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes generation (uint64) which identifies the check's edit.
//
// Concurrency: A stale check cannot clear a newer save request.
func (d *schemaDocuments) finishRegeneration(uri protocol.DocumentURI, generation uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if exists && state.generation == generation {
		state.pendingRegenerate = false
	}
}

// advanceGeneration assigns a generation to diagnostics outside a schema check.
//
// Returns uint64 which is newer than any earlier schema generation.
//
// Concurrency: Safe for concurrent use.
func (d *schemaDocuments) advanceGeneration() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.nextGeneration++
	return d.nextGeneration
}

// remove forgets a closed document and cancels its running check.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns uint64 which is a new generation, or zero if the document was not open.
// Returns int32 which is the document's last version, or zero if unknown.
// Returns bool which is false when the document was not open.
//
// Concurrency: The lock serialises closure with updates to the same document.
func (d *schemaDocuments) remove(uri protocol.DocumentURI) (uint64, int32, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	state, exists := d.entries[uri]
	if !exists {
		return 0, 0, false
	}
	if state.cancel != nil {
		state.cancel(errSchemaDocumentClosed)
	}
	d.totalBytes -= int64(len(state.content))
	delete(d.entries, uri)
	d.nextGeneration++
	return d.nextGeneration, state.version, true
}

// clear cancels every running schema check and drops all retained document buffers.
//
// Concurrency: Cancellation does not wait for running checks to finish.
func (d *schemaDocuments) clear() {
	d.mu.Lock()
	defer d.mu.Unlock()

	for uri, state := range d.entries {
		if state.cancel != nil {
			state.cancel(errSchemaDocumentClosed)
		}
		delete(d.entries, uri)
	}
	d.totalBytes = 0
	d.nextGeneration++
}

// openURIs lists the open schema documents in a stable order.
//
// Returns []protocol.DocumentURI which lists the documents.
//
// Concurrency: The returned slice is a snapshot taken under the lock.
func (d *schemaDocuments) openURIs() []protocol.DocumentURI {
	d.mu.Lock()
	uris := make([]protocol.DocumentURI, 0, len(d.entries))
	for uri := range d.entries {
		uris = append(uris, uri)
	}
	d.mu.Unlock()
	slices.Sort(uris)
	return uris
}

// newSchemaDocuments creates an empty set of schema documents.
//
// Takes limits (SchemaDocumentLimits) which uses defaults for nonpositive fields.
//
// Returns *schemaDocuments which has no open documents.
func newSchemaDocuments(limits SchemaDocumentLimits) *schemaDocuments {
	limits = limits.withDefaults()
	return &schemaDocuments{
		entries:          make(map[protocol.DocumentURI]*schemaDocumentState),
		checks:           make(chan struct{}, limits.MaxConcurrentChecks),
		parseLimits:      schemaParseLimits(limits.parseLimits(), limits.MaxDocumentBytes),
		regenerations:    make(chan struct{}, 1),
		nextGeneration:   0,
		totalBytes:       0,
		maxTotalBytes:    limits.MaxTotalBytes,
		maxDocuments:     limits.MaxOpenDocuments,
		maxDocumentBytes: limits.MaxDocumentBytes,
		checkTimeout:     limits.CheckTimeout,
		mu:               sync.Mutex{},
	}
}

// boundedSchemaDelay updates a document's burst start and caps delay against maxWait.
//
// Takes state (*schemaDocumentState) which holds the burst start time under mu.
// Takes now (time.Time) which is the current time.
// Takes delay (time.Duration) which is the requested edit debounce delay.
// Takes maxWait (time.Duration) which caps the wait from the first edit when positive.
//
// Returns time.Duration which is the bounded wait, or delay unchanged when nonpositive.
func boundedSchemaDelay(state *schemaDocumentState, now time.Time, delay, maxWait time.Duration) time.Duration {
	if delay <= 0 {
		state.firstEditAt = time.Time{}
		return delay
	}
	if state.firstEditAt.IsZero() {
		state.firstEditAt = now
	}
	if maxWait <= 0 {
		return delay
	}
	remaining := state.firstEditAt.Add(maxWait).Sub(now)
	if delay < remaining {
		return delay
	}
	return max(remaining, 0)
}

// schemaParseLimits fills in default parse limits and caps the parsed text.
//
// Takes limits (schemagen_dto.Limits) which hold the configured parse limits.
// Takes maxSchemaBytes (int) which caps the parsed text in bytes.
//
// Returns schemagen_dto.Limits which uses maxSchemaBytes for the document size limit.
func schemaParseLimits(limits schemagen_dto.Limits, maxSchemaBytes int) schemagen_dto.Limits {
	limits = limits.WithDefaults()
	limits.MaxSchemaBytes = maxSchemaBytes
	return limits
}
