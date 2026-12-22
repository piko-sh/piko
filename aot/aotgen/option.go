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

// Package aotgen adds native AOT output support to a Piko application's generator.
package aotgen

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"

	"piko.sh/piko"
	"piko.sh/piko/aot"
	"piko.sh/piko/aot/aotgen/internal/aotmanifest"
	"piko.sh/piko/aot/aotgen/internal/sourcedebug"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	// sourceMapStoreName is the directory, under the internal .piko directory, that holds
	// the private source maps and type sidecars of generated scripts.
	sourceMapStoreName = "debug-source-maps-v2"

	// sourceMapStorePermission is the mode of the source-map store directory, which is
	// private to the user running the build.
	sourceMapStorePermission = 0o700

	// compiledJSProfile is the build profile of a compiled component script.
	compiledJSProfile = "compiled_js"

	// transpiledJSProfile is the build profile of a transpiled TypeScript file.
	transpiledJSProfile = "transpiled_js"

	// minifiedProfile is the build profile of a minified asset.
	minifiedProfile = "minified"
)

var log = logger_domain.GetLogger("aotgen")

// Option registers a producer for this generator. Run piko build --native-aot or
// set PIKO_NATIVE_AOT=1 when running the generator directly to request its outputs.
func Option() piko.Option {
	return bootstrap.WithBuildExtension(func(c *bootstrap.Container) buildcapture.Extension {
		return &producer{container: c}
	})
}

type producer struct {
	container *bootstrap.Container
	builds    atomic.Int32
}

// BeginGeneration attaches the script recorder and enables capture on background workers.
func (p *producer) BeginGeneration(ctx context.Context) (context.Context, func()) {
	p.builds.Add(1)
	return sourcedebug.WithDirectory(ctx, p.storeDirectory()), func() { p.builds.Add(-1) }
}

func (p *producer) baseDir() string {
	if dir := p.container.GetServerConfig().Paths.BaseDir; dir != nil {
		return *dir
	}
	return "."
}

// AfterEmit writes dist/aot/manifest.json after the embedded payload has been
// emitted, listing the generated scripts and this framework's runtime, then prunes the
// private source-map store. It runs no native compiler, and does nothing unless native
// AOT outputs are turned on.
//
// Returns error when the generated scripts or the manifest cannot be read or written.
func (p *producer) AfterEmit(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	factory, err := p.container.GetSandboxFactory()
	if err != nil {
		return fmt.Errorf("getting sandbox factory for the native AOT manifest: %w", err)
	}
	dist, err := factory.Create("aot-output", filepath.Join(p.baseDir(), "dist"), safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf("creating the native AOT output sandbox: %w", err)
	}
	defer func() { _ = dist.Close() }()
	store, err := p.openSourceMapStore(factory)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	options := aotmanifest.Options{
		Dist: dist, SourceMaps: store,
		LookupAsset: func(ctx context.Context, key string) (*registry_dto.ArtefactMeta, error) {
			registry, err := p.container.GetRegistryService()
			if err != nil {
				return nil, err
			}
			return registry.FindArtefactByVariantStorageKey(ctx, key)
		},
		Build: aot.Build{Release: p.container.BuildRelease(), PikoVersion: piko.Version},
	}
	paths := p.container.GetServerConfig().Paths
	if prefix := paths.DistServePath; prefix != nil {
		options.DistPrefix = *prefix
	}
	if prefix := paths.ArtefactServePath; prefix != nil {
		options.AssetPrefix = *prefix
	}
	if err := aotmanifest.Write(ctx, options); err != nil {
		return fmt.Errorf("writing the native AOT manifest: %w", err)
	}
	removed, err := sourcedebug.Prune(ctx, store, sourcedebug.PrunePolicy{
		Now:          clock.RealClock().Now(),
		MaximumBytes: sourcedebug.DefaultMaximumStoreBytes,
		MaximumAge:   sourcedebug.DefaultMaximumStoreAge,
	})
	if err != nil {
		l.Warn(ctx, "Pruning the source-map store failed; it is tried again after the next full generation",
			logger_domain.Error(err))
	}
	if removed > 0 {
		l.Debug(ctx, "Pruned unused entries from the source-map store", logger_domain.Int("removed", removed))
	}
	return nil
}

// storeDirectory locates the private map and type-sidecar cache.
func (p *producer) storeDirectory() string {
	return filepath.Join(p.baseDir(), config.PikoInternalPath, sourceMapStoreName)
}

// openSourceMapStore opens the source-map store read-write, creating it private to the
// user when it does not exist yet.
//
// Takes factory (safedisk.Factory) which creates the sandbox.
//
// Returns safedisk.Sandbox which is the store.
// Returns error when the store cannot be created or opened.
func (p *producer) openSourceMapStore(factory safedisk.Factory) (safedisk.Sandbox, error) {
	directory := p.storeDirectory()
	if err := os.MkdirAll(directory, sourceMapStorePermission); err != nil {
		return nil, fmt.Errorf("creating the source-map store: %w", err)
	}
	store, err := factory.Create("source-map-store", directory, safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("opening the source-map store: %w", err)
	}
	return store, nil
}

// ExecutionContext attaches the source-map store to a worker's context while a
// generation that wants native AOT outputs runs. Queue transports keep trace metadata
// but do not carry arbitrary context values, so the store is attached again here.
//
// Returns context.Context which carries the store, or ctx unchanged.
func (p *producer) ExecutionContext(ctx context.Context) context.Context {
	if p.builds.Load() == 0 {
		return ctx
	}
	return sourcedebug.WithDirectory(ctx, p.storeDirectory())
}

// NeedsRebuild reports whether a cached JavaScript output must be
// built again because the store has no answer for its bytes yet. It is only true while
// a generation that wants native AOT outputs runs, and only for compiled, transpiled
// or minified JavaScript. Once a map or a reason is stored, the output is not built
// again. A store that cannot be read never asks for a rebuild, since the fault would
// repeat on every build.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the cached artefact.
// Takes profile (string) which is the variant's build profile.
//
// Returns bool which is true when the variant should be built again.
func (p *producer) NeedsRebuild(artefact *registry_dto.ArtefactMeta, profile string) bool {
	if p.builds.Load() == 0 || !isJavaScriptProfile(artefact, profile) {
		return false
	}
	index := variantIndex(artefact.ActualVariants, profile)
	if index < 0 {
		return false
	}
	contentHash := artefact.ActualVariants[index].ContentHash
	factory, err := p.container.GetSandboxFactory()
	if err != nil {
		log.Warn(context.Background(), "The source-map store cannot be opened; cached scripts are not rebuilt for their maps", logger_domain.Error(err))
		return false
	}
	store, err := p.openSourceMapStore(factory)
	if err != nil {
		log.Warn(context.Background(), "The source-map store cannot be opened; cached scripts are not rebuilt for their maps", logger_domain.Error(err))
		return false
	}
	defer func() { _ = store.Close() }()
	collected, err := sourcedebug.Collected(store, contentHash, clock.RealClock().Now())
	if err != nil {
		log.Warn(context.Background(), "The source-map store cannot be read; the cached script is not rebuilt for its map",
			logger_domain.String("contentHash", contentHash), logger_domain.Error(err))
		return false
	}
	return !collected
}

// isJavaScriptProfile reports whether profile builds JavaScript: a compiled component,
// a transpiled TypeScript file, or a minified script.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the cached artefact.
// Takes profile (string) which is the variant's build profile.
//
// Returns bool which is true for a JavaScript profile.
func isJavaScriptProfile(artefact *registry_dto.ArtefactMeta, profile string) bool {
	switch profile {
	case compiledJSProfile, transpiledJSProfile:
		return true
	case minifiedProfile:
		for index := range artefact.DesiredProfiles {
			desired := &artefact.DesiredProfiles[index]
			if desired.Name == profile && desired.Profile.CapabilityName == string(capabilities_dto.CapabilityMinifyJS) {
				return true
			}
		}
	}
	return false
}

// variantIndex finds the variant built for profile.
//
// Takes variants ([]registry_dto.Variant) which are the artefact's variants.
// Takes profile (string) which is the build profile.
//
// Returns int which is the variant's index, or -1.
func variantIndex(variants []registry_dto.Variant, profile string) int {
	for index := range variants {
		if variants[index].VariantID == profile {
			return index
		}
	}
	return -1
}
