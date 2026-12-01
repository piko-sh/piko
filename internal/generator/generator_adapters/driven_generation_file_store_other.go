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

//go:build !unix && !windows

package generator_adapters

const (
	// directorySyncSupported is false where directories cannot be synced.
	directorySyncSupported = false

	// filePermissionsReported disables POSIX permission checks on this platform.
	filePermissionsReported = false
)

// tryLockFile takes no lock on a platform without file locking.
//
// Returns error which is always nil.
func tryLockFile(_ uintptr) error {
	return nil
}

// unlockFile releases nothing on a platform without file locking.
//
// Returns error which is always nil.
func unlockFile(_ uintptr) error {
	return nil
}
