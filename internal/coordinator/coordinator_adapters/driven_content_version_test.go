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

package coordinator_adapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

type countingContentSandbox struct {
	safedisk.Sandbox
	opened map[string]int
	mu     sync.Mutex
}

func (s *countingContentSandbox) Open(name string) (safedisk.FileHandle, error) {
	s.mu.Lock()
	s.opened[name]++
	s.mu.Unlock()
	return s.Sandbox.Open(name)
}

func TestDiskContentVersion_TracksTheContentDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	digester := NewDiskContentVersion(func(baseDir string) (safedisk.Sandbox, error) {
		return safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
	})
	version := func() string {
		value, err := digester.ContentVersion(t.Context(), root, nil)
		require.NoError(t, err)
		return value
	}

	missing := version()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "content", "blog"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "content", "blog", "post.md"), []byte("# Post\n"), 0o600))
	created := version()
	assert.NotEqual(t, missing, created)
	assert.Equal(t, created, version())

	require.NoError(t, os.WriteFile(filepath.Join(root, "content", "blog", "post.md"), []byte("# Post, longer\n"), 0o600))
	assert.NotEqual(t, created, version())
}

func openReadOnlyProject(baseDir string) (safedisk.Sandbox, error) {
	return safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
}

func TestDiskContentVersion_SeesASameSizeRewriteWithinTheTimestampGranularity(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	post := filepath.Join(root, "content", "post.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(post), 0o750))
	modified := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	digester := NewDiskContentVersion(openReadOnlyProject, WithContentVersionClock(clock.NewMockClock(modified.Add(time.Second))))
	write := func(content string) string {
		require.NoError(t, os.WriteFile(post, []byte(content), 0o600))
		require.NoError(t, os.Chtimes(post, modified, modified))
		version, err := digester.ContentVersion(t.Context(), root, nil)
		require.NoError(t, err)
		return version
	}

	assert.NotEqual(t, write("# First\n"), write("# Other\n"), "a recent rewrite of the same size and time is told apart by its contents")

	settled := NewDiskContentVersion(openReadOnlyProject, WithContentVersionClock(clock.NewMockClock(modified.Add(time.Hour))))
	first, err := settled.ContentVersion(t.Context(), root, nil)
	require.NoError(t, err)
	second, err := settled.ContentVersion(t.Context(), root, nil)
	require.NoError(t, err)
	assert.Equal(t, first, second)
}

func TestDiskContentVersion_StopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "content"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "content", "post.md"), []byte("# Post\n"), 0o600))
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("the build was superseded")
	cancel(stopped)

	_, err := NewDiskContentVersion(openReadOnlyProject).ContentVersion(ctx, root, nil)

	require.ErrorIs(t, err, stopped)
}

func TestDiskContentVersion_TracksModuleContentDirectories(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	moduleContent := filepath.Join(t.TempDir(), "docs")
	digester := NewDiskContentVersion(openReadOnlyProject, WithContentVersionClock(clock.NewMockClock(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))))
	version := func() string {
		value, err := digester.ContentVersion(t.Context(), project, []string{moduleContent})
		require.NoError(t, err)
		return value
	}

	missing := version()
	require.NoError(t, os.MkdirAll(moduleContent, 0o750))
	page := filepath.Join(moduleContent, "intro.md")
	require.NoError(t, os.WriteFile(page, []byte("# Intro\n"), 0o600))
	created := version()
	assert.NotEqual(t, missing, created)
	assert.Equal(t, created, version())

	require.NoError(t, os.WriteFile(page, []byte("# Introduction\n"), 0o600))
	assert.NotEqual(t, created, version(), "an edit to module-sourced collection content changes the digest")

	withoutModule, err := digester.ContentVersion(t.Context(), project, nil)
	require.NoError(t, err)
	assert.NotEqual(t, withoutModule, version())
}

func TestDiskContentVersion_StopsAtTheEntryLimit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "content"), 0o750))
	for _, name := range []string{"one.md", "two.md", "three.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "content", name), []byte("# Page\n"), 0o600))
	}

	_, err := NewDiskContentVersion(openReadOnlyProject, WithContentVersionEntryLimit(2)).ContentVersion(t.Context(), root, nil)
	require.ErrorIs(t, err, ErrContentVersionEntryLimit)

	_, err = NewDiskContentVersion(openReadOnlyProject, WithContentVersionEntryLimit(4)).ContentVersion(t.Context(), root, nil)
	require.NoError(t, err)
}

func TestDiskContentVersion_FollowsTheContentNotTheTimestamps(t *testing.T) {
	t.Parallel()

	modified := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	settled := clock.NewMockClock(modified.Add(time.Hour))
	tests := []struct {
		change    func(t *testing.T, post string)
		name      string
		wantEqual bool
	}{
		{
			name: "a same-size edit keeping the modification time is a new version in a new process",
			change: func(t *testing.T, post string) {
				t.Helper()
				require.NoError(t, os.WriteFile(post, []byte("# Other\n"), 0o600))
				require.NoError(t, os.Chtimes(post, modified, modified))
			},
		},
		{
			name: "touching a file without changing it keeps the version",
			change: func(t *testing.T, post string) {
				t.Helper()
				later := modified.Add(time.Minute)
				require.NoError(t, os.Chtimes(post, later, later))
			},
			wantEqual: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			post := filepath.Join(root, "content", "post.md")
			require.NoError(t, os.MkdirAll(filepath.Dir(post), 0o750))
			require.NoError(t, os.WriteFile(post, []byte("# First\n"), 0o600))
			require.NoError(t, os.Chtimes(post, modified, modified))
			before, err := NewDiskContentVersion(openReadOnlyProject, WithContentVersionClock(settled)).ContentVersion(t.Context(), root, nil)
			require.NoError(t, err)

			tc.change(t, post)
			after, err := NewDiskContentVersion(openReadOnlyProject, WithContentVersionClock(settled)).ContentVersion(t.Context(), root, nil)
			require.NoError(t, err)

			assert.Equal(t, tc.wantEqual, before == after)
		})
	}
}

func TestDiskContentVersion_ReadsAnUnchangedFileOncePerProcess(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	post := filepath.Join(root, "content", "post.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(post), 0o750))
	require.NoError(t, os.WriteFile(post, []byte("# Post\n"), 0o600))
	modified := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(post, modified, modified))
	counting := &countingContentSandbox{opened: map[string]int{}}
	digester := NewDiskContentVersion(func(baseDir string) (safedisk.Sandbox, error) {
		sandbox, err := safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
		counting.Sandbox = sandbox
		return counting, err
	}, WithContentVersionClock(clock.NewMockClock(modified.Add(time.Hour))))

	first, err := digester.ContentVersion(t.Context(), root, nil)
	require.NoError(t, err)
	second, err := digester.ContentVersion(t.Context(), root, nil)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.Equal(t, 1, counting.opened[filepath.Join("content", "post.md")])
}

func TestDiskContentVersion_RefusesAFileOverTheLimit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "content"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "content", "video.bin"), []byte("0123456789"), 0o600))

	_, err := NewDiskContentVersion(openReadOnlyProject, WithContentVersionFileLimit(4)).ContentVersion(t.Context(), root, nil)

	require.ErrorIs(t, err, ErrContentVersionFileLimit)
}
