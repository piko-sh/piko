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

package annotator_domain

import (
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	bodyRefreshPagePath = "/project/pages/index.pk"
	bodyRefreshPage     = `<template><p>{{ state.Title }}</p></template>
<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct{ Title string }

func title() string { return "one" }

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Title: title()}, piko.Metadata{}, nil
}
</script>
`
	movesPage = `<template><p>{{ state.Body }}</p></template>
<script type="application/x-go">
package main

import "piko.sh/piko"

type Props struct {
	Title string
}

type Response struct {
	Body string
}

type Banner struct {
	Label string
}

func helper() string {
	return "one"
}

type Footer struct {
	Note string
}

func (r Response) Title() string {
	return r.Body
}

func (b Banner) Title() string {
	return b.Label
}

func init() {
	_ = helper()
}

func init() {
	_ = helper()
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{Body: helper()}, piko.Metadata{}, nil
}
</script>
`
)

func virtualiseSingleComponent(t *testing.T, content string) (*IntrospectionSnapshot, *virtualiserTestHarness) {
	t.Helper()
	h := newVirtualiserTestHarness(t, "my-module", "/project")
	component, _, err := ParsePK(t.Context(), []byte(content), bodyRefreshPagePath)
	require.NoError(t, err)
	hashedName := buildAliasFromPath(bodyRefreshPagePath)
	h.graph.Components[hashedName] = component
	h.graph.PathToHashedName[bodyRefreshPagePath] = hashedName
	h.graph.HashedNameToPath[hashedName] = bodyRefreshPagePath
	h.graph.AllSourceContents[bodyRefreshPagePath] = []byte(content)
	module, err := NewModuleVirtualiser(h.resolver, h.pathsConfig).Virtualise(t.Context(), h.graph, h.originalGoFiles, h.makeEntryPoints())
	require.NoError(t, err)
	return &IntrospectionSnapshot{ComponentGraph: h.graph, VirtualModule: module, TypeResolver: NewTypeResolver(nil, module, nil)}, h
}

func TestBodyRefreshMatchesAFullVirtualisation(t *testing.T) {
	t.Parallel()

	cached, h := virtualiseSingleComponent(t, bodyRefreshPage)
	edited := strings.Replace(bodyRefreshPage, `return "one"`, `return "two"`, 1)
	reader := &mockFSReader{files: map[string][]byte{bodyRefreshPagePath: []byte(edited)}}
	service := &AnnotatorService{fsReader: reader, resolver: h.resolver, virtualisationMemo: newVirtualisationMemo(16, 0)}

	fork, err := service.refreshMutableComponentData(t.Context(), reader, h.resolver, cached)
	require.NoError(t, err)

	fresh, _ := virtualiseSingleComponent(t, edited)
	hashedName := buildAliasFromPath(bodyRefreshPagePath)
	virtualPath := fresh.VirtualModule.ComponentsByHash[hashedName].VirtualGoFilePath
	assert.Equal(t, string(fresh.VirtualModule.SourceOverlay[virtualPath]), string(fork.VirtualModule.SourceOverlay[virtualPath]),
		"a body refresh yields the same virtual file as a full virtualisation")
	assert.Contains(t, string(fork.VirtualModule.SourceOverlay[virtualPath]), `"two"`)
	assert.Contains(t, string(cached.VirtualModule.SourceOverlay[virtualPath]), `"one"`, "the cached snapshot is not modified")
	assert.Equal(t, cached.TypeResolver.inspector, fork.TypeResolver.inspector, "the type facts are kept")
}

func TestBodyRefreshRejectsAnInterfaceEdit(t *testing.T) {
	t.Parallel()

	cached, h := virtualiseSingleComponent(t, bodyRefreshPage)
	edited := strings.Replace(bodyRefreshPage, `func title() string`, `func title() int`, 1)
	reader := &mockFSReader{files: map[string][]byte{bodyRefreshPagePath: []byte(edited)}}
	service := &AnnotatorService{fsReader: reader, resolver: h.resolver, virtualisationMemo: newVirtualisationMemo(16, 0)}

	_, err := service.refreshMutableComponentData(t.Context(), reader, h.resolver, cached)

	require.ErrorIs(t, err, ErrIntrospectionStale)
}

func TestBodyRefreshRecordsWhereMovedDeclarationsAreNow(t *testing.T) {
	t.Parallel()

	firstEdit := strings.Replace(movesPage, "\treturn \"one\"\n", "\tfirst := \"one\"\n\tsecond := first\n\treturn second\n", 1)
	secondEdit := strings.Replace(firstEdit, "\treturn b.Label\n", "\tlabel := b.Label\n\treturn label\n", 1)

	testCases := []struct {
		name       string
		owner      string
		declared   string
		occurrence int
		staysPut   bool
	}{
		{name: "a field keeps its place above the edit", owner: "Props", declared: "Title", staysPut: true},
		{name: "a method of the same name as a field moves to the method", owner: "Response", declared: "Title"},
		{name: "the same method on a second receiver moves to that receiver's", owner: "Banner", declared: "Title"},
		{name: "a function below the edit moves with it", declared: "Render"},
		{name: "the first of a name declared twice moves to the first", declared: "init"},
		{name: "the second of a name declared twice moves to the second", declared: "init", occurrence: 1},
		{name: "a field below the edit moves", owner: "Footer", declared: "Note"},
	}

	cached, h := virtualiseSingleComponent(t, movesPage)
	firstFork := refreshFromContent(t, h, cached, firstEdit)
	secondFork := refreshFromContent(t, h, firstFork, secondEdit)
	firstFresh, _ := virtualiseSingleComponent(t, firstEdit)
	secondFresh, _ := virtualiseSingleComponent(t, secondEdit)
	virtualPath := cached.VirtualModule.ComponentsByHash[buildAliasFromPath(bodyRefreshPagePath)].VirtualGoFilePath

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			introspected := declaredPosition(t, cached.VirtualModule.SourceOverlay[virtualPath], testCase.owner, testCase.declared, testCase.occurrence)

			for _, step := range []struct {
				fork  *IntrospectionSnapshot
				fresh *IntrospectionSnapshot
			}{{fork: firstFork, fresh: firstFresh}, {fork: secondFork, fresh: secondFresh}} {
				want := declaredPosition(t, step.fresh.VirtualModule.SourceOverlay[virtualPath], testCase.owner, testCase.declared, testCase.occurrence)
				line, column := step.fork.VirtualModule.RelocateDeclaration(virtualPath, introspected.Line, introspected.Column)

				assert.Equal(t, want, annotator_dto.DeclarationPosition{Line: line, Column: column},
					"relocating the introspected position gives the position a full virtualisation records")
				assert.Equal(t, testCase.staysPut, introspected == want)

				unmapped := step.fork.TypeResolver.unmapVirtualLocationToOriginal(&AnalysisContext{}, virtualPath,
					ast_domain.Location{Line: int32(introspected.Line), Column: int32(introspected.Column)})
				content := strings.Split(string(step.fork.ComponentGraph.AllSourceContents[bodyRefreshPagePath]), "\n")
				require.Positive(t, unmapped.Line)
				assert.True(t, strings.HasPrefix(content[unmapped.Line-1][unmapped.Column-1:], testCase.declared),
					"annotations of the fork place %s on its declaration in the edited .pk, not at %d:%d", testCase.declared, unmapped.Line, unmapped.Column)
			}
		})
	}

	assert.Empty(t, cached.VirtualModule.DeclarationMoves, "the cached snapshot records no moves")
}

func refreshFromContent(t *testing.T, h *virtualiserTestHarness, cached *IntrospectionSnapshot, content string) *IntrospectionSnapshot {
	t.Helper()
	reader := &mockFSReader{files: map[string][]byte{bodyRefreshPagePath: []byte(content)}}
	service := &AnnotatorService{fsReader: reader, resolver: h.resolver, virtualisationMemo: newVirtualisationMemo(16, 0)}
	fork, err := service.refreshMutableComponentData(t.Context(), reader, h.resolver, cached)
	require.NoError(t, err)
	require.NotSame(t, cached, fork)
	return fork
}

func declaredPosition(t *testing.T, printed []byte, owner, name string, occurrence int) annotator_dto.DeclarationPosition {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := goparser.ParseFile(fileSet, "virtual.go", printed, 0)
	require.NoError(t, err)
	var found []token.Pos
	for _, declaration := range file.Decls {
		found = append(found, declarationsNamed(declaration, owner, name)...)
	}
	require.Greater(t, len(found), occurrence, "the declaration is in the virtual file")
	position := fileSet.Position(found[occurrence])
	return annotator_dto.DeclarationPosition{Line: position.Line, Column: position.Column}
}

func declarationsNamed(declaration goast.Decl, owner, name string) []token.Pos {
	switch typed := declaration.(type) {
	case *goast.FuncDecl:
		receiver := ""
		if typed.Recv != nil && len(typed.Recv.List) > 0 {
			if identifier, ok := typed.Recv.List[0].Type.(*goast.Ident); ok {
				receiver = identifier.Name
			}
		}
		if receiver == owner && typed.Name.Name == name {
			return []token.Pos{typed.Name.Pos()}
		}
	case *goast.GenDecl:
		var found []token.Pos
		for _, spec := range typed.Specs {
			typeSpec, ok := spec.(*goast.TypeSpec)
			if !ok || typeSpec.Name.Name != owner {
				continue
			}
			structType, ok := typeSpec.Type.(*goast.StructType)
			if !ok {
				continue
			}
			for _, field := range structType.Fields.List {
				for _, fieldName := range field.Names {
					if fieldName.Name == name {
						found = append(found, fieldName.Pos())
					}
				}
			}
		}
		return found
	}
	return nil
}
