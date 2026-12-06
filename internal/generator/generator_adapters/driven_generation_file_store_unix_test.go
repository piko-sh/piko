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

//go:build unix

package generator_adapters

import (
	"context"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/safedisk"
)

func TestSandboxGenerationFileStore_ARestrictiveUmaskStillGivesTheGeneratedMode(t *testing.T) {
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	store, _ := newTestGenerationFileStore(t)

	require.NoError(t, store.WriteFile(t.Context(), "dist/pages/a/generated.go", []byte("package a")))

	holds, err := store.HoldsContent("dist/pages/a/generated.go", []byte("package a"))
	require.NoError(t, err)
	assert.True(t, holds, "a file written under a restrictive umask is recognised as unchanged")
}

func TestSandboxGenerationFileStore_LockCommitsExcludesAnotherHolder(t *testing.T) {
	t.Parallel()

	store, root := newTestGenerationFileStore(t)
	other, err := safedisk.NewNoOpSandbox(root, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	otherStore, err := NewSandboxGenerationFileStore(other)
	require.NoError(t, err)

	held, err := store.LockCommits(t.Context())
	require.NoError(t, err)
	waitCtx, cancel := context.WithTimeoutCause(t.Context(), 200*time.Millisecond, context.DeadlineExceeded)
	defer cancel()
	_, err = otherStore.LockCommits(waitCtx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	require.NoError(t, held.Close())
	again, err := otherStore.LockCommits(t.Context())
	require.NoError(t, err)
	require.NoError(t, again.Close())
}
