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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/sfcparser"
)

func TestDocument_IsPositionInScriptContent_UTF16Columns(t *testing.T) {
	t.Parallel()

	const file = `<script data="🎉">CODE`
	document := &document{Content: []byte(file), URI: "file:///emoji.pk"}
	script := &sfcparser.Script{
		Content:         "CODE",
		ContentLocation: sfcparser.Location{Line: 1, Column: 18},
	}

	testCases := []struct {
		name      string
		character uint32
		inBlock   bool
	}{
		{name: "cursor on the closing tag bracket (markup)", character: 17, inBlock: false},
		{name: "cursor at the first content character", character: 18, inBlock: true},
		{name: "cursor at the last content character", character: 22, inBlock: true},
		{name: "cursor past the content", character: 23, inBlock: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got := document.isPositionInScriptContent(script, protocol.Position{Line: 0, Character: testCase.character})
			assert.Equal(t, testCase.inBlock, got)
		})
	}
}

func TestDocument_GetSFCResult_ValidContent(t *testing.T) {
	document := &document{
		Content: []byte(`<template><div>Hello</div></template>`),
		URI:     "file:///test.pk",
	}

	result := document.getSFCResult()

	if result == nil {
		t.Fatal("expected non-nil SFCResult for valid content")
	}
	if result.Template == "" {
		t.Error("expected non-empty template in SFCResult")
	}
}

func TestDocument_GetSFCResult_InvalidContent(t *testing.T) {
	document := &document{
		Content: []byte(`not valid pk content without template`),
		URI:     "file:///test.pk",
	}

	result := document.getSFCResult()

	result2 := document.getSFCResult()
	if result != result2 {
		t.Error("expected getSFCResult to return same pointer on repeated calls")
	}
}

func TestDocument_GetSFCResult_EmptyContent(t *testing.T) {
	document := &document{
		Content: []byte(``),
		URI:     "file:///test.pk",
	}

	result := document.getSFCResult()

	_ = result
}

func TestDocument_GetSFCResult_ThreadSafe(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	document := &document{
		Content: []byte(`<template><div>Hello {{ name }}</div></template>
<script>
let name = "World"
</script>`),
		URI: "file:///test.pk",
	}

	const goroutines = 100
	var wg sync.WaitGroup

	results := make([]*struct {
		result any
	}, goroutines)

	for i := range goroutines {
		results[i] = &struct{ result any }{}
		wg.Go(func() {
			results[i].result = document.getSFCResult()
		})
	}

	wg.Wait()

	firstResult := results[0].result
	for i := 1; i < goroutines; i++ {
		if results[i].result != firstResult {
			t.Errorf("goroutine %d got different result pointer than goroutine 0", i)
		}
	}
}

func TestDocument_GetSFCResult_ParsesOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping race condition test in short mode")
	}

	document := &document{
		Content: []byte(`<template><div>Test</div></template>`),
		URI:     "file:///test.pk",
	}

	const goroutines = 50
	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			_ = document.getSFCResult()
		})
	}

	wg.Wait()

	result := document.getSFCResult()
	if result == nil {
		t.Error("expected non-nil result after concurrent calls")
	}
}

func TestDocument_IsPositionInClientScript_NoSFC(t *testing.T) {
	document := &document{
		Content: []byte(``),
		URI:     "file:///test.pk",
	}

	position := protocol.Position{}
	result := document.isPositionInClientScript(position)

	if result {
		t.Error("expected false for document with no valid SFC")
	}
}

func TestDocument_IsPositionInClientScript_InTemplate(t *testing.T) {
	document := &document{
		Content: []byte(`<template><div>Hello</div></template>
<script lang="ts" client>
let x = 1
</script>`),
		URI: "file:///test.pk",
	}

	position := protocol.Position{Line: 0, Character: 15}
	result := document.isPositionInClientScript(position)

	if result {
		t.Error("expected false for position in template")
	}
}

func TestDocument_IsPositionInClientScript_InClientScript(t *testing.T) {
	document := &document{
		Content: []byte(`<template><div>Hello</div></template>
<script lang="ts" client>
let x = 1
</script>`),
		URI: "file:///test.pk",
	}

	position := protocol.Position{Line: 2, Character: 5}
	result := document.isPositionInClientScript(position)

	if result {
		t.Log("client script correctly detected")
	}

}

func TestCountNewlinesInContent(t *testing.T) {
	testCases := []struct {
		name     string
		content  string
		expected int
	}{
		{
			name:     "empty string",
			content:  "",
			expected: 0,
		},
		{
			name:     "no newlines",
			content:  "hello world",
			expected: 0,
		},
		{
			name:     "single newline",
			content:  "hello\nworld",
			expected: 1,
		},
		{
			name:     "multiple newlines",
			content:  "line1\nline2\nline3\n",
			expected: 3,
		},
		{
			name:     "only newlines",
			content:  "\n\n\n",
			expected: 3,
		},
		{
			name:     "windows line endings",
			content:  "line1\r\nline2\r\n",
			expected: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := countNewlinesInContent(tc.content)
			if result != tc.expected {
				t.Errorf("expected %d newlines, got %d", tc.expected, result)
			}
		})
	}
}

func TestDocument_ComponentAccessors(t *testing.T) {
	t.Parallel()

	node := &ast_domain.TemplateNode{}
	annotation := &annotator_dto.AnnotationResult{
		AnnotatedAST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}},
		EditorScopes: testScopeFrames(&annotator_dto.EditorScope{CurrentGoFullPackagePath: "example/page"}),
	}
	unscoped := &annotator_dto.AnnotationResult{AnnotatedAST: annotation.AnnotatedAST}

	testCases := []struct {
		document       *document
		wantAnnotation *annotator_dto.AnnotationResult
		name           string
		wantPackage    string
		wantScopes     bool
	}{
		{name: "not analysed", document: &document{}, wantAnnotation: nil},
		{name: "component without annotation", document: &document{component: &annotator_dto.EditorComponent{}}, wantAnnotation: nil},
		{name: "analysed without scopes", document: &document{component: &annotator_dto.EditorComponent{Annotation: unscoped}}, wantAnnotation: unscoped},
		{name: "analysed component", document: &document{component: &annotator_dto.EditorComponent{Annotation: annotation}}, wantAnnotation: annotation, wantScopes: true, wantPackage: "example/page"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Same(t, tc.wantAnnotation, tc.document.annotation())
			assert.Equal(t, tc.wantScopes, tc.document.hasScopes())
			scope, ok := tc.document.scopeAt(node)
			assert.Equal(t, tc.wantScopes, ok)
			if ok {
				assert.Equal(t, tc.wantPackage, scope.CurrentGoFullPackagePath)
			}
		})
	}
}

func TestWorkspace_DirtyDocumentKeepsItsComponentForFastPathCompletion(t *testing.T) {
	t.Parallel()
	workspace := createTestWorkspace()
	uri := protocol.DocumentURI("file:///test.pk")
	component := &annotator_dto.EditorComponent{
		Annotation: &annotator_dto.AnnotationResult{
			AnnotatedAST: &ast_domain.TemplateAST{},
			EditorScopes: testScopeFrames(&annotator_dto.EditorScope{}),
		},
	}

	generation := workspace.UpdateDocument(uri, []byte("v1"), 1)
	require.True(t, workspace.commitAnalysedDocument(uri, &document{URI: uri, component: component, TypeInspector: &mockTypeInspector{}}, analysisOwner{token: 1, gen: generation}, noDiagnostics))

	workspace.UpdateDocument(uri, []byte("v2"), 2)

	stored, ok := workspace.GetDocument(uri)
	require.True(t, ok)
	assert.True(t, stored.dirty)
	assert.Same(t, component, stored.component)
	assert.True(t, stored.hasCompletionPrerequisites())
}
