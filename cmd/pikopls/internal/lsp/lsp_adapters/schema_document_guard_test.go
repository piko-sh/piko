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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/jsonrpc2"
)

type recordedReply struct {
	result  any
	err     error
	replied bool
}

func runGuard(t *testing.T, request jsonrpc2.Request) (handled bool, reply recordedReply) {
	t.Helper()
	handler := guardSchemaDocuments(func(context.Context, jsonrpc2.Replier, jsonrpc2.Request) error {
		handled = true
		return nil
	})
	err := handler(t.Context(), func(_ context.Context, result any, replyErr error) error {
		reply = recordedReply{result: result, err: replyErr, replied: true}
		return nil
	}, request)
	require.NoError(t, err)
	return handled, reply
}

func newTestCall(t *testing.T, method string, params any) jsonrpc2.Request {
	t.Helper()
	call, err := jsonrpc2.NewCall(jsonrpc2.NewNumberID(1), method, params)
	require.NoError(t, err)
	return call
}

func TestGuardSchemaDocuments_AnswersSchemaRequestsItself(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"textDocument": map[string]any{"uri": "file:///project/schemas/order.pwk"},
		"position":     map[string]any{"line": 1, "character": 2},
	}
	for _, method := range []string{"textDocument/references", "textDocument/completion", "textDocument/willSaveWaitUntil"} {
		handled, reply := runGuard(t, newTestCall(t, method, params))
		assert.False(t, handled, method)
		assert.True(t, reply.replied, method)
		assert.Nil(t, reply.result, method)
		assert.NoError(t, reply.err, method)
	}
}

func TestGuardSchemaDocuments_AnswersLargeSchemaPayloads(t *testing.T) {
	t.Parallel()
	largePadding := strings.Repeat("x", 96*1024)

	testCases := []struct {
		name   string
		method string
		params any
	}{
		{
			name:   "large payload after textDocument",
			method: "textDocument/completion",
			params: map[string]any{
				"textDocument": map[string]any{"uri": "file:///project/schemas/order.pwk"},
				"padding":      largePadding,
			},
		},
		{
			name:   "large payload before textDocument",
			method: "textDocument/codeAction",
			params: map[string]any{
				"aaaPadding":   largePadding,
				"textDocument": map[string]any{"uri": "file:///project/schemas/order.pwk"},
			},
		},
		{
			name:   "large text field before uri inside textDocument",
			method: "textDocument/didOpen",
			params: map[string]any{
				"textDocument": map[string]any{
					"aaaText": largePadding,
					"uri":     "file:///project/schemas/order.pwk",
				},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			handled, reply := runGuard(t, newTestCall(t, testCase.method, testCase.params))
			assert.False(t, handled)
			assert.True(t, reply.replied)
			assert.Nil(t, reply.result)
			assert.NoError(t, reply.err)
		})
	}
}

func TestGuardSchemaDocuments_PassesOtherMessagesOn(t *testing.T) {
	t.Parallel()
	schemaParams := map[string]any{"textDocument": map[string]any{"uri": "file:///project/schemas/order.pwk"}}
	notification, err := jsonrpc2.NewNotification("textDocument/didOpen", schemaParams)
	require.NoError(t, err)

	testCases := []struct {
		request jsonrpc2.Request
		name    string
	}{
		{name: "schema notification", request: notification},
		{name: "template request", request: newTestCall(t, "textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": "file:///project/pages/index.pk"}})},
		{name: "large template request", request: newTestCall(t, "textDocument/hover", map[string]any{
			"textDocument": map[string]any{"uri": "file:///project/pages/index.pk"},
			"padding":      strings.Repeat("x", 96*1024),
		})},
		{name: "uppercase extension matches IsSchemaFile", request: newTestCall(t, "textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": "file:///project/schemas/order.PWK"}})},
		{name: "snapshot request", request: newTestCall(t, "textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": "file:///project/schemas/.periwinkle-snapshot.pwk"}})},
		{name: "workspace request", request: newTestCall(t, "workspace/symbol", map[string]any{"query": "order.pwk"})},
		{name: "unsaved document", request: newTestCall(t, "textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": "untitled:order.pwk"}})},
		{name: "unreadable params", request: newTestCall(t, "textDocument/hover", []string{"order.pwk"})},
		{name: "schema formatting", request: newTestCall(t, "textDocument/formatting", schemaParams)},
		{name: "schema document symbols", request: newTestCall(t, "textDocument/documentSymbol", schemaParams)},
		{name: "schema hover", request: newTestCall(t, "textDocument/hover", schemaParams)},
		{name: "schema definition", request: newTestCall(t, "textDocument/definition", schemaParams)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			handled, reply := runGuard(t, testCase.request)
			assert.True(t, handled)
			assert.False(t, reply.replied)
		})
	}
}
