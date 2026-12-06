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
	"sync"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

// earlyDiagnosticsSink publishes diagnostics for the triggering document before its
// dependents finish.
//
// A tracked goroutine publishes only the current generation. Full diagnostics, including
// project-wide checks, take precedence over early diagnostics.
//
// Takes uri (protocol.DocumentURI) which is the triggering document.
// Takes owner (analysisOwner) which is the analysis and the generation it serves.
//
// Returns annotator_dto.AnnotatedComponentSink which has a nil Deliver when the URI does
// not map to a file.
func (w *workspace) earlyDiagnosticsSink(ctx context.Context, uri protocol.DocumentURI, owner analysisOwner) annotator_dto.AnnotatedComponentSink {
	filePath, err := uriToPath(uri)
	if err != nil {
		return annotator_dto.AnnotatedComponentSink{Deliver: nil, FirstSourcePath: "", Generation: owner.gen}
	}
	publishCtx := context.WithoutCancel(ctx)
	var once sync.Once
	return annotator_dto.AnnotatedComponentSink{
		Deliver: func(event *annotator_dto.AnnotatedComponentEvent) {
			if event.SourcePath != filePath {
				return
			}
			once.Do(func() {
				w.spawnTracked(publishCtx, "lsp.workspace.publishEarlyDiagnostics", func() {
					w.publishEarlyDiagnostics(publishCtx, uri, filePath, event, owner.token)
				})
			})
		},
		FirstSourcePath: filePath,
		Generation:      owner.gen,
	}
}

// publishEarlyDiagnostics publishes one component event's diagnostics for the triggering
// document when its generation is still current.
//
// Takes uri (protocol.DocumentURI) which is the triggering document.
// Takes filePath (string) which is the document's file path.
// Takes event (*annotator_dto.AnnotatedComponentEvent) which holds the diagnostics.
// Takes token (uint64) which is the token of the analysis that delivered the event.
//
// Concurrency: Submits under the workspace read lock and flushes after releasing it.
func (w *workspace) publishEarlyDiagnostics(
	ctx context.Context,
	uri protocol.DocumentURI,
	filePath string,
	event *annotator_dto.AnnotatedComponentEvent,
	token uint64,
) {
	ctx, l := logger_domain.From(ctx, log)

	w.mu.RLock()
	submitted := false
	if w.requestedGeneration[uri] == event.Generation {
		existing := w.documents[uri]
		render := func(ctx context.Context) []protocol.Diagnostic {
			var pkcDiagnostics []protocol.Diagnostic
			if existing != nil {
				pkcDiagnostics = existing.getPKCDiagnostics()
			}
			return mergeDiagnostics(
				convertDiagnosticsToLSP(ctx, event.Diagnostics, filePath),
				pkcDiagnostics,
				w.goplsDiagnosticsFor(uri),
			)
		}
		submitted = w.publisher.submit(uri, publishStamp{generation: event.Generation, token: token, phase: phaseEarly}, safeconv.Int32ToUint32(w.versions[uri]), render, false)
	}
	w.mu.RUnlock()

	if !submitted {
		l.Trace(ctx, "Dropping early diagnostics of a superseded generation",
			logger_domain.String(keyURI, uri.Filename()))
		return
	}
	w.publisher.flush(ctx, uri)
}
