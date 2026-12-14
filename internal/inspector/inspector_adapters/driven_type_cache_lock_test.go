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

package inspector_adapters

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func newTestDirectoryLock(t *testing.T, lockClock clock.Clock) (directoryLock, string) {
	t.Helper()
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	return newDirectoryLock(sandbox, lockClock, typeCacheLockName), filepath.Join(directory, typeCacheLockName)
}

func TestDirectoryLockReleaseLeavesALockAnotherProcessTookOver(t *testing.T) {
	t.Parallel()

	lock, lockPath := newTestDirectoryLock(t, clock.RealClock())
	release, acquired, err := lock.tryAcquire()
	require.NoError(t, err)
	require.True(t, acquired)

	require.NoError(t, os.WriteFile(lockPath, []byte("another holder"), 0o644))
	require.ErrorIs(t, release(), errLockReleasedByAnother)

	held, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	assert.Equal(t, "another holder", string(held))

	require.NoError(t, os.Remove(lockPath))
	release, acquired, err = lock.tryAcquire()
	require.NoError(t, err)
	require.True(t, acquired)
	require.NoError(t, release())
	_, statErr := os.Stat(lockPath)
	assert.True(t, os.IsNotExist(statErr), "a holder removes its own lock")
}

func TestDirectoryLockIsContendedWhileFresh(t *testing.T) {
	t.Parallel()

	lock, lockPath := newTestDirectoryLock(t, clock.RealClock())
	require.NoError(t, os.WriteFile(lockPath, []byte("holder"), 0o644))

	release, acquired, err := lock.tryAcquire()
	require.NoError(t, err)
	assert.False(t, acquired)
	assert.Nil(t, release)
}

func TestDirectoryLockStalenessFollowsTheInjectedClock(t *testing.T) {
	t.Parallel()

	lockClock := clock.NewMockClock(time.Now())
	lock, lockPath := newTestDirectoryLock(t, lockClock)
	require.NoError(t, os.WriteFile(lockPath, nil, 0o644))

	assert.False(t, lock.isStale(lock.name))
	lockClock.Advance(2 * typeCacheLockStaleAfter)
	assert.True(t, lock.isStale(lock.name))
}

func TestDirectoryLockTakesOverAStaleLock(t *testing.T) {
	t.Parallel()

	lockClock := clock.NewMockClock(time.Now())
	lock, lockPath := newTestDirectoryLock(t, lockClock)
	require.NoError(t, os.WriteFile(lockPath, []byte("crashed holder"), 0o644))
	lockClock.Advance(2 * typeCacheLockStaleAfter)

	release, acquired, err := lock.tryAcquire()
	require.NoError(t, err)
	require.True(t, acquired)
	held, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	assert.NotEqual(t, "crashed holder", string(held))
	require.NoError(t, release())

	entries, err := os.ReadDir(filepath.Dir(lockPath))
	require.NoError(t, err)
	assert.Empty(t, entries, "the stale lock moved aside is removed")
}

func TestDirectoryLockPutsBackALockRenewedDuringTakeover(t *testing.T) {
	t.Parallel()

	lockClock := clock.NewMockClock(time.Now())
	lock, lockPath := newTestDirectoryLock(t, lockClock)
	require.NoError(t, os.WriteFile(lockPath, []byte("renewed holder"), 0o644))
	aside := lockPath + staleLockMarker + "taker"
	require.NoError(t, os.Rename(lockPath, aside))

	require.NoError(t, lock.restore(filepath.Base(aside)))

	held, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	assert.Equal(t, "renewed holder", string(held))
	_, statErr := os.Stat(aside)
	assert.True(t, os.IsNotExist(statErr))
}

func TestDirectoryLockKeepsAFreshLockItMovedAside(t *testing.T) {
	t.Parallel()

	lockClock := clock.NewMockClock(time.Now())
	lock, lockPath := newTestDirectoryLock(t, lockClock)
	require.NoError(t, os.WriteFile(lockPath, []byte("fresh holder"), 0o644))
	staleLock := lock
	staleLock.staleAfter = -time.Second

	takenOver, err := staleLock.takeOverStale([]byte("taker"))
	require.NoError(t, err)
	assert.True(t, takenOver, "a lock past staleAfter is taken over")

	require.NoError(t, os.WriteFile(lockPath, []byte("fresh holder"), 0o644))
	takenOver, err = lock.takeOverStale([]byte("taker"))
	require.NoError(t, err)
	assert.False(t, takenOver, "a fresh lock is left alone")
	held, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	assert.Equal(t, "fresh holder", string(held))
}
