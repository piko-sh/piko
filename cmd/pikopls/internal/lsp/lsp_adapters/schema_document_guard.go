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

package lsp_adapters

import (
	"context"
	"strings"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/uri"
	"piko.sh/json"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// textDocumentMethodPrefix starts the name of every request about one document.
	textDocumentMethodPrefix = "textDocument/"
)

var (
	// schemaDocumentMethods lists the document requests the server answers for schemas.
	schemaDocumentMethods = map[string]struct{}{
		"textDocument/definition":     {},
		"textDocument/documentSymbol": {},
		"textDocument/formatting":     {},
		"textDocument/hover":          {},
	}
)

// documentRequestParams holds the only field the guard reads from document requests.
type documentRequestParams struct {
	// TextDocument identifies the document the request is about.
	TextDocument documentIdentifier `json:"textDocument"`
}

// documentIdentifier holds the URI of a text document.
type documentIdentifier struct {
	// URI names the document.
	URI uri.URI `json:"uri"`
}

// guardSchemaDocuments returns a null result for unsupported schema requests.
//
// Takes handler (jsonrpc2.Handler) which receives notifications and all other requests.
//
// Returns jsonrpc2.Handler which filters requests before forwarding them to handler.
func guardSchemaDocuments(handler jsonrpc2.Handler) jsonrpc2.Handler {
	return func(ctx context.Context, reply jsonrpc2.Replier, request jsonrpc2.Request) error {
		ctx, l := logger_domain.From(ctx, log)
		if isUnservedSchemaRequest(request) {
			l.Trace(ctx, "Answering a schema document request with an empty result",
				logger_domain.String("method", request.Method()))
			return reply(ctx, nil, nil)
		}
		return handler(ctx, reply, request)
	}
}

// isUnservedSchemaRequest identifies unsupported textDocument calls on schema files.
//
// Takes request (jsonrpc2.Request) which is the incoming message.
//
// Returns bool which is false for notifications and calls without a readable schema URI.
func isUnservedSchemaRequest(request jsonrpc2.Request) bool {
	call, isCall := request.(*jsonrpc2.Call)
	if !isCall || !strings.HasPrefix(call.Method(), textDocumentMethodPrefix) {
		return false
	}
	if _, served := schemaDocumentMethods[call.Method()]; served {
		return false
	}
	params := call.Params()
	if len(params) == 0 {
		return false
	}
	var decoded documentRequestParams
	if err := json.Unmarshal(params, &decoded); err != nil || decoded.TextDocument.URI == "" {
		return false
	}
	return lsp_domain.IsSchemaDocument(decoded.TextDocument.URI)
}
