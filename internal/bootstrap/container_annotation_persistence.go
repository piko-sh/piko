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

package bootstrap

import (
	"context"
	"fmt"
	"path/filepath"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

// AnnotationCacheLimits bounds persisted annotation entries under
// .piko/cache/annotations.
//
// Non-positive limits use the store defaults.
type AnnotationCacheLimits struct {
	// MaxEntries bounds the number of entries kept.
	MaxEntries int

	// MaxTotalBytes bounds the total size of the entries kept.
	MaxTotalBytes int64

	// MaxEntryBytes limits the size of an entry eligible for persistence.
	MaxEntryBytes int64

	// MaxStringBytes limits one string inside an entry frame when positive.
	MaxStringBytes uint32

	// MaxDepth limits how deeply an entry frame may nest when positive.
	MaxDepth uint32

	// DisableCompression stores entries as plain frames. Entries are compressed by default.
	DisableCompression bool
}

// WithAnnotationCacheLimits bounds the annotation results one-shot builds and development
// daemons persist across processes.
//
// Takes limits (AnnotationCacheLimits) which holds the bounds. Zero fields keep the
// defaults.
//
// Returns Option which applies the setting.
func WithAnnotationCacheLimits(limits AnnotationCacheLimits) Option {
	return func(c *Container) {
		c.annotationCacheLimits = limits
	}
}

// storeOptions selects the annotation store's size and compression settings.
//
// Returns []coordinator_adapters.DiskAnnotationEntryStoreOption which applies
// positive storage limits and disables compression when requested.
func (limits AnnotationCacheLimits) storeOptions() []coordinator_adapters.DiskAnnotationEntryStoreOption {
	var options []coordinator_adapters.DiskAnnotationEntryStoreOption
	if limits.MaxEntries > 0 {
		options = append(options, coordinator_adapters.WithMaxAnnotationEntries(limits.MaxEntries))
	}
	if limits.MaxTotalBytes > 0 {
		options = append(options, coordinator_adapters.WithMaxAnnotationStoreBytes(limits.MaxTotalBytes))
	}
	if limits.MaxEntryBytes > 0 {
		options = append(options, coordinator_adapters.WithMaxAnnotationEntryBytes(limits.MaxEntryBytes))
	}
	if limits.DisableCompression {
		options = append(options, coordinator_adapters.WithAnnotationEntryCompression(false))
	}
	return options
}

// frameLimits selects the verification limits for persisted annotation entries.
//
// Returns coordinator_adapters.FrameLimits which uses defaults for zero fields.
func (limits AnnotationCacheLimits) frameLimits() coordinator_adapters.FrameLimits {
	return coordinator_adapters.FrameLimits{
		MaxEntryBytes:  limits.MaxEntryBytes,
		MaxStringBytes: int64(limits.MaxStringBytes),
		MaxDepth:       limits.MaxDepth,
	}
}

// effectiveAnnotationCacheLimits fills unset annotation limits from the build settings.
//
// Explicit limits and DisableCompression take precedence.
//
// Returns AnnotationCacheLimits which combines both sources.
func (c *Container) effectiveAnnotationCacheLimits() AnnotationCacheLimits {
	limits := c.annotationCacheLimits
	build := &c.serverConfig.Build
	if limits.MaxStringBytes == 0 {
		limits.MaxStringBytes = safeconv.IntToUint32(max(deref(build.AnnotationCacheMaxStringBytes, 0), 0))
	}
	if limits.MaxDepth == 0 {
		limits.MaxDepth = safeconv.IntToUint32(max(deref(build.AnnotationCacheMaxDepth, 0), 0))
	}
	if !limits.DisableCompression {
		limits.DisableCompression = !deref(build.AnnotationCacheCompression, true)
	}
	return limits
}

// annotationPersistence selects the annotation cache for this container.
//
// Builds and development daemons cache entries under .piko/cache/annotations. The
// language server and binaries without a build identity skip persistence. An unavailable
// cache directory is reported and skipped.
//
// Takes baseDir (string) which is the project root.
//
// Returns *coordinator_domain.AnnotationPersistence which is the origin's capability.
func (c *Container) annotationPersistence(baseDir string) *coordinator_domain.AnnotationPersistence {
	if c.typeOrigin == typeOriginEditor {
		return coordinator_domain.NoPersistedAnnotations()
	}
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	identity := generator_adapters.RunningBuildIdentity()
	if identity == "" {
		l.Warn(ctx, "The running binary has no build identity; annotation results are not persisted")
		return coordinator_domain.NoPersistedAnnotations()
	}
	persistence, err := c.createAnnotationPersistence(baseDir, identity)
	if err != nil {
		l.Warn(ctx, "Annotation results are not persisted", logger_domain.Error(err))
		return coordinator_domain.NoPersistedAnnotations()
	}
	return persistence
}

// createAnnotationPersistence creates the disk-backed annotation persistence.
//
// Takes baseDir (string) which is the project root.
// Takes identity (string) which identifies the running piko build.
//
// Returns *coordinator_domain.AnnotationPersistence which persists entries.
// Returns error when the cache directory, its sandbox or the store cannot be created.
func (c *Container) createAnnotationPersistence(baseDir, identity string) (*coordinator_domain.AnnotationPersistence, error) {
	base, err := c.createSandbox("coordinator-annotation-base", baseDir, safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating the project sandbox for annotation persistence: %w", err)
	}
	cacheDir := filepath.Join(config.PikoInternalPath, filepath.FromSlash(coordinator_adapters.AnnotationEntryDirectory))
	mkdirErr := base.MkdirAll(cacheDir, generator_domain.DirectoryPermission)
	closeErr := base.Close()
	if mkdirErr != nil {
		return nil, fmt.Errorf("creating the annotation cache directory: %w", mkdirErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("closing the project sandbox for annotation persistence: %w", closeErr)
	}
	cache, err := c.createSandbox("coordinator-annotations", filepath.Join(baseDir, cacheDir), safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating the annotation cache sandbox: %w", err)
	}
	store, err := coordinator_adapters.NewDiskAnnotationEntryStore(cache, identity, c.effectiveAnnotationCacheLimits().storeOptions()...)
	if err != nil {
		return nil, fmt.Errorf("creating the annotation entry store: %w", err)
	}
	shutdown.Register(c.GetAppContext(), "AnnotationEntryStore", func(context.Context) error {
		return store.Close()
	})
	return coordinator_domain.PersistAnnotations(store)
}
