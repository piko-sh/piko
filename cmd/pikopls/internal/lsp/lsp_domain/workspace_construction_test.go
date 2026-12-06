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
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkspace_ConstructedOnlyByNewWorkspace(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, paths)

	fileSet := token.NewFileSet()
	var literals []string
	for _, path := range paths {
		file, parseErr := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr, path)
		literals = append(literals, workspaceLiteralsOutsideConstructor(fileSet, file)...)
	}

	require.Empty(t, literals, "a workspace literal can leave its maps nil; construct it with newWorkspace or newTestWorkspace")
}

func TestNewTestWorkspace_InitialisesEveryMap(t *testing.T) {
	ws := newTestWorkspace(func(testWorkspace *workspace) {
		testWorkspace.client = &mockClient{}
	})

	require.NotNil(t, ws.documents)
	require.NotNil(t, ws.cancelFuncs)
	require.NotNil(t, ws.analysisDone)
	require.NotNil(t, ws.versions)
	require.NotNil(t, ws.committedVersion)
	require.NotNil(t, ws.requestedGeneration)
	require.NotNil(t, ws.inFlight)
	require.NotNil(t, ws.scheduledEdits)
	require.NotNil(t, ws.analysedContents)
	require.NotNil(t, ws.lastEditAt)
	require.NotNil(t, ws.actionProviders)
	require.NotNil(t, ws.modules)
	require.NotNil(t, ws.docCache)
}

func workspaceLiteralsOutsideConstructor(fileSet *token.FileSet, file *ast.File) []string {
	var literals []string
	for _, declaration := range file.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if isFunction && function.Recv == nil && function.Name.Name == "newWorkspace" {
			continue
		}
		for node := range ast.Preorder(declaration) {
			literal, isLiteral := node.(*ast.CompositeLit)
			if !isLiteral {
				continue
			}
			if identifier, isIdentifier := literal.Type.(*ast.Ident); isIdentifier && identifier.Name == "workspace" {
				literals = append(literals, fileSet.Position(literal.Pos()).String())
			}
		}
	}
	return literals
}
