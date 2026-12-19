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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"strings"
	"sync"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

var (
	// errImportNotSchema reports an import path that does not name a .pwk file.
	errImportNotSchema = errors.New("imported path is not a .pwk schema file")

	// errImportLink reports an import that passes through a link or special file.
	errImportLink = errors.New("imported path passes through a link or special file, which are not read")

	// errImportBudget reports that the shared read budget is used up.
	errImportBudget = errors.New("the schemas read in one run exceed the byte budget")
)

// ImportLoader reads imported schema files from the schemas directory.
//
// The loader reuses recorded files before consulting the overlay or disk. Disk reads
// reject links and special files at every level of the import path.
//
// Concurrency: Calls may overlap if the overlay supports concurrent lookups. Callers must
// treat the returned bytes as read-only.
type ImportLoader struct {
	// sandbox confines reads to the schemas directory, or is nil when it does not exist.
	sandbox safedisk.Sandbox

	// overlay returns unsaved text for an import path before the disk is read, or is nil.
	overlay func(importPath string) ([]byte, bool)

	// remaining is the shared byte budget, or nil for none.
	remaining *int64

	// files records the text served for each import path.
	files map[string][]byte

	// maxFileBytes caps one imported file.
	maxFileBytes int64

	// mu guards files and the shared budget.
	mu sync.Mutex
}

// ImportLoaderOption configures an ImportLoader.
type ImportLoaderOption func(*ImportLoader)

// NewImportLoader creates a loader for imports relative to the schemas directory.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the schemas directory. A nil
// sandbox allows imports only from the overlay.
// Takes options (...ImportLoaderOption) which add an overlay, limits or a budget.
//
// Returns *ImportLoader which implements periwinkle.SchemaLoader.
func NewImportLoader(sandbox safedisk.Sandbox, options ...ImportLoaderOption) *ImportLoader {
	loader := &ImportLoader{
		sandbox:      sandbox,
		overlay:      nil,
		remaining:    nil,
		files:        make(map[string][]byte),
		maxFileBytes: int64(schemagen_dto.DefaultMaxSchemaBytes),
		mu:           sync.Mutex{},
	}
	for _, option := range options {
		if option != nil {
			option(loader)
		}
	}
	return loader
}

// LoadSchema reads an imported schema within the loader's limits.
//
// Takes importPath (string) which is the clean path relative to the schemas directory.
//
// Returns []byte which shares the loader's read-only copy of the schema text.
// Returns error which wraps periwinkle.ErrSchemaLimit for oversized imports or reports
// cancellation, a rejected path or a read failure.
func (l *ImportLoader) LoadSchema(ctx context.Context, importPath string) ([]byte, error) {
	return l.load(ctx, importPath, l.maxFileBytes)
}

// LoadSchemaWithLimit applies the parser's byte limit to new imports.
//
// The smaller of the parser and loader limits applies. A recorded import is returned even
// if a later call specifies a smaller limit.
//
// Takes importPath (string) which is the clean path relative to the schemas directory.
// Takes maxBytes (int) which limits new reads when positive.
//
// Returns []byte which shares the loader's read-only copy of the schema text.
// Returns error which wraps periwinkle.ErrSchemaLimit for oversized imports or reports
// cancellation, a rejected path or a read failure.
func (l *ImportLoader) LoadSchemaWithLimit(ctx context.Context, importPath string, maxBytes int) ([]byte, error) {
	limit := l.maxFileBytes
	if maxBytes > 0 {
		limit = min(limit, int64(maxBytes))
	}
	return l.load(ctx, importPath, limit)
}

// Files returns the files the loader has served.
//
// Returns map[string][]byte which copies the path map and shares its read-only bytes.
//
// Concurrency: Each call captures a snapshot while other reads may be in progress.
func (l *ImportLoader) Files() map[string][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.files)
}

// load reuses a recorded import or reads it from the overlay or disk.
//
// Cancellation takes precedence over a bad extension or a cached result.
//
// Takes importPath (string) which is the clean path relative to the schemas directory.
// Takes limit (int64) which caps this file before the shared budget applies.
//
// Returns []byte which shares the recorded schema text.
// Returns error when the path is refused, the file is missing or over a limit, or the
// read fails.
func (l *ImportLoader) load(ctx context.Context, importPath string, limit int64) ([]byte, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if !strings.HasSuffix(importPath, schemagen_dto.SchemaFileExtension) {
		return nil, fmt.Errorf("%w: %s", errImportNotSchema, importPath)
	}
	if content, found := l.recorded(importPath); found {
		return content, nil
	}
	if l.overlay != nil {
		if content, found := l.overlay(importPath); found {
			if int64(len(content)) > limit {
				return nil, fmt.Errorf("%w: import %s is %d bytes, more than the limit of %d", periwinkle.ErrSchemaLimit, importPath, len(content), limit)
			}
			return l.record(importPath, content), nil
		}
	}
	return l.readDisk(importPath, limit)
}

// readDisk reads one import from the schemas directory within the shared budget.
//
// Takes importPath (string) which is the clean path relative to the schemas directory.
// Takes limit (int64) which caps this file before the shared budget applies.
//
// Returns []byte which holds the schema text.
// Returns error when the path is refused, the file is missing or over a limit, or the
// read fails.
func (l *ImportLoader) readDisk(importPath string, limit int64) ([]byte, error) {
	if l.sandbox == nil {
		return nil, fmt.Errorf("import %s: %w", importPath, fs.ErrNotExist)
	}
	if err := checkImportPath(l.sandbox, importPath); err != nil {
		return nil, err
	}
	limit, err := l.reserve(importPath, limit)
	if err != nil {
		return nil, err
	}
	content, size, err := l.sandbox.ReadFileLimit(importPath, limit)
	if err != nil {
		content = nil
	}
	l.settle(importPath, limit, content)
	if errors.Is(err, safedisk.ErrFileExceedsLimit) {
		return nil, fmt.Errorf("%w: import %s is %d bytes, more than the limit of %d: %w", periwinkle.ErrSchemaLimit, importPath, size, limit, err)
	}
	if err != nil {
		return nil, fmt.Errorf("reading import %s: %w", importPath, err)
	}
	return content, nil
}

// reserve sets aside part of the shared budget for a disk read.
//
// Takes importPath (string) which names the import in errors.
// Takes limit (int64) which caps the file.
//
// Returns int64 which is the smaller of limit and the remaining budget.
// Returns error which wraps periwinkle.ErrSchemaLimit and errImportBudget when no budget
// remains.
//
// Concurrency: Other reads cannot spend the reserved bytes until settle returns them.
func (l *ImportLoader) reserve(importPath string, limit int64) (int64, error) {
	if l.remaining == nil {
		return limit, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if *l.remaining <= 0 {
		return 0, fmt.Errorf("%w: %w before import %s", periwinkle.ErrSchemaLimit, errImportBudget, importPath)
	}
	allowance := min(limit, *l.remaining)
	*l.remaining -= allowance
	return allowance, nil
}

// settle returns the unused part of a read allowance and records the text read.
//
// Takes importPath (string) which is the import path.
// Takes allowance (int64) which is the allowance taken by reserve.
// Takes content ([]byte) which the loader retains without copying, or nil on failure.
//
// Concurrency: Other calls see the budget and the file record change together.
func (l *ImportLoader) settle(importPath string, allowance int64, content []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.remaining != nil {
		*l.remaining += allowance - int64(len(content))
	}
	if content != nil {
		l.files[importPath] = content
	}
}

// recorded returns a file the loader has already served.
//
// Takes importPath (string) which is the import path.
//
// Returns []byte which shares the read-only text stored by the loader.
// Returns bool which is false when the file has not been served.
//
// Concurrency: A read in progress becomes visible only once the loader records it.
func (l *ImportLoader) recorded(importPath string) ([]byte, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	content, found := l.files[importPath]
	return content, found
}

// record copies the schema text from the overlay into the loader.
//
// Takes importPath (string) which is the import path.
// Takes content ([]byte) which is the text served.
//
// Returns []byte which shares the loader's read-only copy.
//
// Concurrency: Concurrent readers see only complete copies.
func (l *ImportLoader) record(importPath string, content []byte) []byte {
	stored := bytes.Clone(content)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.files[importPath] = stored
	return stored
}

// WithImportOverlay lets unsaved schemas take precedence over files on disk.
//
// Takes lookup (func(importPath string) ([]byte, bool)) which returns schema text and
// true to use the overlay, or false to read from disk.
//
// Returns ImportLoaderOption which applies the overlay.
func WithImportOverlay(lookup func(importPath string) ([]byte, bool)) ImportLoaderOption {
	return func(loader *ImportLoader) {
		loader.overlay = lookup
	}
}

// WithImportMaxFileBytes caps one imported file.
//
// Takes maxBytes (int) which replaces the current limit when positive.
//
// Returns ImportLoaderOption which applies the cap.
func WithImportMaxFileBytes(maxBytes int) ImportLoaderOption {
	return func(loader *ImportLoader) {
		if maxBytes > 0 {
			loader.maxFileBytes = int64(maxBytes)
		}
	}
}

// WithImportByteBudget limits the total bytes read from disk.
//
// Only successful disk reads consume the budget. Recorded imports and overlay text remain
// available after the budget runs out.
//
// The loader synchronises its own budget updates. Other readers must not access
// remaining during a load.
//
// Takes remaining (*int64) which tracks the bytes left, or nil for no budget.
//
// Returns ImportLoaderOption which applies the budget.
func WithImportByteBudget(remaining *int64) ImportLoaderOption {
	return func(loader *ImportLoader) {
		loader.remaining = remaining
	}
}

// ParseOptions configures the Periwinkle parser with the schema generator's limits.
//
// Takes limits (schemagen_dto.Limits) which use defaults for nonpositive fields.
// Takes loader (periwinkle.SchemaLoader) which resolves imports, or is nil so that any
// import is reported as unresolved.
//
// Returns []periwinkle.ParseOption which sets the limits and import loader.
func ParseOptions(limits schemagen_dto.Limits, loader periwinkle.SchemaLoader) []periwinkle.ParseOption {
	resolved := limits.WithDefaults()
	return buildParseOptions(resolved, resolved.MaxSchemaBytes, loader)
}

// checkImportPath refuses an import whose path passes through a link or special file.
//
// Takes sandbox (safedisk.Sandbox) which confines access to the schemas directory.
// Takes importPath (string) which is the clean, slash-separated import path.
//
// Returns error which wraps errImportLink for a link or special file, or reports a
// missing path or stat failure.
func checkImportPath(sandbox safedisk.Sandbox, importPath string) error {
	current := ""
	segments := strings.Split(importPath, "/")
	for index, segment := range segments {
		current = path.Join(current, segment)
		fileInformation, err := sandbox.Lstat(current)
		if err != nil {
			return fmt.Errorf("checking import %s: %w", importPath, err)
		}
		last := index == len(segments)-1
		if (last && !fileInformation.Mode().IsRegular()) || (!last && !fileInformation.IsDir()) {
			return fmt.Errorf("%w: %s", errImportLink, importPath)
		}
	}
	return nil
}
