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

package sourceset_adapters

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/safedisk"
)

// DiskTree reads project files through a sandbox rooted at the project directory.
//
// WalkDir visits entries in lexical order and reports slash-separated project-relative
// paths.
type DiskTree struct {
	// openSandbox opens the read-only sandbox rooted at the project.
	openSandbox func() (safedisk.Sandbox, error)

	// baseDir is the project root.
	baseDir string
}

var (
	_ sourceset_domain.SourceTreePort = (*DiskTree)(nil)

	// errNoSourceSandbox reports a disk tree without a sandbox opener.
	errNoSourceSandbox = errors.New("source tree has no sandbox")
)

// NewDiskTree creates a disk tree rooted at baseDir.
//
// Takes baseDir (string) which is the project root.
// Takes openSandbox (func() (safedisk.Sandbox, error)) which opens the project's
// read-only sandbox. A nil opener makes reads fail with errNoSourceSandbox.
//
// Returns *DiskTree which reads the project from disk.
func NewDiskTree(baseDir string, openSandbox func() (safedisk.Sandbox, error)) *DiskTree {
	return &DiskTree{openSandbox: openSandbox, baseDir: baseDir}
}

// NewReadOnlyDiskTree creates a disk tree rooted at baseDir that reads through its own
// read-only sandbox, for callers that hold no sandbox factory.
//
// Takes baseDir (string) which is the project root.
//
// Returns sourceset_domain.SourceTreePort which reads the project from disk.
func NewReadOnlyDiskTree(baseDir string) sourceset_domain.SourceTreePort {
	return NewDiskTree(baseDir, func() (safedisk.Sandbox, error) {
		return safedisk.NewSandbox(baseDir, safedisk.ModeReadOnly)
	})
}

// Stat returns information about a path relative to the project root.
//
// Takes relPath (string) which is the relative path.
//
// Returns fs.FileInfo which describes the path.
// Returns error when the sandbox cannot be created or the path cannot be read.
func (t *DiskTree) Stat(relPath string) (fs.FileInfo, error) {
	sandbox, err := t.sandbox()
	if err != nil {
		return nil, err
	}
	defer func() { _ = sandbox.Close() }()
	return sandbox.Stat(relPath)
}

// WalkDir walks a directory relative to the project root through the sandbox, passing
// slash-separated relative paths.
//
// Takes relPath (string) which is the directory to walk.
// Takes walkFunction (fs.WalkDirFunc) which is called for every entry.
//
// Returns error when the sandbox cannot be created, or the first error walkFunction
// returns.
func (t *DiskTree) WalkDir(relPath string, walkFunction fs.WalkDirFunc) error {
	sandbox, err := t.sandbox()
	if err != nil {
		return err
	}
	defer func() { _ = sandbox.Close() }()
	return sandbox.WalkDir(filepath.FromSlash(path.Clean(relPath)), func(walked string, entry fs.DirEntry, walkErr error) error {
		return walkFunction(filepath.ToSlash(walked), entry, walkErr)
	})
}

// sandbox opens the read-only sandbox.
//
// Returns safedisk.Sandbox which is rooted at the project.
// Returns error when there is no opener or it fails.
func (t *DiskTree) sandbox() (safedisk.Sandbox, error) {
	if t.openSandbox == nil {
		return nil, errNoSourceSandbox
	}
	sandbox, err := t.openSandbox()
	if err != nil {
		return nil, fmt.Errorf("creating sandbox for '%s': %w", t.baseDir, err)
	}
	return sandbox, nil
}
