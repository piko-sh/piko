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
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// typeCacheLockStaleAfter sets the age at which another process may take over a
	// directory lock.
	typeCacheLockStaleAfter = 2 * time.Minute

	// typeCacheLockTokenBytes sets the number of random bytes identifying a lock holder.
	typeCacheLockTokenBytes = 16

	// maxTypeCacheLockBytes bounds lock file reads to the hex-encoded token length.
	maxTypeCacheLockBytes int64 = typeCacheLockTokenBytes * 2

	// lockCreateAttempts allows one retry after a stale lock disappears.
	lockCreateAttempts = 2

	// staleLockMarker separates a lock's name from the holder token of a process taking it
	// over.
	staleLockMarker = ".stale-"
)

var (
	// errLockReleasedByAnother reports a lock file that no longer holds the releasing
	// holder's token.
	errLockReleasedByAnother = errors.New("lock is no longer held by this process")
)

// directoryLock coordinates processes sharing a cache directory through an advisory lock
// file.
//
// A random token identifies the holder. Another process can take over the lock once the
// file reaches staleAfter.
type directoryLock struct {
	// sandbox provides access to the cache directory.
	sandbox safedisk.Sandbox

	// clock supplies the current time for the stale check.
	clock clock.Clock

	// name is the lock file's name.
	name string

	// staleAfter is the age at which the lock can be taken over.
	staleAfter time.Duration
}

// tryAcquire attempts to acquire the lock without waiting for another holder.
//
// Returns func() error which releases the lock, or nil when not acquired.
// Returns bool which reports whether the lock was acquired.
// Returns error when token generation, lock creation or stale lock takeover fails.
// Contention alone returns nil.
func (l directoryLock) tryAcquire() (func() error, bool, error) {
	token, err := newLockToken()
	if err != nil {
		return nil, false, err
	}
	for range lockCreateAttempts {
		err := l.create(token)
		if err == nil {
			return func() error { return l.release(token) }, true, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, false, err
		}
		takenOver, takeoverErr := l.takeOverStale(token)
		if takeoverErr != nil {
			return nil, false, takeoverErr
		}
		if !takenOver {
			return nil, false, nil
		}
	}
	return nil, false, nil
}

// create writes the holder's token to a new lock file.
//
// Takes token ([]byte) which identifies the holder.
//
// Returns error which wraps fs.ErrExist if the lock already exists or reports a failure
// to create, write or close the file.
func (l directoryLock) create(token []byte) error {
	lock, err := l.sandbox.OpenFile(l.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, defaultFilePerm)
	if err != nil {
		return fmt.Errorf("creating lock %s: %w", l.name, err)
	}
	_, writeErr := lock.Write(token)
	if err := errors.Join(writeErr, lock.Close()); err != nil {
		if removeErr := l.sandbox.Remove(l.name); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
		return fmt.Errorf("writing lock %s: %w", l.name, err)
	}
	return nil
}

// release removes the lock only when the stored token matches.
//
// Takes token ([]byte) which identifies the releasing holder.
//
// Returns error which wraps errLockReleasedByAnother for a different token or reports a
// failure to read or remove the lock.
func (l directoryLock) release(token []byte) error {
	held, _, err := l.sandbox.ReadFileLimit(l.name, maxTypeCacheLockBytes)
	if err != nil {
		return fmt.Errorf("reading lock %s before release: %w", l.name, err)
	}
	if !bytes.Equal(held, token) {
		return fmt.Errorf("releasing lock %s: %w", l.name, errLockReleasedByAnother)
	}
	if err := l.sandbox.Remove(l.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing lock %s: %w", l.name, err)
	}
	return nil
}

// takeOverStale removes the lock when it is stale.
//
// The lock is renamed to a name only this taker uses, and the moved file's age is checked
// again. Rename keeps the file's modification time, so a fresh file means another process
// replaced the stale lock in between. That lock is linked back without replacing any
// newer lock.
//
// Takes token ([]byte) which identifies the taker.
//
// Returns bool which is true when the caller should try to create the lock again.
// Returns error when the stale lock cannot be moved, restored or removed.
func (l directoryLock) takeOverStale(token []byte) (bool, error) {
	if !l.isStale(l.name) {
		return false, nil
	}
	aside := l.name + staleLockMarker + string(token)
	if err := l.sandbox.Rename(l.name, aside); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, fmt.Errorf("moving stale lock %s: %w", l.name, err)
	}
	if !l.isStale(aside) {
		return false, l.restore(aside)
	}
	if err := l.sandbox.Remove(aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("removing stale lock %s: %w", aside, err)
	}
	return true, nil
}

// restore puts back a live lock moved aside by mistake, without replacing a newer lock.
//
// Takes aside (string) which is the name the lock was moved to.
//
// Returns error when the lock cannot be linked back or the moved name removed.
func (l directoryLock) restore(aside string) error {
	if err := l.sandbox.Link(aside, l.name); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("restoring renewed lock %s: %w", l.name, err)
	}
	if err := l.sandbox.Remove(aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing moved lock %s: %w", aside, err)
	}
	return nil
}

// isStale reports whether a lock file is old enough to take over.
//
// Takes name (string) which is the lock file to check.
//
// Returns bool which is true when the lock is stale or already gone.
func (l directoryLock) isStale(name string) bool {
	info, err := l.sandbox.Stat(name)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return l.clock.Now().Sub(info.ModTime()) > l.staleAfter
}

// newDirectoryLock creates a handle on a cache directory's lock file.
//
// Takes sandbox (safedisk.Sandbox) which provides access to the cache directory.
// Takes lockClock (clock.Clock) which supplies the current time.
// Takes name (string) which is the lock file's name.
//
// Returns directoryLock which is ready to use.
func newDirectoryLock(sandbox safedisk.Sandbox, lockClock clock.Clock, name string) directoryLock {
	return directoryLock{sandbox: sandbox, clock: lockClock, name: name, staleAfter: typeCacheLockStaleAfter}
}

// newLockToken generates a random hex-encoded lock holder token.
//
// Returns []byte which is the token.
// Returns error when random bytes cannot be read.
func newLockToken() ([]byte, error) {
	token := make([]byte, typeCacheLockTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("generating lock token: %w", err)
	}
	return []byte(hex.EncodeToString(token)), nil
}
