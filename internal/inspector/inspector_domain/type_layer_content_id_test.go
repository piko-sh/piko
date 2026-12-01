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

package inspector_domain

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"

	"piko.sh/safedisk"
)

func parsedPackage(t *testing.T, file string, content string) *packages.Package {
	t.Helper()
	fset := token.NewFileSet()
	syntax, err := parser.ParseFile(fset, file, content, parser.ParseComments)
	require.NoError(t, err)
	return &packages.Package{PkgPath: "example.com/m/a", Fset: fset, Syntax: []*ast.File{syntax}}
}

func moduleEncodeKey(t *testing.T, pkg *packages.Package, sourceHashes map[string]uint64) string {
	t.Helper()
	builder := &moduleEncodeKeyBuilder{
		factory:        nil,
		overlay:        nil,
		sourceHashes:   sourceHashes,
		replaceTargets: nil,
		digests:        map[string]string{},
		storeKey:       "store",
		moduleName:     "example.com/m",
	}
	key, err := builder.key(pkg)
	require.NoError(t, err)
	return key
}

func TestModuleEncodeKeyNamesTheBytesTheLoaderParsed(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "a.go")
	loaded := "package a\n\nvar X = 1\n"
	saved := "package a\n\nvar X = \"saved after the load\"\n"
	require.NoError(t, os.WriteFile(file, []byte(loaded), 0o600))
	pkg := parsedPackage(t, file, loaded)
	keyOfLoadedContent := moduleEncodeKey(t, pkg, nil)

	require.NoError(t, os.WriteFile(file, []byte(saved), 0o600))
	keyOfSavedContent := moduleEncodeKey(t, pkg, nil)
	keyAfterTheSave := moduleEncodeKey(t, pkg, map[string]uint64{file: xxhash.Sum64String(loaded)})

	assert.Equal(t, keyOfLoadedContent, keyAfterTheSave, "the key names the bytes the encoding came from")
	assert.NotEqual(t, keyOfSavedContent, keyAfterTheSave, "the encoding of the loaded bytes never takes the saved content's key")
}

func TestPackageContentIDPrefersTheOverlayOverTheDisk(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "a.go")
	require.NoError(t, os.WriteFile(file, []byte("package a\n"), 0o600))
	pkg := parsedPackage(t, file, "package a\n")

	fromDisk, err := packageContentID(pkg, contentSources{factory: nil, overlay: nil, sourceHashes: nil, replaceTargets: nil})
	require.NoError(t, err)
	fromOverlay, err := packageContentID(pkg, contentSources{factory: nil, overlay: map[string][]byte{file: []byte("package a\n\nvar Y = 2\n")}, sourceHashes: nil, replaceTargets: nil})
	require.NoError(t, err)

	assert.NotEqual(t, fromDisk, fromOverlay)
}

func TestPackageContentID_ReadsFilesOutsideTheProjectOnlyUnderAReplaceTarget(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	replaceTarget := t.TempDir()
	elsewhere := t.TempDir()
	targetFile := filepath.Join(replaceTarget, "nested", "lib.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(targetFile), 0o700))
	require.NoError(t, os.WriteFile(targetFile, []byte("package lib\n"), 0o600))
	strayFile := filepath.Join(elsewhere, "stray.go")
	require.NoError(t, os.WriteFile(strayFile, []byte("package stray\n"), 0o600))
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{AllowedPaths: []string{project}, CWD: project, Enabled: true})
	require.NoError(t, err)
	sources := contentSources{factory: factory, overlay: nil, sourceHashes: nil, replaceTargets: []string{replaceTarget}}

	first, err := packageContentID(&packages.Package{PkgPath: "example.com/lib", GoFiles: []string{targetFile}}, sources)
	require.NoError(t, err, "a type-checked replace target package is outside the project sandbox but still identified")
	require.NoError(t, os.WriteFile(targetFile, []byte("package lib\n\nvar Edited = 1\n"), 0o600))
	second, err := packageContentID(&packages.Package{PkgPath: "example.com/lib", GoFiles: []string{targetFile}}, sources)
	require.NoError(t, err)
	assert.NotEqual(t, first, second)

	_, err = packageContentID(&packages.Package{PkgPath: "example.com/stray", GoFiles: []string{strayFile}}, sources)
	require.ErrorIs(t, err, safedisk.ErrPathNotAllowed, "a file outside the project and every replace target is refused")
}
