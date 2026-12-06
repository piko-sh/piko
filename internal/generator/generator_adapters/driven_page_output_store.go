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

package generator_adapters

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/safedisk"
)

const (
	// pageOutputLedgerFileName is the page output ledger's file name inside its cache
	// directory.
	pageOutputLedgerFileName = "page-outputs.bin"

	// defaultMaxPageOutputFileBytes limits the size of a generated file the store hashes by
	// default.
	defaultMaxPageOutputFileBytes = 64 << 20

	// maxPageOutputLedgerBytes bounds the persisted ledger read back.
	maxPageOutputLedgerBytes = 64 << 20
)

var (
	_ generator_domain.PageOutputStorePort = (*SandboxPageOutputStore)(nil)

	// errNoPageOutputSandbox reports a page output store constructed without a sandbox.
	errNoPageOutputSandbox = errors.New("page output store needs a project and a cache sandbox")

	// errPageOutputChangedWhileRead reports a generated file that changed while it was read.
	errPageOutputChangedWhileRead = errors.New("generated file changed while it was read")
)

// SandboxPageOutputStore persists the page output ledger in a cache directory and
// identifies generated files through a sandbox rooted at the project.
type SandboxPageOutputStore struct {
	// project reads and stats generated files by their project-relative path.
	project safedisk.Sandbox

	// cache holds the ledger file.
	cache safedisk.Sandbox

	// maxFileBytes limits the size of a generated file the store hashes.
	maxFileBytes int64
}

// PageOutputStoreOption configures a SandboxPageOutputStore.
type PageOutputStoreOption func(*SandboxPageOutputStore)

// NewSandboxPageOutputStore creates a page output store backed by caller-owned sandboxes.
//
// Takes project (safedisk.Sandbox) which is rooted at the project root.
// Takes cache (safedisk.Sandbox) which is the read-write directory the ledger is kept in.
// Takes opts (...PageOutputStoreOption) which configure the store.
//
// Returns *SandboxPageOutputStore which persists the ledger.
// Returns error when a sandbox is nil.
func NewSandboxPageOutputStore(project, cache safedisk.Sandbox, opts ...PageOutputStoreOption) (*SandboxPageOutputStore, error) {
	if project == nil || cache == nil {
		return nil, errNoPageOutputSandbox
	}
	store := &SandboxPageOutputStore{project: project, cache: cache, maxFileBytes: defaultMaxPageOutputFileBytes}
	for _, opt := range opts {
		opt(store)
	}
	return store, nil
}

// ReadLedger returns the persisted ledger.
//
// Returns []byte which is the ledger.
// Returns error which wraps the cancellation cause or the read failure. A missing ledger
// wraps fs.ErrNotExist and an oversized ledger wraps safedisk.ErrFileExceedsLimit.
func (s *SandboxPageOutputStore) ReadLedger(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("reading the page output ledger: %w", context.Cause(ctx))
	}
	data, _, err := s.cache.ReadFileLimit(pageOutputLedgerFileName, maxPageOutputLedgerBytes)
	if err != nil {
		return nil, fmt.Errorf("reading the page output ledger: %w", err)
	}
	return data, nil
}

// WriteLedger replaces the persisted ledger atomically.
//
// Takes data ([]byte) which is the new ledger.
//
// Returns error when the ledger cannot be written.
func (s *SandboxPageOutputStore) WriteLedger(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("writing the page output ledger: %w", context.Cause(ctx))
	}
	if err := s.cache.WriteFileAtomic(pageOutputLedgerFileName, data, generator_domain.FilePermission); err != nil {
		return fmt.Errorf("writing the page output ledger: %w", err)
	}
	return nil
}

// DigestOutput hashes a generated file and checks its size and modification time across
// the read.
//
// Takes path (string) which is slash-separated and relative to the project root.
//
// Returns generator_domain.PageOutputFileStat which describes the file.
// Returns uint64 which is the xxhash of its content.
// Returns error which wraps a stat or read failure, including
// safedisk.ErrFileExceedsLimit for an oversized file. A change in size or modification
// time, or a byte count that disagrees with the file size, wraps
// errPageOutputChangedWhileRead.
func (s *SandboxPageOutputStore) DigestOutput(path string) (generator_domain.PageOutputFileStat, uint64, error) {
	name := filepath.FromSlash(path)
	before, err := s.project.Stat(name)
	if err != nil {
		return generator_domain.PageOutputFileStat{}, 0, fmt.Errorf("statting generated file %s: %w", path, err)
	}
	content, _, err := s.project.ReadFileLimit(name, s.maxFileBytes)
	if err != nil {
		return generator_domain.PageOutputFileStat{}, 0, fmt.Errorf("digesting generated file %s: %w", path, err)
	}
	afterInfo, err := s.project.Stat(name)
	if err != nil {
		return generator_domain.PageOutputFileStat{}, 0, fmt.Errorf("statting generated file %s after reading it: %w", path, err)
	}
	after := statOf(afterInfo)
	if statOf(before) != after || after.Size != int64(len(content)) {
		return generator_domain.PageOutputFileStat{}, 0, fmt.Errorf("%s: %w", path, errPageOutputChangedWhileRead)
	}
	return after, xxhash.Sum64(content), nil
}

// statOf converts file info to a page output stat.
//
// Takes info (fs.FileInfo) which describes the file.
//
// Returns generator_domain.PageOutputFileStat which holds its size and modification time.
func statOf(info fs.FileInfo) generator_domain.PageOutputFileStat {
	return generator_domain.PageOutputFileStat{Size: info.Size(), ModTimeNanos: info.ModTime().UnixNano()}
}

// WithMaxPageOutputFileBytes limits the size of a generated file the store hashes.
//
// Takes limit (int64) which sets the maximum in bytes when positive. Other values leave
// the current limit in effect.
//
// Returns PageOutputStoreOption which applies the setting.
func WithMaxPageOutputFileBytes(limit int64) PageOutputStoreOption {
	return func(s *SandboxPageOutputStore) {
		if limit > 0 {
			s.maxFileBytes = limit
		}
	}
}
