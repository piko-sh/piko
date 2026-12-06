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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

func listingFixture() map[string]string {
	files := diamondFiles()
	files["go.sum"] = ""
	files["assets/assets.go"] = "package assets\n\nimport \"embed\"\n\n//go:embed static\nvar Static embed.FS\n"
	files["assets/static/index.html"] = "<p>hello</p>\n"
	files["p/ignored.go"] = "//go:build ignore\n\npackage p\n"
	files["nested/go.mod"] = "module example.com/nested\n\ngo 1.22\n"
	files["nested/n.go"] = "package nested\n"
	return files
}

func listingOptions(cacheDirectory string) LoadOptions {
	return LoadOptions{ExportCacheDirectory: cacheDirectory}
}

func listedLoad(t *testing.T, root string, overlay map[string][]byte, options LoadOptions) ([]*packages.Package, LoadStats) {
	t.Helper()
	roots, stats, err := LoadWithStats(t.Context(), moduleConfig(root, overlay), options, "./...")
	require.NoError(t, err)
	return roots, stats
}

func TestLoadRestoresAPersistedListingWhileItsInputsHold(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, listingFixture())
	settleModule(t, root)
	options := listingOptions(t.TempDir())

	_, first := listedLoad(t, root, nil, options)
	assert.Equal(t, 1, first.GoListInvocations)
	assert.Zero(t, first.ListingsRestored)

	roots, second := listedLoad(t, root, nil, options)
	assert.Zero(t, second.GoListInvocations)
	assert.Equal(t, 1, second.ListingsRestored)
	disabled := options
	disabled.DisableListingCache = true
	fresh, _ := listedLoad(t, root, nil, disabled)
	assert.Equal(t, describeWithErrorPositions(fresh), describeWithErrorPositions(roots))

	sPath := filepath.Join(root, "s", "s.go")
	require.NoError(t, os.WriteFile(sPath, []byte("package s\n\nimport \"fmt\"\n\nfunc Show() string {\n\treturn fmt.Sprint(\"body\")\n}\n\nfunc Added() int { return 1 }\n"), 0o600))
	roots, afterBody := listedLoad(t, root, nil, options)
	assert.Equal(t, 1, afterBody.ListingsRestored, "a body edit leaves the listing as it was")
	fresh, _ = listedLoad(t, root, nil, disabled)
	assert.Equal(t, describeWithErrorPositions(fresh), describeWithErrorPositions(roots))

	overlay := map[string][]byte{sPath: []byte("package s\n\nimport \"fmt\"\n\nfunc Show() string { return fmt.Sprint(\"overlay\") }\n")}
	roots, withOverlay := listedLoad(t, root, overlay, options)
	assert.Equal(t, 1, withOverlay.ListingsRestored, "an overlay that keeps the headers keeps the listing")
	fresh, _ = listedLoad(t, root, overlay, disabled)
	assert.Equal(t, describeWithErrorPositions(fresh), describeWithErrorPositions(roots))
}

func TestPersistedListingEqualsWhatGoListPrints(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, listingFixture())
	settleModule(t, root)
	options := listingOptions(t.TempDir())
	listedLoad(t, root, nil, options)
	require.NoError(t, os.WriteFile(filepath.Join(root, "q", "q.go"), []byte(strings.Replace(diamondFiles()["q/q.go"], "p.New()", "p.New() // edited", 1)), 0o600))

	config := moduleConfig(root, nil)
	cache, err := openExportCache(options)
	require.NoError(t, err)
	defer cache.close()
	store := openListingStore(t.Context(), config, options, []string{"./..."}, cache)
	require.NotNil(t, store)
	restored, ok := store.restore(t.Context())
	require.True(t, ok)
	listed, err := runGoList(t.Context(), config, "", []string{"./..."}, options.resolvedLimits())
	require.NoError(t, err)
	assert.Equal(t, listed, restored)
}

func TestLoadListsAgainWhenAListingInputChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	write := func(t *testing.T, root, name, content string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0o600))
	}
	testCases := []struct {
		edit       func(t *testing.T, root string) map[string][]byte
		name       string
		buildFlags []string
	}{
		{name: "import added", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "s/s.go", "package s\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\nfunc Show() string {\n\treturn fmt.Sprint(strings.ToUpper(\"s\"))\n}\n")
			return nil
		}},
		{name: "file added", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "s/more.go", "package s\n")
			return nil
		}},
		{name: "file removed", edit: func(t *testing.T, root string) map[string][]byte {
			require.NoError(t, os.Remove(filepath.Join(root, "p", "doc.go")))
			return nil
		}},
		{name: "package directory added", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "t/t.go", "package t\n")
			return nil
		}},
		{name: "build constraint changed", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "p/ignored.go", "package p\n")
			return nil
		}},
		{name: "go.mod changed", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "go.mod", "module "+diamondModule+"\n\ngo 1.23\n")
			return nil
		}},
		{name: "go.sum changed", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "go.sum", "\n")
			return nil
		}},
		{name: "nested module joined", edit: func(t *testing.T, root string) map[string][]byte {
			require.NoError(t, os.Remove(filepath.Join(root, "nested", "go.mod")))
			return nil
		}},
		{name: "file added beside embedded files", edit: func(t *testing.T, root string) map[string][]byte {
			write(t, root, "assets/static/extra.css", "p {}\n")
			return nil
		}},
		{name: "overlay file in a new directory", edit: func(_ *testing.T, root string) map[string][]byte {
			return map[string][]byte{filepath.Join(root, "pages", "home", "home.go"): []byte("package home\n")}
		}},
		{name: "overlay changes a header", edit: func(_ *testing.T, root string) map[string][]byte {
			return map[string][]byte{filepath.Join(root, "s", "s.go"): []byte("package s\n\nimport \"os\"\n\nvar Show = os.Getpid\n")}
		}},
		{name: "build flags changed", buildFlags: []string{"-tags=other"}, edit: func(_ *testing.T, _ string) map[string][]byte {
			return nil
		}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			root := writeModule(t, listingFixture())
			settleModule(t, root)
			options := listingOptions(t.TempDir())
			_, seeded := listedLoad(t, root, nil, options)
			require.Equal(t, 1, seeded.GoListInvocations)
			overlay := testCase.edit(t, root)
			config := moduleConfig(root, overlay)
			config.BuildFlags = testCase.buildFlags

			roots, stats, err := LoadWithStats(t.Context(), config, options, "./...")
			require.NoError(t, err)
			assert.Equal(t, 1, stats.GoListInvocations)
			assert.Zero(t, stats.ListingsRestored)
			disabled := options
			disabled.DisableListingCache = true
			fresh, _, err := LoadWithStats(t.Context(), config, disabled, "./...")
			require.NoError(t, err)
			assert.Equal(t, describeWithErrorPositions(fresh), describeWithErrorPositions(roots))
		})
	}
}

func TestLoadDoesNotPersistAListingItCannotVouchFor(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	testCases := []struct {
		prepare func(t *testing.T, root string)
		name    string
		files   map[string]string
	}{
		{name: "inputs changed while listing", files: diamondFiles(), prepare: func(*testing.T, string) {}},
		{name: "listing error", files: map[string]string{
			"go.mod": "module example.com/broken\n\ngo 1.22\n",
			"a/a.go": "package a\n\nimport \"example.com/broken/missing\"\n\nvar _ = missing.X\n",
		}, prepare: settleModule},
		{name: "local cgo package", files: map[string]string{
			"go.mod": "module example.com/native\n\ngo 1.22\n",
			"c/c.go": "package c\n\n// int answer(void) { return 42; }\nimport \"C\"\n\nfunc Answer() int { return int(C.answer()) }\n",
		}, prepare: settleModule},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			root := writeModule(t, testCase.files)
			testCase.prepare(t, root)
			options := listingOptions(t.TempDir())
			config := moduleConfig(root, nil)
			config.Env = append(config.Env, "CGO_ENABLED=1")
			for range 2 {
				_, stats, err := LoadWithStats(t.Context(), config, options, "./...")
				require.NoError(t, err)
				assert.Equal(t, 1, stats.GoListInvocations)
			}
		})
	}
}

func TestDisableListingCacheListsEveryTime(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	settleModule(t, root)
	options := listingOptions(t.TempDir())
	options.DisableListingCache = true
	for range 2 {
		_, stats := listedLoad(t, root, nil, options)
		assert.Equal(t, 1, stats.GoListInvocations)
	}
}

func TestPersistablePatternsAcceptsOnlyRelativeDirectories(t *testing.T) {
	t.Parallel()

	assert.True(t, persistablePatterns([]string{"./..."}))
	assert.True(t, persistablePatterns([]string{".", "./cmd/tool", "./internal/..."}))
	for _, patterns := range [][]string{
		nil,
		{"example.com/m/..."},
		{"std"},
		{"./a/.../b"},
		{"./../sibling/..."},
		{"/absolute/path"},
		{"file.go"},
	} {
		assert.False(t, persistablePatterns(patterns), "%v", patterns)
	}
}

func TestSameDirectoryIgnoresTheStatsOfUnchangedHeaders(t *testing.T) {
	t.Parallel()

	recorded := &recordedDirectory{Path: "/m/a", Entries: []string{"a.go"}, Sources: []recordedSource{{Name: "a.go", ModTime: 1, Size: 10, Header: 7}}}
	touched := &recordedDirectory{Path: "/m/a", Entries: []string{"a.go"}, Sources: []recordedSource{{Name: "a.go", ModTime: 2, Size: 12, Header: 7}}}
	edited := &recordedDirectory{Path: "/m/a", Entries: []string{"a.go"}, Sources: []recordedSource{{Name: "a.go", ModTime: 2, Size: 12, Header: 8}}}
	assert.True(t, sameDirectory(touched, recorded))
	assert.False(t, sameDirectory(edited, recorded))
	assert.False(t, sameDirectory(touched, nil))
}

func TestAddListedInputsRecordsWhatEachPackageDependsOn(t *testing.T) {
	t.Parallel()

	goRoot := filepath.Join(t.TempDir(), "goroot")
	local := map[string]recordMode{}
	present := map[string]bool{}
	compiled := filepath.Join(t.TempDir(), "cache", "cgo.go")
	netDirectory := filepath.Join(goRoot, "src", "net")
	require.NoError(t, addListedInputs(&goListPkg{ImportPath: "net", Dir: netDirectory, Standard: true, CgoFiles: []string{"cgo_unix.go"}, CompiledGoFiles: []string{compiled}}, local, present))
	assert.Equal(t, recordFullContent, local[netDirectory], "a development toolchain's cgo package is recorded in full")
	assert.True(t, present[compiled])

	module := filepath.Join(t.TempDir(), "m")
	require.NoError(t, addListedInputs(&goListPkg{ImportPath: "example.com/m/e", Dir: filepath.Join(module, "e"), EmbedFiles: []string{"static/site.css"}}, local, present))
	assert.Equal(t, recordListingEntries, local[filepath.Join(module, "e")])
	assert.Equal(t, recordAllEntries, local[filepath.Join(module, "e", "static")])

	err := addListedInputs(&goListPkg{ImportPath: "example.com/m/c", Dir: filepath.Join(module, "c"), CgoFiles: []string{"c.go"}}, local, present)
	require.ErrorIs(t, err, errListingNotPersistable)
	err = addListedInputs(&goListPkg{ImportPath: "example.com/m/bad", Dir: filepath.Join(module, "bad"), Error: &goListError{Err: "broken"}}, local, present)
	require.ErrorIs(t, err, errListingNotPersistable)
}

func TestLocalModuleDirectoriesNamesReplaceTargetsAndWorkspaceModules(t *testing.T) {
	t.Parallel()

	goMod := "module example.com/m\n\ngo 1.22\n\nreplace example.com/local => ../local\n\nreplace example.com/pinned => example.com/fork v1.2.3\n"
	directories, err := localModuleDirectories("/work/m/go.mod", []byte(goMod))
	require.NoError(t, err)
	assert.Equal(t, []string{"../local"}, directories)
	goWork := "go 1.22\n\nuse (\n\t./a\n\t./b\n)\n\nreplace example.com/x => ./x\n"
	directories, err = localModuleDirectories("/work/go.work", []byte(goWork))
	require.NoError(t, err)
	assert.Equal(t, []string{"./a", "./b", "./x"}, directories)
	_, err = localModuleDirectories("/work/go.work", []byte("use (\n"))
	require.Error(t, err)
	_, err = localModuleDirectories("/work/m/go.mod", []byte("module \"\n"))
	require.Error(t, err)

	paths := map[string]bool{}
	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "go.mod"), []byte(goMod), 0o600))
	require.NoError(t, addReplaceTargets(paths, filepath.Join(directory, "go.mod"), nil))
	assert.Equal(t, map[string]bool{filepath.Join(filepath.Dir(directory), "local", "go.mod"): true}, paths)
	require.ErrorIs(t, addReplaceTargets(paths, filepath.Join(directory, "missing.mod"), nil), errListingNotPersistable)
}

func TestOpenListingStoreDeclinesWhatItCannotKey(t *testing.T) {
	t.Parallel()

	cache, err := openExportCache(LoadOptions{ExportCacheDirectory: t.TempDir()})
	require.NoError(t, err)
	defer cache.close()
	absolute := &packages.Config{Dir: t.TempDir()}
	assert.Nil(t, openListingStore(t.Context(), absolute, LoadOptions{DisableListingCache: true}, []string{"./..."}, cache))
	assert.Nil(t, openListingStore(t.Context(), absolute, LoadOptions{}, []string{"./..."}, nil))
	assert.Nil(t, openListingStore(t.Context(), &packages.Config{Dir: "relative"}, LoadOptions{}, []string{"./..."}, cache))
	assert.Nil(t, openListingStore(t.Context(), absolute, LoadOptions{}, []string{"example.com/m/..."}, cache))
	withModuleFile := &packages.Config{Dir: absolute.Dir, BuildFlags: []string{"-modfile=other.mod"}}
	assert.Nil(t, openListingStore(t.Context(), withModuleFile, LoadOptions{}, []string{"./..."}, cache))
}

func TestLoadListsAgainWhenALocalReplacementChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	edits := map[string]func(t *testing.T, root string){
		"replacement go.mod": func(t *testing.T, root string) {
			require.NoError(t, os.WriteFile(filepath.Join(root, "local", "go.mod"), []byte("module example.com/local\n\ngo 1.22\n"), 0o600))
		},
		"replacement package header": func(t *testing.T, root string) {
			require.NoError(t, os.WriteFile(filepath.Join(root, "local", "local.go"), []byte("package local\n\nimport \"strings\"\n\nvar Y = len(strings.ToUpper(\"y\"))\n"), 0o600))
		},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			root := writeModule(t, map[string]string{
				"m/go.mod":       "module example.com/m\n\ngo 1.22\n\nrequire example.com/local v0.0.0\n\nreplace example.com/local => ../local\n",
				"m/a/a.go":       "package a\n\nimport \"example.com/local\"\n\nvar X = local.Y\n",
				"local/go.mod":   "module example.com/local\n",
				"local/local.go": "package local\n\nvar Y = 1\n",
			})
			settleModule(t, root)
			options := listingOptions(t.TempDir())
			config := moduleConfig(filepath.Join(root, "m"), nil)
			for range 2 {
				_, _, err := LoadWithStats(t.Context(), config, options, "./...")
				require.NoError(t, err)
			}
			_, restored, err := LoadWithStats(t.Context(), config, options, "./...")
			require.NoError(t, err)
			require.Equal(t, 1, restored.ListingsRestored)

			edit(t, root)
			_, stats, err := LoadWithStats(t.Context(), config, options, "./...")
			require.NoError(t, err)
			assert.Equal(t, 1, stats.GoListInvocations)
		})
	}
}
