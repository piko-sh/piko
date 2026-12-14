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
	"path"
	"path/filepath"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

// acquireWriteLock opens the schema writer lock in the project's .piko directory.
//
// If the project root is unset, missing or outside the sandbox, the lock file goes
// in the schemas directory. Only Unix and Windows enforce the lock.
//
// Takes schemasSandbox (safedisk.Sandbox) which provides the fallback lock directory.
//
// Returns io.Closer which releases the held lock and closes any sandbox it opened.
// Returns error which wraps errSchemaLockTimeout on timeout or reports cancellation
// or a file system failure.
func (s *Service) acquireWriteLock(ctx context.Context, schemasSandbox safedisk.Sandbox) (io.Closer, error) {
	if s.baseDirectory != "" {
		baseSandbox, err := s.factory.Create(sandboxPurpose, s.baseDirectory, safedisk.ModeReadWrite)
		if err == nil {
			if mkdirErr := baseSandbox.MkdirAll(schemaLockDirectoryName, schemaLockDirectoryPermissions); mkdirErr != nil {
				return nil, errors.Join(fmt.Errorf("creating %q for the schema lock: %w", schemaLockDirectoryName, mkdirErr), baseSandbox.Close())
			}
			return s.locker.acquire(ctx, baseSandbox, path.Join(schemaLockDirectoryName, schemaLockFileName), baseSandbox)
		}
		if !errors.Is(err, safedisk.ErrPathNotAllowed) && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("opening the project directory for the schema lock: %w", err)
		}
	}
	return s.locker.acquire(ctx, schemasSandbox, schemasFallbackLockFileName, nil)
}

// openWritableSandbox opens an existing schemas directory for writing without creating
// it.
//
// Returns safedisk.Sandbox which confines writes to the schemas directory.
// Returns bool which is false when the directory does not exist.
// Returns error when opening the directory or closing the read-only probe fails.
func (s *Service) openWritableSandbox() (safedisk.Sandbox, bool, error) {
	probe, exists, err := s.openSandbox(safedisk.ModeReadOnly)
	if err != nil || !exists {
		return nil, exists, err
	}
	if err := probe.Close(); err != nil {
		return nil, false, fmt.Errorf("closing the schemas directory probe %q: %w", s.schemasRoot, err)
	}
	return s.openSandbox(safedisk.ModeReadWrite)
}

// openSandbox opens the schemas directory.
//
// Takes mode (safedisk.Mode) which is the access mode.
//
// Returns safedisk.Sandbox which confines access to the schemas directory.
// Returns bool which is false when the directory does not exist.
// Returns error when the sandbox cannot be created.
func (s *Service) openSandbox(mode safedisk.Mode) (safedisk.Sandbox, bool, error) {
	sandbox, err := s.factory.Create(sandboxPurpose, s.schemasRoot, mode)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("opening the schemas directory %q: %w", s.schemasRoot, err)
	}
	if _, err := sandbox.Stat(rootDirectory); err != nil {
		_ = sandbox.Close()
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("checking the schemas directory %q: %w", s.schemasRoot, err)
	}
	return sandbox, true, nil
}

// relativeSchemaPath resolves a slash-separated schema path under the schemas directory.
//
// The filename is checked before the directory boundary. Paths in skipped directories are
// rejected after that boundary check, except shared files in directories whose names
// start with an underscore.
//
// Takes schemaPath (string) which is absolute or relative to the working directory.
//
// Returns string which is the path inside the schemas directory.
// Returns bool which is true for a shared file.
// Returns error which wraps ErrNotSchemaFile, ErrPathOutsideSchemas or a path resolution
// error.
func (s *Service) relativeSchemaPath(schemaPath string) (string, bool, error) {
	if !schemagen_dto.IsSchemaFile(schemaPath) {
		return "", false, fmt.Errorf("%w: %q", ErrNotSchemaFile, schemaPath)
	}
	root, err := filepath.Abs(s.schemasRoot)
	if err != nil {
		return "", false, fmt.Errorf("resolving the schemas directory: %w", err)
	}
	absolute, err := filepath.Abs(schemaPath)
	if err != nil {
		return "", false, fmt.Errorf("resolving %q: %w", schemaPath, err)
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || !filepath.IsLocal(relative) {
		return "", false, fmt.Errorf("%w: %q", ErrPathOutsideSchemas, schemaPath)
	}
	relative = filepath.ToSlash(relative)
	if schemagen_dto.IsSharedSchemaPath(relative) {
		return relative, true, nil
	}
	if !schemagen_dto.IsSchemaPath(relative) {
		return "", false, fmt.Errorf("%w: %q is in a skipped directory", ErrNotSchemaFile, schemaPath)
	}
	return relative, false, nil
}

// closeSandbox closes a sandbox and logs a failure.
//
// Takes sandbox (safedisk.Sandbox) which is the sandbox to close.
func closeSandbox(ctx context.Context, sandbox safedisk.Sandbox) {
	if err := sandbox.Close(); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Closing the schemas sandbox failed", logger_domain.Error(err))
	}
}
