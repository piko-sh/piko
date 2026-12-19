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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func makeLoaderPkg(id string, importPaths []string, importMap map[string]string) *loaderPkg {
	return &loaderPkg{
		Package: &packages.Package{
			ID:      id,
			PkgPath: id,
			Name:    id,
			Imports: make(map[string]*packages.Package),
		},
		importPaths: importPaths,
		importMap:   importMap,
	}
}

func TestResolveImportPath(t *testing.T) {
	t.Parallel()

	t.Run("nil map returns original", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "fmt", resolveImportPath(nil, "fmt"))
	})

	t.Run("missing key returns original", func(t *testing.T) {
		t.Parallel()
		importMap := map[string]string{"x": "y"}
		assert.Equal(t, "fmt", resolveImportPath(importMap, "fmt"))
	})

	t.Run("found key returns mapped value", func(t *testing.T) {
		t.Parallel()
		importMap := map[string]string{"golang.org/x/net": "vendor/golang.org/x/net"}
		assert.Equal(t, "vendor/golang.org/x/net", resolveImportPath(importMap, "golang.org/x/net"))
	})
}

func TestGoarch(t *testing.T) {
	t.Parallel()

	t.Run("empty env defaults to runtime", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, runtime.GOARCH, goarch(nil))
	})

	t.Run("explicit GOARCH", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "arm64", goarch([]string{"GOARCH=arm64"}))
	})

	t.Run("GOARCH among other vars", func(t *testing.T) {
		t.Parallel()
		env := []string{"GOPATH=/tmp", "GOARCH=amd64", "HOME=/home"}
		assert.Equal(t, "amd64", goarch(env))
	})
}

func TestSelectParseInitial(t *testing.T) {
	t.Parallel()

	t.Run("nil callback returns default with comments", func(t *testing.T) {
		t.Parallel()
		parseFn := selectParseInitial(nil)
		fileSet := token.NewFileSet()
		file, err := parseFn(fileSet, "test.go", []byte("package foo\n// A comment.\nvar X int\n"))
		require.NoError(t, err)
		require.NotNil(t, file)
		assert.NotEmpty(t, file.Comments)
	})

	t.Run("non-nil callback is returned as-is", func(t *testing.T) {
		t.Parallel()
		called := false
		custom := func(fileSet *token.FileSet, filename string, src []byte) (*ast.File, error) {
			called = true
			return parser.ParseFile(fileSet, filename, src, parser.AllErrors)
		}
		parseFn := selectParseInitial(custom)
		fileSet := token.NewFileSet()
		_, err := parseFn(fileSet, "test.go", []byte("package foo\n"))
		require.NoError(t, err)
		assert.True(t, called)
	})
}

func TestParseDep(t *testing.T) {
	t.Parallel()

	t.Run("regular function body stripped", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		file, err := parseDep(fileSet, "test.go", []byte("package foo\nfunc Foo() { x := 1; _ = x }\n"))
		require.NoError(t, err)
		require.NotNil(t, file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			assert.Nil(t, fn.Body)
		}
	})

	t.Run("init body preserved", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		file, err := parseDep(fileSet, "test.go", []byte("package foo\nfunc init() { x := 1; _ = x }\n"))
		require.NoError(t, err)
		require.NotNil(t, file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Name.Name == "init" {
				assert.NotNil(t, fn.Body)
			}
		}
	})

	t.Run("generic function body preserved", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		src := "package foo\nfunc Map[T any](s []T) []T { return s }\n"
		file, err := parseDep(fileSet, "test.go", []byte(src))
		require.NoError(t, err)
		require.NotNil(t, file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Name.Name == "Map" {
				assert.NotNil(t, fn.Body)
			}
		}
	})

	t.Run("parse error returns error and partial file", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		file, err := parseDep(fileSet, "test.go", []byte("package foo\nfunc {"))
		assert.Error(t, err)
		assert.NotNil(t, file)
	})
}

func TestCollectOverlayFiles(t *testing.T) {
	t.Parallel()

	t.Run("empty map", func(t *testing.T) {
		t.Parallel()
		result := collectOverlayFiles(map[string][]byte{})
		assert.Empty(t, result)
	})

	t.Run("populated map", func(t *testing.T) {
		t.Parallel()
		overlay := map[string][]byte{
			"/a.go": []byte("package a"),
			"/b.go": []byte("package b"),
		}
		result := collectOverlayFiles(overlay)
		assert.Len(t, result, 2)
		assert.Equal(t, "package a", result["/a.go"])
		assert.Equal(t, "package b", result["/b.go"])
	})
}

func TestCreatePackages(t *testing.T) {
	t.Parallel()

	noopParse := func(_ *token.FileSet, _ string, _ []byte) (*ast.File, error) {
		return nil, nil
	}

	t.Run("single initial package", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		listed := []goListPkg{
			{
				ImportPath: "test/foo",
				Name:       "foo",
				Dir:        "/src/foo",
				GoFiles:    []string{"foo.go"},
				DepOnly:    false,
			},
		}
		packagesByPath, roots := createPackages(listed, fileSet, noopParse, noopParse)

		require.Len(t, packagesByPath, 1)
		require.Len(t, roots, 1)

		loader := packagesByPath["test/foo"]
		require.NotNil(t, loader)
		assert.Equal(t, "test/foo", loader.PkgPath)
		assert.Equal(t, "foo", loader.Name)
		assert.True(t, loader.initial)
		assert.Equal(t, []string{"/src/foo/foo.go"}, loader.goFiles)
	})

	t.Run("initial and dep-only", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		listed := []goListPkg{
			{ImportPath: "test/root", Name: "root", DepOnly: false},
			{ImportPath: "test/dep", Name: "dep", DepOnly: true},
		}
		packagesByPath, roots := createPackages(listed, fileSet, noopParse, noopParse)

		assert.Len(t, packagesByPath, 2)
		assert.Len(t, roots, 1)
		assert.Equal(t, "test/root", roots[0].PkgPath)
		assert.True(t, packagesByPath["test/root"].initial)
		assert.False(t, packagesByPath["test/dep"].initial)
	})

	t.Run("error propagated from go list", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		listed := []goListPkg{
			{
				ImportPath: "test/broken",
				Name:       "broken",
				Error:      &goListError{Pos: "broken.go:1:1", Err: "something went wrong"},
			},
		}
		packagesByPath, _ := createPackages(listed, fileSet, noopParse, noopParse)

		loader := packagesByPath["test/broken"]
		require.Len(t, loader.Errors, 1)
		assert.Equal(t, packages.ListError, loader.Errors[0].Kind)
		assert.Equal(t, "something went wrong", loader.Errors[0].Msg)
	})
}

func TestWireImports(t *testing.T) {
	t.Parallel()

	t.Run("simple chain A imports B", func(t *testing.T) {
		t.Parallel()
		pkgA := makeLoaderPkg("A", []string{"B"}, nil)
		pkgB := makeLoaderPkg("B", nil, nil)
		packagesByPath := map[string]*loaderPkg{"A": pkgA, "B": pkgB}

		wireImports(packagesByPath)

		assert.Contains(t, pkgA.Imports, "B")
		assert.Equal(t, pkgB.Package, pkgA.Imports["B"])
		assert.Contains(t, pkgB.preds, pkgA)
		assert.Equal(t, int32(1), pkgA.unfinishedDependencies.Load())
		assert.Equal(t, int32(0), pkgB.unfinishedDependencies.Load())
	})

	t.Run("diamond dependency", func(t *testing.T) {
		t.Parallel()
		pkgA := makeLoaderPkg("A", []string{"B", "C"}, nil)
		pkgB := makeLoaderPkg("B", []string{"D"}, nil)
		pkgC := makeLoaderPkg("C", []string{"D"}, nil)
		pkgD := makeLoaderPkg("D", nil, nil)
		packagesByPath := map[string]*loaderPkg{"A": pkgA, "B": pkgB, "C": pkgC, "D": pkgD}

		wireImports(packagesByPath)

		assert.Equal(t, int32(2), pkgA.unfinishedDependencies.Load())
		assert.Equal(t, int32(1), pkgB.unfinishedDependencies.Load())
		assert.Equal(t, int32(1), pkgC.unfinishedDependencies.Load())
		assert.Equal(t, int32(0), pkgD.unfinishedDependencies.Load())
		assert.Len(t, pkgD.preds, 2)
	})

	t.Run("missing dep skipped", func(t *testing.T) {
		t.Parallel()
		pkgA := makeLoaderPkg("A", []string{"missing"}, nil)
		packagesByPath := map[string]*loaderPkg{"A": pkgA}

		wireImports(packagesByPath)

		assert.NotContains(t, pkgA.Imports, "missing")
		assert.Equal(t, int32(0), pkgA.unfinishedDependencies.Load())
	})

	t.Run("import map resolution", func(t *testing.T) {
		t.Parallel()
		pkgA := makeLoaderPkg("A", []string{"golang.org/x/net"}, map[string]string{
			"golang.org/x/net": "vendor/golang.org/x/net",
		})
		pkgVendored := makeLoaderPkg("vendor/golang.org/x/net", nil, nil)
		packagesByPath := map[string]*loaderPkg{"A": pkgA, "vendor/golang.org/x/net": pkgVendored}

		wireImports(packagesByPath)

		assert.Contains(t, pkgA.Imports, "golang.org/x/net")
		assert.Equal(t, pkgVendored.Package, pkgA.Imports["golang.org/x/net"])
		assert.Equal(t, int32(1), pkgA.unfinishedDependencies.Load())
	})
}

func TestBuildPackageGraph(t *testing.T) {
	t.Parallel()

	noopParse := func(_ *token.FileSet, _ string, _ []byte) (*ast.File, error) {
		return nil, nil
	}

	t.Run("two packages A imports B", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		listed := []goListPkg{
			{ImportPath: "A", Name: "a", Imports: []string{"B"}, DepOnly: false},
			{ImportPath: "B", Name: "b", DepOnly: true},
		}

		packagesByPath, roots := createPackages(listed, fileSet, noopParse, noopParse)
		wireImports(packagesByPath)

		assert.Len(t, packagesByPath, 2)
		assert.Len(t, roots, 1)
		assert.Equal(t, "A", roots[0].PkgPath)
		assert.Contains(t, packagesByPath["A"].Imports, "B")
		assert.Equal(t, int32(1), packagesByPath["A"].unfinishedDependencies.Load())
		assert.Equal(t, int32(0), packagesByPath["B"].unfinishedDependencies.Load())
	})
}

func TestParsePackageFiles(t *testing.T) {
	t.Parallel()

	t.Run("overlay takes priority over readFile", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		st := &typeCheckState{
			sources: newSourceRecorder(),
			clock:   clock.RealClock(),
			fileSet: fileSet,
			overlay: map[string][]byte{"/src/a.go": []byte("package a\n")},
			readFile: func(name string) ([]byte, error) {
				t.Fatal("readFile should not be called for overlay file")
				return nil, nil
			},
		}
		loader := &loaderPkg{
			Package: &packages.Package{},
			goFiles: []string{"/src/a.go"},
			parseFile: func(fileSet *token.FileSet, filename string, src []byte) (*ast.File, error) {
				return parser.ParseFile(fileSet, filename, src, parser.AllErrors)
			},
		}

		result := st.parsePackageFiles(context.Background(), loader)
		assert.Len(t, result, 1)
		assert.Empty(t, loader.Errors)
	})

	t.Run("readFile error records parse error", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		st := &typeCheckState{
			sources: newSourceRecorder(),
			clock:   clock.RealClock(),
			fileSet: fileSet,
			overlay: nil,
			readFile: func(name string) ([]byte, error) {
				return nil, errors.New("disk failure")
			},
		}
		loader := &loaderPkg{
			Package: &packages.Package{},
			goFiles: []string{"/src/missing.go"},
		}

		result := st.parsePackageFiles(context.Background(), loader)
		assert.Empty(t, result)
		require.Len(t, loader.Errors, 1)
		assert.Equal(t, packages.ParseError, loader.Errors[0].Kind)
		assert.Contains(t, loader.Errors[0].Msg, "disk failure")
	})

	t.Run("parse error with nil file skips file", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		st := &typeCheckState{
			sources:  newSourceRecorder(),
			clock:    clock.RealClock(),
			fileSet:  fileSet,
			overlay:  map[string][]byte{"/src/bad.go": []byte("not valid go")},
			readFile: os.ReadFile,
		}
		loader := &loaderPkg{
			Package: &packages.Package{},
			goFiles: []string{"/src/bad.go"},
			parseFile: func(_ *token.FileSet, _ string, _ []byte) (*ast.File, error) {
				return nil, errors.New("parse failed completely")
			},
		}

		result := st.parsePackageFiles(context.Background(), loader)
		assert.Empty(t, result)
		require.Len(t, loader.Errors, 1)
	})

	t.Run("parse error with non-nil file includes file", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		partialFile := &ast.File{Name: ast.NewIdent("foo")}
		st := &typeCheckState{
			sources:  newSourceRecorder(),
			clock:    clock.RealClock(),
			fileSet:  fileSet,
			overlay:  map[string][]byte{"/src/partial.go": []byte("package foo\nfunc {")},
			readFile: os.ReadFile,
		}
		loader := &loaderPkg{
			Package: &packages.Package{},
			goFiles: []string{"/src/partial.go"},
			parseFile: func(_ *token.FileSet, _ string, _ []byte) (*ast.File, error) {
				return partialFile, errors.New("partial parse")
			},
		}

		result := st.parsePackageFiles(context.Background(), loader)
		assert.Len(t, result, 1)
		assert.Equal(t, partialFile, result[0])
		require.Len(t, loader.Errors, 1)
	})

	t.Run("cancelled context returns early", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		st := &typeCheckState{
			sources: newSourceRecorder(),
			clock:   clock.RealClock(),
			fileSet: fileSet,
			overlay: nil,
			readFile: func(name string) ([]byte, error) {
				t.Fatal("readFile should not be called with cancelled context")
				return nil, nil
			},
		}
		loader := &loaderPkg{
			Package: &packages.Package{},
			goFiles: []string{"/src/a.go", "/src/b.go"},
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		result := st.parsePackageFiles(ctx, loader)
		assert.Empty(t, result)
	})
}

func TestLoadFromExportData(t *testing.T) {
	t.Parallel()

	t.Run("openFile error returns false", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		st := &typeCheckState{
			fileSet:       fileSet,
			exportImports: make(map[string]*types.Package),
			exports:       testExportEntryCodec(t),
			openFile: func(name string) (io.ReadCloser, error) {
				return nil, errors.New("file not found")
			},
		}
		loader := &loaderPkg{
			Package:    &packages.Package{PkgPath: "test/pkg"},
			exportFile: "/cache/test/pkg.a",
		}

		result := st.loadFromExportData(context.Background(), loader)
		assert.False(t, result)
		assert.Nil(t, loader.Types)
	})

	t.Run("cancelled context returns false", func(t *testing.T) {
		t.Parallel()
		st := &typeCheckState{
			openFile: func(name string) (io.ReadCloser, error) {
				t.Fatal("openFile should not be called with cancelled context")
				return nil, nil
			},
		}
		loader := &loaderPkg{
			Package:    &packages.Package{PkgPath: "test/pkg"},
			exportFile: "/cache/test/pkg.a",
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		result := st.loadFromExportData(ctx, loader)
		assert.False(t, result)
	})

	t.Run("invalid export data returns false", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		st := &typeCheckState{
			fileSet:       fileSet,
			exportImports: make(map[string]*types.Package),
			exports:       testExportEntryCodec(t),
			openFile: func(name string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("not valid export data")), nil
			},
		}
		loader := &loaderPkg{
			Package:    &packages.Package{PkgPath: "test/pkg"},
			exportFile: "/cache/test/pkg.a",
		}

		result := st.loadFromExportData(context.Background(), loader)
		assert.False(t, result)
	})

	t.Run("no export codec returns false", func(t *testing.T) {
		t.Parallel()
		st := &typeCheckState{
			openFile: func(name string) (io.ReadCloser, error) {
				t.Fatal("openFile should not be called without an export codec")
				return nil, nil
			},
		}
		loader := &loaderPkg{
			Package:    &packages.Package{PkgPath: "test/pkg"},
			exportFile: "/cache/test/pkg.a",
		}
		assert.False(t, st.loadFromExportData(context.Background(), loader))
	})

	t.Run("oversized entry returns false", func(t *testing.T) {
		t.Parallel()
		exports := newExportEntryCodec(LoadOptions{}.WithLimits(WithMaxExportEntryBytes(1)))
		t.Cleanup(func() { require.NoError(t, exports.close()) })
		st := &typeCheckState{
			fileSet:       token.NewFileSet(),
			exportImports: make(map[string]*types.Package),
			exports:       exports,
			openFile: func(name string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(strings.Repeat("x", int(exports.maxStoredBytes())+1))), nil
			},
		}
		loader := &loaderPkg{
			Package:    &packages.Package{PkgPath: "test/pkg"},
			exportFile: "/cache/test/pkg.a",
		}
		assert.False(t, st.loadFromExportData(context.Background(), loader))
	})

	t.Run("valid entry loads the package", func(t *testing.T) {
		t.Parallel()
		exports := testExportEntryCodec(t)
		fileSet := token.NewFileSet()
		var data bytes.Buffer
		require.NoError(t, gcexportdata.Write(&data, fileSet, types.NewPackage("test/pkg", "pkg")))
		stored, err := exports.encode(data.Bytes())
		require.NoError(t, err)
		st := &typeCheckState{
			fileSet:       fileSet,
			exportImports: make(map[string]*types.Package),
			exports:       exports,
			openFile: func(name string) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(stored)), nil
			},
		}
		loader := &loaderPkg{
			Package:    &packages.Package{PkgPath: "test/pkg"},
			exportFile: "/cache/test/pkg.a",
		}
		require.True(t, st.loadFromExportData(context.Background(), loader))
		assert.Equal(t, "pkg", loader.Types.Name())
	})
}

func TestTypeCheckPackage(t *testing.T) {
	t.Parallel()

	t.Run("initial package gets TypesInfo", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		src := "package foo\nvar X int = 1\n"
		file, err := parser.ParseFile(fileSet, "foo.go", src, parser.AllErrors)
		require.NoError(t, err)

		loader := &loaderPkg{
			Package: &packages.Package{
				PkgPath: "test/foo",
				Name:    "foo",
				Syntax:  []*ast.File{file},
				Imports: make(map[string]*packages.Package),
			},
			initial: true,
		}
		loader.Types = types.NewPackage("test/foo", "foo")

		st := &typeCheckState{
			fileSet:     fileSet,
			sizes:       types.SizesFor("gc", runtime.GOARCH),
			acquireSlot: newLocalSlotAcquirer(1),
		}

		st.typeCheckPackage(context.Background(), loader)

		assert.NotNil(t, loader.TypesInfo)
		assert.NotEmpty(t, loader.TypesInfo.Defs)
		assert.Equal(t, st.sizes, loader.TypesSizes)
	})

	t.Run("dep package gets nil TypesInfo", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		src := "package bar\nvar Y string\n"
		file, err := parser.ParseFile(fileSet, "bar.go", src, parser.AllErrors)
		require.NoError(t, err)

		loader := &loaderPkg{
			Package: &packages.Package{
				PkgPath: "test/bar",
				Name:    "bar",
				Syntax:  []*ast.File{file},
				Imports: make(map[string]*packages.Package),
			},
			initial: false,
		}
		loader.Types = types.NewPackage("test/bar", "bar")

		st := &typeCheckState{
			fileSet:     fileSet,
			sizes:       types.SizesFor("gc", runtime.GOARCH),
			acquireSlot: newLocalSlotAcquirer(1),
		}

		st.typeCheckPackage(context.Background(), loader)

		assert.Nil(t, loader.TypesInfo)
		assert.True(t, loader.Types.Complete())
	})

	t.Run("import resolution across packages", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()

		depFile, err := parser.ParseFile(fileSet, "dep.go", "package dep\nvar Value int = 42\n", parser.AllErrors)
		require.NoError(t, err)
		depTypes := types.NewPackage("test/dep", "dep")
		depSt := &typeCheckState{
			fileSet:     fileSet,
			sizes:       types.SizesFor("gc", runtime.GOARCH),
			acquireSlot: newLocalSlotAcquirer(1),
		}
		depLP := &loaderPkg{
			Package: &packages.Package{
				PkgPath: "test/dep",
				Name:    "dep",
				Syntax:  []*ast.File{depFile},
				Imports: make(map[string]*packages.Package),
			},
			initial: true,
		}
		depLP.Types = depTypes
		depSt.typeCheckPackage(context.Background(), depLP)
		require.True(t, depTypes.Complete())

		mainFile, err := parser.ParseFile(fileSet, "main.go", "package main\nimport \"test/dep\"\nvar _ = dep.Value\n", parser.AllErrors)
		require.NoError(t, err)
		mainLP := &loaderPkg{
			Package: &packages.Package{
				PkgPath: "test/main",
				Name:    "main",
				Syntax:  []*ast.File{mainFile},
				Imports: map[string]*packages.Package{
					"test/dep": depLP.Package,
				},
			},
			initial: true,
		}
		mainLP.Types = types.NewPackage("test/main", "main")

		mainSt := &typeCheckState{
			fileSet:     fileSet,
			sizes:       types.SizesFor("gc", runtime.GOARCH),
			acquireSlot: newLocalSlotAcquirer(1),
		}
		mainSt.typeCheckPackage(context.Background(), mainLP)

		assert.NotNil(t, mainLP.TypesInfo)
		assert.Empty(t, mainLP.Errors)
	})

	t.Run("cancelled context skips type-checking", func(t *testing.T) {
		t.Parallel()
		fileSet := token.NewFileSet()
		loader := &loaderPkg{
			Package: &packages.Package{
				PkgPath: "test/foo",
				Name:    "foo",
				Imports: make(map[string]*packages.Package),
			},
			initial: true,
		}
		loader.Types = types.NewPackage("test/foo", "foo")

		st := &typeCheckState{
			fileSet:     fileSet,
			sizes:       types.SizesFor("gc", runtime.GOARCH),
			acquireSlot: newLocalSlotAcquirer(1),
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		st.typeCheckPackage(ctx, loader)
		assert.Nil(t, loader.TypesInfo)
	})
}

func TestWriteOverlayJSON(t *testing.T) {
	t.Parallel()

	t.Run("nil overlay returns empty", func(t *testing.T) {
		t.Parallel()
		path, cleanup, err := writeOverlayJSON(nil)
		require.NoError(t, err)
		assert.Empty(t, path)
		cleanup()
	})

	t.Run("empty overlay returns empty", func(t *testing.T) {
		t.Parallel()
		path, cleanup, err := writeOverlayJSON(map[string][]byte{})
		require.NoError(t, err)
		assert.Empty(t, path)
		cleanup()
	})

	t.Run("populated overlay creates valid JSON", func(t *testing.T) {
		t.Parallel()
		overlay := map[string][]byte{
			"/src/a.go": []byte("package a"),
		}

		path, cleanup, err := writeOverlayJSON(overlay)
		require.NoError(t, err)
		defer cleanup()

		assert.NotEmpty(t, path)
		assert.True(t, strings.HasSuffix(path, "overlay.json"))

		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)

		var result overlayJSON
		require.NoError(t, json.Unmarshal(data, &result))
		require.Contains(t, result.Replace, "/src/a.go")

		contentPath := result.Replace["/src/a.go"]
		content, readErr := os.ReadFile(contentPath)
		require.NoError(t, readErr)
		assert.Equal(t, "package a", string(content))
	})

	t.Run("cleanup removes temp directory", func(t *testing.T) {
		t.Parallel()
		overlay := map[string][]byte{"/src/b.go": []byte("package b")}

		path, cleanup, err := writeOverlayJSON(overlay)
		require.NoError(t, err)
		require.NotEmpty(t, path)

		dir := filepath.Dir(path)
		_, statErr := os.Stat(dir)
		require.NoError(t, statErr)

		cleanup()

		_, statErr = os.Stat(dir)
		assert.True(t, os.IsNotExist(statErr))
	})
}

func TestWriteOverlayToDisk(t *testing.T) {
	t.Parallel()

	t.Run("files written with correct content", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		sandbox, err := safedisk.NewSandbox(tmpDir, safedisk.ModeReadWrite)
		require.NoError(t, err)
		defer func() { _ = sandbox.Close() }()

		overlay := map[string][]byte{"/logical/a.go": []byte("package a")}
		newFiles := collectOverlayFiles(overlay)

		overlayPath, writeErr := writeOverlayToDisk(sandbox, newFiles, overlay)
		require.NoError(t, writeErr)
		require.NotEmpty(t, overlayPath)

		data, readErr := os.ReadFile(overlayPath)
		require.NoError(t, readErr)

		var result overlayJSON
		require.NoError(t, json.Unmarshal(data, &result))
		require.Contains(t, result.Replace, "/logical/a.go")

		replacePath := result.Replace["/logical/a.go"]
		assert.True(t, strings.HasPrefix(replacePath, sandbox.Root()))

		content, readErr := os.ReadFile(replacePath)
		require.NoError(t, readErr)
		assert.Equal(t, "package a", string(content))
	})

	t.Run("sandbox write error propagates", func(t *testing.T) {
		t.Parallel()
		mockSandbox := safedisk.NewMockSandbox("/mock", safedisk.ModeReadWrite)
		mockSandbox.WriteFileErr = errors.New("disk full")
		defer func() { _ = mockSandbox.Close() }()

		overlay := map[string][]byte{"/logical/c.go": []byte("package c")}
		newFiles := collectOverlayFiles(overlay)

		_, writeErr := writeOverlayToDisk(mockSandbox, newFiles, overlay)
		require.Error(t, writeErr)
		assert.Contains(t, writeErr.Error(), "disk full")
	})
}

func TestParseAndTypeCheck_Cancellation(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	noopParse := func(_ *token.FileSet, _ string, _ []byte) (*ast.File, error) {
		return nil, nil
	}

	listed := []goListPkg{
		{ImportPath: "test/a", Name: "a", DepOnly: false, GoFiles: []string{"a.go"}, Dir: "/src/a"},
	}
	packagesByPath, _ := createPackages(listed, fileSet, noopParse, noopParse)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	newTypeCheckState(fileSet, types.SizesFor("gc", runtime.GOARCH), nil, newLocalSlotAcquirer(1), false).run(ctx, packagesByPath)

	assert.Nil(t, packagesByPath["test/a"].Types)
}

func TestLoad_SimplePackage(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	cfg := &packages.Config{}

	pkgs, _, err := LoadWithStats(t.Context(), cfg, LoadOptions{}, "errors")
	require.NoError(t, err)
	require.Len(t, pkgs, 1)

	pkg := pkgs[0]
	assert.Equal(t, "errors", pkg.Name)
	assert.NotNil(t, pkg.Types)
	assert.True(t, pkg.Types.Complete())
	assert.NotNil(t, pkg.TypesInfo)
	assert.NotEmpty(t, pkg.Syntax)
	assert.Empty(t, pkg.Errors)
}

func TestLoad_CompileFailureIsTypeError(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	moduleDirectory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(moduleDirectory, "go.mod"), []byte("module example.com/typeerror\n\ngo 1.27.0\n"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(moduleDirectory, "broken"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(moduleDirectory, "broken", "broken.go"), []byte("package broken\n\nvar Value int = \"not an int\"\n"), 0o600))

	cfg := &packages.Config{
		Dir: moduleDirectory,
		Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod"),
	}

	pkgs, _, err := LoadWithStats(t.Context(), cfg, LoadOptions{}, "./broken")
	require.NoError(t, err)
	require.Len(t, pkgs, 1)
	require.NotEmpty(t, pkgs[0].Errors)

	for _, packageError := range pkgs[0].Errors {
		assert.NotEqual(t, packages.ListError, packageError.Kind,
			"a type error must not surface as a list error, or best-effort introspection aborts: %s", packageError.Msg)
	}
}

func TestLoad_RecordDefinitionsOnlyKeepsDefinitionsAndTypes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Parallel()

	moduleDirectory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(moduleDirectory, "go.mod"), []byte("module example.com/defs\n\ngo 1.27.0\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(moduleDirectory, "defs.go"), []byte(`package defs

import "strings"

type Card struct{ Title string }

func (c Card) Upper() string {
	value := strings.ToUpper(c.Title)
	return value
}

const Limit = 3
`), 0o600))
	load := func(options LoadOptions) *packages.Package {
		cfg := &packages.Config{
			Dir: moduleDirectory,
			Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod"),
		}
		pkgs, _, err := LoadWithStats(t.Context(), cfg, options, ".")
		require.NoError(t, err)
		require.Len(t, pkgs, 1)
		require.Empty(t, pkgs[0].Errors)
		return pkgs[0]
	}
	definitionNames := func(pkg *packages.Package) []string {
		var names []string
		for identifier, object := range pkg.TypesInfo.Defs {
			if object != nil {
				names = append(names, identifier.Name+" "+object.Type().String())
			}
		}
		slices.Sort(names)
		return names
	}

	full := load(LoadOptions{AcquireTypeCheckSlot: nil, RecordDefinitionsOnly: false})
	trimmed := load(LoadOptions{AcquireTypeCheckSlot: nil, RecordDefinitionsOnly: true})

	assert.Equal(t, definitionNames(full), definitionNames(trimmed))
	assert.Equal(t, full.Types.Scope().Names(), trimmed.Types.Scope().Names())
	assert.NotEmpty(t, full.TypesInfo.Uses)
	assert.Nil(t, trimmed.TypesInfo.Uses)
	assert.Nil(t, trimmed.TypesInfo.Types)
	assert.Nil(t, trimmed.TypesInfo.Selections)
}

func TestTypeCheckStateGuardReleasesTheSlotWhenTheCheckerPanics(t *testing.T) {
	t.Parallel()

	var released atomic.Int64
	st := newTypeCheckState(token.NewFileSet(), types.SizesFor("gc", runtime.GOARCH), nil, func(context.Context) (func(), error) {
		return func() { released.Add(1) }, nil
	}, false)
	loader := &loaderPkg{
		Package: &packages.Package{PkgPath: "test/foo", Name: "foo", Syntax: []*ast.File{nil}, Imports: map[string]*packages.Package{}},
		initial: true,
	}
	loader.Types = types.NewPackage("test/foo", "foo")

	st.guard(t.Context(), loader, func() { st.typeCheckPackage(t.Context(), loader) })

	assert.Equal(t, int64(1), released.Load())
	assert.True(t, st.panicked.Load())
	require.Len(t, loader.Errors, 1)
	assert.Equal(t, packages.UnknownError, loader.Errors[0].Kind)
}

func TestGraphFromListingTurnsAPanickingLoadIntoAPackageError(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	require.NoError(t, os.MkdirAll(directory, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "a.go"), []byte("package a\n"), 0o600))
	listed := []goListPkg{{ImportPath: "example.com/m/a", Name: "a", Dir: directory, GoFiles: []string{"a.go"}}}
	config := &packages.Config{ParseFile: func(*token.FileSet, string, []byte) (*ast.File, error) {
		panic("parser fault")
	}}

	graph, err := graphFromListing(t.Context(), listed, config, LoadOptions{}, false, nil)
	require.NoError(t, err)

	require.Len(t, graph.roots, 1)
	require.NotEmpty(t, graph.roots[0].Errors)
	assert.Equal(t, packages.UnknownError, graph.roots[0].Errors[0].Kind)
	assert.NotNil(t, graph.roots[0].Types)
}

func TestReadSourceRecordsTheBytesHandedToTheParser(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "a.go")
	require.NoError(t, os.WriteFile(path, []byte("package a\n"), 0o600))
	st := newTypeCheckState(token.NewFileSet(), nil, map[string][]byte{"virtual.go": []byte("package v\n")}, nil, false)
	st.statFile = os.Stat

	fromDisk, err := st.readSource(path)
	require.NoError(t, err)
	fromOverlay, err := st.readSource("virtual.go")
	require.NoError(t, err)
	_, err = st.readSource(filepath.Join(t.TempDir(), "missing.go"))
	require.Error(t, err)

	hashes := st.stats().SourceHashes
	assert.Equal(t, map[string]uint64{path: xxhash.Sum64(fromDisk), "virtual.go": xxhash.Sum64(fromOverlay)}, hashes)
}

func TestRunGoListFailsWhenTheOutputExceedsTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	t.Parallel()

	limits := LoadOptions{}.WithLimits(WithMaxGoListOutputBytes(16)).resolvedLimits()
	_, err := runGoList(t.Context(), &packages.Config{}, "", []string{"errors"}, limits)

	require.ErrorIs(t, err, errGoListOutputTooLarge)
}

func TestRunGoListStopsAtTheTimeout(t *testing.T) {
	t.Parallel()

	limits := LoadOptions{}.WithLimits(WithGoListTimeout(time.Nanosecond)).resolvedLimits()
	_, err := runGoList(t.Context(), &packages.Config{}, "", []string{"errors"}, limits)

	require.ErrorIs(t, err, errGoListTimedOut)
}

func TestGraphFromListingFailsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	require.NoError(t, os.MkdirAll(directory, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "a.go"), []byte("package a\n"), 0o600))
	listed := []goListPkg{{ImportPath: "example.com/m/a", Name: "a", Dir: directory, GoFiles: []string{"a.go"}}}
	stopped := errors.New("stopped by the caller")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stopped)

	graph, err := graphFromListing(ctx, listed, &packages.Config{}, LoadOptions{}, false, nil)

	require.ErrorIs(t, err, stopped)
	assert.Nil(t, graph)
}

func TestGraphFromListingLoadsADependencyChainWithOneWorker(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sources := map[string]string{
		"a": "package a\n\nimport \"example.com/m/b\"\n\nconst A = b.B\n",
		"b": "package b\n\nimport \"example.com/m/c\"\n\nconst B = c.C\n",
		"c": "package c\n\nconst C = 1\n",
	}
	imports := map[string][]string{"a": {"example.com/m/b"}, "b": {"example.com/m/c"}}
	var listed []goListPkg
	for _, name := range []string{"a", "b", "c"} {
		directory := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(directory, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(directory, name+".go"), []byte(sources[name]), 0o600))
		listed = append(listed, goListPkg{ImportPath: "example.com/m/" + name, Name: name, Dir: directory, GoFiles: []string{name + ".go"}, Imports: imports[name]})
	}

	graph, err := graphFromListing(t.Context(), listed, &packages.Config{}, LoadOptions{}.WithLimits(WithLoadWorkers(1)), false, nil)

	require.NoError(t, err)
	require.Len(t, graph.roots, 3)
	for _, loaded := range graph.roots {
		assert.Empty(t, loaded.Errors, loaded.PkgPath)
		require.NotNil(t, loaded.Types, loaded.PkgPath)
		assert.True(t, loaded.Types.Complete(), loaded.PkgPath)
	}
	assert.Equal(t, 3, graph.stats.PackagesTypeChecked)
}
