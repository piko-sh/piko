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
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

type keyGraph struct {
	app, lib *loaderPkg
	packages map[string]*loaderPkg
}

func newKeyGraph(t *testing.T) keyGraph {
	t.Helper()
	directory := t.TempDir()
	writeKeyFile(t, filepath.Join(directory, "lib", "lib.go"), "package lib\n\nfunc Lib() int { return 1 }\n")
	writeKeyFile(t, filepath.Join(directory, "app", "app.go"), "package app\n\nimport \"example.com/lib\"\n\nvar Value = lib.Lib()\n")
	lib := keyPackage("example.com/lib", filepath.Join(directory, "lib"), []string{"lib.go"}, nil)
	app := keyPackage("example.com/app", filepath.Join(directory, "app"), []string{"app.go"}, []string{"example.com/lib"})
	return keyGraph{app: app, lib: lib, packages: map[string]*loaderPkg{lib.PkgPath: lib, app.PkgPath: app}}
}

func keyPackage(path, directory string, files, imports []string) *loaderPkg {
	return &loaderPkg{
		Package:     &packages.Package{ID: path, PkgPath: path, Name: filepath.Base(path), Module: &packages.Module{Path: "example.com", GoVersion: "1.27"}},
		directory:   directory,
		goFiles:     absoluteFiles(directory, files),
		importPaths: imports,
	}
}

func writeKeyFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	old := time.Now().Add(-time.Minute)
	require.NoError(t, os.Chtimes(path, old, old))
}

func deriveKeys(t *testing.T, graph keyGraph, overlay map[string][]byte) (app, lib string) {
	t.Helper()
	keyer := &exportKeyer{
		packagesByPath: graph.packages,
		overlay:        overlay,
		files:          newFileDigestMemo(),
		keys:           make(map[*loaderPkg]string),
		visiting:       make(map[*loaderPkg]bool),
		target:         "go1.27 amd64",
	}
	keyer.digestFiles(t.Context(), 2)
	return keyer.key(graph.app, 0), keyer.key(graph.lib, 0)
}

func TestExportKeysAreStableAndFollowSourcesAndImports(t *testing.T) {
	graph := newKeyGraph(t)
	app, lib := deriveKeys(t, graph, nil)
	require.NotEmpty(t, app)
	require.NotEmpty(t, lib)
	again, _ := deriveKeys(t, graph, nil)
	assert.Equal(t, app, again)

	writeKeyFile(t, graph.lib.goFiles[0], "package lib\n\nfunc Lib() int { return 2 }\n")
	changedApp, changedLib := deriveKeys(t, graph, nil)
	assert.NotEqual(t, lib, changedLib, "a source edit changes the package's key")
	assert.NotEqual(t, app, changedApp, "and the keys of its importers")
}

func TestExportKeysHashOverlayContent(t *testing.T) {
	graph := newKeyGraph(t)
	app, lib := deriveKeys(t, graph, nil)
	overlayApp, overlayLib := deriveKeys(t, graph, map[string][]byte{graph.lib.goFiles[0]: []byte("package lib\n\nfunc Lib() int { return 3 }\n")})
	assert.NotEqual(t, lib, overlayLib)
	assert.NotEqual(t, app, overlayApp)
}

func TestExportKeysAreEmptyForUnreadableSourcesAndTheirImporters(t *testing.T) {
	graph := newKeyGraph(t)
	require.NoError(t, os.Remove(graph.lib.goFiles[0]))
	app, lib := deriveKeys(t, graph, nil)
	assert.Empty(t, lib)
	assert.Empty(t, app)
}

func TestExportKeysAreEmptyForImportCycles(t *testing.T) {
	graph := newKeyGraph(t)
	graph.lib.importPaths = []string{"example.com/app"}
	app, lib := deriveKeys(t, graph, nil)
	assert.Empty(t, app)
	assert.Empty(t, lib)
}

func TestExportKeysNameUnlistedImports(t *testing.T) {
	graph := newKeyGraph(t)
	_, lib := deriveKeys(t, graph, nil)
	graph.lib.importPaths = []string{"example.com/missing"}
	_, withMissing := deriveKeys(t, graph, nil)
	assert.NotEmpty(t, withMissing)
	assert.NotEqual(t, lib, withMissing)
}

func TestImmutableIdentityTrustsModuleCacheVersions(t *testing.T) {
	keyer := &exportKeyer{}
	moduleDirectory := filepath.Join(t.TempDir(), "example.com", "dep@v1.2.3")
	loader := keyPackage("example.com/dep/sub", filepath.Join(moduleDirectory, "sub"), []string{"sub.go"}, nil)
	loader.Module = &packages.Module{Path: "example.com/dep", Version: "v1.2.3", Dir: moduleDirectory}
	assert.Equal(t, "module example.com/dep@v1.2.3", keyer.immutableIdentity(loader))

	loader.cgo = true
	assert.Empty(t, keyer.immutableIdentity(loader), "cgo output depends on the C toolchain")
	loader.cgo = false
	loader.Module.Replace = &packages.Module{Path: "../dep"}
	assert.Empty(t, keyer.immutableIdentity(loader), "a replaced module can change in place")
	loader.Module.Replace = nil
	loader.Module.Dir = filepath.Join(t.TempDir(), "dep")
	assert.Empty(t, keyer.immutableIdentity(loader), "a module outside the module cache can change in place")
}

func TestImmutableIdentityTrustsReleasedStandardLibraries(t *testing.T) {
	keyer := &exportKeyer{}
	release := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(release, goRootVersionFile), []byte("go1.27.0\ntime 2026-08-01T00:00:00Z\n"), 0o600))
	loader := keyPackage("net/http", filepath.Join(release, "src", "net", "http"), []string{"server.go"}, nil)
	loader.Module = nil
	loader.standard = true
	assert.Equal(t, "std go1.27.0 "+filepath.ToSlash(release), keyer.immutableIdentity(loader))

	development := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(development, goRootVersionFile), []byte("devel go1.28-146327d7b3\n"), 0o600))
	loader.directory = filepath.Join(development, "src", "net", "http")
	assert.Empty(t, keyer.immutableIdentity(loader), "a development toolchain can change in place")

	loader.directory = filepath.Join(t.TempDir(), "elsewhere")
	assert.Empty(t, keyer.immutableIdentity(loader))
}

func TestFileDigestMemoReadsAgainOnlyWhenTheStatChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.go")
	writeKeyFile(t, path, "package a\n")
	memo := newFileDigestMemo()
	first, err := memo.digest(path)
	require.NoError(t, err)
	again, err := memo.digest(path)
	require.NoError(t, err)
	assert.Equal(t, first, again)

	writeKeyFile(t, path, "package b\n")
	later := time.Now().Add(-30 * time.Second)
	require.NoError(t, os.Chtimes(path, later, later))
	changed, err := memo.digest(path)
	require.NoError(t, err)
	assert.NotEqual(t, first, changed)

	_, err = memo.digest(filepath.Join(t.TempDir(), "missing.go"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestFileDigestMemoStartsAgainWhenFull(t *testing.T) {
	memo := newFileDigestMemo()
	for index := range maxFileDigests {
		memo.digests[fmt.Sprintf("/nowhere/%d.go", index)] = fileDigest{}
	}
	path := filepath.Join(t.TempDir(), "file.go")
	writeKeyFile(t, path, "package a\n")
	_, err := memo.digest(path)
	require.NoError(t, err)
	assert.Len(t, memo.digests, 1)
}
