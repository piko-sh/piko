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
	"golang.org/x/tools/go/packages"
	"piko.sh/json"
	"piko.sh/piko/wdk/clock"
)

var (
	selectionFixture = map[string]string{
		"go.mod":             "module example.com/selection\n\ngo 1.22\n",
		"d/a.go":             "package d\n",
		"d/b_linux.go":       "package d\n",
		"d/b_windows.go":     "package d\n",
		"d/c_arm64.go":       "package d\n",
		"d/c_linux_amd64.go": "package d\n",
		"d/tagged.go":        "//go:build foo\n\npackage d\n",
		"d/untagged.go":      "//go:build !foo\n\npackage d\n",
		"d/old.go":           "// +build bar\n\npackage d\n",
		"d/future.go":        "//go:build go1.99\n\npackage d\n",
		"d/past.go":          "//go:build go1.1\n\npackage d\n",
		"d/unix.go":          "//go:build unix\n\npackage d\n",
		"d/ignored.go":       "//go:build ignore\n\npackage d\n",
		"d/experiment.go":    "//go:build goexperiment.jsonv2\n\npackage d\n",
		"d/level.go":         "//go:build amd64.v3\n\npackage d\n",
		"d/native.go":        "package d\n\n// int answer(void) { return 42; }\nimport \"C\"\n",
		"d/_scratch.go":      "package d\n",
		"d/.hidden.go":       "package d\n",
		"d/d_test.go":        "package d\n",
		"d/notes.txt":        "not go\n",
	}
)

func listedSelection(t *testing.T, config *packages.Config, directory string) goListPkg {
	t.Helper()
	overlayFile, cleanup, err := writeOverlayJSON(config.Overlay)
	require.NoError(t, err)
	defer cleanup()
	args := []string{"list", "-e", "-json=Name,GoFiles,CgoFiles,IgnoredGoFiles"}
	if overlayFile != "" {
		args = append(args, "-overlay="+overlayFile)
	}
	args = append(append(args, config.BuildFlags...), directory)
	output, err := runGoCommand(t.Context(), config, args, LoadOptions{}.resolvedLimits())
	require.NoError(t, err)
	var listed goListPkg
	require.NoError(t, json.Unmarshal(output.Bytes(), &listed))
	return listed
}

func TestSelectPackageFilesMatchesGoList(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	root := writeModule(t, selectionFixture)
	directory := filepath.Join(root, "d")
	overlay := map[string][]byte{
		filepath.Join(directory, "virtual.go"):  []byte("package d\n"),
		filepath.Join(directory, "untagged.go"): []byte("//go:build foo && !foo\n\npackage d\n"),
	}
	testCases := []struct {
		name        string
		environment []string
		buildFlags  []string
		overlay     map[string][]byte
	}{
		{name: "host"},
		{name: "another operating system", environment: []string{"GOOS=windows"}},
		{name: "another architecture", environment: []string{"GOARCH=arm64"}},
		{name: "build flag tags", buildFlags: []string{"-tags=foo,bar"}},
		{name: "tags from GOFLAGS", environment: []string{"GOFLAGS=-mod=mod -tags=foo"}},
		{name: "build flag tags over GOFLAGS", environment: []string{"GOFLAGS=-mod=mod -tags=bar"}, buildFlags: []string{"-tags=foo"}},
		{name: "cgo disabled", environment: []string{"CGO_ENABLED=0"}},
		{name: "architecture level", environment: []string{"GOAMD64=v3"}},
		{name: "overlay", overlay: overlay},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			config := moduleConfig(root, testCase.overlay)
			config.Env = append(config.Env, testCase.environment...)
			config.BuildFlags = testCase.buildFlags
			buildContext, err := queryBuildContext(t.Context(), config, LoadOptions{}.resolvedLimits())
			require.NoError(t, err)

			disk := diskAccess{readFile: os.ReadFile, statFile: os.Stat, clock: clock.RealClock()}
			selected, files, err := selectPackageFiles(*buildContext, testCase.overlay, disk, directory)
			require.NoError(t, err)
			listed := listedSelection(t, config, directory)

			assert.Equal(t, listed.Name, selected.Name)
			assert.Equal(t, listed.GoFiles, selected.GoFiles)
			assert.Equal(t, listed.CgoFiles, selected.CgoFiles)
			assert.Equal(t, listed.IgnoredGoFiles, selected.IgnoredGoFiles)
			assert.Equal(t, goFileNames(directory), files.onDisk[directory])
			for name := range testCase.overlay {
				assert.NotContains(t, files.reads, name, "overlay files are not read from disk")
			}
		})
	}
}

func TestParseBuildContextRejectsWhatItCannotMirror(t *testing.T) {
	t.Parallel()

	valid := "linux\namd64\ngc\ntrue\nfalse\n\nfoo,bar\namd64.v1\ngo1.1,go1.2\n/goroot\n/gopath\n"
	buildContext, err := parseBuildContext(valid)
	require.NoError(t, err)
	assert.Equal(t, []string{"foo", "bar"}, buildContext.BuildTags)
	assert.Equal(t, []string{"go1.1", "go1.2"}, buildContext.ReleaseTags)
	assert.True(t, buildContext.CgoEnabled)
	assert.Empty(t, buildContext.InstallSuffix)

	for name, output := range map[string]string{
		"missing fields":   "linux\namd64\n",
		"another compiler": "linux\namd64\ngccgo\ntrue\nfalse\n\n\n\n\n/goroot\n/gopath\n",
		"all files":        "linux\namd64\ngc\ntrue\ntrue\n\n\n\n\n/goroot\n/gopath\n",
		"bad flag":         "linux\namd64\ngc\nmaybe\nfalse\n\n\n\n\n/goroot\n/gopath\n",
	} {
		_, err := parseBuildContext(output)
		assert.ErrorIs(t, err, errUnexpectedBuildContext, name)
	}
}

func TestSessionReselectsChangedFileSetsWithoutListing(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	testCases := []struct {
		name string
		edit func(t *testing.T, root string, overlay map[string][]byte) map[string][]byte
	}{
		{
			name: "new file on disk",
			edit: func(t *testing.T, root string, overlay map[string][]byte) map[string][]byte {
				require.NoError(t, os.WriteFile(filepath.Join(root, "q", "extra.go"), []byte("package q\n\nvar Extra = Make()\n"), 0o600))
				return overlay
			},
		},
		{
			name: "file removed from disk",
			edit: func(t *testing.T, root string, overlay map[string][]byte) map[string][]byte {
				require.NoError(t, os.Remove(filepath.Join(root, "p", "doc.go")))
				return overlay
			},
		},
		{
			name: "new overlay file",
			edit: func(_ *testing.T, root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, filepath.Join(root, "s", "more.go"), "package s\n\nimport \"strings\"\n\nvar More = strings.ToUpper(Show())\n")
			},
		},
		{
			name: "build constraint excludes a file",
			edit: func(_ *testing.T, root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, filepath.Join(root, "p", "doc.go"), "//go:build never\n\npackage p\n")
			},
		},
		{
			name: "excluded overlay file included",
			edit: func(_ *testing.T, root string, overlay map[string][]byte) map[string][]byte {
				return editedOverlay(overlay, filepath.Join(root, "p", "ignored.go"), "package p\n\nvar Included = New()\n")
			},
		},
		{
			name: "excluded file on disk included",
			edit: func(t *testing.T, root string, overlay map[string][]byte) map[string][]byte {
				require.NoError(t, os.WriteFile(filepath.Join(root, "r", "later.go"), []byte("package r\n\nvar Later = Value\n"), 0o600))
				return overlay
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			files := diamondFiles()
			files["p/ignored.go"] = "//go:build ignore\n\npackage p\n"
			files["r/later.go"] = "//go:build ignore\n\npackage r\n"
			root := writeModule(t, files)
			settleModule(t, root)
			overlay := moduleOverlay(t, root)
			delete(overlay, filepath.Join(root, "r", "later.go"))
			delete(overlay, filepath.Join(root, "p", "doc.go"))
			delete(overlay, filepath.Join(root, "q", "q.go"))
			session, _, _ := seedSession(t, root, overlay, SessionOptions{})

			edited := testCase.edit(t, root, overlay)
			roots, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: edited, Universe: "universe"})
			require.NoError(t, err)
			require.Len(t, result.Reselected, 1)
			assert.False(t, result.Rebuilt)
			assert.LessOrEqual(t, result.Stats.GoListInvocations, 1, "only the build context is asked for")
			assert.Equal(t, describeWithErrorPositions(freshLoad(t, root, edited)), describeWithErrorPositions(roots))

			roots, result = reload(t, session, edited)
			assert.Empty(t, result.Rechecked, "the reselected files are recorded")
			assert.Equal(t, describeWithErrorPositions(freshLoad(t, root, edited)), describeWithErrorPositions(roots))
		})
	}
}

func TestSessionAsksForTheBuildContextOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	first := editedOverlay(overlay, filepath.Join(root, "s", "one.go"), "package s\n")
	_, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: first, Universe: "universe"})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Stats.GoListInvocations)

	second := editedOverlay(first, filepath.Join(root, "s", "two.go"), "package s\n")
	_, result, err = session.Reload(t.Context(), ReloadRequest{Overlay: second, Universe: "universe"})
	require.NoError(t, err)
	assert.Zero(t, result.Stats.GoListInvocations)
	assert.Equal(t, []string{diamondModule + "/s"}, result.Reselected)
}

func TestSessionRebuildKeepsReselectedFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})

	added := editedOverlay(overlay, filepath.Join(root, "s", "codec.go"), "package s\n\nimport \"encoding/base32\"\n\nvar Codec = base32.StdEncoding\n")
	roots, result, err := session.Reload(t.Context(), ReloadRequest{Overlay: added, Universe: "universe"})
	require.NoError(t, err)
	assert.True(t, result.Rebuilt, "a new file importing an unheld package rebuilds")
	assert.Equal(t, []string{diamondModule + "/s"}, result.Reselected)
	assert.Equal(t, describeWithErrorPositions(freshLoad(t, root, added)), describeWithErrorPositions(roots))

	edited := editedOverlay(added, filepath.Join(root, "s", "s.go"), "package s\n\nimport \"fmt\"\n\nfunc Show() string {\n\treturn fmt.Sprint(2)\n}\n")
	roots, result = reload(t, session, edited)
	assert.False(t, result.Rebuilt)
	assert.Empty(t, result.Reselected)
	assert.Equal(t, describeWithErrorPositions(freshLoad(t, root, edited)), describeWithErrorPositions(roots))
}

func TestSessionGoesStaleWhenASelectedFileChangesBeforeItIsParsed(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	root := writeModule(t, diamondFiles())
	overlay := moduleOverlay(t, root)
	delete(overlay, filepath.Join(root, "s", "s.go"))
	session, _, _ := seedSession(t, root, overlay, SessionOptions{})
	extra := filepath.Join(root, "s", "extra.go")
	require.NoError(t, os.WriteFile(extra, []byte("package s\n"), 0o600))
	reads := 0
	session.readFile = func(path string) ([]byte, error) {
		if path == extra {
			reads++
			if reads > 1 {
				return []byte("package s\n\nvar Saved = 1\n"), nil
			}
		}
		return os.ReadFile(path)
	}

	_, _, err := session.Reload(t.Context(), ReloadRequest{Overlay: overlay, Universe: "universe"})
	require.ErrorIs(t, err, ErrSessionStale)
	assert.ErrorContains(t, err, reasonHeaderChanged)
}

func TestSessionFilesWithReselectedMovesOwnership(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(string(filepath.Separator), "module", "a")
	kept, dropped, joined := filepath.Join(directory, "a.go"), filepath.Join(directory, "b.go"), filepath.Join(directory, "c.go")
	excluded := filepath.Join(directory, "x.go")
	files := sessionFiles{
		overlay:        map[string]uint64{},
		disk:           map[string]fileIdentity{kept: {hash: 1}, dropped: {hash: 2}},
		excluded:       map[string]fileIdentity{joined: {hash: 3}},
		owner:          map[string]string{kept: "example.com/a", dropped: "example.com/a"},
		directories:    map[string][]string{directory: {"a.go", "b.go", "c.go"}},
		packageNames:   map[string]string{directory: "a"},
		directoryRoots: map[string]string{directory: "example.com/a"},
	}
	previous := &loaderPkg{Package: &packages.Package{}, directory: directory, goFiles: []string{kept, dropped}, directoryFiles: []string{"a.go", "b.go", "c.go"}}
	meta := &loaderPkg{Package: &packages.Package{}, directory: directory, goFiles: []string{kept, joined}, directoryFiles: []string{"a.go", "c.go", "x.go"}}
	next := files.withReselected(map[string]*derivedRoot{"example.com/a": {
		meta:     meta,
		previous: previous,
		reads:    map[string]fileIdentity{kept: {hash: 1}, joined: {hash: 3}, excluded: {hash: 4}},
		onDisk:   []string{"a.go", "c.go", "x.go"},
	}})

	assert.Equal(t, map[string]string{kept: "example.com/a", joined: "example.com/a"}, next.owner)
	assert.Equal(t, map[string]fileIdentity{excluded: {hash: 4}}, next.excluded)
	assert.NotContains(t, next.disk, dropped)
	assert.Equal(t, []string{"a.go", "c.go", "x.go"}, next.directories[directory])
	assert.Equal(t, []string{"a.go", "b.go", "c.go"}, files.directories[directory], "the recorded files are not changed")
	assert.Contains(t, files.owner, dropped)
}

func settleModule(t *testing.T, root string) {
	t.Helper()
	settled := time.Now().Add(-time.Hour)
	require.NoError(t, filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, settled, settled)
	}))
}

func TestSessionTrustsExcludedFilesThatPredateTheListing(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	files := diamondFiles()
	files["r/later.go"] = "//go:build ignore\n\npackage r\n"
	root := writeModule(t, files)
	settleModule(t, root)
	session, _, _ := seedSession(t, root, nil, SessionOptions{})

	_, result := reload(t, session, nil)
	assert.Empty(t, result.Reselected)
	assert.Zero(t, result.Stats.GoListInvocations)

	require.NoError(t, os.WriteFile(filepath.Join(root, "r", "later.go"), []byte("//go:build ignore\n\npackage r\n\n// edited\n"), 0o600))
	_, result = reload(t, session, nil)
	assert.Equal(t, []string{diamondModule + "/r"}, result.Reselected, "an edited excluded file is selected again")
}

func TestSelectionFilesServeOverlayOnlyDirectories(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	virtual := filepath.Join(root, "pages", "home", "home.go")
	files := &selectionFiles{
		overlay: map[string][]byte{virtual: []byte("package home\n")},
		reads:   map[string]fileIdentity{},
		onDisk:  map[string][]string{},
		disk:    diskAccess{readFile: os.ReadFile, statFile: os.Stat, clock: clock.RealClock()},
	}
	assert.True(t, files.isDir(root))
	assert.True(t, files.isDir(filepath.Join(root, "pages", "home")), "a directory only the overlay holds exists")
	assert.False(t, files.isDir(filepath.Join(root, "missing")))

	infos, err := files.readDir(filepath.Join(root, "pages", "home"))
	require.NoError(t, err)
	require.Len(t, infos, 1)
	info := infos[0]
	assert.Equal(t, "home.go", info.Name())
	assert.Equal(t, int64(len("package home\n")), info.Size())
	assert.False(t, info.IsDir())
	assert.Zero(t, info.Mode())
	assert.True(t, info.ModTime().IsZero())
	assert.Nil(t, info.Sys())
	assert.Empty(t, files.onDisk[filepath.Join(root, "pages", "home")])
}

func TestHasListErrorIgnoresTypeErrors(t *testing.T) {
	t.Parallel()

	assert.False(t, hasListError([]packages.Error{{Msg: "mismatched types", Kind: packages.TypeError}}))
	assert.True(t, hasListError([]packages.Error{{Msg: "mismatched types", Kind: packages.TypeError}, {Msg: "no such package", Kind: packages.ListError}}))
}
