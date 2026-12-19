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

package pagecontract_adapters

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"piko.sh/safedisk"
)

const (
	// DefaultManifestMaxBytes is the default limit on the size of a manifest file.
	DefaultManifestMaxBytes int64 = 256 << 20
)

var (
	// ErrManifestPathMissing is returned when a manifest provider was given no file path.
	ErrManifestPathMissing = errors.New("manifest provider requires a valid file path")

	// ErrManifestSandboxUnavailable is returned when the sandbox around the manifest
	// directory could not be created.
	ErrManifestSandboxUnavailable = errors.New("manifest provider sandbox not available")

	// ErrManifestTooLarge is returned when a manifest file is larger than its limit.
	ErrManifestTooLarge = errors.New("manifest file is larger than its limit")

	// ErrCorruptManifest is returned when a manifest's payload cannot be decoded.
	ErrCorruptManifest = errors.New("failed to parse corrupt manifest")
)

// readManifestFile reads a manifest file from its sandbox up to a size limit.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the manifest directory, or nil.
// Takes sandboxErr (error) which is why the sandbox could not be created, or nil.
// Takes manifestFileName (string) which is the file within the sandbox.
// Takes maxBytes (int64) which sets the size limit in bytes.
//
// Returns []byte which contains the manifest.
// Returns error which identifies a missing path (ErrManifestPathMissing), an unavailable
// sandbox, an oversized file or a read failure. An unavailable sandbox preserves both
// ErrManifestSandboxUnavailable and the setup error. Oversized files wrap
// ErrManifestTooLarge.
func readManifestFile(sandbox safedisk.Sandbox, sandboxErr error, manifestFileName string, maxBytes int64) ([]byte, error) {
	if manifestFileName == "" {
		return nil, ErrManifestPathMissing
	}
	if sandbox == nil {
		if sandboxErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrManifestSandboxUnavailable, sandboxErr)
		}
		return nil, ErrManifestSandboxUnavailable
	}
	data, _, err := sandbox.ReadFileLimit(manifestFileName, maxBytes)
	switch {
	case err == nil:
		return data, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("manifest file not found at %s: %w", manifestFileName, err)
	case errors.Is(err, safedisk.ErrFileExceedsLimit):
		return nil, fmt.Errorf("%s: %w (%d bytes): %w", manifestFileName, ErrManifestTooLarge, maxBytes, err)
	default:
		return nil, fmt.Errorf("failed to read manifest file %s: %w", manifestFileName, err)
	}
}

// createManifestSandbox creates a read-only sandbox for the directory containing the
// manifest file. When factory is non-nil it is used to create the sandbox; otherwise a
// read-only sandbox rooted at that directory is opened directly.
//
// Takes manifestPath (string) which is the path to the manifest file. The parent
// directory is used as the sandbox root.
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths. May be
// nil.
// Takes description (string) which identifies the sandbox in diagnostics.
//
// Returns safedisk.Sandbox which provides read access to the manifest directory.
// Returns error when the sandbox cannot be created.
func createManifestSandbox(manifestPath string, factory safedisk.Factory, description string) (safedisk.Sandbox, error) {
	manifestDir := filepath.Dir(manifestPath)
	if factory != nil {
		return factory.Create(description, manifestDir, safedisk.ModeReadOnly)
	}
	return safedisk.NewSandbox(manifestDir, safedisk.ModeReadOnly)
}
