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
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWalkPatternSkipsWhatTheGoCommandSkips(t *testing.T) {
	t.Parallel()

	root := writeModule(t, map[string]string{
		"go.mod":              "module example.com/walk\n\ngo 1.22\n",
		"a/a.go":              "package a\n",
		"node_modules/m/m.go": "package m\n",
		"testdata/t/t.go":     "package t\n",
		"_hidden/h.go":        "package hidden\n",
		".dot/d.go":           "package dot\n",
		"nested/go.mod":       "module example.com/nested\n",
		"nested/n.go":         "package nested\n",
	})
	observer := &listingObserver{
		settledBefore:  time.Time{},
		overlay:        nil,
		overlayEntries: nil,
		headers:        newHeaderDigestMemo(),
		maxDirectories: defaultMaxListingDirectories,
		directories:    0,
	}
	recorded := map[string]*recordedDirectory{}
	nested, err := observer.walkPattern(t.Context(), root, recorded, nil)
	require.NoError(t, err)

	walked := make([]string, 0, len(recorded))
	for path := range recorded {
		relative, relErr := filepath.Rel(root, path)
		require.NoError(t, relErr)
		walked = append(walked, filepath.ToSlash(relative))
	}
	assert.ElementsMatch(t, []string{".", "a", "node_modules", "node_modules/m"}, walked)
	assert.Equal(t, []string{filepath.Join(root, "nested", "go.mod")}, nested)
	assert.Equal(t, []string{".dot/", "_hidden/", "a/", "go.mod", "nested/", "node_modules/", "testdata/"}, recorded[root].Entries)
}

func TestListingObserverReadsTheOverlayFirst(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600))
	virtual := filepath.Join(root, "pages", "home.go")
	overlay := map[string][]byte{filepath.Join(root, "a.go"): []byte("package a\n\nimport \"os\"\n"), virtual: []byte("package pages\n")}
	observer := &listingObserver{
		settledBefore:  time.Time{},
		overlay:        overlay,
		overlayEntries: overlayEntriesByDirectory(overlay),
		headers:        newHeaderDigestMemo(),
		maxDirectories: defaultMaxListingDirectories,
		directories:    0,
	}
	recorded := map[string]*recordedDirectory{}
	_, err := observer.walkPattern(t.Context(), root, recorded, nil)
	require.NoError(t, err)

	require.Contains(t, recorded, filepath.Join(root, "pages"), "a directory only the overlay holds is walked")
	assert.Equal(t, []recordedSource{{Name: "a.go", ModTime: 0, Size: -1, Header: headerDigest(overlay[filepath.Join(root, "a.go")])}}, recorded[root].Sources)
}

func TestHeaderDigestCoversWhatGoListReads(t *testing.T) {
	t.Parallel()

	base := headerDigest([]byte("//go:build linux\n\n// Package p is p.\npackage p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1) }\n"))
	same := map[string]string{
		"body edit":          "//go:build linux\n\n// Package p is p.\npackage p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(2) }\n",
		"declaration added":  "//go:build linux\n\n// Package p is p.\npackage p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1) }\n\nfunc G() {}\n",
		"body syntax broken": "//go:build linux\n\n// Package p is p.\npackage p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1\n",
	}
	for name, content := range same {
		assert.Equal(t, base, headerDigest([]byte(content)), name)
	}
	different := map[string]string{
		"constraint changed": "//go:build darwin\n\n// Package p is p.\npackage p\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1) }\n",
		"package renamed":    "//go:build linux\n\n// Package p is p.\npackage q\n\nimport \"fmt\"\n\nfunc F() { fmt.Println(1) }\n",
		"import added":       "//go:build linux\n\n// Package p is p.\npackage p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc F() { fmt.Println(os.Args) }\n",
		"embed added":        "//go:build linux\n\n// Package p is p.\npackage p\n\nimport \"fmt\"\n\n//go:embed x\nvar x string\n\nfunc F() { fmt.Println(1) }\n",
		"header broken":      "//go:build linux\n\npackag p\n",
	}
	for name, content := range different {
		assert.NotEqual(t, base, headerDigest([]byte(content)), name)
	}
	assert.NotEqual(t, headerDigest([]byte("packag p\n")), headerDigest([]byte("packag q\n")))
}

func TestOverlayEntriesByDirectoryNamesFilesAndSubdirectories(t *testing.T) {
	t.Parallel()

	root := filepath.Join(string(filepath.Separator), "module")
	overlay := map[string][]byte{
		filepath.Join(root, "a", "a.go"):         nil,
		filepath.Join(root, "a", "deep", "d.go"): nil,
	}
	entries := overlayEntriesByDirectory(overlay)
	assert.ElementsMatch(t, []string{"a.go", "deep/"}, entries[filepath.Join(root, "a")])
	assert.ElementsMatch(t, []string{"d.go"}, entries[filepath.Join(root, "a", "deep")])
	assert.ElementsMatch(t, []string{"a/"}, entries[root])
}

func TestListingObserverRefusesInputsNewerThanTheListing(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "a.go"), []byte("package a\n"), 0o600))
	observer := &listingObserver{
		settledBefore:  time.Now(),
		overlay:        nil,
		overlayEntries: nil,
		headers:        newHeaderDigestMemo(),
		maxDirectories: 1,
		directories:    0,
	}
	_, err := observer.directory(directory, recordListingEntries, nil)
	require.ErrorIs(t, err, errListingInputUnsettled)

	observer.settledBefore = time.Time{}
	_, err = observer.directory(directory, recordListingEntries, nil)
	require.ErrorIs(t, err, errListingInputsTooMany)
}

func TestListingObserverRecordsEveryFileOfAFullContentDirectory(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	for name, content := range map[string]string{"a.go": "package a\n\nimport \"C\"\n\nfunc A() {}\n", "native.c": "int x;\n", "notes.txt": "x\n"} {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600))
	}
	observer := &listingObserver{
		settledBefore:  time.Time{},
		overlay:        nil,
		overlayEntries: nil,
		headers:        newHeaderDigestMemo(),
		maxDirectories: defaultMaxListingDirectories,
		directories:    0,
	}
	recorded, err := observer.directory(directory, recordFullContent, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(recorded.Sources))
	for _, source := range recorded.Sources {
		names = append(names, source.Name)
	}
	assert.Equal(t, []string{"a.go", "native.c", "notes.txt"}, names)

	require.NoError(t, os.WriteFile(filepath.Join(directory, "a.go"), []byte("package a\n\nimport \"C\"\n\nfunc A() { _ = 1 }\n"), 0o600))
	edited, err := observer.directory(directory, recordFullContent, &recorded)
	require.NoError(t, err)
	assert.False(t, sameDirectory(&edited, &recorded), "a body edit changes a cgo package's generated files")
}
