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
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/periwinkle"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/limitutil"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/schemagen/schemagen_adapters"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safeconv"
)

const (
	// DefaultSchemaCheckTimeout limits validation and regeneration after a check slot opens.
	DefaultSchemaCheckTimeout = 30 * time.Second

	// DefaultMaxConcurrentSchemaChecks limits simultaneous schema checks.
	DefaultMaxConcurrentSchemaChecks = 2

	// DefaultMaxOpenSchemaDocuments caps the number of open schemas kept in memory.
	DefaultMaxOpenSchemaDocuments = 256

	// DefaultMaxSchemaDocumentBytes caps the size of one open schema document.
	DefaultMaxSchemaDocumentBytes = schemagen_dto.DefaultMaxSchemaBytes

	// DefaultMaxTotalSchemaDocumentBytes caps the combined size of all open schema
	// documents.
	DefaultMaxTotalSchemaDocumentBytes int64 = 64 << 20
)

var (
	// errSchemaCheckTimeout reports a check that ran longer than the check timeout.
	errSchemaCheckTimeout = errors.New("schema check timed out")

	// errSchemaCheckSuperseded marks a check cancelled by a newer edit.
	errSchemaCheckSuperseded = fmt.Errorf("schema check superseded by a newer edit: %w", context.Canceled)

	// errSchemaDocumentClosed marks a check cancelled when the editor closes the document.
	errSchemaDocumentClosed = fmt.Errorf("schema document closed: %w", context.Canceled)

	// errWorkspaceNotInitialised reports a schema check run before workspace setup.
	errWorkspaceNotInitialised = errors.New("the workspace is not initialised")

	// errTooManySchemaDocuments reports opening more schema documents than allowed.
	errTooManySchemaDocuments = errors.New("too many open schema documents")

	// errSchemaDocumentTooLarge reports one schema document over the per-document limit.
	errSchemaDocumentTooLarge = errors.New("schema document exceeds size limit")

	// errSchemaDocumentsMemoryLimit reports open schema documents over the total byte cap.
	errSchemaDocumentsMemoryLimit = errors.New("open schema documents exceed total memory limit")
)

// SchemaDocumentLimits bounds the work and memory spent on open schema documents.
//
// Zero or negative fields use their defaults.
type SchemaDocumentLimits struct {
	// ParseLimits sets parser limits for symbols, hovers and definitions, or uses
	// defaults when nil. MaxDocumentBytes overrides MaxSchemaBytes.
	ParseLimits *schemagen_dto.Limits

	// MaxTotalBytes caps the combined size of all open schema documents.
	MaxTotalBytes int64

	// CheckTimeout limits validation and regeneration after a check slot opens.
	CheckTimeout time.Duration

	// MaxConcurrentChecks limits simultaneous schema checks.
	MaxConcurrentChecks int

	// MaxOpenDocuments limits how many open schema documents stay in memory at once.
	MaxOpenDocuments int

	// MaxDocumentBytes caps the size of one open schema document.
	MaxDocumentBytes int
}

// withDefaults replaces nonpositive limits with their defaults in a copy.
//
// Returns SchemaDocumentLimits which includes a separate copy of the parser limits.
func (l SchemaDocumentLimits) withDefaults() SchemaDocumentLimits {
	return SchemaDocumentLimits{
		ParseLimits:         new(l.parseLimits().WithDefaults()),
		MaxTotalBytes:       limitutil.PositiveOr(l.MaxTotalBytes, DefaultMaxTotalSchemaDocumentBytes),
		CheckTimeout:        limitutil.PositiveOr(l.CheckTimeout, DefaultSchemaCheckTimeout),
		MaxConcurrentChecks: limitutil.PositiveOr(l.MaxConcurrentChecks, DefaultMaxConcurrentSchemaChecks),
		MaxOpenDocuments:    limitutil.PositiveOr(l.MaxOpenDocuments, DefaultMaxOpenSchemaDocuments),
		MaxDocumentBytes:    limitutil.PositiveOr(l.MaxDocumentBytes, DefaultMaxSchemaDocumentBytes),
	}
}

// parseLimits returns the configured parse limits.
//
// Returns schemagen_dto.Limits which is a copy, or the zero value when none are set.
func (l SchemaDocumentLimits) parseLimits() schemagen_dto.Limits {
	if l.ParseLimits == nil {
		return schemagen_dto.Limits{}
	}
	return *l.ParseLimits
}

// updateSchemaDocument records an edit and starts a background check.
//
// Without new text, the server skips closed documents and rejected buffers.
// The server retains the supplied bytes, so callers must leave them unchanged.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes content ([]byte) which is the new text, or nil to keep the current text.
// Takes version (int32) which is the editor's version, or zero when unknown.
// Takes delay (time.Duration) which is how long to wait for more edits.
// Takes regenerate (bool) which requests regeneration after successful validation.
// Takes revalidate (bool) which preserves a pending request to regenerate on save.
func (s *Server) updateSchemaDocument(
	ctx context.Context,
	uri protocol.DocumentURI,
	content []byte,
	version int32,
	delay time.Duration,
	regenerate, revalidate bool,
) {
	ctx, l := logger_domain.From(ctx, log)
	check, open, err := s.schemas.update(schemaUpdate{
		now:        s.now(),
		uri:        uri,
		content:    content,
		delay:      delay,
		maxWait:    s.maxEditAnalysisWait,
		version:    version,
		regenerate: regenerate,
		revalidate: revalidate,
	})
	if err != nil {
		l.Warn(ctx, "Schema document rejected by buffer limit",
			logger_domain.String(keyURI, uri.Filename()),
			logger_domain.Error(err))
		s.publishSchemaLimitDiagnostic(ctx, uri, version, err)
		return
	}
	if !open {
		return
	}
	s.goBackground(func(ctx context.Context) {
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		if !s.schemas.attach(check.uri, check.generation, cancel) {
			return
		}
		s.runSchemaCheck(ctx, check)
	})
	if content != nil {
		s.recheckSchemaDependants(ctx, uri, delay)
	}
}

// recheckSchemaDependants revalidates open documents that import the changed file.
//
// Each recheck replaces the document's running check, waits for a check slot and
// triggers no further rechecks.
//
// Takes uri (protocol.DocumentURI) which identifies the changed document.
// Takes delay (time.Duration) which is how long to wait for more edits.
func (s *Server) recheckSchemaDependants(ctx context.Context, uri protocol.DocumentURI, delay time.Duration) {
	for _, dependant := range s.schemas.dependantsOf(uri.Filename()) {
		if dependant == uri {
			continue
		}
		s.updateSchemaDocument(ctx, dependant, nil, 0, delay, false, true)
	}
}

// closeSchemaDocument forgets a closed schema document and clears its diagnostics.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
func (s *Server) closeSchemaDocument(ctx context.Context, uri protocol.DocumentURI) {
	generation, version, open := s.schemas.remove(uri)
	if open {
		s.recheckSchemaDependants(ctx, uri, 0)
	}
	if s.workspace == nil {
		return
	}
	if !open {
		generation = s.schemas.advanceGeneration()
	}
	publisher := s.workspace.publisher
	if !publisher.submit(uri, publishStamp{generation: generation, token: 0, phase: phaseFull},
		safeconv.Int32ToUint32(version), noDiagnostics, true) {
		return
	}
	s.goBackground(func(ctx context.Context) {
		publisher.flush(ctx, uri)
	})
}

// revalidateSchemaDocuments rechecks open schemas after files or snapshots change.
func (s *Server) revalidateSchemaDocuments(ctx context.Context) {
	for _, uri := range s.schemas.openURIs() {
		s.updateSchemaDocument(ctx, uri, nil, 0, 0, false, true)
	}
}

// runSchemaCheck validates a document and publishes diagnostics for the current edit.
//
// The timeout starts once the edit delay expires and a check slot opens. A newer edit
// or closing the document cancels the check. The editor receives diagnostics before
// the server regenerates the package.
//
// Takes check (schemaCheck) which identifies the edit and whether to regenerate.
func (s *Server) runSchemaCheck(ctx context.Context, check schemaCheck) {
	ctx, l := logger_domain.From(ctx, log)
	if !s.waitForSchemaDelay(ctx, check.delay) || !acquireSlot(ctx, s.schemas.checks) {
		return
	}
	defer releaseSlot(s.schemas.checks)
	ctx, cancel := context.WithTimeoutCause(ctx, s.schemas.checkTimeout, errSchemaCheckTimeout)
	defer cancel()

	path := check.uri.Filename()
	moduleContext, service, err := s.schemaServiceFor(ctx, path)
	if err != nil {
		l.Debug(ctx, "Schema check skipped; no schema service for the document",
			logger_domain.String(keyURI, path), logger_domain.Error(err))
		s.parseSchemaForSymbols(ctx, check, nil)
		s.finishSchemaCheck(ctx, check)
		return
	}
	imports := s.openSchemaImports(ctx, moduleContext, service)
	defer imports.close(ctx)
	s.parseSchemaForSymbols(ctx, check, imports)
	diagnostics, err := service.Validate(ctx, path, check.content,
		schemagen_domain.WithValidateImportOverlay(imports.overlay),
		schemagen_domain.WithValidateImports(imports.record))
	s.schemas.storeImports(check.uri, check.generation, imports.importedPaths())
	if errors.Is(err, schemagen_domain.ErrPathOutsideSchemas) || errors.Is(err, schemagen_domain.ErrNotSchemaFile) {
		l.Debug(ctx, "Schema document is not inside the schemas directory", logger_domain.String(keyURI, path))
		s.publishSchemaDiagnostics(ctx, check, nil, imports)
		s.finishSchemaCheck(ctx, check)
		return
	}
	if err != nil {
		logSchemaCheckFailure(ctx, "Schema check failed", path, err)
		s.finishSchemaCheck(ctx, check)
		return
	}
	s.publishSchemaDiagnostics(ctx, check, diagnostics, imports)
	s.schemas.finishBurst(check.uri, check.generation)
	if check.regenerate && !schemagen_dto.HasErrors(diagnostics) {
		s.regenerateSchemaPackage(ctx, service, path)
	}
	s.finishSchemaCheck(ctx, check)
}

// finishSchemaCheck clears the edit timer and any save request for a completed check.
//
// Takes check (schemaCheck) which identifies the finished check.
func (s *Server) finishSchemaCheck(ctx context.Context, check schemaCheck) {
	if ctx.Err() != nil {
		return
	}
	s.schemas.finishBurst(check.uri, check.generation)
	if check.regenerate {
		s.schemas.finishRegeneration(check.uri, check.generation)
	}
}

// regenerateSchemaPackage regenerates the saved schema using recorded options.
//
// The server serialises writes and skips packages without usable options. Breaking
// changes produce warnings and leave the compatibility snapshot unchanged.
//
// Takes service (*schemagen_domain.Service) which generates the package.
// Takes path (string) which is the saved schema file.
func (s *Server) regenerateSchemaPackage(ctx context.Context, service *schemagen_domain.Service, path string) {
	ctx, l := logger_domain.From(ctx, log)
	if !acquireSlot(ctx, s.schemas.regenerations) {
		return
	}
	defer releaseSlot(s.schemas.regenerations)

	report, err := service.RegeneratePackage(ctx, path, schemagen_dto.CompatibilityWarn)
	if err != nil {
		logSchemaCheckFailure(ctx, "Schema package regeneration failed", path, err)
		return
	}
	if slices.ContainsFunc(report.Packages, func(result schemagen_dto.PackageResult) bool { return result.OptionsMissing }) {
		l.Debug(ctx, "Schema package not regenerated; it has no recorded options until piko generate runs",
			logger_domain.String(keyURI, path))
		return
	}
	l.Debug(ctx, "Schema package regenerated",
		logger_domain.String(keyURI, path),
		logger_domain.Int("changedPackages", len(report.ChangedPackages())))
}

// publishSchemaDiagnostics sends findings only for the current edit of an open document.
//
// Takes check (schemaCheck) which identifies the document and its generation.
// Takes diagnostics ([]schemagen_dto.Diagnostic) which lists the package's findings.
// Takes imports (*schemaImportContext) which holds the imported files, or is nil.
func (s *Server) publishSchemaDiagnostics(
	ctx context.Context,
	check schemaCheck,
	diagnostics []schemagen_dto.Diagnostic,
	imports *schemaImportContext,
) {
	if s.workspace == nil || !s.schemas.isCurrent(check.uri, check.generation) {
		return
	}
	path := check.uri.Filename()
	rendered := renderSchemaDiagnostics(diagnostics, path, check.content, imports.diagnosticSources())
	render := func(context.Context) []protocol.Diagnostic {
		return rendered
	}
	publisher := s.workspace.publisher
	if publisher.submit(check.uri, publishStamp{generation: check.generation, token: 0, phase: phaseFull},
		safeconv.Int32ToUint32(check.version), render, false) {
		publisher.flush(context.WithoutCancel(ctx), check.uri)
	}
}

// publishSchemaLimitDiagnostic reports a buffer-limit rejection as an S006 diagnostic.
//
// Takes uri (protocol.DocumentURI) which identifies the rejected document.
// Takes version (int32) which is the editor's document version, or zero when unknown.
// Takes limitErr (error) which describes the limit that was hit.
func (s *Server) publishSchemaLimitDiagnostic(ctx context.Context, uri protocol.DocumentURI, version int32, limitErr error) {
	if s.workspace == nil {
		return
	}
	path := uri.Filename()
	converted := schemaDiagnosticsForDocument([]schemagen_dto.Diagnostic{{
		Code:         schemagen_dto.CodeLimitExceeded,
		Message:      limitErr.Error(),
		File:         path,
		Line:         1,
		Column:       1,
		ImportLine:   0,
		ImportColumn: 0,
		Severity:     schemagen_dto.SeverityError,
	}}, path, nil)
	render := func(ctx context.Context) []protocol.Diagnostic {
		return convertDiagnosticsToLSP(ctx, converted, path)
	}
	generation := s.schemas.advanceGeneration()
	publisher := s.workspace.publisher
	if publisher.submit(uri, publishStamp{generation: generation, token: 0, phase: phaseFull},
		safeconv.Int32ToUint32(version), render, false) {
		publisher.flush(context.WithoutCancel(ctx), uri)
	}
}

// schemaServiceFor finds the module and schema service for a file.
//
// Takes path (string) which is the schema file.
//
// Returns *ModuleContext which is the module the file belongs to.
// Returns *schemagen_domain.Service which checks the module's schemas.
// Returns error when the module or its schema service cannot be found.
func (s *Server) schemaServiceFor(ctx context.Context, path string) (*ModuleContext, *schemagen_domain.Service, error) {
	if s.workspace == nil || s.workspace.moduleManager == nil {
		return nil, nil, errWorkspaceNotInitialised
	}
	moduleContext, err := s.workspace.moduleManager.GetContextForFile(ctx, path)
	if err != nil {
		return nil, nil, fmt.Errorf("finding the module of %s: %w", path, err)
	}
	service, err := moduleContext.SchemaService()
	if err != nil {
		return nil, nil, err
	}
	return moduleContext, service, nil
}

// formatSchemaDocument applies Periwinkle's canonical layout to an open schema.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns []protocol.TextEdit which replaces the whole document, or is empty when the
// document is unknown, already formatted, or cannot be parsed.
func (s *Server) formatSchemaDocument(ctx context.Context, uri protocol.DocumentURI) []protocol.TextEdit {
	ctx, l := logger_domain.From(ctx, log)
	content, found := s.schemas.documentContent(uri)
	if !found {
		l.Trace(ctx, "Schema formatting skipped; the document is not open", logger_domain.String(keyURI, uri.Filename()))
		return []protocol.TextEdit{}
	}
	formatted, err := periwinkle.FormatContext(ctx, content, periwinkle.WithMaxSchemaBytes(s.schemas.maxDocumentBytes))
	if err != nil {
		l.Trace(ctx, "Schema formatting skipped; the schema cannot be parsed",
			logger_domain.String(keyURI, uri.Filename()), logger_domain.Error(err))
		return []protocol.TextEdit{}
	}
	if bytes.Equal(content, formatted) {
		return []protocol.TextEdit{}
	}
	return []protocol.TextEdit{{
		Range: protocol.Range{
			Start: protocol.Position{Line: 0, Character: 0},
			End:   protocol.Position{Line: maxFormattingBytes, Character: 0},
		},
		NewText: string(formatted),
	}}
}

// waitForSchemaDelay waits for the edit delay or cancellation.
//
// Takes delay (time.Duration) which skips the wait when nonpositive.
//
// Returns bool which is false when ctx ended first.
func (s *Server) waitForSchemaDelay(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := s.clock.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C():
		return true
	case <-ctx.Done():
		return false
	}
}

// IsSchemaDocument recognises file URIs with a visible Periwinkle schema name.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns bool which is true for a .pwk file whose name starts with neither `.` nor `_`.
func IsSchemaDocument(uri protocol.DocumentURI) bool {
	path, err := uriToPath(uri)
	return err == nil && schemagen_dto.IsSchemaFile(path)
}

// schemaDiagnosticsForDocument maps package diagnostics to an open document.
//
// The editor measures columns in UTF-16 code units, so local findings need their
// columns converted from Unicode code points. Findings from other files appear at the
// start of the document. Those from other schemas include the file name.
//
// Takes diagnostics ([]schemagen_dto.Diagnostic) which lists the package's findings.
// Takes path (string) which is the open document's file path.
// Takes content ([]byte) which is the checked text, or nil to keep columns unchanged.
//
// Returns []*ast_domain.Diagnostic which holds the findings, all pointing at path.
func schemaDiagnosticsForDocument(diagnostics []schemagen_dto.Diagnostic, path string, content []byte) []*ast_domain.Diagnostic {
	converted := schemagen_adapters.ToASTDiagnostics(diagnostics)
	text := newSchemaText(content)
	for _, diagnostic := range converted {
		if !sameFile(diagnostic.SourcePath, path) {
			if diagnostic.SourcePath != "" && schemagen_dto.IsSchemaFile(diagnostic.SourcePath) {
				diagnostic.Message = filepath.Base(diagnostic.SourcePath) + ": " + diagnostic.Message
			}
			diagnostic.Location = ast_domain.Location{Line: 1, Column: 1}
		} else if content != nil {
			diagnostic.Location.Column = safeconv.IntToInt32(text.utf16Column(int(diagnostic.Location.Line), int(diagnostic.Location.Column)))
		}
		diagnostic.SourcePath = path
		diagnostic.Location.Line = max(diagnostic.Location.Line, 1)
		diagnostic.Location.Column = max(diagnostic.Location.Column, 1)
	}
	return converted
}

// sameFile reports whether two paths name the same file once cleaned and made absolute.
//
// Takes first (string) which is one path.
// Takes second (string) which is the other path.
//
// Returns bool which is true when they match.
func sameFile(first, second string) bool {
	if first == second {
		return true
	}
	firstAbsolute, firstErr := filepath.Abs(first)
	secondAbsolute, secondErr := filepath.Abs(second)
	return firstErr == nil && secondErr == nil && firstAbsolute == secondAbsolute
}

// acquireSlot takes a slot from a semaphore unless ctx ends first.
//
// Takes slots (chan struct{}) which is the semaphore.
//
// Returns bool which is true when a slot was taken.
func acquireSlot(ctx context.Context, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// releaseSlot gives back a slot taken with acquireSlot.
//
// Takes slots (chan struct{}) which is the semaphore.
func releaseSlot(slots chan struct{}) {
	<-slots
}

// logSchemaCheckFailure warns about failures and timeouts but logs other cancellations at
// trace level.
//
// Takes message (string) which describes the step that failed.
// Takes path (string) which is the schema file.
// Takes err (error) which is the failure.
func logSchemaCheckFailure(ctx context.Context, message, path string, err error) {
	ctx, l := logger_domain.From(ctx, log)
	if ctx.Err() != nil && !errors.Is(context.Cause(ctx), errSchemaCheckTimeout) {
		l.Trace(ctx, message, logger_domain.String(keyURI, path), logger_domain.Error(err))
		return
	}
	l.Warn(ctx, message, logger_domain.String(keyURI, path), logger_domain.Error(err))
}
