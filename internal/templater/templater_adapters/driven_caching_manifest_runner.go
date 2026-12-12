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

package templater_adapters

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/cespare/xxhash/v2"

	"piko.sh/json"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// cacheKeyHexDigits is the number of hex digits for hash representation (64-bit / 4 bits
	// per digit).
	cacheKeyHexDigits = 16

	// cacheKeyNibbleMask selects the lowest 4 bits to extract one hex digit.
	cacheKeyNibbleMask = 0xf

	// cacheKeyNibbleShift is the number of bits to shift when extracting each hex digit.
	cacheKeyNibbleShift = 4
)

// CachingManifestRunner is a decorator that adds multi-level caching to a
// ManifestRunnerPort. It intercepts calls to RunPage and RunPartial, checking the cache
// before delegating to the next runner on a cache miss.
type CachingManifestRunner struct {
	// next is the wrapped runner called when the cache does not contain the result.
	next templater_domain.ManifestRunnerPort

	// cache stores template AST entries with support for multi-level caching.
	cache ast_domain.ASTCacheService
}

const (
	// backgroundCacheWriteConcurrency caps in-flight backgroundCacheWrite goroutines so a
	// cache-miss storm does not spawn one goroutine plus one AST clone per request.
	backgroundCacheWriteConcurrency = 8

	// backgroundCacheWriteTimeout bounds one background cache write.
	backgroundCacheWriteTimeout = 10 * time.Second
)

var (
	_ templater_domain.ManifestRunnerPort = (*CachingManifestRunner)(nil)

	_ templater_domain.DirectManifestRunnerPort = (*CachingManifestRunner)(nil)

	// backgroundCacheWriteSem bounds in-flight backgroundCacheWrite goroutines to
	// backgroundCacheWriteConcurrency.
	backgroundCacheWriteSem = make(chan struct{}, backgroundCacheWriteConcurrency)

	// cacheKeyHasherPool provides reusable xxhash Digest instances for cache key generation,
	// avoiding per-request allocations.
	cacheKeyHasherPool = sync.Pool{
		New: func() any {
			return xxhash.New()
		},
	}

	// cacheKeyNullSeparator is a pre-allocated byte for cache key component separation,
	// avoiding allocation per-separator.
	cacheKeyNullSeparator = []byte{0}

	// cacheKeyHexTable maps nibble values to hex characters.
	cacheKeyHexTable = []byte("0123456789abcdef")
)

// missFunction is a callback type used by RunPage and RunPartial methods. It keeps the
// runWithCache method simpler and provides type safety.
type missFunction func(
	context.Context,
	templater_dto.PageDefinition,
	*http.Request,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error)

// directRunFunction renders an uncached page or partial through the wrapped direct
// runner.
//
// Returns templater_dto.InternalMetadata which holds the component metadata.
// Returns string which contains the CSS.
// Returns bool which reports whether a direct renderer handled the request.
// Returns error when direct rendering fails.
type directRunFunction func(
	context.Context,
	templater_dto.PageDefinition,
	*http.Request,
	*ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error)

// RunPage returns a page from the cache if it is available.
//
// If the page is not in the cache or cannot be cached, RunPage calls the wrapped runner
// and stores the result in the cache.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the HTTP request context.
//
// Returns *ast_domain.TemplateAST which is the parsed template structure.
// Returns templater_dto.InternalMetadata which contains internal page metadata.
// Returns string which is the cache key used for this page.
// Returns error when the page cannot be rendered or retrieved from the cache.
func (c *CachingManifestRunner) RunPage(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	return c.runWithCache(ctx, pageDef, request, c.next.RunPage)
}

// RunPartial attempts to serve a partial from the cache, following the same logic as
// RunPage.
//
// Takes pageDef (templater_dto.PageDefinition) which defines the partial to render.
// Takes request (*http.Request) which provides the HTTP request context.
//
// Returns *ast_domain.TemplateAST which contains the parsed template tree.
// Returns templater_dto.InternalMetadata which holds rendering metadata.
// Returns string which is the cache key used for this partial.
// Returns error when cache lookup or partial rendering fails.
func (c *CachingManifestRunner) RunPartial(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	return c.runWithCache(ctx, pageDef, request, c.next.RunPartial)
}

// RunPageDirect delegates uncached pages to the wrapped runner's direct render path.
// Pages with an active cache policy return handled=false so RunPage serves from and
// populates the AST cache.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
//
// Returns templater_dto.InternalMetadata which holds internal page metadata.
// Returns string which is the page's scoped CSS.
// Returns bool which reports whether the direct path handled the page.
// Returns error when execution fails.
func (c *CachingManifestRunner) RunPageDirect(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error) {
	directNext, ok := c.next.(templater_domain.DirectManifestRunnerPort)
	if !ok {
		return templater_dto.InternalMetadata{}, "", false, nil
	}
	return c.runDirectWithCacheCheck(ctx, pageDef, request, emitContext, directNext.RunPageDirect)
}

// RunPartialDirect delegates uncached partials to the wrapped runner's direct render
// path. Partials with an active cache policy return handled=false so RunPartial uses the
// AST cache.
//
// Takes pageDef (templater_dto.PageDefinition) which defines the partial to render.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
//
// Returns templater_dto.InternalMetadata which holds rendering metadata.
// Returns string which is the partial's scoped CSS.
// Returns bool which reports whether the direct path handled the partial.
// Returns error when execution fails.
func (c *CachingManifestRunner) RunPartialDirect(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
) (templater_dto.InternalMetadata, string, bool, error) {
	directNext, ok := c.next.(templater_domain.DirectManifestRunnerPort)
	if !ok {
		return templater_dto.InternalMetadata{}, "", false, nil
	}
	return c.runDirectWithCacheCheck(ctx, pageDef, request, emitContext, directNext.RunPartialDirect)
}

// RunPartialWithProps bypasses caching for prop-driven renders and delegates directly to
// the next runner. Caching with arbitrary props is non-trivial and outside current scope;
// this preserves correctness.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes props (any) which contains the properties to pass to the partial.
//
// Returns *ast_domain.TemplateAST which is the parsed template structure.
// Returns templater_dto.InternalMetadata which contains rendering metadata.
// Returns string which is the rendered output.
// Returns error when the underlying runner fails.
func (c *CachingManifestRunner) RunPartialWithProps(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	props any,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	return c.next.RunPartialWithProps(ctx, pageDef, request, props)
}

// GetPageEntry delegates to the wrapped runner to retrieve a page entry.
//
// Takes manifestKey (string) which identifies the page entry to retrieve.
//
// Returns templater_domain.PageEntryView which contains the page entry data.
// Returns error when the wrapped runner fails to retrieve the entry.
func (c *CachingManifestRunner) GetPageEntry(ctx context.Context, manifestKey string) (templater_domain.PageEntryView, error) {
	return c.next.GetPageEntry(ctx, manifestKey)
}

// runDirectWithCacheCheck checks whether the component uses AST caching and delegates to
// directRun only when caching is disabled or bypassed.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the component to run.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes emitContext (*ast_domain.DirectEmitContext) which receives the rendered body
// bytes.
// Takes directRun (directRunFunction) which executes the wrapped runner's direct path.
//
// Returns templater_dto.InternalMetadata which contains rendering metadata.
// Returns string which is the component's scoped CSS.
// Returns bool which reports whether the direct path handled the component.
// Returns error when direct execution fails.
func (c *CachingManifestRunner) runDirectWithCacheCheck(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	emitContext *ast_domain.DirectEmitContext,
	directRun directRunFunction,
) (templater_dto.InternalMetadata, string, bool, error) {
	pageEntry, err := c.GetPageEntry(ctx, pageDef.OriginalPath)
	if err != nil {
		return templater_dto.InternalMetadata{}, "", false, nil
	}
	if pageEntry.GetHasCachePolicy() && isCacheableMethod(request) {
		return templater_dto.InternalMetadata{}, "", false, nil
	}
	return directRun(ctx, pageDef, request, emitContext)
}

// runWithCache contains the core, shared logic for the caching strategy.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the HTTP request context.
// Takes missFunction (missFunction) which handles cache misses by generating fresh
// content.
//
// Returns *ast_domain.TemplateAST which is the parsed template tree.
// Returns templater_dto.InternalMetadata which contains internal page metadata.
// Returns string which is the styling configuration for the page.
// Returns error when page entry lookup, request parsing, or rendering fails.
func (c *CachingManifestRunner) runWithCache(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	missFunction missFunction,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	if !isCacheableMethod(request) {
		l.Trace(ctx, "Non-cacheable HTTP method, bypassing AST cache",
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		return missFunction(ctx, pageDef, request)
	}

	pageEntry, err := c.GetPageEntry(ctx, pageDef.OriginalPath)
	if err != nil {
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("getting page entry for %q: %w", pageDef.OriginalPath, err)
	}

	requestData, err := templater_domain.ParseRequestData(request, "")
	if err != nil {
		l.Error(ctx, "Failed to parse request data for cache policy",
			logger_domain.Error(err),
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("parsing request data for cache policy on %q: %w", pageDef.OriginalPath, err)
	}
	defer requestData.Release()

	policy := pageEntry.GetCachePolicy(requestData)
	ttl := time.Duration(policy.MaxAgeSeconds) * time.Second

	if !policy.Enabled || policy.NoStore {
		l.Trace(ctx, "Caching disabled for this page, bypassing",
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		return missFunction(ctx, pageDef, request)
	}

	cacheKey := generateCacheKey(request, pageEntry, requestData.Locale(), policy.Key)

	cachedEntry, err := c.cache.Get(ctx, cacheKey)

	if err == nil {
		l.Trace(ctx, "AST cache hit",
			logger_domain.String(logFieldPath, pageDef.OriginalPath),
			logger_domain.String(logFieldCacheKey, cacheKey))

		var metadata templater_dto.InternalMetadata
		if err := json.UnmarshalString(cachedEntry.Metadata, &metadata); err != nil {
			l.Error(ctx, "Corrupt metadata in cache; invalidating entry and regenerating",
				logger_domain.Error(err),
				logger_domain.String(logFieldCacheKey, cacheKey))
			_ = c.cache.Delete(ctx, cacheKey)
			return c.handleCacheMiss(ctx, pageDef, request, missFunction, cacheKey, ttl)
		}

		cachedAST, err := cachedEntry.AST.DeepClone()
		if err != nil {
			return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("copying cached page %s: %w", cacheKey, err)
		}
		return cachedAST, metadata, pageEntry.GetStyling(), nil
	}

	return c.processCacheMiss(ctx, err, pageDef, request, missFunction, cacheKey, ttl)
}

// processCacheMiss handles cache miss cases, telling apart expected misses from errors.
//
// Takes err (error) which is the cache lookup result to check.
// Takes pageDef (templater_dto.PageDefinition) which defines the page to render.
// Takes request (*http.Request) which provides the incoming HTTP request.
// Takes missFunction (missFunction) which creates fresh content on cache miss.
// Takes cacheKey (string) which identifies the cache entry.
// Takes ttl (time.Duration) which is how long a fresh entry stays cached, resolved from
// the page's cache policy while the request is live.
//
// Returns *ast_domain.TemplateAST which is the parsed template tree.
// Returns templater_dto.InternalMetadata which contains rendering metadata.
// Returns string which is the rendered content.
// Returns error when content creation fails.
func (c *CachingManifestRunner) processCacheMiss(
	ctx context.Context,
	err error,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	missFunction missFunction,
	cacheKey string,
	ttl time.Duration,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	if !errors.Is(err, ast_domain.ErrCacheMiss) {
		l.Error(ctx, "Error retrieving from cache; falling back to generating fresh content",
			logger_domain.Error(err),
			logger_domain.String(logFieldCacheKey, cacheKey))
		return missFunction(ctx, pageDef, request)
	}

	return c.handleCacheMiss(ctx, pageDef, request, missFunction, cacheKey, ttl)
}

// handleCacheMiss renders and caches a page missing from the cache.
//
// Takes pageDef (templater_dto.PageDefinition) which specifies the page to render.
// Takes request (*http.Request) which provides the HTTP request.
// Takes missFunction (missFunction) which renders uncached content.
// Takes cacheKey (string) which identifies the cache entry.
// Takes ttl (time.Duration) which sets the lifetime of the cache entry.
//
// Returns *ast_domain.TemplateAST which holds the rendered template.
// Returns templater_dto.InternalMetadata which holds the page metadata.
// Returns string which holds the page CSS.
// Returns error when the wrapped runner fails.
//
// Concurrency: The cache write can outlive the request. It runs with a separate 10-second
// timeout and does not access the request or its pooled carrier.
func (c *CachingManifestRunner) handleCacheMiss(
	ctx context.Context,
	pageDef templater_dto.PageDefinition,
	request *http.Request,
	missFunction missFunction,
	cacheKey string,
	ttl time.Duration,
) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
	ctx, l := logger_domain.From(ctx, log)

	l.Trace(ctx, "AST cache miss",
		logger_domain.String(logFieldPath, pageDef.OriginalPath),
		logger_domain.String(logFieldCacheKey, cacheKey))

	freshAST, metadata, styling, err := missFunction(ctx, pageDef, request)
	if err != nil {
		l.Error(ctx, "Failed to generate fresh AST on cache miss",
			logger_domain.Error(err),
			logger_domain.String(logFieldCacheKey, cacheKey))
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("generating fresh AST on cache miss for %q: %w", pageDef.OriginalPath, err)
	}

	if err := freshAST.RequireTree(); err != nil {
		ast_domain.PutTree(freshAST)
		l.Error(ctx, "A page with a cache policy produced a compiled body, which cannot be cached",
			logger_domain.Error(err),
			logger_domain.String(logFieldPath, pageDef.OriginalPath))
		return nil, templater_dto.InternalMetadata{}, "", fmt.Errorf("caching page %q: %w", pageDef.OriginalPath, err)
	}

	metadataBytes, err := json.Marshal(metadata)
	if err != nil {
		l.Error(ctx, "Failed to encode metadata for caching; serving uncached response",
			logger_domain.Error(err),
			logger_domain.String(logFieldCacheKey, cacheKey))
		return freshAST, metadata, styling, nil
	}

	select {
	case backgroundCacheWriteSem <- struct{}{}:
		clonedForCache, cloneErr := freshAST.DeepClone()
		if cloneErr != nil {
			<-backgroundCacheWriteSem
			l.Warn(ctx, "Page cannot be copied for caching; serving it uncached",
				logger_domain.Error(cloneErr),
				logger_domain.String(logFieldCacheKey, cacheKey))
			return freshAST, metadata, styling, nil
		}
		backgroundCtx := daemon_dto.DetachRequestContext(ctx)
		go func() {
			defer func() { <-backgroundCacheWriteSem }()
			defer goroutine.RecoverPanic(backgroundCtx, "templater.backgroundCacheWrite")
			c.backgroundCacheWrite(backgroundCtx, cacheKey, ttl, clonedForCache, metadataBytes)
		}()
	default:
		l.Trace(ctx, "backgroundCacheWrite shedding due to saturated semaphore",
			logger_domain.String(logFieldCacheKey, cacheKey))
	}

	return freshAST, metadata, styling, nil
}

// backgroundCacheWrite stores the cloned AST entry in the cache in a background goroutine
// with its own timeout context.
//
// Takes cacheKey (string) which identifies the cache entry.
// Takes ttl (time.Duration) which is how long the entry stays cached.
// Takes clonedAST (*ast_domain.TemplateAST) which is the AST to cache.
// Takes metadataBytes ([]byte) which is the serialised metadata.
func (c *CachingManifestRunner) backgroundCacheWrite(
	ctx context.Context,
	cacheKey string,
	ttl time.Duration,
	clonedAST *ast_domain.TemplateAST,
	metadataBytes []byte,
) {
	ctx, cancel := context.WithTimeoutCause(ctx, backgroundCacheWriteTimeout,
		errors.New("background cache operation exceeded its timeout"))
	defer cancel()

	ctx, l := logger_domain.From(ctx, log)

	l.Trace(ctx, "Starting background cache write",
		logger_domain.String(logFieldCacheKey, cacheKey))

	entryToCache := &ast_domain.CachedASTEntry{
		AST:      clonedAST,
		Metadata: string(metadataBytes),
	}

	if err := c.cache.SetWithTTL(ctx, cacheKey, entryToCache, ttl); err != nil {
		l.Error(ctx, "Failed to write to AST cache in background",
			logger_domain.Error(err),
			logger_domain.String(logFieldCacheKey, cacheKey))
		return
	}
	l.Trace(ctx, "Background cache write successful",
		logger_domain.String(logFieldCacheKey, cacheKey))
}

// NewCachingManifestRunner creates a new caching decorator.
//
// Takes next (templater_domain.ManifestRunnerPort) which is the runner to fall back to
// when the cache misses.
// Takes cache (ast_domain.ASTCacheService) which provides the configured AST cache
// service.
//
// Returns templater_domain.ManifestRunnerPort which wraps the next runner with caching
// behaviour.
func NewCachingManifestRunner(next templater_domain.ManifestRunnerPort, cache ast_domain.ASTCacheService) templater_domain.ManifestRunnerPort {
	return &CachingManifestRunner{
		next:  next,
		cache: cache,
	}
}

// isCacheableMethod checks whether the request method permits AST caching.
//
// Takes request (*http.Request) which supplies the incoming HTTP request.
//
// Returns bool which reports whether request is nil or uses GET or HEAD.
func isCacheableMethod(request *http.Request) bool {
	if request == nil {
		return true
	}
	return request.Method == http.MethodGet || request.Method == http.MethodHead
}

// generateCacheKey hashes the request, page, locale and cache policy key.
//
// The raw query is hashed as it is, so a fragment request never shares a key with the
// full page.
//
// Takes r (*http.Request) which supplies the URL path and query parameters.
// Takes entry (templater_domain.PageEntryView) which supplies the page path.
// Takes locale (string) which is the active request locale.
// Takes policyKey (string) which is the optional custom key from the page policy.
//
// Returns string which holds the hex-encoded cache key.
func generateCacheKey(r *http.Request, entry templater_domain.PageEntryView, locale, policyKey string) string {
	hasher, ok := cacheKeyHasherPool.Get().(*xxhash.Digest)
	if !ok {
		hasher = xxhash.New()
	}

	_, _ = hasher.WriteString(entry.GetOriginalPath())
	_, _ = hasher.Write(cacheKeyNullSeparator)
	_, _ = hasher.WriteString(r.URL.Path)
	_, _ = hasher.WriteString("?")
	_, _ = hasher.WriteString(r.URL.RawQuery)
	_, _ = hasher.Write(cacheKeyNullSeparator)
	_, _ = hasher.WriteString(locale)
	_, _ = hasher.Write(cacheKeyNullSeparator)
	_, _ = hasher.WriteString(policyKey)

	sum := hasher.Sum64()
	hasher.Reset()
	cacheKeyHasherPool.Put(hasher)

	return formatCacheKeyHex(sum)
}

// formatCacheKeyHex formats a hash value as a 16-character hex string. Uses direct hex
// encoding instead of hex.EncodeToString to avoid memory allocations (except the final
// string conversion).
//
// Takes hash (uint64) which is the value to convert to hexadecimal.
//
// Returns string which is the 16-character hex-encoded hash.
func formatCacheKeyHex(hash uint64) string {
	buffer := make([]byte, cacheKeyHexDigits)
	for i := cacheKeyHexDigits - 1; i >= 0; i-- {
		buffer[i] = cacheKeyHexTable[hash&cacheKeyNibbleMask]
		hash >>= cacheKeyNibbleShift
	}
	return string(buffer)
}
