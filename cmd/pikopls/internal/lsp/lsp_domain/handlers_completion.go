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

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/logger/logger_domain"
)

// Completion finds completions for the requested document version.
//
// Takes params (*protocol.CompletionParams) which specifies the cursor position and
// document for which to provide completions.
//
// Returns *protocol.CompletionList which is empty and incomplete when that version has no
// available analysis, so the client can request completion again.
// Returns error when the completions cannot be retrieved.
func (s *Server) Completion(ctx context.Context, params *protocol.CompletionParams) (*protocol.CompletionList, error) {
	ctx, l := logger_domain.From(ctx, log)

	l.Debug(ctx, "Completion request received", logger_domain.String("uri", params.TextDocument.URI.Filename()))

	if result, handled := s.goScriptCompletion(ctx, params); handled {
		return result, nil
	}

	if result := s.tryFastPathCompletion(ctx, params); result != nil {
		l.Debug(ctx, "Completion: fast-path succeeded",
			logger_domain.String("uri", params.TextDocument.URI.Filename()),
			logger_domain.Int("item_count", len(result.Items)))
		return result, nil
	}

	document, err := s.workspace.GetDocumentForCompletion(ctx, params.TextDocument.URI)
	if err != nil {
		l.Debug(ctx, "Completion: no analysis of the requested version; answering with an incomplete list",
			logger_domain.Error(err))
		return &protocol.CompletionList{IsIncomplete: true, Items: []protocol.CompletionItem{}}, nil
	}

	if completions, handled := s.goplsCompletion(ctx, document, params.Position); handled {
		return completions, nil
	}

	return document.GetCompletions(ctx, params.Position)
}
