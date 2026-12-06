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
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

const (
	diamondModule = "example.com/diamond"
	diamondP      = diamondModule + "/p"
	diamondQ      = diamondModule + "/q"
	diamondR      = diamondModule + "/r"
)

func diamondFiles() map[string]string {
	return map[string]string{
		"go.mod":   "module " + diamondModule + "\n\ngo 1.22\n",
		"p/p.go":   "package p\n\nimport \"strings\"\n\ntype T struct {\n\tName string\n}\n\nfunc New() T {\n\treturn T{Name: strings.ToUpper(\"p\")}\n}\n",
		"q/q.go":   "package q\n\nimport \"example.com/diamond/p\"\n\nfunc Make() p.T {\n\treturn p.New()\n}\n",
		"r/r.go":   "package r\n\nimport (\n\t\"example.com/diamond/p\"\n\t\"example.com/diamond/q\"\n)\n\nvar Value p.T = q.Make()\n\nfunc Use(value p.T) string {\n\treturn value.Name\n}\n",
		"s/s.go":   "package s\n\nimport \"fmt\"\n\nfunc Show() string {\n\treturn fmt.Sprint(1)\n}\n",
		"p/doc.go": "package p\n",
	}
}

func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return root
}

func moduleOverlay(t *testing.T, root string) map[string][]byte {
	t.Helper()
	overlay := map[string][]byte{}
	require.NoError(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		content, readErr := os.ReadFile(path)
		overlay[path] = content
		return readErr
	}))
	return overlay
}

func editedOverlay(overlay map[string][]byte, path string, content string) map[string][]byte {
	edited := maps.Clone(overlay)
	edited[path] = []byte(content)
	return edited
}

func moduleConfig(root string, overlay map[string][]byte) *packages.Config {
	return &packages.Config{
		Dir:     root,
		Env:     append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod"),
		Overlay: overlay,
	}
}

func seedSession(t *testing.T, root string, overlay map[string][]byte, options SessionOptions) (*Session, []*packages.Package, LoadStats) {
	t.Helper()
	if options.Universe == "" {
		options.Universe = "universe"
	}
	session, roots, stats, err := NewSession(t.Context(), moduleConfig(root, overlay), options, "./...")
	require.NoError(t, err)
	return session, roots, stats
}

func reload(t *testing.T, session *Session, overlay map[string][]byte) ([]*packages.Package, ReloadResult) {
	t.Helper()
	roots, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: overlay, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err)
	return roots, result
}

func freshLoad(t *testing.T, root string, overlay map[string][]byte) []*packages.Package {
	t.Helper()
	roots, _, err := LoadWithStats(t.Context(), moduleConfig(root, overlay), LoadOptions{}, "./...")
	require.NoError(t, err)
	return roots
}

func describeRoots(roots []*packages.Package) []string {
	var lines []string
	for _, root := range roots {
		qualifier := func(pkg *types.Package) string { return pkg.Path() }
		scope := root.Types.Scope()
		for _, name := range scope.Names() {
			object := scope.Lookup(name)
			position := root.Fset.Position(object.Pos())
			lines = append(lines, fmt.Sprintf("%s %s %s:%d:%d", root.PkgPath, types.ObjectString(object, qualifier),
				filepath.Base(position.Filename), position.Line, position.Column))
			if named, ok := object.Type().(*types.Named); ok {
				for method := range named.Methods() {
					methodPosition := root.Fset.Position(method.Pos())
					lines = append(lines, fmt.Sprintf("%s method %s %d:%d", root.PkgPath, types.ObjectString(method, qualifier),
						methodPosition.Line, methodPosition.Column))
				}
			}
		}
		for _, packageError := range root.Errors {
			lines = append(lines, root.PkgPath+" error "+packageError.Msg)
		}
	}
	slices.Sort(lines)
	return lines
}

func requireOneIdentityPerPath(t *testing.T, roots []*packages.Package) {
	t.Helper()
	for _, root := range roots {
		seen := map[string]map[*types.Package]bool{}
		var walk func(pkg *types.Package)
		walk = func(pkg *types.Package) {
			for _, imported := range pkg.Imports() {
				if seen[imported.Path()] == nil {
					seen[imported.Path()] = map[*types.Package]bool{}
				}
				if seen[imported.Path()][imported] {
					continue
				}
				seen[imported.Path()][imported] = true
				walk(imported)
			}
		}
		walk(root.Types)
		for path, identities := range seen {
			require.Len(t, identities, 1, "%s sees %d packages for %s", root.PkgPath, len(identities), path)
		}
	}
}

func rootByPath(roots []*packages.Package, path string) *packages.Package {
	for _, root := range roots {
		if root.PkgPath == path {
			return root
		}
	}
	return nil
}

func TestSessionDiamondBodyEditKeepsOneImporteePerPath(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, seeded, _ := seedSession(t, root, overlay, SessionOptions{})
	seededP := rootByPath(seeded, diamondP).Types

	pPath := filepath.Join(root, "p", "p.go")
	bodyEdit := editedOverlay(overlay, pPath, strings.Replace(diamondFiles()["p/p.go"], `"p"`, `"edited"`, 1))
	afterP, result := reload(t, session, bodyEdit)
	assert.Equal(t, []string{diamondP}, result.Rechecked)
	assert.Empty(t, result.APIChanged)
	assert.NotSame(t, seededP, rootByPath(afterP, diamondP).Types)
	assert.Same(t, seededP, session.importees.lookup(diamondP))
	requireOneIdentityPerPath(t, afterP)

	rPath := filepath.Join(root, "r", "r.go")
	rEdit := editedOverlay(bodyEdit, rPath, strings.Replace(diamondFiles()["r/r.go"], "return value.Name", "var copied p.T = q.Make()\n\treturn copied.Name + value.Name", 1))
	afterR, result := reload(t, session, rEdit)
	assert.Equal(t, []string{diamondR}, result.Rechecked)
	assert.Empty(t, rootByPath(afterR, diamondR).Errors)
	requireOneIdentityPerPath(t, afterR)
	assert.Equal(t, describeRoots(freshLoad(t, root, rEdit)), describeRoots(afterR))
}

func TestSessionDiamondAPIChangeRechecksDependents(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	pPath := filepath.Join(root, "p", "p.go")
	apiEdit := editedOverlay(overlay, pPath, strings.Replace(diamondFiles()["p/p.go"], "\tName string\n", "\tName string\n\tAge  int\n", 1))
	roots, result := reload(t, session, apiEdit)
	assert.Equal(t, []string{diamondP, diamondQ, diamondR}, result.Rechecked)
	assert.Equal(t, []string{diamondP, diamondQ, diamondR}, result.APIChanged)
	requireOneIdentityPerPath(t, roots)
	for _, checked := range roots {
		assert.Empty(t, checked.Errors, checked.PkgPath)
	}
	assert.Equal(t, describeRoots(freshLoad(t, root, apiEdit)), describeRoots(roots))
	assert.Same(t, rootByPath(roots, diamondP), rootByPath(roots, diamondQ).Imports[diamondP])
	assert.Same(t, rootByPath(roots, diamondQ), rootByPath(roots, diamondR).Imports[diamondQ])
}

func TestSessionLineShiftingBodyEditReplacesTheImportee(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := diamondFiles()
	files["p/p.go"] += "\nfunc Later() int {\n\treturn 1\n}\n"
	root := writeModule(t, files)
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	pPath := filepath.Join(root, "p", "p.go")
	shifted := editedOverlay(overlay, pPath, strings.Replace(files["p/p.go"], "\treturn T{", "\tconst extra = 1\n\t_ = extra\n\treturn T{", 1))
	roots, result := reload(t, session, shifted)
	assert.Equal(t, []string{diamondP, diamondQ, diamondR}, result.APIChanged)
	assert.Equal(t, describeRoots(freshLoad(t, root, shifted)), describeRoots(roots))
}

func TestSessionReloadRunsNoGoListAndDecodesNoExportData(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, seedStats := seedSession(t, root, overlay, SessionOptions{})
	assert.Equal(t, 1, seedStats.GoListInvocations)
	assert.Positive(t, seedStats.ExportDecodes)
	assert.Equal(t, 4, seedStats.PackagesTypeChecked)

	pPath := filepath.Join(root, "p", "p.go")
	bodyEdit := editedOverlay(overlay, pPath, strings.Replace(diamondFiles()["p/p.go"], `"p"`, `"body"`, 1))
	_, body := reload(t, session, bodyEdit)
	assert.Equal(t, [3]int{0, 0, 1}, loadCounters(body.Stats))
	assert.Equal(t, xxhash.Sum64(bodyEdit[pPath]), body.Stats.SourceHashes[pPath])
	assert.Len(t, body.Stats.SourceHashes, len(overlay))

	exported := editedOverlay(bodyEdit, pPath, strings.Replace(diamondFiles()["p/p.go"], "\tName string\n", "\tName  string\n\tColour string\n", 1))
	_, api := reload(t, session, exported)
	assert.Equal(t, [3]int{0, 0, 3}, loadCounters(api.Stats))

	_, unchanged := reload(t, session, exported)
	assert.Empty(t, unchanged.Rechecked)
	assert.Equal(t, [3]int{0, 0, 0}, loadCounters(unchanged.Stats))
}

func loadCounters(stats LoadStats) [3]int {
	return [3]int{stats.GoListInvocations, stats.ExportDecodes, stats.PackagesTypeChecked}
}

func TestSessionReloadSeesDiskEdits(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	session, _, _ := seedSession(t, root, nil, SessionOptions{})

	sPath := filepath.Join(root, "s", "s.go")
	require.NoError(t, os.WriteFile(sPath, []byte("package s\n\nimport \"fmt\"\n\nfunc Show() string {\n\treturn fmt.Sprint(2)\n}\n\nfunc Extra() int { return 2 }\n"), 0o600))
	roots, result := reload(t, session, nil)
	assert.Equal(t, []string{diamondModule + "/s"}, result.Rechecked)
	assert.Equal(t, describeRoots(freshLoad(t, root, nil)), describeRoots(roots))
}

func TestSessionFallbacks(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	testCases := []struct {
		name    string
		options SessionOptions
		prepare func(t *testing.T, root string, session *Session, overlay map[string][]byte) ReloadRequest
		reason  string
	}{
		{
			name: "session key change",
			prepare: func(_ *testing.T, _ string, _ *Session, overlay map[string][]byte) ReloadRequest {
				return ReloadRequest{Overlay: overlay, Universe: "another universe"}
			},
			reason: reasonUniverseChanged,
		},
		{
			name: "missing export file",
			prepare: func(_ *testing.T, _ string, session *Session, overlay map[string][]byte) ReloadRequest {
				session.statFile = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
				return ReloadRequest{Overlay: overlay, Universe: "universe"}
			},
			reason: reasonExportDataMissing,
		},
		{
			name: "new virtual package",
			prepare: func(_ *testing.T, root string, _ *Session, overlay map[string][]byte) ReloadRequest {
				edited := editedOverlay(overlay, filepath.Join(root, "pages", "home", "home.go"), "package home\n")
				return ReloadRequest{Overlay: edited, Universe: "universe"}
			},
			reason: reasonOverlaySetChanged,
		},
		{
			name: "new cgo file",
			prepare: func(_ *testing.T, root string, _ *Session, overlay map[string][]byte) ReloadRequest {
				edited := editedOverlay(overlay, filepath.Join(root, "p", "native.go"), "package p\n\n// int answer(void) { return 42; }\nimport \"C\"\n")
				return ReloadRequest{Overlay: edited, Universe: "universe"}
			},
			reason: reasonSelectionUncertain,
		},
		{
			name: "package clause change",
			prepare: func(_ *testing.T, root string, _ *Session, overlay map[string][]byte) ReloadRequest {
				edited := editedOverlay(overlay, filepath.Join(root, "s", "s.go"), "package renamed\n\nfunc Show() string {\n\treturn \"\"\n}\n")
				return ReloadRequest{Overlay: edited, Universe: "universe"}
			},
			reason: reasonSelectionUncertain,
		},
		{
			name: "every file excluded",
			prepare: func(_ *testing.T, root string, _ *Session, overlay map[string][]byte) ReloadRequest {
				edited := editedOverlay(overlay, filepath.Join(root, "s", "s.go"), "//go:build ignore\n\npackage s\n")
				return ReloadRequest{Overlay: edited, Universe: "universe"}
			},
			reason: reasonSelectionUncertain,
		},
		{
			name: "changed file outside the root packages",
			prepare: func(_ *testing.T, root string, _ *Session, overlay map[string][]byte) ReloadRequest {
				edited := editedOverlay(overlay, filepath.Join(root, "elsewhere", "e.go"), "package elsewhere\n")
				return ReloadRequest{Overlay: edited, Universe: "universe"}
			},
			reason: reasonOverlaySetChanged,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			files := diamondFiles()
			files["p/ignored.go"] = "//go:build ignore\n\npackage p\n"
			root := writeModule(t, files)
			overlay := moduleOverlay(t, root)
			session, _, _ := seedSession(t, root, overlay, testCase.options)
			request := testCase.prepare(t, root, session, overlay)

			_, _, err := session.Reload(t.Context(), request)
			require.ErrorIs(t, err, ErrSessionStale)
			assert.ErrorContains(t, err, testCase.reason)

			_, _, err = session.Reload(t.Context(), ReloadRequest{Overlay: overlay, Universe: "universe"})
			require.ErrorIs(t, err, ErrSessionStale, "a stale session stays stale")
		})
	}
}

func TestSessionDependencyImportingARootIsUnsupported(t *testing.T) {
	t.Parallel()

	rootPackage := &packages.Package{PkgPath: "example.com/m/a"}
	dependency := &packages.Package{PkgPath: "example.com/dep", Imports: map[string]*packages.Package{"example.com/m/a": rootPackage}}
	session := &Session{
		external: map[string]*loaderPkg{"example.com/dep": {Package: dependency}},
		roots:    map[string]*sessionRoot{"example.com/m/a": {meta: &loaderPkg{Package: rootPackage}}},
	}
	assert.True(t, session.externalImportsRoot())
	assert.Contains(t, session.staleError(reasonUnsupportedGraph).Error(), reasonUnsupportedGraph)
}

func TestSessionCancelledReloadLeavesTheSessionUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	edited := editedOverlay(overlay, filepath.Join(root, "p", "p.go"), strings.Replace(diamondFiles()["p/p.go"], "\tName string\n", "\tName string\n\tAge  int\n", 1))
	cause := errors.New("reload superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	_, _, err := session.Reload(ctx, ReloadRequest{Overlay: edited, Universe: "universe"})
	require.ErrorIs(t, err, cause)

	roots, result := reload(t, session, edited)
	assert.Equal(t, []string{diamondP, diamondQ, diamondR}, result.Rechecked)
	assert.Equal(t, describeRoots(freshLoad(t, root, edited)), describeRoots(roots))
}

func TestSessionsReloadConcurrently(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	type module struct {
		session *Session
		root    string
		overlay map[string][]byte
	}
	modules := make([]module, 2)
	for index := range modules {
		root := writeModule(t, diamondFiles())
		overlay := moduleOverlay(t, root)
		session, _, _ := seedSession(t, root, overlay, SessionOptions{})
		modules[index] = module{session: session, root: root, overlay: overlay}
	}

	errs := make(chan error, 8)
	for index := range 8 {
		target := modules[index%2]
		go func() {
			content := strings.Replace(diamondFiles()["p/p.go"], `"p"`, fmt.Sprintf("%q", fmt.Sprint(index)), 1)
			edited := editedOverlay(target.overlay, filepath.Join(target.root, "p", "p.go"), content)
			roots, _, err := target.session.Reload(t.Context(), ReloadRequest{Overlay: edited, Universe: "universe"})
			if err == nil && rootByPath(roots, diamondP) == nil {
				err = fmt.Errorf("no root %s", diamondP)
			}
			errs <- err
		}()
	}
	for range 8 {
		require.NoError(t, <-errs)
	}
}

func TestSessionReloadWithoutATypeCheckSlotLeavesTheSessionUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})
	edited := editedOverlay(overlay, filepath.Join(root, "p", "p.go"), strings.Replace(diamondFiles()["p/p.go"], `"p"`, `"denied"`, 1))
	deny := SlotAcquirer(func(context.Context) (func(), error) { return nil, errors.New("budget closed") })

	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: edited, Universe: "universe", Load: LoadOptions{AcquireTypeCheckSlot: deny}})
	require.ErrorIs(t, err, errSlotDenied)

	roots, result := reload(t, session, edited)
	assert.Equal(t, []string{diamondP}, result.Rechecked)
	assert.Equal(t, describeRoots(freshLoad(t, root, edited)), describeRoots(roots))
}

func TestSessionSeededWithoutATypeCheckSlotIsStale(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	deny := SlotAcquirer(func(context.Context) (func(), error) { return nil, errors.New("build abandoned") })
	session, _, _ := seedSession(t, root, overlay, SessionOptions{Load: LoadOptions{AcquireTypeCheckSlot: deny}})

	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: overlay, Universe: "universe"})
	require.ErrorIs(t, err, ErrSessionStale)
	assert.Contains(t, err.Error(), reasonSeedSlotDenied)
}

func listedPackage(t *testing.T, directory, importPath string, files map[string]string) goListPkg {
	t.Helper()
	require.NoError(t, os.MkdirAll(directory, 0o750))
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600))
	}
	return goListPkg{ImportPath: importPath, Name: filepath.Base(importPath), Dir: directory, GoFiles: slices.Sorted(maps.Keys(files))}
}

func seedFromListing(t *testing.T, config *packages.Config, listed ...goListPkg) *Session {
	t.Helper()
	graph, err := graphFromListing(t.Context(), listed, config, LoadOptions{}, true, nil)
	require.NoError(t, err)
	graph.listedAt = time.Now()
	return newSessionFromGraph(graph, config, SessionOptions{Universe: "universe"}, nil)
}

func TestNewSessionFromGraphRecordsTheBytesTheLoadParsed(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n\nvar X = 1\n"})
	config := &packages.Config{ParseFile: func(fileSet *token.FileSet, filename string, src []byte) (*ast.File, error) {
		file, err := parser.ParseFile(fileSet, filename, src, parser.ParseComments)
		if writeErr := os.WriteFile(filename, []byte("package a\n\nvar X = \"saved\"\n"), 0o600); writeErr != nil {
			return file, writeErr
		}
		return file, err
	}}
	session := seedFromListing(t, config, listed)

	_, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/a"}, result.Rechecked, "a file saved while the seed was loading is seen by the first reload")
}

func TestNewSessionFromGraphGoesStaleWhenAFileWasAddedAfterTheListing(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n"})
	require.NoError(t, os.WriteFile(filepath.Join(directory, "b.go"), []byte("package a\n\nvar Added = 1\n"), 0o600))
	session := seedFromListing(t, &packages.Config{}, listed)

	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.ErrorIs(t, err, ErrSessionStale)
	assert.ErrorContains(t, err, reasonDirectoryChanged)
}

func TestNewSessionFromGraphKeepsFilesTheListingIgnored(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "a")
	listed := listedPackage(t, directory, "example.com/m/a", map[string]string{"a.go": "package a\n"})
	require.NoError(t, os.WriteFile(filepath.Join(directory, "ignored.go"), []byte("//go:build ignore\n\npackage a\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "a_test.go"), []byte("package a\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "_scratch.go"), []byte("package a\n"), 0o600))
	listed.IgnoredGoFiles = []string{"ignored.go"}
	settled := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(directory, "ignored.go"), settled, settled))
	session := seedFromListing(t, &packages.Config{}, listed)

	_, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: nil, Universe: "universe", Load: LoadOptions{}})
	require.NoError(t, err)
	assert.Empty(t, result.Rechecked)
}

func TestSessionReportsARootTypeErrorOnceOnSeedAndReload(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := diamondFiles()
	files["s/s.go"] = "package s\n\nimport \"fmt\"\n\nfunc Show() string {\n\treturn fmt.Sprint(1) + 2\n}\n"
	root := writeModule(t, files)
	overlay := moduleOverlay(t, root)
	_, seeded, _ := seedSession(t, root, overlay, SessionOptions{})
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})
	seededErrors := rootByPath(seeded, diamondModule+"/s").Errors
	require.Len(t, seededErrors, 1)

	sPath := filepath.Join(root, "s", "s.go")
	edited := editedOverlay(overlay, sPath, files["s/s.go"]+"\n")
	reloaded, result := reload(t, session, edited)
	require.Equal(t, []string{diamondModule + "/s"}, result.Rechecked)
	assert.Equal(t, seededErrors, rootByPath(reloaded, diamondModule+"/s").Errors)
}

const (
	randomModule = "example.com/random"
	randomSteps  = 40
)

var (
	randomRoots           = []string{"alpha", "beta", "gamma", "delta"}
	randomStandardImports = map[string]string{
		"bytes":          "bytes.Equal",
		"encoding/csv":   "csv.NewReader",
		"errors":         "errors.New",
		"fmt":            "fmt.Sprint",
		"net/url":        "url.Parse",
		"sort":           "sort.Ints",
		"strconv":        "strconv.Itoa",
		"strings":        "strings.ToUpper",
		"text/tabwriter": "tabwriter.NewWriter",
	}
)

type randomRoot struct {
	standard    map[string]bool
	roots       map[string]bool
	extraImport string
	fields      []string
	body        int
	extraValue  int
	commentPad  int
	typeError   bool
	extra       bool
	extraIgnore bool
}

type diskChange int

const (
	diskUnchanged diskChange = iota
	diskContentChanged
	diskFileAddedOrRemoved
)

type randomProject struct {
	roots map[string]*randomRoot
}

func newRandomProject() *randomProject {
	project := &randomProject{roots: make(map[string]*randomRoot, len(randomRoots))}
	for _, name := range randomRoots {
		project.roots[name] = &randomRoot{standard: map[string]bool{"strings": true}, roots: map[string]bool{}}
	}
	return project
}

func (p *randomProject) render(name string) string {
	root := p.roots[name]
	var source strings.Builder
	fmt.Fprintf(&source, "package %s\n\n%simport (\n", name, strings.Repeat("// pad\n", root.commentPad))
	for _, path := range slices.Sorted(maps.Keys(root.standard)) {
		fmt.Fprintf(&source, "\t%q\n", path)
	}
	for _, imported := range slices.Sorted(maps.Keys(root.roots)) {
		fmt.Fprintf(&source, "\t%q\n", randomModule+"/"+imported)
	}
	source.WriteString(")\n\n")
	for _, path := range slices.Sorted(maps.Keys(root.standard)) {
		fmt.Fprintf(&source, "var _ = %s\n", randomStandardImports[path])
	}
	for _, imported := range slices.Sorted(maps.Keys(root.roots)) {
		fmt.Fprintf(&source, "var Peer%s %s.T\n", strings.ToUpper(imported[:1])+imported[1:], imported)
	}
	source.WriteString("\n// T is the root's type.\ntype T struct {\n\tName string\n")
	for _, field := range root.fields {
		fmt.Fprintf(&source, "\t%s int\n", field)
	}
	fmt.Fprintf(&source, "}\n\n// Value returns a number.\nfunc Value() int {\n\treturn %d\n}\n", root.body)
	if root.typeError {
		source.WriteString("\nfunc broken() int {\n\treturn \"broken\"\n}\n")
	}
	return source.String()
}

func (p *randomProject) renderExtra(name string) string {
	root := p.roots[name]
	var source strings.Builder
	if root.extraIgnore {
		source.WriteString("//go:build never\n\n")
	}
	fmt.Fprintf(&source, "package %s\n\n", name)
	if root.extraImport != "" {
		fmt.Fprintf(&source, "import %q\n\nvar _ = %s\n\n", root.extraImport, randomStandardImports[root.extraImport])
	}
	fmt.Fprintf(&source, "// Extra is the extra file's value.\nvar Extra = %d\n", root.extraValue)
	return source.String()
}

func extraPath(directory, name string) string {
	return filepath.Join(directory, name, name+"_extra.go")
}

func (p *randomProject) syncExtra(t *testing.T, directory, name string) {
	t.Helper()
	path := extraPath(directory, name)
	if !p.roots[name].extra {
		require.NoError(t, os.Remove(path))
		return
	}
	require.NoError(t, os.WriteFile(path, []byte(p.renderExtra(name)), 0o600))
}

func (p *randomProject) editExtra(random *rand.Rand, name string) (string, diskChange) {
	root := p.roots[name]
	if !root.extra {
		root.extra = true
		return "extra file added", diskFileAddedOrRemoved
	}
	switch random.IntN(4) {
	case 0:
		root.extra = false
		return "extra file removed", diskFileAddedOrRemoved
	case 1:
		root.extraIgnore = !root.extraIgnore
		return fmt.Sprintf("extra file excluded %v", root.extraIgnore), diskContentChanged
	case 2:
		if root.extraImport != "" {
			root.extraImport = ""
			return "extra import removed", diskContentChanged
		}
		root.extraImport = slices.Sorted(maps.Keys(randomStandardImports))[random.IntN(len(randomStandardImports))]
		return "extra import added: " + root.extraImport, diskContentChanged
	default:
		root.extraValue++
		return "extra body edit", diskContentChanged
	}
}

func (p *randomProject) files() map[string]string {
	files := map[string]string{"go.mod": "module " + randomModule + "\n\ngo 1.22\n"}
	for _, name := range randomRoots {
		files[name+"/"+name+".go"] = p.render(name)
	}
	return files
}

func (p *randomProject) edit(random *rand.Rand) (string, string, diskChange) {
	index := random.IntN(len(randomRoots))
	name := randomRoots[index]
	if random.IntN(3) == 0 {
		description, change := p.editExtra(random, name)
		return name, description, change
	}
	description := p.editMain(random, index)
	return name, description, diskUnchanged
}

func (p *randomProject) editMain(random *rand.Rand, index int) string {
	name := randomRoots[index]
	root := p.roots[name]
	switch random.IntN(7) {
	case 0:
		root.body++
		return "body edit"
	case 1:
		root.fields = append(root.fields, fmt.Sprintf("Field%d", len(root.fields)))
		return "field added"
	case 2:
		if len(root.fields) > 0 {
			root.fields = root.fields[:len(root.fields)-1]
			return "field removed"
		}
		root.body++
		return "body edit"
	case 3:
		path := slices.Sorted(maps.Keys(randomStandardImports))[random.IntN(len(randomStandardImports))]
		root.standard[path] = !root.standard[path]
		if !root.standard[path] {
			delete(root.standard, path)
			return "standard import removed: " + path
		}
		return "standard import added: " + path
	case 4:
		if index == 0 {
			root.commentPad++
			return "lines moved"
		}
		imported := randomRoots[random.IntN(index)]
		if root.roots[imported] {
			delete(root.roots, imported)
			return "root import removed: " + imported
		}
		root.roots[imported] = true
		return "root import added: " + imported
	case 5:
		root.typeError = !root.typeError
		return fmt.Sprintf("type error %v", root.typeError)
	default:
		root.commentPad++
		return "lines moved"
	}
}

func overlayOf(root string, files map[string]string) map[string][]byte {
	overlay := make(map[string][]byte, len(files))
	for name, content := range files {
		if strings.HasSuffix(name, ".go") {
			overlay[filepath.Join(root, filepath.FromSlash(name))] = []byte(content)
		}
	}
	return overlay
}

func describeWithErrorPositions(roots []*packages.Package) []string {
	lines := describeRoots(roots)
	for _, root := range roots {
		for _, packageError := range root.Errors {
			lines = append(lines, root.PkgPath+" error at "+packageError.Pos)
		}
		for _, name := range root.Types.Scope().Names() {
			object := root.Types.Scope().Lookup(name)
			lines = append(lines, root.PkgPath+" "+name+" "+types.TypeString(object.Type().Underlying(), (*types.Package).Path))
		}
	}
	slices.Sort(lines)
	return lines
}

func randomDiskChanges(random *rand.Rand, change diskChange, path string) *DiskChanges {
	switch {
	case change == diskFileAddedOrRemoved || random.IntN(4) == 0:
		return nil
	case change == diskContentChanged:
		return &DiskChanges{Paths: []string{path}}
	default:
		return &DiskChanges{Paths: nil}
	}
}

func TestSessionMatchesFreshLoadsOverRandomEdits(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	for _, seed := range []uint64{1, 2, 3} {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			random := rand.New(rand.NewPCG(seed, seed*7919))
			project := newRandomProject()
			root := writeModule(t, project.files())
			overlay := overlayOf(root, project.files())
			session, _, _ := seedSession(t, root, overlay, SessionOptions{})
			var history []string
			counts := map[string]int{}
			for step := range randomSteps {
				name, edit, change := project.edit(random)
				history = append(history, fmt.Sprintf("%d %s: %s", step, name, edit))
				overlay = overlayOf(root, project.files())
				if change != diskUnchanged {
					project.syncExtra(t, root, name)
				}
				request := ReloadRequest{Overlay: overlay, Universe: "universe", DiskChanges: randomDiskChanges(random, change, extraPath(root, name))}

				roots, result, err := session.Reload(t.Context(), request)
				switch {
				case errors.Is(err, ErrSessionStale):
					counts["stale"]++
					session, roots, _ = seedSession(t, root, overlay, SessionOptions{})
				case err != nil:
					require.NoError(t, err, strings.Join(history, "\n"))
				case result.Rebuilt:
					counts["rebuilt"]++
				default:
					counts["reloaded"]++
				}
				if len(result.Reselected) > 0 {
					counts["reselected"]++
				}
				if request.DiskChanges != nil {
					counts["change set"]++
				}
				require.Equal(t, describeWithErrorPositions(freshLoad(t, root, overlay)), describeWithErrorPositions(roots),
					"after edits:\n%s", strings.Join(history, "\n"))
			}
			t.Logf("seed %d: %v", seed, counts)
			require.Zero(t, counts["stale"], "every edit the model makes is one a session absorbs or rebuilds for")
			require.Positive(t, counts["reselected"], "the model adds, removes and excludes files")
			require.Positive(t, counts["change set"], "the model names the files it changes on disk")
		})
	}
}
