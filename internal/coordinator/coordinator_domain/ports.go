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

package coordinator_domain

import (
	"context"
	"time"

	"piko.sh/piko/internal/sourceset/sourceset_domain"

	"piko.sh/piko/internal/inspector/inspector_dto"

	"piko.sh/piko/internal/coordinator/coordinator_dto"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// CoordinatorService is the primary driving port for the coordinator service. It defines
// capabilities for managing the Piko project's build lifecycle, acting as a long-lived,
// stateful service that orchestrates expensive build operations with caching and
// concurrency management.
type CoordinatorService interface {
	// Subscribe registers a listener for new successful build results.
	//
	// Takes name (string) which identifies the subscriber for observability.
	//
	// Returns <-chan BuildNotification which yields build notifications.
	// Returns UnsubscribeFunc which must be called to prevent resource leaks.
	Subscribe(name string) (<-chan BuildNotification, UnsubscribeFunc)

	// LastResultOrBuild returns the last successful full result or builds one on a cold
	// start.
	//
	// The request applies only when there is no successful result.
	//
	// Takes request (coordinator_dto.PreparedRequest) which specifies what to build on a
	// cold start.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which contains the build result.
	// Returns error when the cold-start build fails.
	LastResultOrBuild(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)

	// GetOrBuildProject retrieves or builds annotation for the request's current sources.
	//
	// Targeted builds preserve the last full result.
	//
	// Takes request (coordinator_dto.PreparedRequest) which describes the build.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which contains the build output.
	// Returns error when the build fails or is cancelled.
	//
	// Concurrency: Callers with matching inputs share one build.
	GetOrBuildProject(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)

	// GetOrBuildGeneration retrieves or builds the annotation result and identifies its
	// generation.
	//
	// Takes request (coordinator_dto.PreparedRequest) which describes the build.
	//
	// Returns coordinator_dto.BuildOutcome which holds the result and its generation.
	// Returns error when the build fails or is cancelled.
	GetOrBuildGeneration(ctx context.Context, request coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error)

	// StyleImporters returns the project components that import a stylesheet.
	//
	// Takes stylesheet (string) which is the stylesheet's absolute path.
	//
	// Returns []string which holds the importers' absolute source paths.
	StyleImporters(stylesheet string) []string

	// ImportedStylesheets returns every stylesheet the project's components import.
	//
	// Returns []string which holds absolute stylesheet paths.
	ImportedStylesheets() []string

	// ForgetComponentStyles drops a removed component's stylesheet imports.
	//
	// Takes component (string) which is the component's absolute source path.
	ForgetComponentStyles(component string)

	// RequestRebuild queues a build without waiting for completion.
	//
	// Rapid requests share a debounced wakeup.
	//
	// Takes request (coordinator_dto.PreparedRequest) which describes the build.
	RequestRebuild(ctx context.Context, request coordinator_dto.PreparedRequest)

	// GetLastSuccessfulBuild is a fast, non-blocking, read-only method that returns the most
	// recent successfully completed build result from memory.
	//
	// It never triggers a build. This is ideal for consumers that need access to the
	// project's state without incurring the cost of a potential build, such as serving
	// slightly stale content while a new build triggered by RequestRebuild is running in the
	// background.
	//
	// Returns *ProjectAnnotationResult which is the most recent successful build.
	// Returns bool which indicates whether a successful build was available.
	GetLastSuccessfulBuild() (*annotator_dto.ProjectAnnotationResult, bool)

	// Invalidate clears the build cache.
	//
	// Forces the next call to GetOrBuildProject to do a full build without using the cache.
	// Does not start a build on its own. Use to force a refresh, typically in tests or admin
	// tools. For most cases where a trigger starts a rebuild, use RequestRebuild instead.
	//
	// Returns error when the cache cannot be cleared.
	Invalidate(ctx context.Context) error

	// Shutdown performs a graceful shutdown of the coordinator service, ensuring that
	// background goroutines are terminated cleanly. This should be called once when the
	// application is exiting.
	Shutdown(ctx context.Context)
}

// BuildResultCachePort is the driven port for caching complete build results. This stores
// the final ProjectAnnotationResult after both introspection and annotation phases have
// completed, decoupling the coordinator service from the specific caching implementation.
type BuildResultCachePort interface {
	// Get retrieves a build result from the cache using the given key.
	//
	// Takes key (string) which is the cache key to look up.
	//
	// Returns *ProjectAnnotationResult which is the cached build result.
	// Returns error when the lookup fails.
	// Returns ErrCacheMiss if the item is not in the cache.
	Get(ctx context.Context, key string) (*annotator_dto.ProjectAnnotationResult, error)

	// Set stores a build result in the cache.
	//
	// Takes key (string) which identifies the cached result.
	// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the data to
	// store.
	//
	// Returns error when the cache operation fails.
	Set(ctx context.Context, key string, result *annotator_dto.ProjectAnnotationResult) error

	// Clear removes all entries from the cache.
	//
	// Returns error when the operation fails. Does not return an error if the cache is
	// already empty.
	Clear(ctx context.Context) error
}

// IntrospectionCachePort is the driven port for caching type introspection results (Tier
// 1). This is the first tier of the two-tier caching system that stores the expensive
// results of the introspection stage (buildUnifiedGraph + virtualiseModule +
// initialiseTypeResolver).
//
// Introspection is much more expensive than annotation because it invokes packages.Load()
// for full Go type analysis. However, it only depends on the <script> blocks from .pk
// files and all .go files in the project.
//
// When only <template>, <style>, or <i18n> blocks change, the cached introspection data
// is reused, skipping directly to the annotation stage for a substantial performance
// improvement.
type IntrospectionCachePort interface {
	// Get retrieves an introspection cache entry using the introspection hash.
	//
	// Takes key (string) which is the introspection hash to look up.
	//
	// Returns *IntrospectionCacheEntry which contains the cached data.
	// Returns error when the lookup fails.
	// Returns ErrCacheMiss if the item is not found. Implementations must validate the entry
	// before returning, including version checks and nil checks.
	Get(ctx context.Context, key string) (*IntrospectionCacheEntry, error)

	// Set stores an introspection cache entry.
	//
	// Takes key (string) which identifies the cache entry.
	// Takes entry (*IntrospectionCacheEntry) which is the data to store.
	//
	// Returns error when the entry is not valid (ErrInvalidCacheEntry).
	Set(ctx context.Context, key string, entry *IntrospectionCacheEntry) error

	// Clear removes all entries from the introspection cache.
	//
	// Returns error when the cache cannot be cleared.
	Clear(ctx context.Context) error
}

// SourceIndexPort is a long-lived process's maintained view of its project sources, so a
// build neither walks the project nor stats unchanged files.
type SourceIndexPort interface {
	// Sources returns a project root's Go sources and components relative to it.
	//
	// Takes baseDir (string) which is the project root.
	//
	// Returns sourceset_domain.ProjectSources which lists the sources.
	// Returns error when the root cannot be indexed.
	Sources(baseDir string) (sourceset_domain.ProjectSources, error)

	// Stamp returns a file's change stamp, which changes whenever the file is reported
	// changed, when the index vouches for the file.
	//
	// Takes path (string) which is the file's absolute path.
	//
	// Returns uint64 which is the stamp.
	// Returns bool which is false when the file must be checked on disk instead.
	Stamp(path string) (uint64, bool)

	// Version returns a number that increases on every reported change, so a build that
	// reads the same version before and after hashing its sources knows they reflect that
	// version.
	//
	// Returns uint64 which is the current version.
	Version() uint64
}

// FileHashCachePort caches content hashes by path, modification time and size.
type FileHashCachePort interface {
	// Get retrieves the cached hash for a file if its modification time and size match.
	//
	// Takes path (string) which is the file path to look up in the cache.
	// Takes modTime (time.Time) which is the expected modification time.
	// Takes size (int64) which is the expected size in bytes.
	//
	// Returns hash (string) which holds the cached hash on a hit.
	// Returns found (bool) which reports whether the path, size and modification time match.
	Get(ctx context.Context, path string, modTime time.Time, size int64) (hash string, found bool)

	// Set stores or updates the hash for a file with its modification time and size. Call
	// this after you have calculated a new hash from the file's content.
	//
	// Takes path (string) which is the file path to store the hash for.
	// Takes modTime (time.Time) which is when the file was last changed.
	// Takes size (int64) which is the file size in bytes.
	// Takes hash (string) which is the hash value to store.
	Set(ctx context.Context, path string, modTime time.Time, size int64, hash string)

	// Load reads the cache from persistent storage into memory. This should be called during
	// coordinator initialisation and should handle a missing cache file gracefully.
	//
	// Returns error when reading or parsing the cache file fails.
	Load(ctx context.Context) error

	// Persist saves the cache from memory to storage. Call this during shutdown to keep the
	// cache for the next restart.
	//
	// Returns error when the write to storage fails.
	Persist(ctx context.Context) error
}

// UnsubscribeFunc is a function that stops receiving build notifications.
type UnsubscribeFunc func()

// DiagnosticOutputPort defines the driven port for diagnostic output. Following hexagonal
// architecture, it lets the coordinator emit diagnostics without knowing the context (CLI
// outputs ANSI to stderr; LSP is a no-op).
type DiagnosticOutputPort interface {
	// OutputDiagnostics writes formatted diagnostics to the appropriate output channel for
	// the current execution context.
	//
	// Takes diagnostics ([]*ast_domain.Diagnostic) which is the list of diagnostics to
	// output.
	// Takes sourceContents (map[string][]byte) which maps file paths to their source code
	// for formatting with context.
	// Takes isError (bool) which indicates whether these diagnostics contain errors rather
	// than only warnings.
	OutputDiagnostics(diagnostics []*ast_domain.Diagnostic, sourceContents map[string][]byte, isError bool)
}

// TypeUniverseFingerprintPort identifies the inputs outside a module's sources that
// affect Go type resolution.
type TypeUniverseFingerprintPort interface {
	// UniverseKey returns the module's type universe key.
	//
	// Takes baseDir (string) which is the module root.
	// Takes moduleName (string) which is the module path.
	//
	// Returns inspector_dto.UniverseKey which identifies the type universe.
	// Returns error when the inputs cannot be read.
	UniverseKey(ctx context.Context, baseDir string, moduleName string) (inspector_dto.UniverseKey, error)
}
