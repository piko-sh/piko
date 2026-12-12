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

package interp_piko_symbols

import (
	"bufio"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/wdk/binder"
)

func TestProviderExportsContainsExpectedPackages(t *testing.T) {
	t.Parallel()

	provider := NewProvider()
	exports := provider.Exports()

	expectedPackages := []string{
		"piko.sh/piko",
		"piko.sh/piko/wdk/binder",
		"piko.sh/piko/wdk/logger",
		"piko.sh/piko/wdk/runtime",
	}

	for _, pkg := range expectedPackages {
		_, ok := exports[pkg]
		require.True(t, ok, "expected package %q in exports", pkg)
	}
}

func TestProviderExportsContainsKeySymbols(t *testing.T) {
	t.Parallel()

	provider := NewProvider()
	exports := provider.Exports()

	tests := []struct {
		pkg  string
		name string
	}{

		{pkg: "piko.sh/piko/wdk/runtime", name: "GetArena"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "PutArena"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "GetDirectWriter"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "EvaluateTruthiness"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "ValueToString"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "AppendDiagnostic"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "BuildClassBytes4Arena"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "EncodeActionPayloadBytes0Arena"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "RegisterASTFunc"},

		{pkg: "piko.sh/piko/wdk/runtime", name: "TemplateAST"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "TemplateNode"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "DirectWriter"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "HTMLAttribute"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "RenderArena"},

		{pkg: "piko.sh/piko/wdk/runtime", name: "NodeElement"},
		{pkg: "piko.sh/piko/wdk/runtime", name: "NodeText"},

		{pkg: "piko.sh/piko/wdk/binder", name: "Bind"},
		{pkg: "piko.sh/piko/wdk/binder", name: "BindMap"},
		{pkg: "piko.sh/piko/wdk/binder", name: "IgnoreUnknownKeys"},

		{pkg: "piko.sh/piko/wdk/logger", name: "GetLogger"},
		{pkg: "piko.sh/piko/wdk/logger", name: "String"},
		{pkg: "piko.sh/piko/wdk/logger", name: "Error"},

		{pkg: "piko.sh/piko", name: "NotFound"},
		{pkg: "piko.sh/piko", name: "RegisterActions"},
	}

	for _, tt := range tests {
		t.Run(tt.pkg+"."+tt.name, func(t *testing.T) {
			t.Parallel()

			packageSymbols, ok := exports[tt.pkg]
			require.True(t, ok, "package %q not found", tt.pkg)

			value, ok := packageSymbols[tt.name]
			require.True(t, ok, "%s.%s not found", tt.pkg, tt.name)
			require.True(t, value.IsValid(), "%s.%s is invalid", tt.pkg, tt.name)
		})
	}
}

func TestProviderFunctionsAreCallable(t *testing.T) {
	t.Parallel()

	provider := NewProvider()
	exports := provider.Exports()

	truthiness := exports["piko.sh/piko/wdk/runtime"]["EvaluateTruthiness"]
	require.Equal(t, reflect.Func, truthiness.Kind())

	result := truthiness.Call([]reflect.Value{reflect.ValueOf("hello")})
	require.Len(t, result, 1)
	require.True(t, result[0].Bool())

	result = truthiness.Call([]reflect.Value{reflect.ValueOf("")})
	require.Len(t, result, 1)
	require.False(t, result[0].Bool())
}

func TestProviderImplementsInterface(t *testing.T) {
	t.Parallel()

	provider := NewProvider()
	require.NotNil(t, provider.Exports())
}

func TestBinderSizeSentinelIsAvailableToInterpretedGo(t *testing.T) {
	const path = "piko.sh/piko/wdk/binder"
	const name = "ErrBindJSONTooLarge"
	value := NewProvider().Exports()[path][name]
	require.True(t, value.IsValid(), "missing runtime binding")
	require.Same(t, binder.ErrBindJSONTooLarge, value.Interface())

	if runtime.GOOS != "js" || runtime.GOARCH != "wasm" {
		typePackages := TypesPackages()
		require.NoError(t, TypesPackagesLoadError())
		require.NotNil(t, typePackages[path])
		require.NotNil(t, typePackages[path].Scope().Lookup(name), "missing compile-time type")
	}
}

func TestRenderedMathsTypesAvailableToInterpreter(t *testing.T) {
	const path = "piko.sh/piko/wdk/maths"
	symbols := NewProvider().Exports()[path]
	checkTypes := runtime.GOOS != "js" || runtime.GOARCH != "wasm"
	var all map[string]*types.Package
	if checkTypes {
		all = TypesPackages()
		require.NoError(t, TypesPackagesLoadError())
		require.NotNil(t, all[path])
	}
	for _, name := range []string{"Decimal", "BigInt", "NewDecimalFromString", "NewBigIntFromString"} {
		require.True(t, symbols[name].IsValid(), name)
		if checkTypes {
			require.NotNil(t, all[path].Scope().Lookup(name), name)
		}
	}
}

func TestRuntimeSymbolsCoverGeneratedCodeSurface(t *testing.T) {
	names := generatedCodeSurfaceNames(t)
	require.NotEmpty(t, names)
	assertRuntimeNamesAvailable(t, names)
}

func TestRuntimeSymbolsCoverEveryExportedRuntimeName(t *testing.T) {
	if runtime.GOOS == "js" && runtime.GOARCH == "wasm" {
		t.Skip("the runtime sources are not readable from the wasm test host")
	}
	names := exportedRuntimeNames(t)
	require.NotEmpty(t, names)
	assertRuntimeNamesAvailable(t, names)
}

func assertRuntimeNamesAvailable(t *testing.T, names []string) {
	t.Helper()
	const path = "piko.sh/piko/wdk/runtime"
	symbols := NewProvider().Exports()[path]
	require.NotNil(t, symbols)
	checkTypes := runtime.GOOS != "js" || runtime.GOARCH != "wasm"
	var scope *types.Scope
	if checkTypes {
		typePackages := TypesPackages()
		require.NoError(t, TypesPackagesLoadError())
		require.NotNil(t, typePackages[path])
		scope = typePackages[path].Scope()
	}
	for _, name := range names {
		assert.True(t, symbols[name].IsValid(), "runtime symbol %s is missing; run make generate-interp-piko-symbols", name)
		if checkTypes {
			assert.NotNil(t, scope.Lookup(name), "runtime type data for %s is missing; run make generate-interp-piko-symbols", name)
		}
	}
}

func generatedCodeSurfaceNames(t *testing.T) []string {
	t.Helper()
	file, err := os.Open(filepath.Join("..", "..", "runtime", "testdata", "generated_code_surface.golden"))
	require.NoError(t, err)
	defer func() { require.NoError(t, file.Close()) }()

	var names []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		keyword, rest, found := strings.Cut(scanner.Text(), " ")
		if !found {
			continue
		}
		switch keyword {
		case "var", "func", "const", "type":
			if end := strings.IndexAny(rest, " ([="); end >= 0 {
				rest = rest[:end]
			}
			names = append(names, rest)
		}
	}
	require.NoError(t, scanner.Err())
	return names
}

func exportedRuntimeNames(t *testing.T) []string {
	t.Helper()
	directory := filepath.Join("..", "..", "runtime")
	buildPackage, err := build.ImportDir(directory, 0)
	require.NoError(t, err)

	fileSet := token.NewFileSet()
	var names []string
	for _, fileName := range buildPackage.GoFiles {
		parsed, parseErr := parser.ParseFile(fileSet, filepath.Join(directory, fileName), nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr)
		names = append(names, exportedDeclarationNames(parsed)...)
	}
	return names
}

func exportedDeclarationNames(file *ast.File) []string {
	var names []string
	for _, declaration := range file.Decls {
		switch typed := declaration.(type) {
		case *ast.FuncDecl:
			if typed.Recv == nil && typed.Type.TypeParams == nil && typed.Name.IsExported() {
				names = append(names, typed.Name.Name)
			}
		case *ast.GenDecl:
			names = append(names, exportedSpecNames(typed.Specs)...)
		}
	}
	return names
}

func exportedSpecNames(specs []ast.Spec) []string {
	var names []string
	for _, spec := range specs {
		switch typed := spec.(type) {
		case *ast.TypeSpec:
			if typed.Name.IsExported() {
				names = append(names, typed.Name.Name)
			}
		case *ast.ValueSpec:
			for _, identifier := range typed.Names {
				if identifier.IsExported() {
					names = append(names, identifier.Name)
				}
			}
		}
	}
	return names
}
