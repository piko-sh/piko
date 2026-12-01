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

package inspector_domain_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	surfaceTestSource = "package models\n" +
		"\n" +
		"import \"fmt\"\n" +
		"\n" +
		"type Item[T any] struct {\n" +
		"\tName  string `json:\"name\"`\n" +
		"\tValue T\n" +
		"}\n" +
		"\n" +
		"func (i Item[T]) Label() string {\n" +
		"\treturn \"item\"\n" +
		"}\n" +
		"\n" +
		"type Status int\n" +
		"\n" +
		"var Default = \"default\"\n" +
		"\n" +
		"func Pick[T any](values []T) T {\n" +
		"\treturn values[0]\n" +
		"}\n" +
		"\n" +
		"func Describe(count int) string {\n" +
		"\treturn fmt.Sprint(count)\n" +
		"}\n"
)

func surfaceOfSource(t *testing.T, moduleDir, source string) inspector_domain.PackageSurface {
	t.Helper()
	config := &packages.Config{
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedDeps | packages.NeedTypesInfo |
			packages.NeedSyntax | packages.NeedImports | packages.NeedModule,
		Dir:     moduleDir,
		Overlay: map[string][]byte{filepath.Join(moduleDir, "models", "models.go"): []byte(source)},
		Env:     append(os.Environ(), "GOWORK=off"),
		Tests:   false,
	}
	loadedPackages, err := packages.Load(config, "testmodule/models")
	require.NoError(t, err)
	require.Zero(t, packages.PrintErrors(loadedPackages))
	typeData, err := extractAndEncode(t.Context(), loadedPackages, "testmodule")
	require.NoError(t, err)
	pkg := typeData.Packages["testmodule/models"]
	require.NotNil(t, pkg)
	return inspector_domain.PackageSurfaceOf(pkg)
}

func TestPackageSurfaceOf_TracksWhatTemplatesObserve(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		old           string
		replacement   string
		surfaceChange bool
		layoutChange  bool
	}{
		{name: "body edit on one line", old: `return "item"`, replacement: `return "edited item"`},
		{name: "body edit adding lines after every declaration", old: "\treturn fmt.Sprint(count)\n", replacement: "\tcount++\n\tcount++\n\treturn fmt.Sprint(count)\n"},
		{name: "body edit moving later declarations", old: "\treturn \"item\"\n", replacement: "\tlabel := \"item\"\n\treturn label\n", layoutChange: true},
		{name: "field added", old: "\tValue T\n", replacement: "\tValue T\n\tCount int\n", surfaceChange: true, layoutChange: true},
		{name: "struct tag changed", old: "`json:\"name\"`", replacement: "`json:\"title\"`", surfaceChange: true},
		{name: "method added", old: "type Status int\n", replacement: "type Status int\n\nfunc (s Status) Next() Status { return s + 1 }\n", surfaceChange: true, layoutChange: true},
		{name: "method removed", old: "func (i Item[T]) Label() string {\n\treturn \"item\"\n}\n", replacement: "\n\n\n", surfaceChange: true},
		{name: "method signature changed", old: "func (i Item[T]) Label() string {", replacement: "func (i Item[T]) Label() int {\n\treturn 0\n}\n\nfunc (i Item[T]) unused() string {", surfaceChange: true},
		{name: "stringability via String added", old: "type Status int\n", replacement: "type Status int\n\nfunc (s Status) String() string { return \"status\" }\n", surfaceChange: true, layoutChange: true},
		{name: "function type parameter constraint changed", old: "func Pick[T any]", replacement: "func Pick[T comparable]", surfaceChange: true},
		{name: "generic type constraint changed, which the encoder does not carry", old: "type Item[T any] struct {", replacement: "type Item[T comparable] struct {"},
		{name: "function signature changed", old: "func Describe(count int) string {", replacement: "func Describe(count int64) string {", surfaceChange: true},
		{name: "variable type changed", old: `var Default = "default"`, replacement: `var Default = 1`, surfaceChange: true},
	}
	moduleDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(moduleDir, "go.mod"), []byte("module testmodule\n\ngo 1.22\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(moduleDir, "models"), 0o750))
	base := surfaceOfSource(t, moduleDir, surfaceTestSource)
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			require.Contains(t, surfaceTestSource, testCase.old)
			edited := surfaceOfSource(t, moduleDir, strings.Replace(surfaceTestSource, testCase.old, testCase.replacement, 1))

			assert.Equal(t, testCase.surfaceChange, base.Surface != edited.Surface, "surface digest")
			if !testCase.surfaceChange {
				assert.Equal(t, testCase.layoutChange, base.Layout != edited.Layout, "layout digest")
			}
		})
	}
}

func TestPackageSurfaceOf_SeparatesPositionsFromTheSurface(t *testing.T) {
	t.Parallel()

	pkg := &inspector_dto.Package{
		Path: "example.com/models",
		NamedTypes: map[string]*inspector_dto.Type{
			"Item": {Name: "Item", DefinitionLine: 3, Fields: []*inspector_dto.Field{{Name: "Name", TypeString: "string", DefinitionLine: 4}}},
		},
	}
	base := inspector_domain.PackageSurfaceOf(pkg)

	pkg.NamedTypes["Item"].Fields[0].DefinitionLine = 9
	moved := inspector_domain.PackageSurfaceOf(pkg)
	assert.Equal(t, base.Surface, moved.Surface)
	assert.NotEqual(t, base.Layout, moved.Layout)

	pkg.NamedTypes["Item"].Fields[0].RawTag = `prop:"name"`
	tagged := inspector_domain.PackageSurfaceOf(pkg)
	assert.NotEqual(t, moved.Surface, tagged.Surface)
	assert.Equal(t, moved.Layout, tagged.Layout)
}

func TestPackageSurfaceOf_NilAndEmptyCollectionsDigestAlike(t *testing.T) {
	t.Parallel()

	withNil := &inspector_dto.Package{Path: "example.com/models", NamedTypes: map[string]*inspector_dto.Type{"Item": {Name: "Item"}}}
	withEmpty := &inspector_dto.Package{
		Path:        "example.com/models",
		FileImports: map[string]map[string]string{},
		NamedTypes:  map[string]*inspector_dto.Type{"Item": {Name: "Item", Fields: []*inspector_dto.Field{}, Methods: []*inspector_dto.Method{}}},
		Funcs:       map[string]*inspector_dto.Function{},
		Variables:   map[string]*inspector_dto.Variable{},
	}

	assert.Equal(t, inspector_domain.PackageSurfaceOf(withNil), inspector_domain.PackageSurfaceOf(withEmpty))
	assert.Equal(t, inspector_domain.PackageSurfaceOf(nil), inspector_domain.PackageSurfaceOf(nil))
}

func TestPackageSurfaceOf_DigestsEveryEncodedKind(t *testing.T) {
	t.Parallel()

	supported := map[reflect.Kind]bool{
		reflect.Pointer: true, reflect.Struct: true, reflect.Slice: true, reflect.Map: true, reflect.String: true,
		reflect.Bool: true, reflect.Int: true, reflect.Int8: true, reflect.Int16: true, reflect.Int32: true, reflect.Int64: true,
		reflect.Uint: true, reflect.Uint8: true, reflect.Uint16: true, reflect.Uint32: true, reflect.Uint64: true,
	}
	visited := map[reflect.Type]bool{}
	var visit func(typ reflect.Type, path string)
	visit = func(typ reflect.Type, path string) {
		if visited[typ] {
			return
		}
		visited[typ] = true
		require.True(t, supported[typ.Kind()], "%s has kind %s, which the surface digest does not walk", path, typ.Kind())
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice:
			visit(typ.Elem(), path+"[]")
		case reflect.Map:
			require.Equal(t, reflect.String, typ.Key().Kind(), "%s must be keyed by strings", path)
			visit(typ.Elem(), path+"{}")
		case reflect.Struct:
			for field := range typ.Fields() {
				visit(field.Type, path+"."+field.Name)
			}
		}
	}
	visit(reflect.TypeFor[inspector_dto.Package](), "Package")
}
