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

package quickpackages

import (
	"context"
	"runtime"
	"sync"
	"time"
)

const (
	// defaultGoListTimeout limits the time go list can spend producing a listing and any
	// missing export data.
	defaultGoListTimeout = 30 * time.Minute

	// defaultMaxGoListOutputBytes bounds the JSON go list may write for one load.
	defaultMaxGoListOutputBytes = 1 << 30

	// defaultLoadWorkers limits concurrent package loads in a single pass.
	defaultLoadWorkers = 64

	// defaultMaxExportEntryBytes bounds the export data of one cached package.
	defaultMaxExportEntryBytes = 256 << 20
)

// SlotAcquirer takes one type-check slot, blocking until one is free.
//
// It returns the function that gives the slot back, or an error when no slot can be taken
// (for example because the caller's request was cancelled).
type SlotAcquirer func(ctx context.Context) (release func(), err error)

// LoadLimit sets a time, output size or worker limit for a load.
type LoadLimit func(*loadLimits)

// loadLimits bounds listing time, input sizes, cache size and concurrent workers.
type loadLimits struct {
	// goListTimeout bounds one go list run.
	goListTimeout time.Duration

	// maxGoListOutputBytes bounds the JSON go list may write.
	maxGoListOutputBytes int

	// workers bounds the goroutines loading packages concurrently.
	workers int

	// maxExportCacheBytes bounds the export data cache on disk.
	maxExportCacheBytes int64

	// maxExportEntryBytes bounds the export data of one cached package.
	maxExportEntryBytes int64

	// maxListingDirectories bounds the directories a persisted listing records.
	maxListingDirectories int
}

// LoadOptions holds the optional settings of a load.
type LoadOptions struct {
	// AcquireTypeCheckSlot bounds concurrent type-checks, typically by a process-wide work
	// budget. Nil bounds them by GOMAXPROCS for this load alone.
	AcquireTypeCheckSlot SlotAcquirer

	// readSource reads a source file from disk, or nil to read it with os.ReadFile. Tests
	// set it to see how a load copes with a file that goes missing.
	readSource fileReader

	// ExportCacheDirectory is where the load keeps the export data it writes for dependency
	// packages. Empty selects piko/exportdata under the user cache directory.
	ExportCacheDirectory string

	// limits holds the hardening limits set through WithLimits.
	limits loadLimits

	// Scope selects which dependency packages the load decodes. The zero value decodes only
	// what the roots import.
	Scope LoadScope

	// RecordDefinitionsOnly fills only TypesInfo.Defs for root packages, sparing the type
	// checker from recording expression types, uses, selections and scopes, for callers that
	// read declarations alone.
	RecordDefinitionsOnly bool

	// DisableListingCache makes every load run go list.
	//
	// By default a load whose patterns are relative directory patterns keeps its listing in
	// the export cache directory with what it was derived from. A later load, in this
	// process or another, reuses it when the go command's settings, the module files, the
	// toolchain and every matched or local package directory's Go files and their headers
	// are unchanged.
	DisableListingCache bool

	// DisableExportCacheCompression writes plain export data and listings while still
	// accepting both plain and Zstandard-compressed entries on read.
	DisableExportCacheCompression bool
}

// WithLimits returns a copy of the options with the given limits applied.
//
// Takes limits (...LoadLimit) which adjust the load's hardening limits.
//
// Returns LoadOptions which carries the limits.
func (o LoadOptions) WithLimits(limits ...LoadLimit) LoadOptions {
	for _, limit := range limits {
		limit(&o.limits)
	}
	return o
}

// resolvedLimits returns the load's limits with every unset limit at its default.
//
// Returns loadLimits which holds positive limits.
func (o LoadOptions) resolvedLimits() loadLimits {
	resolved := o.limits
	if resolved.goListTimeout <= 0 {
		resolved.goListTimeout = defaultGoListTimeout
	}
	if resolved.maxGoListOutputBytes <= 0 {
		resolved.maxGoListOutputBytes = defaultMaxGoListOutputBytes
	}
	if resolved.workers <= 0 {
		resolved.workers = defaultLoadWorkers
	}
	if resolved.maxExportCacheBytes <= 0 {
		resolved.maxExportCacheBytes = defaultMaxExportCacheBytes
	}
	if resolved.maxExportEntryBytes <= 0 {
		resolved.maxExportEntryBytes = defaultMaxExportEntryBytes
	}
	if resolved.maxListingDirectories <= 0 {
		resolved.maxListingDirectories = defaultMaxListingDirectories
	}
	return resolved
}

// typeCheckSlots returns the acquirer type-checks use.
//
// Returns SlotAcquirer which is the configured one, or a GOMAXPROCS-sized semaphore local
// to one load.
func (o LoadOptions) typeCheckSlots() SlotAcquirer {
	if o.AcquireTypeCheckSlot != nil {
		return o.AcquireTypeCheckSlot
	}
	return newLocalSlotAcquirer(runtime.GOMAXPROCS(0))
}

// WithGoListTimeout bounds how long one go list run may take before it is stopped.
//
// Takes timeout (time.Duration) which sets the timeout. A non-positive duration selects
// the default.
//
// Returns LoadLimit which applies the bound.
func WithGoListTimeout(timeout time.Duration) LoadLimit {
	return func(limits *loadLimits) {
		limits.goListTimeout = timeout
	}
}

// WithMaxGoListOutputBytes bounds the JSON one go list run may write. A larger listing
// fails the load.
//
// Takes maxBytes (int) which sets the byte limit. A non-positive size selects the
// default.
//
// Returns LoadLimit which applies the bound.
func WithMaxGoListOutputBytes(maxBytes int) LoadLimit {
	return func(limits *loadLimits) {
		limits.maxGoListOutputBytes = maxBytes
	}
}

// WithLoadWorkers bounds the goroutines that load packages concurrently. Type-checks are
// further bounded by the type-check slots.
//
// Takes workers (int) which sets the worker limit. A non-positive count selects the
// default.
//
// Returns LoadLimit which applies the bound.
func WithLoadWorkers(workers int) LoadLimit {
	return func(limits *loadLimits) {
		limits.workers = workers
	}
}

// WithMaxExportCacheBytes bounds the export data cache on disk. A trim removes the least
// recently used entries once the cache grows past it.
//
// Takes maxBytes (int64) which sets the byte limit. A non-positive size selects the
// default.
//
// Returns LoadLimit which applies the bound.
func WithMaxExportCacheBytes(maxBytes int64) LoadLimit {
	return func(limits *loadLimits) {
		limits.maxExportCacheBytes = maxBytes
	}
}

// WithMaxExportEntryBytes limits the export data written for one cached package.
//
// Reads allow extra space for framing and compression. The registered frame limits apply
// after decompression.
//
// Takes maxBytes (int64) which sets the byte limit, or selects 256 MiB when non-positive.
//
// Returns LoadLimit which skips writes that exceed the limit.
func WithMaxExportEntryBytes(maxBytes int64) LoadLimit {
	return func(limits *loadLimits) {
		limits.maxExportEntryBytes = maxBytes
	}
}

// WithMaxListingDirectories bounds the directories a persisted listing may record. A load
// whose patterns and local packages span more runs go list every time.
//
// Takes count (int) which sets the directory limit. A non-positive count selects the
// default.
//
// Returns LoadLimit which applies the bound.
func WithMaxListingDirectories(count int) LoadLimit {
	return func(limits *loadLimits) {
		limits.maxListingDirectories = count
	}
}

// newLocalSlotAcquirer returns a semaphore-backed acquirer, the standalone default.
//
// Takes limit (int) which is the number of slots.
//
// Returns SlotAcquirer which hands out at most limit slots at once.
func newLocalSlotAcquirer(limit int) SlotAcquirer {
	slots := make(chan struct{}, max(1, limit))
	return func(ctx context.Context) (func(), error) {
		select {
		case slots <- struct{}{}:
			return sync.OnceFunc(func() { <-slots }), nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}
