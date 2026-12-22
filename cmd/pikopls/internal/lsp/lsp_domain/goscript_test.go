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
	"strings"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/clientscript"
)

const goScriptComponent = "<template name=\"gs-counter\"><p p-text=\"state.count\"></p><button p-on:click=\"increment\">+</button></template>\n" +
	"<script lang=\"gs\">\npackage counter\n\nimport \"piko.sh/pkc\"\n\ntype State struct {\n\tCount int32 `json:\"count\"`\n}\n\n" +
	"type Counter struct {\n\tctx   pkc.Context\n\tstate State\n}\n\n" +
	"func Create(ctx pkc.Context, initial State) *Counter { return &Counter{ctx: ctx, state: initial} }\n\n" +
	"func (c *Counter) State() State { return c.state }\n\nfunc (c *Counter) Increment() { c.state.Count++ }\n</script>\n"

type fakeGoScript struct {
	offsets []int
}

func (f *fakeGoScript) Hover(_ context.Context, request *clientscript.Request, offset int) (string, GoScriptSpan, bool, error) {
	f.offsets = append(f.offsets, offset)
	return "field Count int32", GoScriptSpan{Start: offset, End: offset + 5, InHost: true}, true, nil
}

func (f *fakeGoScript) Definition(context.Context, *clientscript.Request, int) (GoScriptSpan, bool, error) {
	return GoScriptSpan{}, false, nil
}

func (f *fakeGoScript) Complete(context.Context, *clientscript.Request, int) ([]GoScriptCompletion, error) {
	return []GoScriptCompletion{{Name: "Count", Kind: "field", Detail: "int32"}}, nil
}

func (f *fakeGoScript) Diagnostics(_ context.Context, request *clientscript.Request) ([]clientscript.Diagnostic, error) {
	return []clientscript.Diagnostic{{Severity: clientscript.SeverityError, Code: "check.x", Message: "bad", Line: 3, Column: 1, EndLine: 3, EndColumn: 8}}, nil
}

func goScriptDocument() *document {
	return &document{URI: protocol.DocumentURI("file:///project/components/gs-counter.pkc"), Content: []byte(goScriptComponent)}
}

func TestDocument_GoScriptOffsetOnlyInsideTheBlock(t *testing.T) {
	document := goScriptDocument()
	use := strings.Index(goScriptComponent, "c.state.Count++") + len("c.state.")
	position := positionOfByteOffset(goScriptComponent, use)

	request, offset, ok := document.goScriptOffset(position)
	require.True(t, ok)
	assert.Equal(t, use, offset)
	assert.Equal(t, clientscript.KindComponent, request.Kind)
	assert.Equal(t, "gs-counter", request.TagName)

	_, _, ok = document.goScriptOffset(protocol.Position{Line: 0, Character: 5})
	assert.False(t, ok, "the template is not GoScript")
}

func TestByteOffsetOfPosition_CountsUTF16Units(t *testing.T) {
	text := "a\n🐾b\n"
	offset, ok := byteOffsetOfPosition(text, protocol.Position{Line: 1, Character: 2})
	require.True(t, ok)
	assert.Equal(t, strings.Index(text, "b"), offset)
	assert.Equal(t, protocol.Position{Line: 1, Character: 2}, positionOfByteOffset(text, offset))
}

func TestGoScriptMetadata_ReadsStateAndHandlers(t *testing.T) {
	meta := extractPKCMetadata("gs-counter.pkc", goScriptDocument().getSFCResult())
	require.Contains(t, meta.StateProperties, "count")
	assert.Equal(t, "number", meta.StateProperties["count"].JSType)
	assert.Contains(t, meta.Functions, "increment")
	assert.Empty(t, goScriptDocument().getPKCDiagnostics(), "template references resolve against the GoScript State and handlers")
}

func TestServer_RoutesGoScriptBlocksToTheLanguagePort(t *testing.T) {
	fake := &fakeGoScript{}
	server := &Server{goScript: fake}
	document := goScriptDocument()
	w := newWorkspace(workspaceDependencies{GoScript: fake}, "")

	diagnostics := w.goScriptDiagnostics(t.Context(), document)
	require.Len(t, diagnostics, 1)
	assert.Equal(t, uint32(2), diagnostics[0].Range.Start.Line)
	assert.Equal(t, "goscript", diagnostics[0].Source)

	request, offset, ok := document.goScriptOffset(positionOfByteOffset(goScriptComponent, strings.Index(goScriptComponent, "Increment()")))
	require.True(t, ok)
	text, _, found, err := server.goScript.Hover(t.Context(), request, offset)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Contains(t, text, "Count")
	assert.Equal(t, protocol.CompletionItemKindField, goScriptCompletionKind("field"))
}
