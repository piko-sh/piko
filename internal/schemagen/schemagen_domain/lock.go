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
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"piko.sh/piko/internal/filelock"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// schemaLockDirectoryName names the project directory for the schema lock file.
	schemaLockDirectoryName = ".piko"

	// schemaLockFileName names the lock file that serialises schema writes across processes.
	schemaLockFileName = "schemas.lock"

	// schemaLockDirectoryPermissions is the mode of the internal lock directory.
	schemaLockDirectoryPermissions fs.FileMode = 0o750

	// schemaLockRetryInterval is how often a writer retries while another process holds the
	// schema lock.
	schemaLockRetryInterval = 25 * time.Millisecond

	// schemaLockFilePermissions is the mode of the schema lock file.
	schemaLockFilePermissions fs.FileMode = 0o600
)

var (
	// errSchemaLockTimeout reports that another run held the schema lock for longer than the
	// configured lock timeout.
	errSchemaLockTimeout = errors.New("timed out waiting for the schema lock")
)

// schemaLocker takes the cross-process schema lock within a time limit.
type schemaLocker struct {
	// clock paces the retries while another run holds the lock.
	clock clock.Clock

	// timeout caps how long acquire waits for the lock.
	timeout time.Duration
}

// schemaLock is a held cross-process schema lock.
type schemaLock struct {
	// handle is the open lock file, which holds the lock while open.
	handle safedisk.FileHandle

	// ownedSandbox is closed after the lock file when the lock opened its own sandbox.
	ownedSandbox safedisk.Sandbox
}

// Close releases the schema lock and closes its file handle.
//
// Returns error which joins failures to unlock the file, close it or close the owned
// sandbox.
//
// Concurrency: The lock holder must release the lock exactly once.
func (l *schemaLock) Close() error {
	err := errors.Join(filelock.Unlock(l.handle.Fd()), l.handle.Close())
	if l.ownedSandbox != nil {
		err = errors.Join(err, l.ownedSandbox.Close())
	}
	return err
}

// acquire waits for an exclusive lock on fileName inside sandbox.
//
// Takes sandbox (safedisk.Sandbox) which confines access to the lock directory in
// read-write mode.
// Takes fileName (string) which is the lock file path inside sandbox.
// Takes ownedSandbox (safedisk.Sandbox) which closes on failure or when the lock is
// released. Pass nil if the caller owns the sandbox.
//
// Returns io.Closer which releases the lock.
// Returns error which wraps errSchemaLockTimeout on timeout or reports cancellation, a
// file error or a failure to close the sandbox.
//
// Concurrency: On Unix and Windows, writers sharing the lock file wait for its holder to
// release it. Other platforms provide no exclusion.
func (l *schemaLocker) acquire(ctx context.Context, sandbox safedisk.Sandbox, fileName string, ownedSandbox safedisk.Sandbox) (io.Closer, error) {
	closeOwned := func(err error) error {
		if ownedSandbox != nil {
			return errors.Join(err, ownedSandbox.Close())
		}
		return err
	}
	if err := context.Cause(ctx); err != nil {
		return nil, closeOwned(fmt.Errorf("waiting for the schema lock: %w", err))
	}
	handle, err := sandbox.OpenFile(fileName, os.O_RDWR|os.O_CREATE, schemaLockFilePermissions)
	if err != nil {
		return nil, closeOwned(fmt.Errorf("opening the schema lock: %w", err))
	}
	var retry clock.Ticker
	var deadline clock.ChannelTimer
	defer func() {
		if retry != nil {
			retry.Stop()
			deadline.Stop()
		}
	}()
	for {
		lockErr := filelock.TryLock(handle.Fd())
		if lockErr == nil {
			return &schemaLock{handle: handle, ownedSandbox: ownedSandbox}, nil
		}
		if !errors.Is(lockErr, filelock.ErrLocked) {
			return nil, closeOwned(errors.Join(fmt.Errorf("locking the schema lock: %w", lockErr), handle.Close()))
		}
		if retry == nil {
			retry = l.clock.NewTicker(schemaLockRetryInterval)
			deadline = l.clock.NewTimer(l.timeout)
		}
		select {
		case <-ctx.Done():
			return nil, closeOwned(errors.Join(fmt.Errorf("waiting for the schema lock: %w", context.Cause(ctx)), handle.Close()))
		case <-deadline.C():
			return nil, closeOwned(errors.Join(fmt.Errorf("%w after %s", errSchemaLockTimeout, l.timeout), handle.Close()))
		case <-retry.C():
		}
	}
}

// releaseSchemaLock closes a held schema lock and logs any failure.
//
// Takes lock (io.Closer) which is the lock to release.
func releaseSchemaLock(ctx context.Context, lock io.Closer) {
	if err := lock.Close(); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Releasing the schema lock failed", logger_domain.Error(err))
	}
}
