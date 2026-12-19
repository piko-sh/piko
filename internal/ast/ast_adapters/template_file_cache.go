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

package ast_adapters

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// defaultDeletionWorkers is the default number of goroutines dedicated to deleting
	// expired cache files.
	defaultDeletionWorkers = 4

	// defaultDeleteChanSize is the buffer size for the background deletion channel. A buffer
	// helps prevent the Get method from blocking under high load if workers are busy.
	defaultDeleteChanSize = 128

	// cacheDirectoryPermissions is the file mode for cache directories (owner: rwx, group:
	// rx, other: none).
	cacheDirectoryPermissions = 0750

	// cacheFilePermissions is the file mode for cache files (owner: rw, group: none, other:
	// none).
	cacheFilePermissions = 0600

	// cacheFileSuffix ends the name of every cache file.
	cacheFileSuffix = ".ast.bin"

	// atomicTempFilePrefix starts the hidden temporary file an atomic write creates next to
	// its target.
	atomicTempFilePrefix = "."

	// atomicTempFileInfix follows the cache file suffix in the name of an atomic write's
	// temporary file.
	atomicTempFileInfix = ".tmp."

	// staleTempFileAge is how old an atomic write's temporary file must be before startup
	// pruning treats it as left over from an interrupted write.
	staleTempFileAge = time.Hour

	// defaultMaxPruneEntries bounds how many entries other than current cache files and
	// directories a startup prune visits before stopping.
	defaultMaxPruneEntries = 100_000
)

var (
	// errNilAST reports an attempt to store a nil AST in the file cache.
	errNilAST = errors.New("cannot cache a nil AST")

	// errPruneEntryLimitExceeded reports a startup prune that hit its walk limit.
	errPruneEntryLimitExceeded = errors.New("AST cache prune entry limit exceeded")

	// errCacheShutdown stops a startup prune when the cache shuts down.
	errCacheShutdown = errors.New("AST cache shut down")

	// metricCacheLevelL2 is a pre-built metric attribute identifying the L2 cache level.
	metricCacheLevelL2 = metric.WithAttributes(attribute.String("cache.level", "l2"))

	// slogCacheLevelL2 is a pre-built log attribute identifying the L2 cache level.
	slogCacheLevelL2 = logger_domain.String("cache.level", "l2")
)

// templateFileCacheConfig holds the settings for the file-based cache.
type templateFileCacheConfig struct {
	// Clock provides time functions; nil uses the real system clock.
	Clock clock.Clock

	// Sandbox is an optional sandbox for testing filesystem operations. When nil, one is
	// created for BaseDir; callers must close injected sandboxes.
	Sandbox safedisk.Sandbox

	// SandboxFactory creates sandboxes when Sandbox is nil. When both are nil, a real
	// sandbox rooted at BaseDir is created with safedisk.NewSandbox.
	SandboxFactory safedisk.Factory

	// BaseDir is the folder path where cache files are stored.
	BaseDir string

	// NumDeletionWorkers sets how many workers run for background file deletion. A value of
	// 0 or less uses the default.
	NumDeletionWorkers int

	// DeletionQueueSize is the buffer size for the deletion channel. Zero or negative uses
	// the default.
	DeletionQueueSize int

	// DisableCompression stores plain frames instead of Zstandard streams. Both formats are
	// read either way.
	DisableCompression bool

	// MaxPruneEntries bounds how many entries other than current cache files and directories
	// a startup prune visits. Zero or negative uses the default.
	MaxPruneEntries int
}

// templateFileCache stores each AST on disk as a verified frame that carries its expiry.
//
// Reads check expiry before converting the frame. Background workers remove expired and
// corrupt entries between Start and Shutdown.
type templateFileCache struct {
	// clock provides the current time for checking cache entry expiry.
	clock clock.Clock

	// sandbox handles file system operations for cache storage.
	sandbox safedisk.Sandbox

	// compressor turns frames into the stored form and back.
	compressor *framecompress.Codec

	// deleteChan holds cache keys that are waiting for background deletion. It is never
	// closed, so enqueueing after Shutdown cannot panic.
	deleteChan chan string

	// shutdownCh is closed by Shutdown to signal workers to stop processing.
	shutdownCh chan struct{}

	// wg tracks worker pool goroutines so Shutdown can wait for them to finish.
	wg sync.WaitGroup

	// maxFileBytes bounds the size of cache files Get reads from disk.
	maxFileBytes int64

	// maxPruneEntries limits how many entries other than current cache files and directories
	// a startup prune visits.
	maxPruneEntries int

	// numDeletionWorkers is how many deletion workers Start launches.
	numDeletionWorkers int

	// startOnce ensures the deletion workers are launched at most once.
	startOnce sync.Once

	// shutdownOnce ensures Shutdown releases resources at most once.
	shutdownOnce sync.Once

	// ownsSandbox is true when the cache created its sandbox and must close it on Shutdown;
	// injected sandboxes are closed by their owner.
	ownsSandbox bool
}

// Start launches the startup prune and the deletion workers once.
//
// The prune and the workers stop when ctx is cancelled or Shutdown is called.
func (c *templateFileCache) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		c.wg.Go(func() {
			c.pruneStaleCacheFiles(ctx)
		})
		for range c.numDeletionWorkers {
			c.wg.Go(func() {
				c.runDeletionWorker(ctx)
			})
		}
	})
}

// Shutdown waits for the deletion workers to stop and closes any sandbox the cache
// created.
//
// Repeated calls have no effect.
func (c *templateFileCache) Shutdown(ctx context.Context) {
	c.shutdownOnce.Do(func() {
		close(c.shutdownCh)
		c.wg.Wait()
		_, l := logger_domain.From(ctx, log)
		if err := c.compressor.Close(); err != nil {
			l.Warn(ctx, "Failed to close AST cache compressor", logger_domain.Error(err))
		}
		if !c.ownsSandbox {
			return
		}
		if err := c.sandbox.Close(); err != nil {
			l.Warn(ctx, "Failed to close AST cache sandbox", logger_domain.Error(err))
		}
	})
}

// Get checks expiry before decoding a cached AST.
//
// Expired, corrupt and incompatible files are scheduled for deletion.
//
// Takes key (string) which identifies the cached template to retrieve.
//
// Returns *ast_domain.TemplateAST which is the decoded template AST, sharing the bytes
// read from the file.
// Returns error which is ast_domain.ErrCacheMiss for missing or unusable entries, or
// wraps another read failure.
func (c *templateFileCache) Get(ctx context.Context, key string) (*ast_domain.TemplateAST, error) {
	ctx, l := logger_domain.From(ctx, log)
	startTime := c.clock.Now()
	spanCtx, span, _ := l.Span(ctx, "ast_file_cache.get",
		logger_domain.String("cache.key", key),
		slogCacheLevelL2,
	)
	defer span.End()
	defer func() {
		l2CacheMetrics.latency.Record(spanCtx, float64(c.clock.Now().Sub(startTime).Milliseconds()), metricCacheLevelL2)
	}()

	filePath := c.getFilePath(key)
	stored, _, err := c.sandbox.ReadFileLimit(filePath, c.maxFileBytes)
	if err != nil {
		return nil, c.handleGetReadError(spanCtx, span, key, err)
	}

	if !c.matchesStoredFormat(stored) {
		return nil, c.handleGetDecodeError(spanCtx, span, key, fmt.Errorf("%w: stored in another format", errCorruptAST))
	}
	data, err := c.compressor.Decode(stored)
	if errors.Is(err, framecompress.ErrClosed) {
		return nil, fmt.Errorf("reading cache file for key %q: %w", key, err)
	}
	if err != nil {
		return nil, c.handleGetDecodeError(spanCtx, span, key, fmt.Errorf("%w: %w", errCorruptAST, err))
	}

	view, err := openTemplateFrame(data)
	if err != nil {
		return nil, c.handleGetDecodeError(spanCtx, span, key, err)
	}

	if c.isExpired(view.ExpiresAtUnixNano()) {
		l2CacheMetrics.evictions.Add(spanCtx, 1, metricCacheLevelL2)
		span.SetAttributes(attribute.Bool("cache.expired", true))
		c.enqueueDeletion(spanCtx, key)
		span.SetStatus(codes.Error, "cache expired")
		return nil, ast_domain.ErrCacheMiss
	}

	ast, err := buildTemplateFromView(spanCtx, &view, false)
	if err != nil {
		if spanCtx.Err() != nil {
			return nil, fmt.Errorf("decoding cache file for key %q: %w", key, err)
		}
		return nil, c.handleGetDecodeError(spanCtx, span, key, err)
	}

	l2CacheMetrics.hits.Add(spanCtx, 1, metricCacheLevelL2)
	span.SetStatus(codes.Ok, "")
	return ast, nil
}

// Set stores an AST in the cache with a "never expires" TTL.
//
// Takes key (string) which identifies the cache entry.
// Takes ast (*ast_domain.TemplateAST) which is the parsed template to store.
//
// Returns error when the cache operation fails.
func (c *templateFileCache) Set(ctx context.Context, key string, ast *ast_domain.TemplateAST) error {
	return c.setInternal(ctx, key, ast, nil)
}

// SetWithTTL stores an AST in the cache with a specific time-to-live.
//
// Takes key (string) which identifies the cache entry.
// Takes ast (*ast_domain.TemplateAST) which is the parsed template to store.
// Takes ttl (time.Duration) which specifies how long the entry remains valid.
//
// Returns error when the cache write fails.
func (c *templateFileCache) SetWithTTL(ctx context.Context, key string, ast *ast_domain.TemplateAST, ttl time.Duration) error {
	if ttl <= 0 {
		c.enqueueDeletion(ctx, key)
		return nil
	}
	return c.setInternal(ctx, key, ast, new(c.clock.Now().Add(ttl).UnixNano()))
}

// Delete removes the cache file for the given key from the file system.
//
// Takes key (string) which identifies the cache entry to remove.
//
// Returns error when the file cannot be deleted. Missing files are ignored.
func (c *templateFileCache) Delete(ctx context.Context, key string) error {
	ctx, l := logger_domain.From(ctx, log)
	startTime := c.clock.Now()
	err := l.RunInSpan(ctx, "ast_file_cache.delete", func(spanCtx context.Context) error {
		filePath := c.getFilePath(key)
		err := c.sandbox.Remove(filePath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
			return fmt.Errorf("failed to delete cache file: %w", err)
		}

		l2CacheMetrics.deletes.Add(spanCtx, 1, metricCacheLevelL2)
		return nil
	}, logger_domain.String("cache.key", key), slogCacheLevelL2)

	l2CacheMetrics.latency.Record(ctx, float64(c.clock.Now().Sub(startTime).Milliseconds()), metricCacheLevelL2)
	return err
}

// handleGetReadError classifies a cache file read failure, recording metrics and
// scheduling oversized files for deletion.
//
// Takes span (trace.Span) which records the span status.
// Takes key (string) which identifies the cached template.
// Takes err (error) which is the read error returned by the sandbox.
//
// Returns error which is ast_domain.ErrCacheMiss for missing or oversized files, or wraps
// err otherwise.
func (c *templateFileCache) handleGetReadError(
	spanCtx context.Context,
	span trace.Span,
	key string,
	err error,
) error {
	if errors.Is(err, fs.ErrNotExist) {
		l2CacheMetrics.misses.Add(spanCtx, 1, metricCacheLevelL2)
		span.SetStatus(codes.Error, "cache miss")
		return ast_domain.ErrCacheMiss
	}
	spanCtx, l := logger_domain.From(spanCtx, log)
	if errors.Is(err, safedisk.ErrFileExceedsLimit) {
		l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
		l.ReportError(spanCtx, span, err, "cache file exceeds size limit, deleting")
		c.enqueueDeletion(spanCtx, key)
		return ast_domain.ErrCacheMiss
	}
	l.ReportError(spanCtx, span, err, "failed to read cache file")
	l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
	return fmt.Errorf("reading cache file for key %q: %w", key, err)
}

// handleGetDecodeError classifies a frame that cannot be opened or converted, recording
// metrics and scheduling the file for deletion.
//
// Takes span (trace.Span) which records the span status.
// Takes key (string) which identifies the cached template.
// Takes err (error) which is the decoding error.
//
// Returns error which is always ast_domain.ErrCacheMiss.
func (c *templateFileCache) handleGetDecodeError(
	spanCtx context.Context,
	span trace.Span,
	key string,
	err error,
) error {
	spanCtx, l := logger_domain.From(spanCtx, log)
	c.enqueueDeletion(spanCtx, key)
	if errors.Is(err, errASTSchemaVersionMismatch) {
		l2CacheMetrics.evictions.Add(spanCtx, 1, metricCacheLevelL2)
		l.Internal(spanCtx, "AST cache entry written with another schema version, evicting", logger_domain.Error(err), slogCacheLevelL2)
		span.SetStatus(codes.Error, "cache schema mismatch")
		return ast_domain.ErrCacheMiss
	}
	l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
	l.ReportError(spanCtx, span, err, "failed to decode corrupt cache file, deleting")
	return ast_domain.ErrCacheMiss
}

// isExpired reports whether a frame's expiry lies in the past.
//
// Takes expiresAtUnixNano (int64) which is the expiry, or zero for none.
//
// Returns bool which is true when the entry has an expiry and it has passed.
func (c *templateFileCache) isExpired(expiresAtUnixNano int64) bool {
	return expiresAtUnixNano > 0 && c.clock.Now().UnixNano() > expiresAtUnixNano
}

// runDeletionWorker processes queued deletions until shutdown or cancellation.
func (c *templateFileCache) runDeletionWorker(ctx context.Context) {
	for {
		if shouldExit := c.processDeletionTask(ctx); shouldExit {
			return
		}
	}
}

// processDeletionTask waits for and handles a single deletion task.
//
// Returns bool which is true if the worker should exit because shutdown is signalled or
// ctx is cancelled, or false to continue processing.
func (c *templateFileCache) processDeletionTask(ctx context.Context) bool {
	select {
	case key := <-c.deleteChan:
		c.executeBackgroundDeletion(ctx, key)
		return false
	case <-c.shutdownCh:
		return true
	case <-ctx.Done():
		return true
	}
}

// executeBackgroundDeletion removes a cache entry even after cancellation.
//
// The worker recovers from deletion panics so it can process other entries.
//
// Takes key (string) which identifies the cache entry to remove.
func (c *templateFileCache) executeBackgroundDeletion(ctx context.Context, key string) {
	ctx, l := logger_domain.From(context.WithoutCancel(ctx), log)
	err := goroutine.SafeCall(ctx, "ast_adapters.backgroundDeletion", func() error {
		return c.Delete(ctx, key)
	})
	if err != nil {
		l.Warn(ctx, "Background cache deletion failed", logger_domain.String("key", key), logger_domain.Error(err))
	}
}

// pruneStaleCacheFiles removes the temporary files of interrupted atomic writes.
//
// Failures are logged, and the next start tries again.
func (c *templateFileCache) pruneStaleCacheFiles(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	removedCount, removeErr, walkErr := c.removeStaleCacheFiles(ctx)
	if removeErr != nil {
		l.Warn(ctx, "Failed to remove some stale AST cache files", logger_domain.Error(removeErr), slogCacheLevelL2)
	}
	if removedCount > 0 {
		l.Internal(ctx, "Removed stale AST cache files", logger_domain.Int("removed", removedCount), slogCacheLevelL2)
	}
	if walkErr != nil && !errors.Is(walkErr, errCacheShutdown) && ctx.Err() == nil {
		l.Warn(ctx, "Failed to walk the AST cache for stale files", logger_domain.Error(walkErr), slogCacheLevelL2)
	}
}

// removeStaleCacheFiles removes stale temporary files and continues after individual
// failures.
//
// Current cache files and directories do not count towards the entry limit, so a large
// cache can always be walked in full.
//
// Returns removedCount (int) which is how many files were removed.
// Returns removeErr (error) which joins the failures to remove single files, or nil.
// Returns walkErr (error) which joins the failures to read directories, reports a walk
// cap breach, shutdown, or the cause of ctx when cancelled, or nil when the whole
// directory was walked.
func (c *templateFileCache) removeStaleCacheFiles(ctx context.Context) (removedCount int, removeErr error, walkErr error) {
	var removeErrs, walkErrs []error
	visited := 0
	now := c.clock.Now()
	walkErr = c.sandbox.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if stopErr := c.pruneStopCause(ctx); stopErr != nil {
			return stopErr
		}
		if err != nil {
			walkErrs = append(walkErrs, fmt.Errorf("reading %q: %w", path, err))
			return nil
		}
		remove, limitErr := c.shouldPrune(entry, now, &visited)
		if limitErr != nil || !remove {
			return limitErr
		}
		if removalErr := c.sandbox.Remove(path); removalErr != nil && !errors.Is(removalErr, fs.ErrNotExist) {
			removeErrs = append(removeErrs, fmt.Errorf("removing %q: %w", path, removalErr))
			return nil
		}
		removedCount++
		return nil
	})
	if walkErr != nil {
		walkErrs = append(walkErrs, walkErr)
	}
	return removedCount, errors.Join(removeErrs...), errors.Join(walkErrs...)
}

// shouldPrune decides whether startup pruning removes an entry.
//
// Takes entry (fs.DirEntry) which is the directory entry.
// Takes now (time.Time) which is the current time.
// Takes visited (*int) which counts the entries charged to the walk limit.
//
// Returns bool which is true when the entry is a stale temporary file.
// Returns error which wraps errPruneEntryLimitExceeded when the walk limit is reached.
func (c *templateFileCache) shouldPrune(entry fs.DirEntry, now time.Time, visited *int) (bool, error) {
	if entry.IsDir() || isCurrentCacheFile(entry.Name()) {
		return false, nil
	}
	*visited++
	if *visited > c.maxPruneEntries {
		return false, fmt.Errorf("%w (%d entries)", errPruneEntryLimitExceeded, c.maxPruneEntries)
	}
	return isStaleAtomicTempFile(entry, now), nil
}

// matchesStoredFormat reports whether stored data uses the format the cache writes.
//
// Takes stored ([]byte) which is the file content.
//
// Returns bool which is true for a compressed stream when compression is on, or a plain
// frame when it is off.
func (c *templateFileCache) matchesStoredFormat(stored []byte) bool {
	return framecompress.IsPlainFrame(stored) != c.compressor.Compressed()
}

// pruneStopCause reports why a startup prune must stop.
//
// Returns error which is the cause of ctx when cancelled, errCacheShutdown after
// Shutdown, or nil to continue.
func (c *templateFileCache) pruneStopCause(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	select {
	case <-c.shutdownCh:
		return errCacheShutdown
	default:
		return nil
	}
}

// enqueueDeletion queues a deletion without blocking.
//
// A full queue drops the request and logs a warning.
//
// Takes key (string) which identifies the cache entry to delete.
func (c *templateFileCache) enqueueDeletion(ctx context.Context, key string) {
	select {
	case c.deleteChan <- key:
	default:
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "background deletion channel is full, dropping delete task", logger_domain.String("key", key))
	}
}

// setInternal stores the expiry in the encoded frame without changing the caller's tree.
//
// Takes key (string) which identifies the cache entry.
// Takes ast (*ast_domain.TemplateAST) which is the AST to encode and store.
// Takes expiresAtUnixNano (*int64) which sets when the entry expires.
//
// Returns error which is errNilAST when ast is nil, or wraps an encoding, directory
// creation, or atomic write failure.
func (c *templateFileCache) setInternal(ctx context.Context, key string, ast *ast_domain.TemplateAST, expiresAtUnixNano *int64) error {
	if ast == nil {
		return errNilAST
	}
	ctx, l := logger_domain.From(ctx, log)
	startTime := c.clock.Now()
	err := l.RunInSpan(ctx, "ast_file_cache.set", func(spanCtx context.Context) error {
		stored := *ast
		stored.ExpiresAtUnixNano = expiresAtUnixNano
		filePath := c.getFilePath(key)

		frame, err := encodeTemplateFrame(nil, false, &stored, nil, nil)
		if err != nil {
			l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
			return fmt.Errorf("failed to encode AST for caching: %w", err)
		}
		payload, err := c.compressor.Encode(frame)
		if err != nil {
			l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
			return fmt.Errorf("failed to compress AST for caching: %w", err)
		}

		directory := filepath.Dir(filePath)
		if err := c.sandbox.MkdirAll(directory, cacheDirectoryPermissions); err != nil {
			l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
			return fmt.Errorf("failed to create cache directory: %w", err)
		}

		if err := c.sandbox.WriteFileAtomic(filePath, payload, cacheFilePermissions); err != nil {
			l2CacheMetrics.errors.Add(spanCtx, 1, metricCacheLevelL2)
			return fmt.Errorf("failed to write cache file atomically: %w", err)
		}

		l2CacheMetrics.sets.Add(spanCtx, 1, metricCacheLevelL2)
		return nil
	}, logger_domain.String("cache.key", key), slogCacheLevelL2)

	l2CacheMetrics.latency.Record(ctx, float64(c.clock.Now().Sub(startTime).Milliseconds()), metricCacheLevelL2)
	return err
}

// getFilePath hashes a cache key into a path relative to the sandbox.
//
// Takes key (string) which is the cache key to convert into a file path.
//
// Returns string which is a path like "ab/cd1234...ast.bin" for use with the sandbox.
func (*templateFileCache) getFilePath(key string) string {
	hasher := xxhash.New()
	_, _ = hasher.WriteString(key)
	hash := hex.EncodeToString(hasher.Sum(nil))
	return filepath.Join(hash[:2], hash[2:]) + cacheFileSuffix
}

var (
	_ ast_domain.ASTCache = (*templateFileCache)(nil)
)

// newTemplateFileCache creates a file cache and its base directory if needed.
//
// Call Start to launch the deletion workers.
//
// Takes config (templateFileCacheConfig) which configures storage and deletion workers.
//
// Returns *templateFileCache which is the configured cache ready for use.
// Returns error when BaseDir is empty or the folder cannot be created.
func newTemplateFileCache(config templateFileCacheConfig) (*templateFileCache, error) {
	if config.BaseDir == "" {
		return nil, errors.New("baseDir must be provided")
	}

	sandbox, ownsSandbox, err := resolveCacheSandbox(config)
	if err != nil {
		return nil, err
	}

	if mkdirErr := sandbox.MkdirAll(".", cacheDirectoryPermissions); mkdirErr != nil {
		if ownsSandbox {
			mkdirErr = errors.Join(mkdirErr, sandbox.Close())
		}
		return nil, fmt.Errorf("failed to create cache base directory: %w", mkdirErr)
	}

	if config.NumDeletionWorkers <= 0 {
		config.NumDeletionWorkers = defaultDeletionWorkers
	}
	if config.DeletionQueueSize <= 0 {
		config.DeletionQueueSize = defaultDeleteChanSize
	}

	if config.MaxPruneEntries <= 0 {
		config.MaxPruneEntries = defaultMaxPruneEntries
	}

	clk := config.Clock
	if clk == nil {
		clk = clock.RealClock()
	}

	limits := templateASTDefault.Limits()

	return &templateFileCache{
		clock:              clk,
		sandbox:            sandbox,
		compressor:         framecompress.New(limits, framecompress.WithCompression(!config.DisableCompression)),
		deleteChan:         make(chan string, config.DeletionQueueSize),
		shutdownCh:         make(chan struct{}),
		wg:                 sync.WaitGroup{},
		maxFileBytes:       safeconv.Uint64ToInt64(limits.MaxBytes),
		maxPruneEntries:    config.MaxPruneEntries,
		numDeletionWorkers: config.NumDeletionWorkers,
		startOnce:          sync.Once{},
		shutdownOnce:       sync.Once{},
		ownsSandbox:        ownsSandbox,
	}, nil
}

// isCurrentCacheFile reports whether a filename is a cache file in the current format.
//
// Takes name (string) which is the filename.
//
// Returns bool which is true for a cache file the cache reads.
func isCurrentCacheFile(name string) bool {
	base := filepath.Base(name)
	return strings.HasSuffix(base, cacheFileSuffix) && !strings.HasPrefix(base, atomicTempFilePrefix)
}

// isStaleAtomicTempFile reports whether an entry is the temporary file of an atomic write
// that has not finished within staleTempFileAge.
//
// Takes entry (fs.DirEntry) which is the directory entry.
// Takes now (time.Time) which is the current time.
//
// Returns bool which is true when startup pruning should remove the file.
func isStaleAtomicTempFile(entry fs.DirEntry, now time.Time) bool {
	name := filepath.Base(entry.Name())
	if !strings.HasPrefix(name, atomicTempFilePrefix) || !strings.Contains(name, cacheFileSuffix+atomicTempFileInfix) {
		return false
	}
	info, err := entry.Info()
	if err != nil {
		return false
	}
	return now.Sub(info.ModTime()) > staleTempFileAge
}

// resolveCacheSandbox selects the injected sandbox, one from the configured factory, or a
// real sandbox rooted at the base directory, in that order.
//
// Takes config (templateFileCacheConfig) which holds the injected sandbox, factory and
// base directory.
//
// Returns safedisk.Sandbox which provides access to the cache directory.
// Returns bool which is true when the sandbox was created here and must be closed by the
// cache.
// Returns error when the sandbox cannot be created.
func resolveCacheSandbox(config templateFileCacheConfig) (safedisk.Sandbox, bool, error) {
	if config.Sandbox != nil {
		return config.Sandbox, false, nil
	}

	if config.SandboxFactory != nil {
		sandbox, err := config.SandboxFactory.Create("ast-cache", config.BaseDir, safedisk.ModeReadWrite)
		if err != nil {
			return nil, false, fmt.Errorf("failed to create cache sandbox via factory: %w", err)
		}
		return sandbox, true, nil
	}

	sandbox, err := safedisk.NewSandbox(config.BaseDir, safedisk.ModeReadWrite)
	if err != nil {
		return nil, false, fmt.Errorf("failed to create cache sandbox: %w", err)
	}
	return sandbox, true, nil
}
