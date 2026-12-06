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
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSessionAbsorbsImportsOfHeldPackages(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	pBody := diamondFiles()["p/p.go"]
	sBody := diamondFiles()["s/s.go"]
	testCases := []struct {
		name    string
		file    string
		content string
	}{
		{
			name:    "new import of a package another root imports",
			file:    "p/p.go",
			content: strings.Replace(pBody, "import \"strings\"", "import (\n\t\"fmt\"\n\t\"strings\"\n)\n\nvar _ = fmt.Sprint", 1),
		},
		{
			name:    "removed import",
			file:    "p/p.go",
			content: "package p\n\ntype T struct {\n\tName string\n}\n\nfunc New() T {\n\treturn T{Name: \"p\"}\n}\n",
		},
		{
			name:    "new import of a root",
			file:    "s/s.go",
			content: strings.Replace(sBody, "import \"fmt\"", "import (\n\t\"fmt\"\n\n\t\"example.com/diamond/p\"\n)\n\nvar Made = p.New()", 1),
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			root := writeModule(t, diamondFiles())
			overlay := moduleOverlay(t, root)
			session, _, _ := seedSession(t, root, overlay, SessionOptions{})

			edited := editedOverlay(overlay, filepath.Join(root, filepath.FromSlash(testCase.file)), testCase.content)
			roots, result := reload(t, session, edited)
			assert.False(t, result.Rebuilt)
			assert.Zero(t, result.Stats.GoListInvocations)
			assert.Zero(t, result.Stats.ExportDecodes)
			assert.Equal(t, describeRoots(freshLoad(t, root, edited)), describeRoots(roots))
		})
	}
}

func TestSessionAbsorbedRootImportPropagatesLaterAPIChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	sPath := filepath.Join(root, "s", "s.go")
	importing := editedOverlay(overlay, sPath, strings.Replace(diamondFiles()["s/s.go"], "import \"fmt\"",
		"import (\n\t\"fmt\"\n\n\t\"example.com/diamond/p\"\n)\n\nvar Made = p.New()", 1))
	_, result := reload(t, session, importing)
	require.False(t, result.Rebuilt)

	pPath := filepath.Join(root, "p", "p.go")
	changedAPI := editedOverlay(importing, pPath, strings.Replace(diamondFiles()["p/p.go"], "\tName string\n", "\tName string\n\tAge  int\n", 1))
	roots, result := reload(t, session, changedAPI)
	assert.Contains(t, result.Rechecked, diamondModule+"/s", "a root that newly imports p is re-checked when p's API changes")
	assert.Equal(t, describeRoots(freshLoad(t, root, changedAPI)), describeRoots(roots))
}

func TestSessionRebuildsForImportsItDoesNotHold(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	pPath := filepath.Join(root, "p", "p.go")
	edited := editedOverlay(overlay, pPath, strings.Replace(diamondFiles()["p/p.go"], "import \"strings\"",
		"import (\n\t\"encoding/csv\"\n\t\"strings\"\n)\n\nvar Reader *csv.Reader", 1))
	roots, result := reload(t, session, edited)
	assert.True(t, result.Rebuilt)
	assert.Equal(t, 1, result.Stats.GoListInvocations, "only the new import is listed")
	assert.Equal(t, describeRoots(freshLoad(t, root, edited)), describeRoots(roots))

	bodyEdit := editedOverlay(edited, pPath, strings.Replace(string(edited[pPath]), "ToUpper", "ToLower", 1))
	roots, result = reload(t, session, bodyEdit)
	assert.False(t, result.Rebuilt, "the rebuilt session reloads incrementally")
	assert.Equal(t, []string{diamondP}, result.Rechecked)
	assert.Equal(t, describeRoots(freshLoad(t, root, bodyEdit)), describeRoots(roots))
}

func TestSessionImportChangesGoListMustReport(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	pBody := diamondFiles()["p/p.go"]
	testCases := []struct {
		name    string
		file    string
		content string
		extra   map[string]string
	}{
		{
			name:    "import cycle among roots",
			file:    "p/p.go",
			content: strings.Replace(pBody, "import \"strings\"", "import (\n\t\"strings\"\n\n\t\"example.com/diamond/r\"\n)\n\nvar _ = r.Use", 1),
		},
		{
			name:    "internal package of another tree",
			file:    "q/q.go",
			content: "package q\n\nimport (\n\t\"example.com/diamond/p\"\n\t\"example.com/diamond/s/internal/hidden\"\n)\n\nvar _ = hidden.Value\n\nfunc Make() p.T {\n\treturn p.New()\n}\n",
			extra:   map[string]string{"s/internal/hidden/hidden.go": "package hidden\n\nconst Value = 1\n"},
		},
		{
			name:    "package that does not exist",
			file:    "p/p.go",
			content: strings.Replace(pBody, "import \"strings\"", "import (\n\t\"strings\"\n\n\t\"example.com/nowhere\"\n)\n\nvar _ = nowhere.Value", 1),
		},
		{
			name:    "cgo",
			file:    "p/p.go",
			content: strings.Replace(pBody, "import \"strings\"", "import (\n\t\"C\"\n\t\"strings\"\n)", 1),
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			files := diamondFiles()
			maps.Copy(files, testCase.extra)
			root := writeModule(t, files)
			overlay := moduleOverlay(t, root)
			session, _, _ := seedSession(t, root, overlay, SessionOptions{})

			edited := editedOverlay(overlay, filepath.Join(root, filepath.FromSlash(testCase.file)), testCase.content)
			_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: edited, Universe: "universe"})
			require.ErrorIs(t, err, ErrSessionStale)
		})
	}
}

func TestSessionRebuildsPastItsBudgets(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	testCases := []struct {
		name    string
		options SessionOptions
		file    string
		edit    func(string) string
	}{
		{
			name:    "file set growth",
			options: SessionOptions{MaxFileSetGrowth: 1},
			file:    "s/s.go",
			edit:    func(source string) string { return strings.Replace(source, "(1)", "(3)", 1) },
		},
		{
			name:    "superseded packages",
			options: SessionOptions{MaxSupersededBytes: 1},
			file:    "p/p.go",
			edit:    func(source string) string { return strings.Replace(source, `"p"`, `"q"`, 1) },
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			root := writeModule(t, diamondFiles())
			overlay := moduleOverlay(t, root)
			session, _, _ := seedSession(t, root, overlay, testCase.options)
			path := filepath.Join(root, filepath.FromSlash(testCase.file))

			first := editedOverlay(overlay, path, testCase.edit(diamondFiles()[testCase.file]))
			_, result := reload(t, session, first)
			require.False(t, result.Rebuilt)

			second := editedOverlay(first, path, string(first[path])+"\nvar Later = 1\n")
			roots, result := reload(t, session, second)
			assert.True(t, result.Rebuilt, "a session past its budget rebuilds from its listing")
			assert.Zero(t, result.Stats.GoListInvocations)
			assert.Equal(t, describeRoots(freshLoad(t, root, second)), describeRoots(roots))
		})
	}
}

func TestSessionEditToARootBlamedForAListingErrorGoesStale(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := diamondFiles()
	files["s/s.go"] = "package s\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/nowhere\"\n)\n\nvar _ = nowhere.Value\n\nfunc Show() string {\n\treturn fmt.Sprint(1)\n}\n"
	root := writeModule(t, files)
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	sPath := filepath.Join(root, "s", "s.go")
	edited := editedOverlay(overlay, sPath, "// Package s moves its imports down a line.\n"+files["s/s.go"])
	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: edited, Universe: "universe"})
	require.ErrorIs(t, err, ErrSessionStale)
	assert.ErrorContains(t, err, reasonListingErrorSource)
}

func TestInternalImportAllowed(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		importer string
		imported string
		allowed  bool
	}{
		{importer: "example.com/m/a", imported: "example.com/m/b", allowed: true},
		{importer: "example.com/m/a", imported: "example.com/m/internal/x", allowed: true},
		{importer: "example.com/m", imported: "example.com/m/internal/x", allowed: true},
		{importer: "example.com/other", imported: "example.com/m/internal/x", allowed: false},
		{importer: "example.com/m/a", imported: "example.com/m/b/internal/x", allowed: false},
		{importer: "example.com/m/b/c", imported: "example.com/m/b/internal/x", allowed: true},
		{importer: "example.com/m/a", imported: "internal/abi", allowed: false},
		{importer: "example.com/m/internal", imported: "example.com/m/internal", allowed: true},
		{importer: "example.com/m/a", imported: "example.com/m/internal/x/internal/y", allowed: false},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.allowed, internalImportAllowed(testCase.importer, testCase.imported), "%s importing %s", testCase.importer, testCase.imported)
	}
}
