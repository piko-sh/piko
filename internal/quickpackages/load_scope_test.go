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

package quickpackages

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

const (
	scopeModule = "example.com/scope"
	scopeAPI    = scopeModule + "/api"
	scopeLib    = "example.com/scopelib"
)

func scopeFiles() map[string]string {
	return map[string]string{
		"go.mod": "module " + scopeModule + "\n\ngo 1.22\n",
		"api/api.go": `package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

type Handler struct {
	http.Server
	Client  *http.Client
	Decoder *json.Decoder
	mu      sync.Mutex
	Tags    map[string][]string ` + "`json:\"tags\"`" + `
}

type Store[K comparable, V any] struct {
	Items map[K]V
	Next  *Store[K, V]
}

type Reader interface {
	io.Reader
	Close(ctx context.Context) error
}

func (h *Handler) Serve(ctx context.Context, request *http.Request) (*http.Response, error) {
	return nil, ctx.Err()
}

func New() *Handler {
	return &Handler{}
}
`,
	}
}

func scopeLoad(t *testing.T, root string, scope LoadScope) ([]*packages.Package, LoadStats) {
	t.Helper()
	roots, stats, err := LoadWithStats(t.Context(), moduleConfig(root, nil), LoadOptions{AcquireTypeCheckSlot: nil, RecordDefinitionsOnly: false, Scope: scope}, "./...")
	require.NoError(t, err)
	return roots, stats
}

func reachableNamed(roots []*packages.Package) map[string]*types.TypeName {
	found := map[string]*types.TypeName{}
	seen := map[types.Type]bool{}
	var visit func(typ types.Type)
	visitSignature := func(signature *types.Signature) {
		for variable := range signature.Params().Variables() {
			visit(variable.Type())
		}
		for variable := range signature.Results().Variables() {
			visit(variable.Type())
		}
	}
	visit = func(typ types.Type) {
		if typ == nil || seen[typ] {
			return
		}
		seen[typ] = true
		switch value := typ.(type) {
		case *types.Alias:
			visit(types.Unalias(value))
		case *types.Named:
			origin := value.Origin()
			if origin.Obj().Pkg() != nil {
				found[origin.Obj().Pkg().Path()+"."+origin.Obj().Name()] = origin.Obj()
			}
			for argument := range value.TypeArgs().Types() {
				visit(argument)
			}
			for parameter := range origin.TypeParams().TypeParams() {
				visit(parameter.Constraint())
			}
			visit(origin.Underlying())
			for method := range origin.Methods() {
				visitSignature(method.Signature())
			}
		case *types.Pointer:
			visit(value.Elem())
		case *types.Slice:
			visit(value.Elem())
		case *types.Array:
			visit(value.Elem())
		case *types.Chan:
			visit(value.Elem())
		case *types.Map:
			visit(value.Key())
			visit(value.Elem())
		case *types.Signature:
			visitSignature(value)
		case *types.Struct:
			for field := range value.Fields() {
				visit(field.Type())
			}
		case *types.Interface:
			for method := range value.Methods() {
				visitSignature(method.Signature())
			}
			for embedded := range value.EmbeddedTypes() {
				visit(embedded)
			}
		case *types.TypeParam:
			visit(value.Constraint())
		}
	}
	for _, root := range roots {
		scope := root.Types.Scope()
		for _, name := range scope.Names() {
			visit(scope.Lookup(name).Type())
		}
	}
	return found
}

func describeNamed(position func(types.Object) string, object *types.TypeName, interfaces []*types.TypeName) []string {
	qualifier := func(pkg *types.Package) string { return pkg.Path() }
	named, ok := object.Type().(*types.Named)
	lines := []string{types.ObjectString(object, qualifier) + " at " + position(object)}
	if !ok {
		return lines
	}
	lines = append(lines, "underlying "+types.TypeString(named.Underlying(), qualifier))
	for parameter := range named.TypeParams().TypeParams() {
		lines = append(lines, "type parameter "+parameter.Obj().Name()+" "+types.TypeString(parameter.Constraint(), qualifier))
	}
	if structure, isStruct := named.Underlying().(*types.Struct); isStruct {
		for index := range structure.NumFields() {
			field := structure.Field(index)
			lines = append(lines, fmt.Sprintf("field %s %s embedded=%t tag=%q at %s", field.Name(), types.TypeString(field.Type(), qualifier), field.Embedded(), structure.Tag(index), position(field)))
		}
	}
	for _, receiver := range []types.Type{named, types.NewPointer(named)} {
		methodSet := types.NewMethodSet(receiver)
		for selection := range methodSet.Methods() {
			lines = append(lines, fmt.Sprintf("method set %s: %s index=%v at %s", types.TypeString(receiver, qualifier), types.ObjectString(selection.Obj(), qualifier), selection.Index(), position(selection.Obj())))
		}
		for _, candidate := range interfaces {
			iface, isInterface := candidate.Type().Underlying().(*types.Interface)
			if isInterface && named.TypeParams().Len() == 0 && types.Implements(receiver, iface) {
				lines = append(lines, "implements "+candidate.Pkg().Path()+"."+candidate.Name()+" with "+types.TypeString(receiver, qualifier))
			}
		}
	}
	return lines
}

func describeReachable(roots []*packages.Package) []string {
	reachable := reachableNamed(roots)
	var interfaces []*types.TypeName
	for _, object := range reachable {
		if _, ok := object.Type().Underlying().(*types.Interface); ok && object.Type().(*types.Named).TypeParams().Len() == 0 {
			interfaces = append(interfaces, object)
		}
	}
	slices.SortFunc(interfaces, func(a, b *types.TypeName) int {
		return cmp.Compare(a.Pkg().Path()+a.Name(), b.Pkg().Path()+b.Name())
	})
	position := func(object types.Object) string {
		resolved := roots[0].Fset.Position(object.Pos())
		return fmt.Sprintf("%s:%d", filepath.Base(resolved.Filename), resolved.Line)
	}
	var lines []string
	for _, object := range reachable {
		lines = append(lines, describeNamed(position, object, interfaces)...)
	}
	slices.Sort(lines)
	return lines
}

func packageClosure(roots []*packages.Package) map[string]*packages.Package {
	closure := map[string]*packages.Package{}
	packages.Visit(roots, nil, func(pkg *packages.Package) {
		closure[pkg.PkgPath] = pkg
	})
	return closure
}

func TestDirectImportsLoadDecodesOnlyWhatTheRootsImport(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	direct, directStats := scopeLoad(t, root, LoadScopeDirectImports)
	_, fullStats := scopeLoad(t, root, LoadScopeFullClosure)

	assert.Equal(t, 5, directStats.ExportDecodes)
	assert.Equal(t, 1, directStats.PackagesTypeChecked)
	assert.Equal(t, fullStats.PackagesListed, directStats.PackagesListed)
	assert.Positive(t, directStats.PackagesSkipped)
	assert.LessOrEqual(t, directStats.ExportDecodes+directStats.PackagesTypeChecked+directStats.PackagesSkipped, directStats.PackagesListed)
	assert.Greater(t, fullStats.ExportDecodes, 10*directStats.ExportDecodes)
	assert.Zero(t, fullStats.PackagesSkipped)

	closure := packageClosure(direct)
	for _, path := range []string{"context", "encoding/json", "io", "net/http", "sync"} {
		require.Contains(t, closure, path)
		assert.True(t, closure[path].Types.Complete(), path)
		assert.False(t, IsPartial(closure[path]), path)
	}
	for _, path := range []string{"net/url", "crypto/tls", "net/textproto"} {
		require.Contains(t, closure, path)
		assert.True(t, IsPartial(closure[path]), path)
	}
}

func TestDirectImportsLoadMatchesFullClosureForReachableTypes(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	direct, _ := scopeLoad(t, root, LoadScopeDirectImports)
	full, _ := scopeLoad(t, root, LoadScopeFullClosure)

	directLines := describeReachable(direct)
	assert.Greater(t, len(directLines), 200)
	assert.Equal(t, describeReachable(full), directLines)
	assert.Equal(t, describeRoots(full), describeRoots(direct))
}

func TestCompletePackagesMatchesTheFullClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	direct, _ := scopeLoad(t, root, LoadScopeDirectImports)
	full, _ := scopeLoad(t, root, LoadScopeFullClosure)
	directClosure := packageClosure(direct)
	fullClosure := packageClosure(full)

	var partial []*packages.Package
	for _, pkg := range directClosure {
		if IsPartial(pkg) {
			partial = append(partial, pkg)
		}
	}
	require.NotEmpty(t, partial)
	partialBefore := map[string]int{}
	for _, pkg := range partial {
		partialBefore[pkg.PkgPath] = len(pkg.Types.Scope().Names())
	}

	completed, stats, err := CompletePackages(t.Context(), CompleteRequest{Packages: partial, Load: LoadOptions{}})
	require.NoError(t, err)
	assert.Equal(t, len(partial), stats.ExportDecodes)
	for _, pkg := range partial {
		private := completed[pkg.PkgPath]
		require.NotNil(t, private, pkg.PkgPath)
		assert.True(t, private.Types.Complete(), pkg.PkgPath)
		assert.NotSame(t, pkg.Types, private.Types)
		assert.NotSame(t, pkg.Fset, private.Fset)
		assert.Equal(t, describeScope(fullClosure[pkg.PkgPath]), describeScope(private), pkg.PkgPath)
		assert.Len(t, pkg.Types.Scope().Names(), partialBefore[pkg.PkgPath], "completion must not touch the load's universe")
		assert.False(t, pkg.Types.Complete())
	}
}

func describeScope(pkg *packages.Package) []string {
	qualifier := func(other *types.Package) string { return other.Path() }
	scope := pkg.Types.Scope()
	lines := make([]string, 0, len(scope.Names()))
	for _, name := range scope.Names() {
		object := scope.Lookup(name)
		position := pkg.Fset.Position(object.Pos())
		lines = append(lines, fmt.Sprintf("%s at %s:%d", types.ObjectString(object, qualifier), filepath.Base(position.Filename), position.Line))
	}
	return lines
}

func TestCompletePackagesStopsWithTheContext(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	direct, _ := scopeLoad(t, root, LoadScopeDirectImports)
	var partial []*packages.Package
	for _, pkg := range packageClosure(direct) {
		if IsPartial(pkg) {
			partial = append(partial, pkg)
		}
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stopped by the test")
	cancel(cause)
	_, _, err := CompletePackages(ctx, CompleteRequest{Packages: partial, Load: LoadOptions{}})
	require.ErrorIs(t, err, cause)
}

func TestSessionRootNewlyImportingAPartialPackageRebuildsComplete(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	overlay := moduleOverlay(t, root)
	session, seeded, _ := seedSession(t, root, overlay, SessionOptions{})
	require.True(t, IsPartial(packageClosure(seeded)["net/url"]))

	apiPath := filepath.Join(root, "api", "api.go")
	edited := editedOverlay(overlay, apiPath, strings.Replace(scopeFiles()["api/api.go"], "\t\"sync\"\n", "\t\"net/url\"\n\t\"sync\"\n", 1)+
		"\nfunc Address(raw string) (*url.URL, error) {\n\treturn url.Parse(raw)\n}\n")
	reseeded, result := reload(t, session, edited)
	assert.True(t, result.Rebuilt, "a root newly importing a partial package rebuilds the graph")
	assert.Zero(t, result.Stats.GoListInvocations, "net/url was already listed")
	api := rootByPath(reseeded, scopeAPI)
	require.NotNil(t, api)
	assert.Empty(t, api.Errors)
	closure := packageClosure(reseeded)
	assert.True(t, closure["net/url"].Types.Complete())
	assert.False(t, IsPartial(closure["net/url"]))
	assert.Equal(t, describeRoots(freshScopeRoots(t, root, edited, LoadScopeFullClosure)), describeRoots(reseeded))
}

func freshScopeRoots(t *testing.T, root string, overlay map[string][]byte, scope LoadScope) []*packages.Package {
	t.Helper()
	roots, _, err := LoadWithStats(t.Context(), moduleConfig(root, overlay), LoadOptions{AcquireTypeCheckSlot: nil, RecordDefinitionsOnly: false, Scope: scope}, "./...")
	require.NoError(t, err)
	return roots
}

func TestSessionReloadWithAChangedDirectImport(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	overlay := moduleOverlay(t, root)
	session, seeded, _ := seedSession(t, root, overlay, SessionOptions{})
	require.True(t, packageClosure(seeded)["encoding/json"].Types.Complete())

	apiPath := filepath.Join(root, "api", "api.go")
	swapped := strings.Replace(scopeFiles()["api/api.go"], "\"encoding/json\"", "\"encoding/xml\"", 1)
	swapped = strings.Replace(swapped, "*json.Decoder", "*xml.Decoder", 1)
	edited := editedOverlay(overlay, apiPath, swapped)
	rebuilt, rebuild := reload(t, session, edited)
	assert.True(t, rebuild.Rebuilt)
	assert.Equal(t, 1, rebuild.Stats.GoListInvocations, "encoding/xml is listed on its own")
	assert.Equal(t, describeRoots(freshScopeRoots(t, root, edited, LoadScopeFullClosure)), describeRoots(rebuilt))

	reseededSession, reseeded, stats := seedSession(t, root, edited, SessionOptions{})
	closure := packageClosure(reseeded)
	assert.True(t, closure["encoding/xml"].Types.Complete())
	if previous, ok := closure["encoding/json"]; ok {
		assert.True(t, IsPartial(previous))
	}
	assert.Equal(t, 5, stats.ExportDecodes)
	assert.Equal(t, describeRoots(freshScopeRoots(t, root, edited, LoadScopeFullClosure)), describeRoots(reseeded))

	bodyEdit := editedOverlay(edited, apiPath, strings.Replace(swapped, "return &Handler{}", "return &Handler{Tags: nil}", 1))
	reloaded, result := reload(t, reseededSession, bodyEdit)
	assert.Equal(t, []string{scopeAPI}, result.Rechecked)
	assert.Zero(t, result.Stats.ExportDecodes)
	assert.Equal(t, describeRoots(freshScopeRoots(t, root, bodyEdit, LoadScopeFullClosure)), describeRoots(reloaded))
}

func scopeDependencyFiles(extra string) map[string]string {
	return map[string]string{
		"go.mod": "module " + scopeLib + "\n\ngo 1.22\n",
		"lib.go": "package scopelib\n\nimport \"net/http\"\n\ntype Client struct {\n\tTransport *http.Transport\n}\n\nfunc (c *Client) Name() string {\n\treturn \"client\"\n}\n" + extra,
	}
}

func scopeConsumerFiles(libraryDirectory string) map[string]string {
	return map[string]string{
		"go.mod":     "module " + scopeModule + "\n\ngo 1.22\n\nrequire " + scopeLib + " v0.0.0\n\nreplace " + scopeLib + " => " + libraryDirectory + "\n",
		"use/use.go": "package use\n\nimport \"" + scopeLib + "\"\n\ntype Wrapper struct {\n\tscopelib.Client\n}\n\nfunc Make() *Wrapper {\n\treturn &Wrapper{}\n}\n",
	}
}

func TestDependencyAPIChangeIsSeenByTheNextLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	library := writeModule(t, scopeDependencyFiles(""))
	consumer := writeModule(t, scopeConsumerFiles(library))
	overlay := moduleOverlay(t, consumer)
	session, seeded, stats := seedSession(t, consumer, overlay, SessionOptions{})
	assert.Equal(t, 1, stats.ExportDecodes)
	assert.True(t, IsPartial(packageClosure(seeded)["net/http"]))
	wrapper := rootByPath(seeded, scopeModule+"/use").Types.Scope().Lookup("Wrapper").Type()
	missing, _, _ := types.LookupFieldOrMethod(types.NewPointer(wrapper), true, nil, "Close")
	assert.Nil(t, missing)

	libraryFile := filepath.Join(library, "lib.go")
	require.NoError(t, os.WriteFile(libraryFile, []byte(scopeDependencyFiles("\nfunc (c *Client) Close() error {\n\treturn nil\n}\n")["lib.go"]), 0o600))
	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: overlay, Universe: "changed", Load: LoadOptions{}})
	require.ErrorIs(t, err, ErrSessionStale)

	_, reseeded, _ := seedSession(t, consumer, overlay, SessionOptions{Universe: "changed"})
	wrapper = rootByPath(reseeded, scopeModule+"/use").Types.Scope().Lookup("Wrapper").Type()
	closeMethod, _, _ := types.LookupFieldOrMethod(types.NewPointer(wrapper), true, nil, "Close")
	require.NotNil(t, closeMethod)
	assert.Equal(t, "func (*"+scopeLib+".Client).Close() error", types.ObjectString(closeMethod, func(pkg *types.Package) string { return pkg.Path() }))
	assert.Equal(t, describeReachable(freshScopeRoots(t, consumer, overlay, LoadScopeFullClosure)), describeReachable(reseeded))
}

func TestDirectImportWithUnreadableExportDataLoadsItsSkippedImports(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, scopeFiles())
	config := moduleConfig(root, nil)
	options := LoadOptions{ExportCacheDirectory: t.TempDir()}
	_, _, err := LoadWithStats(t.Context(), config, options, "./...")
	require.NoError(t, err)
	listed, err := runGoList(t.Context(), config, "", []string{"./..."}, options.resolvedLimits())
	require.NoError(t, err)
	fileSet := token.NewFileSet()
	packagesByPath, _ := createPackages(listed, fileSet, selectParseInitial(nil), parseDep)
	wireImports(packagesByPath)
	cache, err := openExportCache(options)
	require.NoError(t, err)
	t.Cleanup(cache.close)
	assignExportKeys(t.Context(), packagesByPath, nil, goarch(config.Env), cache, 1)
	require.NotEmpty(t, packagesByPath["encoding/json"].exportFile)
	markNeeded(packagesByPath, LoadScopeDirectImports)
	require.False(t, packagesByPath["net/url"].needed)

	state := newTypeCheckState(fileSet, types.SizesFor("gc", goarch(config.Env)), nil, LoadOptions{}.typeCheckSlots(), false)
	state.exports = cache.exports
	unreadable := packagesByPath["encoding/json"].exportFile
	state.openFile = func(name string) (io.ReadCloser, error) {
		if name == unreadable {
			return nil, os.ErrNotExist
		}
		return os.Open(name)
	}
	state.run(t.Context(), packagesByPath)
	state.fillSkipped(packagesByPath)

	jsonPackage := packagesByPath["encoding/json"]
	assert.NotEmpty(t, jsonPackage.Syntax)
	assert.True(t, jsonPackage.Types.Complete())
	for _, packageError := range jsonPackage.Errors {
		assert.NotContains(t, packageError.Msg, "not yet type-checked")
	}
	for _, dependency := range jsonPackage.dependencies {
		assert.True(t, dependency.Types.Complete(), dependency.PkgPath)
	}
	assert.Empty(t, packagesByPath[scopeAPI].Errors)
	assert.Positive(t, state.skipped.Load())
}

func TestLoadRetriesWhenAListedFileVanishes(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	sPath := filepath.Join(root, "s", "s.go")
	var reads atomic.Int32
	options := LoadOptions{readSource: func(path string) ([]byte, error) {
		if path == sPath && reads.Add(1) == 1 {
			return nil, fs.ErrNotExist
		}
		return os.ReadFile(path) //nolint:gosec // a test module file
	}}
	roots, stats, err := LoadWithStats(t.Context(), moduleConfig(root, nil), options, "./...")
	require.NoError(t, err)
	assert.Equal(t, 2, stats.GoListInvocations, "the load lists again after a file vanished")
	s := rootByPath(roots, diamondModule+"/s")
	require.NotNil(t, s)
	assert.Empty(t, s.Errors)
}
