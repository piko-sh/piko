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

// Hover handles hover requests to show type information for symbols.
//
// Takes params (*protocol.HoverParams) which specifies the document and position to get
// hover information for.
//
// Returns *protocol.Hover which contains the type information to display.
// Returns error when the hover information cannot be found.
func (s *Server) Hover(ctx context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	if hover, handled := s.goScriptHover(ctx, params.TextDocumentPositionParams); handled {
		return hover, nil
	}
	return answerPositionRequest(ctx, s, "Hover", params.TextDocumentPositionParams,
		s.schemaHover, s.goplsHover,
		func(document *document) (*protocol.Hover, error) {
			return document.GetHoverInfo(ctx, params.Position)
		})
}

// answerPositionRequest routes a position request to the appropriate language handler.
//
// Schema requests use cached declarations. Template requests fall back to template
// analysis when gopls does not handle the position.
//
// Takes s (*Server) which holds the documents.
// Takes handlerName (string) which names the request in logs.
// Takes params (protocol.TextDocumentPositionParams) which identifies the document and
// position.
// Takes schema (func(protocol.DocumentURI, protocol.Position) T) which handles schemas.
// Takes gopls (func(context.Context, *document, protocol.Position) (T, bool)) which
// returns the Go answer and whether gopls handled the request.
// Takes template (func(*document) (T, error)) which queries the template analysis.
//
// Returns T which is the answer, or the zero value when the document is unknown.
// Returns error when the template analysis fails.
func answerPositionRequest[T any](
	ctx context.Context,
	s *Server,
	handlerName string,
	params protocol.TextDocumentPositionParams,
	schema func(protocol.DocumentURI, protocol.Position) T,
	gopls func(context.Context, *document, protocol.Position) (T, bool),
	template func(*document) (T, error),
) (T, error) {
	ctx, l := logger_domain.From(ctx, log)

	l.Debug(ctx, handlerName+" request received", logger_domain.String("uri", params.TextDocument.URI.Filename()))

	if IsSchemaDocument(params.TextDocument.URI) {
		return schema(params.TextDocument.URI, params.Position), nil
	}

	var zero T
	document := s.documentWithLastKnownFallback(ctx, handlerName, params.TextDocument.URI)
	if document == nil {
		return zero, nil
	}

	if answer, handled := gopls(ctx, document, params.Position); handled {
		return answer, nil
	}

	return template(document)
}
