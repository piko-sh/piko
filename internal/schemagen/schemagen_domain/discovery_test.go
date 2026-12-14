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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

func walkProject(t *testing.T, project *testProject, limits schemagen_dto.Limits) *discoveryResult {
	t.Helper()
	sandbox, err := project.factory.Create("test", filepath.Join(project.root, "schemas"), safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	walker := &discoveryWalker{
		sandbox:     sandbox,
		displayPath: func(relativePath string) string { return relativePath },
		result:      nil,
		limits:      limits.WithDefaults(),
		entries:     0,
		schemaFiles: 0,
	}
	result, err := walker.walk(t.Context())
	require.NoError(t, err)
	return result
}

func TestDiscoveryWalker_ListsSchemasAndSkipsHiddenDirectories(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", "")
	project.write(t, "billing/v1.pwk", "")
	project.write(t, "billing/notes.txt", "")
	project.write(t, "generated/generated.go", "package generated\n")
	project.write(t, ".git/ignored.pwk", "")
	project.write(t, "_drafts/ignored.pwk", "")
	project.write(t, "testdata/ignored.pwk", "")
	project.write(t, "order/"+snapshotFileName, "")
	project.write(t, "removed/"+optionsFileName, "")

	result := walkProject(t, project, schemagen_dto.Limits{})

	assert.True(t, result.complete)
	assert.Empty(t, result.diagnostics)
	assert.Equal(t, []string{"order.pwk"}, result.listings["."].schemaFiles)
	assert.Equal(t, []string{"v1.pwk"}, result.listings["billing"].schemaFiles)
	assert.True(t, result.listings["generated"].hasGeneratedOutput)
	assert.Empty(t, result.listings["order"].schemaFiles)
	assert.False(t, result.listings["order"].hasGeneratedOutput, "the snapshot is not generated output")
	assert.True(t, result.listings["removed"].hasGeneratedOutput, "an options file is pruned with its package")
	assert.Empty(t, result.listings["removed"].schemaFiles)
	assert.NotContains(t, result.listings, ".git")
	assert.NotContains(t, result.listings, "_drafts")
	assert.NotContains(t, result.listings, "testdata")
}

func TestDiscoveryWalker_Limits(t *testing.T) {
	testCases := []struct {
		name         string
		limits       schemagen_dto.Limits
		wantComplete bool
	}{
		{name: "too many entries", limits: schemagen_dto.Limits{MaxDirectoryEntries: 2}, wantComplete: false},
		{name: "too many schema files", limits: schemagen_dto.Limits{MaxSchemaFiles: 1}, wantComplete: false},
		{name: "too deep", limits: schemagen_dto.Limits{MaxDirectoryDepth: 1}, wantComplete: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			project := newTestProject(t)
			project.write(t, "a.pwk", "")
			project.write(t, "b.pwk", "")
			project.write(t, "deep/er/c.pwk", "")

			result := walkProject(t, project, testCase.limits)

			assert.Equal(t, testCase.wantComplete, result.complete)
			require.NotEmpty(t, result.diagnostics)
			assert.Equal(t, schemagen_dto.CodeLimitExceeded, result.diagnostics[0].Code)
		})
	}
}

func TestDiscoveryWalker_ReportsLinkedSchema(t *testing.T) {
	project := newTestProject(t)
	target := project.write(t, "real.txt", "")
	require.NoError(t, os.Symlink(target, filepath.Join(project.root, "schemas", "linked.pwk")))

	result := walkProject(t, project, schemagen_dto.Limits{})

	require.Len(t, result.diagnostics, 1)
	assert.Equal(t, schemagen_dto.CodeSchemaInvalid, result.diagnostics[0].Code)
	assert.Empty(t, result.listings["."].schemaFiles)
}

func TestListDirectories(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "billing/v2.pwk", "")
	project.write(t, "billing/v1.pwk", "")
	project.write(t, "billing/types.go", "package billing\n")
	project.write(t, "removed/"+optionsFileName, "")
	require.NoError(t, os.MkdirAll(filepath.Join(project.root, "schemas", "empty"), 0o750))
	sandbox, err := project.factory.Create("test", filepath.Join(project.root, "schemas"), safedisk.ModeReadOnly)
	require.NoError(t, err)
	defer func() { _ = sandbox.Close() }()

	listings, err := listDirectories(t.Context(), sandbox, []string{"billing", "removed", "empty", "missing"}, 10)
	require.NoError(t, err)
	require.Contains(t, listings, "billing")
	require.Contains(t, listings, "empty")
	assert.Empty(t, listings["empty"].schemaFiles)
	assert.NotContains(t, listings, "missing")
	assert.Equal(t, []string{"v1.pwk", "v2.pwk"}, listings["billing"].schemaFiles)
	assert.True(t, listings["billing"].hasGeneratedOutput)
	assert.True(t, listings["removed"].hasGeneratedOutput)
	assert.Empty(t, listings["removed"].schemaFiles)

	_, err = listDirectories(t.Context(), sandbox, []string{"billing"}, 1)
	require.ErrorIs(t, err, errLimitExceeded)
}
