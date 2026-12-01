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

package driven_code_emitter_go_literal

import (
	goast "go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/codegenreserved"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/safeconv"
)

func parseScriptComponent(t *testing.T, source string, startLine int) *annotator_dto.VirtualComponent {
	t.Helper()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "script.go", source, parser.AllErrors)
	require.NoError(t, err)

	return &annotator_dto.VirtualComponent{
		HashedName: "test",
		Source: &annotator_dto.ParsedComponent{
			SourcePath: "/test/pages/main.pk",
			Script: &annotator_dto.ParsedScript{
				AST:                 file,
				Fset:                fset,
				ScriptStartLocation: ast_domain.Location{Line: safeconv.IntToInt32(startLine)},
			},
		},
		RewrittenScriptAST: file,
	}
}

func newLocatingEmitter() *emitter {
	return &emitter{
		ctx:    NewEmitterContext(),
		config: EmitterConfig{BaseDir: "/test", CanonicalGoPackagePath: "test.com/pkg"},
	}
}

func TestCopyUserCode_AllowsNamesTheEmitterDoesNotGenerate(t *testing.T) {
	t.Parallel()

	const source = `package p

import "fmt"

func init() { fmt.Println("hi") }

func Render() {}

type Response struct{ Message string }

var staticNodeCount = 1
var tempVar = 2
var loopIter_ = 3

func (Response) BuildAST() {}
`

	component := parseScriptComponent(t, source, 1)
	fileAST := &goast.File{Decls: []goast.Decl{}}

	require.NoError(t, copyUserCode(t.Context(), fileAST, component, newLocatingEmitter()))
	assert.Len(t, fileAST.Decls, 7, "every non-import declaration is copied")
}

func TestBuildImportBlock_FacadeAliasedByScript(t *testing.T) {
	t.Parallel()

	component := parseScriptComponent(t, "package p\n\nimport pk \"piko.sh/piko\"\n", 3)
	result := createMinimalAnnotationResult("test")
	result.VirtualModule.ComponentsByHash["test"] = component

	em := newLocatingEmitter()
	em.registerEmitterImports()

	decl, err := em.buildImportBlock(result, component, fileASTUsing("pk", facadePackageName))
	require.NoError(t, err)
	require.NotNil(t, decl)

	specs := importSpecsForPath(decl, pikoFacadePackagePath)
	require.Len(t, specs, 2, "the script's alias and the emitter's own qualifier are both imported")

	var hasScriptAlias, hasFacadeQualifier bool
	for _, spec := range specs {
		switch importSpecName(spec) {
		case "pk":
			hasScriptAlias = true
		case "", facadePackageName:
			hasFacadeQualifier = true
		}
	}
	assert.True(t, hasScriptAlias, "the script keeps the alias its own code uses")
	assert.True(t, hasFacadeQualifier, "the emitter's references keep resolving")
}

func TestAssertCodegenConstraints(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		mainSource    string
		partialSource string
		wantName      string
	}{
		{
			name:       "main component declares a generated name",
			mainSource: "package p\n\nfunc BuildAST() {}\n",
			wantName:   "BuildAST",
		},
		{
			name:       "main component aliases a reserved qualifier",
			mainSource: "package p\n\nimport fmt \"example.com/other\"\n",
			wantName:   "fmt",
		},
		{
			name:          "invoked partial aliases a reserved qualifier",
			mainSource:    "package p\n",
			partialSource: "package q\n\nimport sort \"example.com/other\"\n",
			wantName:      "sort",
		},
		{
			name:          "invoked partial declarations stay in their own file",
			mainSource:    "package p\n",
			partialSource: "package q\n\nvar tempVar1 = 1\n",
		},
		{
			name:       "no collision",
			mainSource: "package p\n\nimport \"fmt\"\n\nvar tempVarTotal = fmt.Sprint(1)\n",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			component := parseScriptComponent(t, testCase.mainSource, 1)
			result := createMinimalAnnotationResult("test")
			result.VirtualModule.ComponentsByHash["test"] = component
			if testCase.partialSource != "" {
				partial := parseScriptComponent(t, testCase.partialSource, 1)
				partial.HashedName = "partial"
				result.VirtualModule.ComponentsByHash["partial"] = partial
				result.UniqueInvocations = []*annotator_dto.PartialInvocation{{PartialHashedName: "partial"}}
			}

			err := assertCodegenConstraints(result, component)

			if testCase.wantName == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errCodegenConstraintViolated)
			assert.Contains(t, err.Error(), testCase.wantName)
		})
	}
}

func TestEmitCodeRejectsAScriptCollisionAsAnInternalError(t *testing.T) {
	t.Parallel()

	component := parseScriptComponent(t, "package p\n\nfunc BuildAST() {}\n", 10)
	result := createMinimalAnnotationResult("test")
	result.VirtualModule.ComponentsByHash["test"] = component

	em := newLocatingEmitter()
	em.registerEmitterImports()

	code, diagnostics, err := emitThroughStage(t.Context(), t, em, result, generator_dto.GenerateRequest{
		HashedName:  "test",
		PackageName: "p",
		SourcePath:  "pages/main.pk",
	})

	require.ErrorIs(t, err, errCodegenConstraintViolated)
	assert.Nil(t, code)
	assert.Empty(t, diagnostics)
}

func TestEmitterImportAliasesFollowTheReservedList(t *testing.T) {
	t.Parallel()

	imports := codegenreserved.Imports()
	require.Len(t, emitterImportAliases, len(imports))
	for _, codegenImport := range imports {
		alias, ok := emitterImportAliases[codegenImport.Path]
		require.True(t, ok, codegenImport.Path)
		assert.Equal(t, codegenImport.Qualifier, resolvedQualifier(alias, codegenImport.Path))
	}
	assert.Equal(t, "", emitterImportAliases["fmt"])
	assert.Equal(t, runtimePackageName, emitterImportAliases[annotator_dto.CodegenRuntimePackagePath])
}
