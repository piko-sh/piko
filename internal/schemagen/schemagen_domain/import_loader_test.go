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
	"context"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/safedisk"
)

func openTestSandbox(t *testing.T, project *testProject) safedisk.Sandbox {
	t.Helper()
	sandbox, err := project.factory.Create("test", project.root+"/schemas", safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	return sandbox
}

func TestImportLoader_ReadsAndRecordsFiles(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/common.pwk", sharedCommonSchema)
	loader := NewImportLoader(openTestSandbox(t, project), nil)

	content, err := loader.LoadSchema(t.Context(), "_shared/common.pwk")
	require.NoError(t, err)
	assert.Equal(t, sharedCommonSchema, string(content))

	again, err := loader.LoadSchemaWithLimit(t.Context(), "_shared/common.pwk", 0)
	require.NoError(t, err)
	assert.Equal(t, content, again)

	files := loader.Files()
	assert.Equal(t, map[string][]byte{"_shared/common.pwk": content}, files)
	delete(files, "_shared/common.pwk")
	assert.Len(t, loader.Files(), 1)
}

func TestImportLoader_ChargesTheByteBudget(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/common.pwk", sharedCommonSchema)
	project.write(t, "_shared/other.pwk", sharedCommonSchema)
	remaining := int64(len(sharedCommonSchema) + 1)
	loader := NewImportLoader(openTestSandbox(t, project), WithImportByteBudget(&remaining))

	_, err := loader.LoadSchema(t.Context(), "_shared/common.pwk")
	require.NoError(t, err)
	assert.Equal(t, int64(1), remaining)

	_, err = loader.LoadSchema(t.Context(), "_shared/other.pwk")
	require.ErrorIs(t, err, periwinkle.ErrSchemaLimit)
	assert.Equal(t, int64(1), remaining)

	remaining = 0
	_, err = loader.LoadSchema(t.Context(), "_shared/other.pwk")
	require.ErrorIs(t, err, errImportBudget)
}

func TestImportLoader_AppliesTheFileLimit(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/common.pwk", sharedCommonSchema)
	loader := NewImportLoader(openTestSandbox(t, project), WithImportMaxFileBytes(8))

	_, err := loader.LoadSchema(t.Context(), "_shared/common.pwk")
	require.ErrorIs(t, err, periwinkle.ErrSchemaLimit)

	loader = NewImportLoader(openTestSandbox(t, project), WithImportMaxFileBytes(0))
	_, err = loader.LoadSchemaWithLimit(t.Context(), "_shared/common.pwk", 4)
	require.ErrorIs(t, err, periwinkle.ErrSchemaLimit)
	assert.Empty(t, loader.Files())
}

func TestImportLoader_ServesTheOverlayFirst(t *testing.T) {
	overlay := func(importPath string) ([]byte, bool) {
		return []byte("unsaved"), importPath == "_shared/open.pwk"
	}
	loader := NewImportLoader(nil, WithImportOverlay(overlay), WithImportMaxFileBytes(64))

	content, err := loader.LoadSchema(t.Context(), "_shared/open.pwk")
	require.NoError(t, err)
	assert.Equal(t, "unsaved", string(content))

	_, err = loader.LoadSchema(t.Context(), "_shared/closed.pwk")
	require.ErrorIs(t, err, fs.ErrNotExist)

	small := NewImportLoader(nil, WithImportOverlay(overlay), WithImportMaxFileBytes(2))
	_, err = small.LoadSchema(t.Context(), "_shared/open.pwk")
	require.ErrorIs(t, err, periwinkle.ErrSchemaLimit)
}

func TestImportLoader_RefusesOtherPaths(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "_shared/notes.txt", sharedCommonSchema)
	project.write(t, "_shared/folder.pwk/inner.pwk", sharedCommonSchema)
	loader := NewImportLoader(openTestSandbox(t, project))

	_, err := loader.LoadSchema(t.Context(), "_shared/notes.txt")
	require.ErrorIs(t, err, errImportNotSchema)

	_, err = loader.LoadSchema(t.Context(), "_shared/folder.pwk")
	require.ErrorIs(t, err, errImportLink)

	_, err = loader.LoadSchema(t.Context(), "_shared/missing.pwk")
	require.ErrorIs(t, err, fs.ErrNotExist)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = loader.LoadSchema(ctx, "_shared/folder.pwk/inner.pwk")
	require.ErrorIs(t, err, context.Canceled)
}
