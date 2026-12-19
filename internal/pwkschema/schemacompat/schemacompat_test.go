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

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sharedPath = "internal/pwkschema/_shared/point.pwk"
	entryPath  = "internal/example/example.pwk"
)

type fakeSource struct {
	files   map[string]string
	readErr error
	listErr error
}

func (f *fakeSource) ReadFile(_ context.Context, name string, _ int64) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	content, found := f.files[name]
	if !found {
		return nil, os.ErrNotExist
	}
	return []byte(content), nil
}

func (f *fakeSource) ListSchemaFiles(context.Context) ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	names := make([]string, 0, len(f.files))
	for name := range f.files {
		names = append(names, name)
	}
	return names, nil
}

func sharedSchema(fields string) string {
	return "package shared\n\nschema point\n\ntype Point struct {\n" + fields + "}\n"
}

func entrySchema(extra string) string {
	return "package example\n\nschema example\n\nimport \"" + sharedPath + "\"\n\n@root\ntype Entry record {\n\tOrigin Point\n" + extra + "}\n"
}

func writeWorkingTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	return root
}

func runWith(t *testing.T, root string, source baseSource, arguments ...string) (int, string) {
	t.Helper()
	var stderr bytes.Buffer
	all := append([]string{"-base", "HEAD", "-root", root}, arguments...)
	code := run(t.Context(), all, &stderr, func(string, string) baseSource { return source })
	return code, stderr.String()
}

func TestRunResolvesImportsFromEachSide(t *testing.T) {
	t.Parallel()

	base := &fakeSource{files: map[string]string{
		sharedPath: sharedSchema("\tX int32\n\tY int32\n"),
		entryPath:  entrySchema(""),
	}}

	root := writeWorkingTree(t, map[string]string{
		sharedPath: sharedSchema("\tX int32\n\tY int32\n"),
		entryPath:  entrySchema("\tName string @since(1)\n"),
	})
	code, output := runWith(t, root, base, "-old", entryPath, "-new", entryPath)
	assert.Equal(t, exitCompatible, code, output)

	changed := writeWorkingTree(t, map[string]string{
		sharedPath: sharedSchema("\tX int64\n\tY int64\n"),
		entryPath:  entrySchema(""),
	})
	code, output = runWith(t, changed, base, "-old", entryPath, "-new", entryPath)
	assert.Equal(t, exitIncompatible, code)
	assert.NotEmpty(t, output)
}

func TestRunReportsVetErrors(t *testing.T) {
	t.Parallel()

	base := &fakeSource{files: map[string]string{
		entryPath: "package example\n\nschema example\n\ntype Entry record {\n\tID uint64\n}\n",
	}}
	root := writeWorkingTree(t, map[string]string{
		entryPath: "package example\n\nschema example\n\ntype Entry record {\n\tID uint64\n}\n",
	})
	code, output := runWith(t, root, base, "-old", entryPath, "-new", entryPath)
	assert.Equal(t, exitIncompatible, code)
	assert.Contains(t, output, "base:")
}

func TestRunFailsWhenTheCheckCannotRun(t *testing.T) {
	t.Parallel()

	good := entrySchema("")
	root := writeWorkingTree(t, map[string]string{
		sharedPath: sharedSchema("\tX int32\n"),
		entryPath:  good,
	})
	testCases := []struct {
		source *fakeSource
		root   string
		name   string
	}{
		{name: "base file missing", source: &fakeSource{files: map[string]string{}}, root: root},
		{name: "base read fails", source: &fakeSource{readErr: errors.New("broken")}, root: root},
		{name: "base listing fails", source: &fakeSource{files: map[string]string{entryPath: good}, listErr: errors.New("broken")}, root: root},
		{name: "base import missing", source: &fakeSource{files: map[string]string{entryPath: good}}, root: root},
		{name: "working file missing", source: &fakeSource{files: map[string]string{entryPath: good, sharedPath: sharedSchema("\tX int32\n")}}, root: t.TempDir()},
		{name: "working root missing", source: &fakeSource{files: map[string]string{entryPath: good, sharedPath: sharedSchema("\tX int32\n")}}, root: filepath.Join(t.TempDir(), "missing")},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			code, output := runWith(t, testCase.root, testCase.source, "-old", entryPath, "-new", entryPath)
			assert.Equal(t, exitError, code)
			assert.Contains(t, output, "schemacompat:")
		})
	}
}

func TestRunRejectsTooManySharedFiles(t *testing.T) {
	t.Parallel()

	files := map[string]string{entryPath: entrySchema("")}
	for index := range 100 {
		files["internal/pwkschema/_shared/file"+strings.Repeat("x", index)+".pwk"] = sharedSchema("\tX int32\n")
	}
	code, output := runWith(t, t.TempDir(), &fakeSource{files: files}, "-old", entryPath, "-new", entryPath)
	assert.Equal(t, exitError, code)
	assert.Contains(t, output, errTooManySharedFiles.Error())
}

func TestParseArgumentsRejectsBadInput(t *testing.T) {
	t.Parallel()

	absolute := t.TempDir()
	testCases := [][]string{
		{},
		{"-unknown"},
		{"-base", "HEAD", "-root", absolute, "-old", entryPath},
		{"-base", "HEAD", "-root", absolute, "-old", entryPath, "-new", entryPath, "extra"},
		{"-base", "--all", "-root", absolute, "-old", entryPath, "-new", entryPath},
		{"-base", "HEAD", "-root", "relative", "-old", entryPath, "-new", entryPath},
		{"-base", "HEAD", "-root", absolute, "-old", "../escape.pwk", "-new", entryPath},
		{"-base", "HEAD", "-root", absolute, "-old", entryPath, "-new", "internal/example.txt"},
		{"-base", "HEAD", "-root", absolute, "-old", entryPath, "-new", "internal//example.pwk"},
	}
	for _, arguments := range testCases {
		var stderr bytes.Buffer
		_, err := parseArguments(arguments, &stderr)
		require.ErrorIs(t, err, errUsage, "%q", arguments)
	}
}

func TestIsSharedSchemaFile(t *testing.T) {
	t.Parallel()

	assert.True(t, isSharedSchemaFile("internal/pwkschema/_shared/asset_ref.pwk"))
	assert.True(t, isSharedSchemaFile("_shared/asset_ref.pwk"))
	assert.False(t, isSharedSchemaFile("internal/pwkschema/asset_ref.pwk"))
	assert.False(t, isSharedSchemaFile("_asset_ref.pwk"))
	assert.False(t, isSharedSchemaFile("internal/_shared/notes.txt"))
	assert.False(t, isSharedSchemaFile("../_shared/asset_ref.pwk"))
}
