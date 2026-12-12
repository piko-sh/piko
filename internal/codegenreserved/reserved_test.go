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

package codegenreserved

import (
	"fmt"
	goast "go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

func TestIsCodegenReservedDeclName(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "build function", input: "BuildAST", want: true},
		{name: "direct render function", input: "RenderDirect", want: true},
		{name: "custom tags", input: "customTags", want: true},
		{name: "html body function", input: "pikoDirectBody", want: true},
		{name: "html body state", input: "pikoBodyState", want: true},
		{name: "html body state pool", input: "pikoBodyStatePool", want: true},
		{name: "html body state receiver", input: "_pikoState", want: true},
		{name: "stream local buf", input: "_pikoBuf", want: true},
		{name: "stream emit context", input: "_pikoEC", want: true},
		{name: "svg symbols table", input: "_pikoSvgSymbols", want: true},
		{name: "svg catalogue qualifier", input: "svgcatalogue", want: true},
		{name: "counted cold svg miss", input: "_pikoColdSVGMiss1", want: true},
		{name: "counted cold hole", input: "_pikoColdHole2", want: true},
		{name: "user variable b allowed", input: "b", want: false},
		{name: "user variable ec allowed", input: "ec", want: false},
		{name: "counted fetcher", input: "fetchCollection12", want: true},
		{name: "counted temp var", input: "tempVar1", want: true},
		{name: "counted static node", input: "staticNode_9", want: true},
		{name: "counted static attributes", input: "staticAttrs_2", want: true},
		{name: "counted loop iterable", input: "loopIter_4", want: true},
		{name: "prefix without a count", input: "tempVar", want: false},
		{name: "prefix with a name", input: "tempVarTotal", want: false},
		{name: "unrelated name", input: "Render", want: false},
		{name: "init function", input: "init", want: false},
		{name: "empty", input: "", want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, isCodegenReservedDeclName(testCase.input))
		})
	}
}

func TestFindViolations_Declarations(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		source   string
		wantName string
	}{
		{name: "generated build function", source: "package p\n\nfunc BuildAST() {}\n", wantName: "BuildAST"},
		{name: "generated custom tags variable", source: "package p\n\nvar customTags = []string{\"x\"}\n", wantName: "customTags"},
		{name: "hoisted static node variable", source: "package p\n\nvar staticNode_1 = 1\n", wantName: "staticNode_1"},
		{name: "hoisted static attribute type", source: "package p\n\ntype staticAttrs_2 struct{}\n", wantName: "staticAttrs_2"},
		{name: "collection fetcher function", source: "package p\n\nfunc fetchCollection1() {}\n", wantName: "fetchCollection1"},
		{name: "temporary constant", source: "package p\n\nconst tempVar3 = 3\n", wantName: "tempVar3"},
		{name: "loop iterable in a multi-name spec", source: "package p\n\nvar loopIter_4, other = 1, 2\n", wantName: "loopIter_4"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			violations := FindViolations(parseScript(t, testCase.source))

			require.Len(t, violations, 1)
			assert.Equal(t, testCase.wantName, violations[0].Name)
			assert.Empty(t, violations[0].ImportPath)
			assert.Empty(t, violations[0].ReservedPath)
			assert.NotNil(t, violations[0].Node)
		})
	}
}

func TestFindViolations_AllowsNamesGeneratedCodeDoesNotDeclare(t *testing.T) {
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

	assert.Empty(t, FindViolations(parseScript(t, source)))
	assert.Empty(t, FindViolations(nil))
}

func TestFindViolations_Imports(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		source           string
		wantQualifier    string
		wantImportPath   string
		wantReservedPath string
	}{
		{
			name:             "aliased over a standard library import",
			source:           "package p\n\nimport fmt \"example.com/other\"\n",
			wantQualifier:    "fmt",
			wantImportPath:   "example.com/other",
			wantReservedPath: "fmt",
		},
		{
			name:             "package name matching a piko helper",
			source:           "package p\n\nimport \"example.com/x/safeconv\"\n",
			wantQualifier:    "safeconv",
			wantImportPath:   "example.com/x/safeconv",
			wantReservedPath: "piko.sh/safeconv",
		},
		{
			name:             "aliased over the piko facade",
			source:           "package p\n\nimport piko \"example.com/x/piko\"\n",
			wantQualifier:    "piko",
			wantImportPath:   "example.com/x/piko",
			wantReservedPath: annotator_dto.CodegenFacadePackagePath,
		},
		{
			name:             "aliased over the runtime",
			source:           "package p\n\nimport pikoruntime \"example.com/x/runtime\"\n",
			wantQualifier:    annotator_dto.CodegenRuntimeQualifier,
			wantImportPath:   "example.com/x/runtime",
			wantReservedPath: annotator_dto.CodegenRuntimePackagePath,
		},
		{
			name:             "aliased over slices",
			source:           "package p\n\nimport slices \"example.com/x/slices\"\n",
			wantQualifier:    "slices",
			wantImportPath:   "example.com/x/slices",
			wantReservedPath: "slices",
		},
		{
			name:             "aliased over strings",
			source:           "package p\n\nimport strings \"example.com/x/strings\"\n",
			wantQualifier:    "strings",
			wantImportPath:   "example.com/x/strings",
			wantReservedPath: "strings",
		},
		{
			name:             "aliased over svgcatalogue",
			source:           "package p\n\nimport svgcatalogue \"example.com/x/svgcatalogue\"\n",
			wantQualifier:    "svgcatalogue",
			wantImportPath:   "example.com/x/svgcatalogue",
			wantReservedPath: "dist/svgcatalogue",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			violations := FindViolations(parseScript(t, testCase.source))

			require.Len(t, violations, 1)
			assert.Equal(t, testCase.wantQualifier, violations[0].Name)
			assert.Equal(t, testCase.wantImportPath, violations[0].ImportPath)
			assert.Equal(t, testCase.wantReservedPath, violations[0].ReservedPath)
		})
	}
}

func TestFindViolations_AllowsImportsThatResolveToTheReservedPackage(t *testing.T) {
	t.Parallel()

	sources := []string{
		"package p\n\nimport \"fmt\"\n",
		"package p\n\nimport \"slices\"\n",
		"package p\n\nimport \"strings\"\n",
		"package p\n\nimport \"example.com/app/dist/svgcatalogue\"\n",
		"package p\n\nimport piko \"piko.sh/piko\"\n",
		"package p\n\nimport helper \"example.com/x/helper\"\n",
		"package p\n\nimport pk \"piko.sh/piko\"\n",
	}
	for _, source := range sources {
		assert.Empty(t, FindViolations(parseScript(t, source)), source)
	}
}

func TestFindViolations_ReportsImportsBeforeDeclarations(t *testing.T) {
	t.Parallel()

	const source = `package p

import fmt "strings"

var tempVar1 = fmt.ToUpper("x")

func BuildAST() {}
`

	violations := FindViolations(parseScript(t, source))

	require.Len(t, violations, 3)
	assert.Equal(t, "fmt", violations[0].Name)
	assert.Equal(t, "tempVar1", violations[1].Name)
	assert.Equal(t, "BuildAST", violations[2].Name)
}

func TestFindViolations_DeclarationsShadowingGeneratedImports(t *testing.T) {
	t.Parallel()

	for _, codegenImport := range Imports() {
		for _, form := range []string{"var %s = 1", "const %s = 1", "type %s struct{}", "func %s() {}"} {
			declaration := fmt.Sprintf(form, codegenImport.Qualifier)
			t.Run(declaration, func(t *testing.T) {
				t.Parallel()

				violations := FindViolations(parseScript(t, "package p\n\n"+declaration+"\n"))

				require.Len(t, violations, 1)
				assert.Equal(t, codegenImport.Qualifier, violations[0].Name)
				assert.Empty(t, violations[0].ImportPath)
				assert.Equal(t, codegenImport.Path, violations[0].ReservedPath)
				assert.NotNil(t, violations[0].Node)
			})
		}
	}
}

func TestFindViolations_UnquotesRawStringImportPaths(t *testing.T) {
	t.Parallel()

	assert.Empty(t, FindViolations(parseScript(t, "package p\n\nimport fmt `fmt`\n")))

	violations := FindViolations(parseScript(t, "package p\n\nimport fmt `example.com/other`\n"))
	require.Len(t, violations, 1)
	assert.Equal(t, "example.com/other", violations[0].ImportPath)
}

func TestImports_QualifiersAreUniqueAndReturnedAsACopy(t *testing.T) {
	t.Parallel()

	imports := Imports()
	seen := map[string]bool{}
	for _, codegenImport := range imports {
		require.False(t, seen[codegenImport.Qualifier], codegenImport.Qualifier)
		seen[codegenImport.Qualifier] = true
		path, reserved := codegenReservedQualifierPath(codegenImport.Qualifier)
		require.True(t, reserved)
		assert.Equal(t, codegenImport.Path, path)
	}

	imports[0].Qualifier = "changed"
	assert.NotEqual(t, "changed", Imports()[0].Qualifier)
}

func parseScript(t *testing.T, source string) *goast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "script.go", source, parser.AllErrors)
	require.NoError(t, err)
	return file
}
