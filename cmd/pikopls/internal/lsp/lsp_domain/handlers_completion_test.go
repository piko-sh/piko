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
	"sync"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompletion_DocumentNotFound_ReturnsEmptyList(t *testing.T) {

	ws := newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.client = &mockClient{}
	})

	server := &Server{
		workspace: ws,
		docCache:  NewDocumentCache(),
	}

	params := &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{
			URI: "file:///nonexistent.pk",
		},
		Position: protocol.Position{},
	}

	result, err := server.Completion(t.Context(), params)

	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if len(result.Items) != 0 {
		t.Errorf("expected empty items list, got %d items", len(result.Items))
	}
}

func TestCompletion_ValidDocument_ReturnsCompletions(t *testing.T) {

	docCache := NewDocumentCache()
	uri := protocol.DocumentURI("file:///test.pk")
	content := []byte(`<template><div>{{ n }}</div></template>`)
	docCache.Set(uri, content)

	ws := newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.documents = map[protocol.DocumentURI]*document{
			uri: {
				URI:     uri,
				Content: content,
				dirty:   false,
			},
		}
		testWorkspace.docCache = docCache
	})

	server := &Server{
		workspace: ws,
		docCache:  docCache,
	}

	params := &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: 0, Character: 20},
	}

	result, err := server.Completion(t.Context(), params)

	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

}

func TestCompletion_AnEditAfterTheRequestAnswersWithAnIncompleteList(t *testing.T) {
	ws := createTestWorkspace()
	uri := protocol.DocumentURI("file:///project/pages/index.pk")
	ws.UpdateDocument(uri, []byte("<template>{{ st }}</template>"), 1)
	done := make(chan struct{})
	ws.analysisDone[uri] = done
	ctx := WithOrderingRelease(t.Context(), sync.OnceFunc(func() {
		ws.UpdateDocument(uri, []byte("<template>{{ sta }}</template>"), 2)
		close(done)
	}))
	server := &Server{workspace: ws, docCache: ws.docCache}
	params := &protocol.CompletionParams{}
	params.TextDocument.URI = uri
	params.Position = protocol.Position{Line: 0, Character: 15}

	result, err := server.Completion(ctx, params)

	require.NoError(t, err)
	assert.True(t, result.IsIncomplete, "the client asks again for the version it now has")
	assert.Empty(t, result.Items)
}
