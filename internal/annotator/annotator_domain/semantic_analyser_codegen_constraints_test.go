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
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/safeconv"
)

func codegenConstraintComponent(t *testing.T, source string, startLine int) *annotator_dto.VirtualComponent {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "script.go", source, parser.AllErrors)
	require.NoError(t, err)
	return &annotator_dto.VirtualComponent{
		HashedName: "pages_main",
		Source: &annotator_dto.ParsedComponent{
			SourcePath: "/project/pages/main.pk",
			Script: &annotator_dto.ParsedScript{
				AST:                 file,
				Fset:                fileSet,
				ScriptStartLocation: ast_domain.Location{Line: safeconv.IntToInt32(startLine)},
			},
		},
		RewrittenScriptAST: file,
	}
}

func TestAnalyseCodegenConstraints_ReportsEveryViolationAtItsPkLocation(t *testing.T) {
	t.Parallel()

	const source = `package main

import (
	fmt "strings"
)

var tempVar1 = fmt.ToUpper("x")

func BuildAST() {}
`

	diagnostics := analyseCodegenConstraints(codegenConstraintComponent(t, source, 20))

	require.Len(t, diagnostics, 3)
	for _, diagnostic := range diagnostics {
		assert.Equal(t, ast_domain.Error, diagnostic.Severity)
		assert.Equal(t, annotator_dto.CodeReservedGeneratedName, diagnostic.Code)
		assert.Equal(t, "/project/pages/main.pk", diagnostic.SourcePath)
	}

	assert.Equal(t, `Script import "strings" uses the name "fmt", which piko's generated code uses for "fmt". Give the import a different alias.`, diagnostics[0].Message)
	assert.Equal(t, "fmt", diagnostics[0].Expression)
	assert.Equal(t, ast_domain.Location{Line: 23, Column: 2}, diagnostics[0].Location)

	assert.Equal(t, `Script declares "tempVar1", which piko generates for this component. Rename the declaration.`, diagnostics[1].Message)
	assert.Equal(t, ast_domain.Location{Line: 26, Column: 5}, diagnostics[1].Location)

	assert.Contains(t, diagnostics[2].Message, `"BuildAST"`)
	assert.Equal(t, ast_domain.Location{Line: 28, Column: 6}, diagnostics[2].Location)
}

func TestAnalyseCodegenConstraints_AcceptsScriptsWithoutCollisions(t *testing.T) {
	t.Parallel()

	const source = `package main

import "fmt"

var tempVarTotal = fmt.Sprint(1)

func Render() {}
`

	assert.Empty(t, analyseCodegenConstraints(codegenConstraintComponent(t, source, 1)))
	assert.Empty(t, analyseCodegenConstraints(nil))
	assert.Empty(t, analyseCodegenConstraints(&annotator_dto.VirtualComponent{Source: &annotator_dto.ParsedComponent{}}))
}

func TestAnalyseCodegenConstraints_FallsBackToTheScriptStartWithoutPositions(t *testing.T) {
	t.Parallel()

	component := codegenConstraintComponent(t, "package main\n\nfunc BuildAST() {}\n", 7)
	component.Source.Script.Fset = nil

	diagnostics := analyseCodegenConstraints(component)

	require.Len(t, diagnostics, 1)
	assert.Equal(t, ast_domain.Location{Line: 7, Column: 1}, diagnostics[0].Location)
}

func TestAnalyseCodegenConstraints_ReportsDeclarationsShadowingGeneratedImports(t *testing.T) {
	t.Parallel()

	const source = `package main

var sort = 1

func html() {}
`

	diagnostics := analyseCodegenConstraints(codegenConstraintComponent(t, source, 10))

	require.Len(t, diagnostics, 2)
	assert.Equal(t, annotator_dto.CodeReservedGeneratedName, diagnostics[0].Code)
	assert.Equal(t, `Script declares "sort", which piko's generated code uses as the import name for "sort". Rename the declaration.`, diagnostics[0].Message)
	assert.Equal(t, "sort", diagnostics[0].Expression)
	assert.Equal(t, ast_domain.Location{Line: 12, Column: 5}, diagnostics[0].Location)
	assert.Equal(t, "html", diagnostics[1].Expression)
	assert.Equal(t, ast_domain.Location{Line: 14, Column: 6}, diagnostics[1].Location)
}
