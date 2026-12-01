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

package driver_markdown

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func newVersionFixture(t *testing.T, now time.Time) (string, func() string) {
	t.Helper()

	root := t.TempDir()
	collectionDir := filepath.Join(root, "content", "blog")
	require.NoError(t, os.MkdirAll(collectionDir, 0o750))
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadOnly)
	require.NoError(t, err)
	provider := &MarkdownProvider{sandbox: sandbox, clock: clock.NewMockClock(now), name: "markdown"}
	source := collection_dto.ContentSource{Sandbox: sandbox, BasePath: root, IsExternal: false}

	return collectionDir, func() string {
		t.Helper()
		value, versionErr := provider.ContentVersion(t.Context(), "blog", source)
		require.NoError(t, versionErr)
		return value
	}
}

func writeWithModTime(t *testing.T, path, content string, modified time.Time) {
	t.Helper()

	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	require.NoError(t, os.Chtimes(path, modified, modified))
}

func TestMarkdownProvider_ContentVersionOfSettledFilesUsesMetadataOnly(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads files regardless of their permissions")
	}

	now := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	collectionDir, version := newVersionFixture(t, now)
	path := filepath.Join(collectionDir, "first.md")
	writeWithModTime(t, path, "# First\n", now.Add(-time.Hour))
	require.NoError(t, os.Chmod(path, 0o000))
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	initial := version()
	assert.Equal(t, initial, version(), "the digest is stable")

	require.NoError(t, os.Chtimes(path, now.Add(-time.Minute), now.Add(-time.Minute)))
	assert.NotEqual(t, initial, version(), "a new modification time changes the digest")
}

func TestMarkdownProvider_ContentVersionHashesRecentlyModifiedContent(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	collectionDir, version := newVersionFixture(t, now)
	path := filepath.Join(collectionDir, "first.md")
	modified := now.Add(-time.Second)

	writeWithModTime(t, path, "# First\n", modified)
	initial := version()

	writeWithModTime(t, path, "# Fresh\n", modified)
	assert.NotEqual(t, initial, version(), "an edit within the same timestamp tick changes the digest")
}

func TestMarkdownProvider_ContentVersionTracksContentAndAssets(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	collectionDir := filepath.Join(root, "content", "blog")
	require.NoError(t, os.MkdirAll(collectionDir, 0o750))
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(collectionDir, name), []byte(content), 0o600))
	}
	write("first.md", "# First\n")
	write("diagram.svg", "<svg/>")
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadOnly)
	require.NoError(t, err)
	provider := &MarkdownProvider{sandbox: sandbox, clock: clock.RealClock(), name: "markdown"}
	source := collection_dto.ContentSource{Sandbox: sandbox, BasePath: root, IsExternal: false}
	version := func() string {
		value, versionErr := provider.ContentVersion(t.Context(), "blog", source)
		require.NoError(t, versionErr)
		return value
	}

	initial := version()
	assert.Equal(t, initial, version(), "the digest is stable")

	write("first.md", "# First, edited\n")
	edited := version()
	assert.NotEqual(t, initial, edited)

	write("second.md", "# Second\n")
	added := version()
	assert.NotEqual(t, edited, added)

	write("diagram.svg", "<svg><g/></svg>")
	assert.NotEqual(t, added, version(), "a sibling asset edit changes the digest")
}

func TestMarkdownProvider_ContentVersionOfAMissingCollection(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadOnly)
	require.NoError(t, err)
	provider := &MarkdownProvider{sandbox: sandbox, clock: clock.RealClock(), name: "markdown"}

	version, err := provider.ContentVersion(t.Context(), "absent", collection_dto.ContentSource{Sandbox: sandbox, BasePath: root, IsExternal: false})

	require.NoError(t, err)
	assert.NotEmpty(t, version)
}

func TestMarkdownProvider_ContentVersionStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	collectionDir := filepath.Join(root, "content", "blog")
	require.NoError(t, os.MkdirAll(collectionDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(collectionDir, "first.md"), []byte("# First\n"), 0o600))
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadOnly)
	require.NoError(t, err)
	provider := &MarkdownProvider{sandbox: sandbox, clock: clock.RealClock(), name: "markdown"}
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("build abandoned")
	cancel(stopped)

	_, err = provider.ContentVersion(ctx, "blog", collection_dto.ContentSource{Sandbox: sandbox, BasePath: root, IsExternal: false})

	require.ErrorIs(t, err, stopped)
}

func TestMarkdownProvider_ContentVersionReportsAFileThatVanishesMidWalk(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	collectionDir := filepath.Join(root, "content", "blog")
	require.NoError(t, os.MkdirAll(collectionDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(collectionDir, "first.md"), []byte("# First\n"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(collectionDir, "removed.md"), filepath.Join(collectionDir, "dangling.md")))
	sandbox, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadOnly)
	require.NoError(t, err)
	provider := &MarkdownProvider{sandbox: sandbox, clock: clock.RealClock(), name: "markdown"}

	_, err = provider.ContentVersion(t.Context(), "blog", collection_dto.ContentSource{Sandbox: sandbox, BasePath: root, IsExternal: false})

	require.ErrorIs(t, err, os.ErrNotExist)
}
