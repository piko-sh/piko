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

package schemagen_domain

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/safedisk"
)

func newTestWriter(t *testing.T, project *testProject) *packageWriter {
	t.Helper()
	project.write(t, ".keep", "")
	sandbox, err := project.factory.Create("test", filepath.Join(project.root, "schemas"), safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	return &packageWriter{sandbox: sandbox, maxFileBytes: 1 << 20}
}

func TestPackageWriter_WritesChangedFilesAndPrunesStaleOnes(t *testing.T) {
	project := newTestProject(t)
	writer := newTestWriter(t, project)
	project.write(t, "order/old_pwk.go", generatedHeaderPrefix+"v0.9.0. DO NOT EDIT.\n\npackage order\n")
	project.write(t, "order/hand_written.go", "package order\n")
	project.write(t, "order/short.go", "//")
	project.write(t, "order/notes.txt", generatedHeaderPrefix)
	unchanged := generatedHeaderPrefix + "v1.0.0. DO NOT EDIT.\n\npackage order\n"
	project.write(t, "order/same_pwk.go", unchanged)

	written, pruned, err := writer.writeGenerated(t.Context(), "order", []periwinkle.GeneratedFile{
		{Name: "order_pwk.go", Content: []byte(generatedHeaderPrefix + "v1.0.0. DO NOT EDIT.\n\npackage order\n// new\n")},
		{Name: "same_pwk.go", Content: []byte(unchanged)},
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"order/order_pwk.go"}, written)
	assert.Equal(t, []string{"order/old_pwk.go"}, pruned)
	assert.True(t, project.exists(t, "order/hand_written.go"))
	assert.True(t, project.exists(t, "order/short.go"))
	assert.True(t, project.exists(t, "order/notes.txt"))
}

func TestPackageWriter_CreatesMissingDirectory(t *testing.T) {
	project := newTestProject(t)
	writer := newTestWriter(t, project)

	written, pruned, err := writer.writeGenerated(t.Context(), "a/b", []periwinkle.GeneratedFile{{Name: "x_pwk.go", Content: []byte("package b\n")}})

	require.NoError(t, err)
	assert.Equal(t, []string{"a/b/x_pwk.go"}, written)
	assert.Empty(t, pruned)
}

func TestPackageWriter_RejectsUnsafeNames(t *testing.T) {
	project := newTestProject(t)
	writer := newTestWriter(t, project)
	for _, name := range []string{"", "../escape.go", "sub/file.go", `sub\file.go`, "/abs.go"} {
		_, _, err := writer.writeGenerated(t.Context(), "order", []periwinkle.GeneratedFile{{Name: name, Content: []byte("x")}})
		require.ErrorIs(t, err, errUnsafeGeneratedName, name)
	}
}

func TestPackageWriter_PruneMissingDirectory(t *testing.T) {
	project := newTestProject(t)
	writer := newTestWriter(t, project)

	pruned, err := writer.pruneGenerated(t.Context(), "missing", nil)

	require.NoError(t, err)
	assert.Empty(t, pruned)
}

func TestPackageWriter_RewritesFileLargerThanLimit(t *testing.T) {
	project := newTestProject(t)
	writer := newTestWriter(t, project)
	writer.maxFileBytes = 4
	project.write(t, "order/order_pwk.go", "a much longer previous content")

	written, _, err := writer.writeGenerated(t.Context(), "order", []periwinkle.GeneratedFile{{Name: "order_pwk.go", Content: []byte("new")}})

	require.NoError(t, err)
	assert.Equal(t, []string{"order/order_pwk.go"}, written)
	assert.Equal(t, "new", project.read(t, "order/order_pwk.go"))
}

func TestPackageWriter_SweepsStaleTempFiles(t *testing.T) {
	project := newTestProject(t)
	writer := newTestWriter(t, project)
	project.write(t, "order/.order_pwk.go.tmp.12345", "partial")
	project.write(t, "order/..piko-schema-options.tmp.67890", "partial")
	project.write(t, "order/"+snapshotFileName, "snapshot")
	project.write(t, "order/"+optionsFileName, "version=1\n")
	project.write(t, "order/.gitkeep", "")
	project.write(t, "order/hand_written.go", "package order\n")

	written, _, err := writer.writeGenerated(t.Context(), "order", []periwinkle.GeneratedFile{
		{Name: "order_pwk.go", Content: []byte(generatedHeaderPrefix + "v1.0.0. DO NOT EDIT.\n\npackage order\n")},
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"order/order_pwk.go"}, written)
	assert.False(t, project.exists(t, "order/.order_pwk.go.tmp.12345"))
	assert.False(t, project.exists(t, "order/..piko-schema-options.tmp.67890"))
	assert.True(t, project.exists(t, "order/"+snapshotFileName))
	assert.True(t, project.exists(t, "order/"+optionsFileName))
	assert.True(t, project.exists(t, "order/.gitkeep"))
	assert.True(t, project.exists(t, "order/hand_written.go"))

	project.write(t, "order/.stale.go.tmp.55555", "partial")
	pruned, err := writer.pruneGenerated(t.Context(), "order", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"order/order_pwk.go"}, pruned)
	assert.False(t, project.exists(t, "order/.stale.go.tmp.55555"))
}

func TestIsAtomicTempFile(t *testing.T) {
	assert.True(t, isAtomicTempFile(".order_pwk.go.tmp.12345"))
	assert.True(t, isAtomicTempFile("..piko-schema-options.tmp.999"))
	assert.False(t, isAtomicTempFile("order_pwk.go.tmp.12345"))
	assert.False(t, isAtomicTempFile(".tmp.12345"))
	assert.False(t, isAtomicTempFile(".order_pwk.go.tmp."))
	assert.False(t, isAtomicTempFile(snapshotFileName))
	assert.False(t, isAtomicTempFile(optionsFileName))
	assert.False(t, isAtomicTempFile(schemaLockFileName))
}
