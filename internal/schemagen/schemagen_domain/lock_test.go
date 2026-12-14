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
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func openLockSandboxes(t *testing.T) (safedisk.Sandbox, safedisk.Sandbox) {
	t.Helper()
	project := newTestProject(t)
	project.write(t, ".keep", "")
	schemasRoot := filepath.Join(project.root, "schemas")

	sandboxA, err := project.factory.Create("test-a", schemasRoot, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandboxA.Close() })

	sandboxB, err := project.factory.Create("test-b", schemasRoot, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandboxB.Close() })
	return sandboxA, sandboxB
}

func TestSchemaLocker_SerialisesAndHonoursCancellation(t *testing.T) {
	sandboxA, sandboxB := openLockSandboxes(t)
	locker := &schemaLocker{clock: clock.RealClock(), timeout: time.Hour}

	firstLock, err := locker.acquire(t.Context(), sandboxA, schemaLockFileName, nil)
	require.NoError(t, err)

	waitCause := errors.New("lock wait cancelled")
	waitCtx, cancelWait := context.WithTimeoutCause(t.Context(), 80*time.Millisecond, waitCause)
	defer cancelWait()

	_, err = locker.acquire(waitCtx, sandboxB, schemaLockFileName, nil)
	require.ErrorIs(t, err, waitCause)

	acquired := make(chan io.Closer, 1)
	acquireErr := make(chan error, 1)
	go func() {
		lock, lockErr := locker.acquire(t.Context(), sandboxB, schemaLockFileName, nil)
		if lockErr != nil {
			acquireErr <- lockErr
			return
		}
		acquired <- lock
	}()

	require.NoError(t, firstLock.Close())

	select {
	case err := <-acquireErr:
		require.NoError(t, err)
	case secondLock := <-acquired:
		require.NoError(t, secondLock.Close())
	case <-time.After(2 * time.Second):
		require.Fail(t, "second waiter did not acquire the schema lock after release")
	}
}

func TestSchemaLocker_TimesOutWhileHeld(t *testing.T) {
	sandboxA, sandboxB := openLockSandboxes(t)
	mockClock := clock.NewMockClock(time.Unix(0, 0))
	locker := &schemaLocker{clock: mockClock, timeout: time.Minute}

	firstLock, err := locker.acquire(t.Context(), sandboxA, schemaLockFileName, nil)
	require.NoError(t, err)
	defer func() { _ = firstLock.Close() }()

	baseline := mockClock.TimerCount()
	waitErr := make(chan error, 1)
	go func() {
		_, lockErr := locker.acquire(t.Context(), sandboxB, schemaLockFileName, nil)
		waitErr <- lockErr
	}()

	require.Eventually(t, func() bool { return mockClock.TimerCount() >= baseline+2 }, 2*time.Second, time.Millisecond,
		"the waiter never started its retry ticker and deadline timer")
	mockClock.Advance(time.Minute)

	select {
	case err := <-waitErr:
		require.ErrorIs(t, err, errSchemaLockTimeout)
		assert.Contains(t, err.Error(), "1m0s")
	case <-time.After(2 * time.Second):
		require.Fail(t, "the waiter did not time out")
	}
}

func TestSchemaLocker_ClosesOwnedSandboxOnCancellation(t *testing.T) {
	sandbox, owned := openLockSandboxes(t)
	locker := &schemaLocker{clock: clock.RealClock(), timeout: time.Hour}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancelCause := errors.New("stopped")
	cancel(cancelCause)

	_, err := locker.acquire(ctx, sandbox, schemaLockFileName, owned)

	require.ErrorIs(t, err, cancelCause)
}
