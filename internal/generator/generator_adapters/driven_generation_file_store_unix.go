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
	"errors"

	"golang.org/x/sys/unix"
)

const (
	// directorySyncSupported is true where a directory can be opened and synced.
	directorySyncSupported = true

	// filePermissionsReported enables POSIX permission checks on generated files.
	filePermissionsReported = true
)

// tryLockFile takes an exclusive lock on a file without waiting.
//
// Takes fd (uintptr) which is the open lock file's file descriptor.
//
// Returns error which is errCommitLockHeld on contention or the system error on another
// failure.
func tryLockFile(fd uintptr) error {
	err := unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return errCommitLockHeld
	}
	return err
}

// unlockFile releases the lock on a file.
//
// Takes fd (uintptr) which is the open lock file's file descriptor.
//
// Returns error when the lock cannot be released.
func unlockFile(fd uintptr) error {
	return unix.Flock(int(fd), unix.LOCK_UN)
}
