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
	"path/filepath"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

// submitAffectedDiagnostics queues diagnostics for open dependents of the edited
// component. It skips dependents edited after the analysis started.
//
// Takes snapshot (*annotator_dto.EditorAnalysis) which holds the applied diagnostics.
// Takes affectedRelPaths ([]string) which are the project-relative paths of affected
// components (excluding the directly edited file).
// Takes moduleCtx (*ModuleContext) which provides the module root for path conversion.
// Takes owner (analysisOwner) which is the triggering analysis.
//
// Returns []protocol.DocumentURI which lists the documents with a submitted publish, to
// flush.
//
// Concurrency: Holds the workspace read lock while deciding and submitting.
func (w *workspace) submitAffectedDiagnostics(
	snapshot *annotator_dto.EditorAnalysis,
	affectedRelPaths []string,
	moduleCtx *ModuleContext,
	owner analysisOwner,
) []protocol.DocumentURI {
	w.mu.RLock()
	defer w.mu.RUnlock()
	submitted := make([]protocol.DocumentURI, 0, len(affectedRelPaths))
	for _, relPath := range affectedRelPaths {
		absPath := filepath.Join(moduleCtx.ModuleRoot, relPath)
		affectedURI := documentURIForPath(absPath)
		doc, isTracked := w.documents[affectedURI]
		if !isTracked || w.requestedGeneration[affectedURI] > owner.gen {
			continue
		}
		render := func(ctx context.Context) []protocol.Diagnostic {
			return mergeDiagnostics(
				convertDiagnosticsToLSP(ctx, snapshot.Diagnostics.For(absPath), absPath),
				append(doc.getPKCDiagnostics(), w.goScriptDiagnostics(ctx, doc)...),
				w.goplsDiagnosticsFor(affectedURI),
			)
		}
		if w.publisher.submit(affectedURI, publishStamp{generation: owner.gen, token: owner.token, phase: phaseFull}, safeconv.Int32ToUint32(w.versions[affectedURI]), render, false) {
			submitted = append(submitted, affectedURI)
		}
	}
	return submitted
}

// publishFailure publishes one error diagnostic if the failed analysis still matches the
// document's current generation.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes owner (analysisOwner) which is the analysis that failed.
// Takes message (string) which describes the failure.
//
// Concurrency: Decides and submits under the workspace read lock, then flushes after
// releasing it.
func (w *workspace) publishFailure(ctx context.Context, uri protocol.DocumentURI, owner analysisOwner, message string) {
	w.mu.RLock()
	submitted := w.requestedGeneration[uri] == owner.gen &&
		w.publisher.submit(uri, publishStamp{generation: owner.gen, token: owner.token, phase: phaseFull},
			safeconv.Int32ToUint32(w.versions[uri]), failureDiagnostics(message), false)
	w.mu.RUnlock()
	if submitted {
		w.publisher.flush(ctx, uri)
	}
}

// documentDiagnostics returns the renderer of an analysed document's diagnostics.
//
// Without a module snapshot, only component diagnostics are current because the gopls
// overlay belongs to an earlier analysis.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes document (*document) which refers to the module snapshot with diagnostics.
//
// Returns diagnosticsRenderer which merges the analysis, PKC and gopls diagnostics when
// it runs.
func (w *workspace) documentDiagnostics(uri protocol.DocumentURI, document *document) diagnosticsRenderer {
	return func(ctx context.Context) []protocol.Diagnostic {
		ctx, l := logger_domain.From(ctx, log)
		var analysisDiagnostics, goplsDiagnostics []protocol.Diagnostic
		if snapshot := document.snapshot(); snapshot != nil {
			filePath, err := uriToPath(uri)
			if err != nil {
				l.Warn(ctx, "Cannot map a document URI to a file path for its diagnostics", logger_domain.Error(err))
			} else {
				analysisDiagnostics = convertDiagnosticsToLSP(ctx, snapshot.Diagnostics.For(filePath), filePath)
			}
			goplsDiagnostics = w.goplsDiagnosticsFor(uri)
		}
		return mergeDiagnostics(analysisDiagnostics, append(document.getPKCDiagnostics(), w.goScriptDiagnostics(ctx, document)...), goplsDiagnostics)
	}
}

// sendDiagnostics sends diagnostic notifications to the current client.
//
// Takes params (*protocol.PublishDiagnosticsParams) which supplies the diagnostics to
// publish.
//
// Returns error when delivery fails, or nil when no client is attached.
func (w *workspace) sendDiagnostics(ctx context.Context, params *protocol.PublishDiagnosticsParams) error {
	ctx, l := logger_domain.From(ctx, log)
	client := w.getClient()
	if client == nil {
		l.Warn(ctx, "Skipping a diagnostics publish: no client connection is set",
			logger_domain.String(keyURI, params.URI.Filename()))
		return nil
	}
	return client.PublishDiagnostics(ctx, params)
}

// failureDiagnostics creates a renderer for one error diagnostic.
//
// Takes message (string) which describes the failure to the user.
//
// Returns diagnosticsRenderer which produces the one diagnostic.
func failureDiagnostics(message string) diagnosticsRenderer {
	return func(context.Context) []protocol.Diagnostic {
		return []protocol.Diagnostic{{
			Range: protocol.Range{
				Start: protocol.Position{},
				End:   protocol.Position{Line: 0, Character: 1},
			},
			Severity: protocol.DiagnosticSeverityError,
			Source:   "pikopls",
			Message:  message,
		}}
	}
}

// noDiagnostics clears the document's diagnostics when its result is published.
//
// Returns []protocol.Diagnostic which is empty.
func noDiagnostics(context.Context) []protocol.Diagnostic {
	return []protocol.Diagnostic{}
}
