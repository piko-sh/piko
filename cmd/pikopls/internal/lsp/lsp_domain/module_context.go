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

package lsp_domain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_adapters"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
	"piko.sh/safedisk"
)

var (
	// ErrNoModuleFound is returned when no go.mod file is found while searching up the
	// directory tree from a file path.
	ErrNoModuleFound = errors.New("no go.mod file found")
)

// ModuleContext holds the resolver and cached entry points for a single Go module. Each
// module (identified by its go.mod location) gets its own context to ensure correct
// import resolution.
type ModuleContext struct {
	// ModuleRoot is the absolute path to the directory that contains go.mod.
	ModuleRoot string

	// ModuleName is the Go module name from go.mod (for example a GitHub-hosted path of the
	// form "example.com/org/app").
	ModuleName string

	// Resolver provides import path resolution for this module.
	Resolver resolver_domain.ResolverPort

	// PathsConfig holds the path settings used for entry point discovery.
	PathsConfig *config.PathsConfig

	// sandboxFactory creates sandboxes for filesystem access. If nil, a kernel-backed
	// read-only sandbox rooted at the module root is created directly.
	sandboxFactory safedisk.Factory

	// rootSandbox provides file system access for the module root folder. If nil, a sandbox
	// is created when needed.
	rootSandbox safedisk.Sandbox

	// entryPoints caches the entry points found for this module.
	entryPoints []annotator_dto.EntryPoint

	// entryPointsValid indicates whether the cached entry points are still valid.
	entryPointsValid bool

	// mu guards access to the entry points cache.
	mu sync.RWMutex
}

// NewModuleContext creates a new module context for the given module root. It sets up a
// chained resolver that can handle both local paths and external Go module dependencies.
//
// Takes moduleRoot (string) which is the absolute path to the directory that contains
// go.mod.
// Takes basePathsConfig (*config.PathsConfig) which provides the base path settings to
// clone for this module.
// Takes opts (...ModuleContextOption) which provides optional configuration such as
// WithModuleSandbox for testing.
//
// Returns *ModuleContext which is ready to use for path resolution.
// Returns error when the module cannot be detected or the resolver fails to initialise.
func NewModuleContext(ctx context.Context, moduleRoot string, basePathsConfig *config.PathsConfig, opts ...ModuleContextOption) (*ModuleContext, error) {
	ctx, l := logger_domain.From(ctx, log)

	mc := &ModuleContext{
		ModuleRoot:       moduleRoot,
		ModuleName:       "",
		Resolver:         nil,
		PathsConfig:      clonePathsConfigForModule(basePathsConfig, moduleRoot),
		rootSandbox:      nil,
		sandboxFactory:   nil,
		entryPoints:      nil,
		entryPointsValid: false,
		mu:               sync.RWMutex{},
	}

	for _, opt := range opts {
		opt(mc)
	}

	localResolverOptions := make([]resolver_adapters.LocalModuleResolverOption, 0, 1)
	if mc.sandboxFactory != nil {
		localResolverOptions = append(localResolverOptions, resolver_adapters.WithSandboxFactory(mc.sandboxFactory))
	}
	localResolver := resolver_adapters.NewLocalModuleResolver(moduleRoot, localResolverOptions...)
	cacheResolver := resolver_adapters.NewGoModuleCacheResolver()
	resolver := resolver_adapters.NewChainedResolver(localResolver, cacheResolver)

	if err := resolver.DetectLocalModule(ctx); err != nil {
		return nil, fmt.Errorf("failed to detect module at %s: %w", moduleRoot, err)
	}

	mc.ModuleName = resolver.GetModuleName()
	mc.Resolver = resolver

	l.Debug("Created module context",
		logger_domain.String("moduleRoot", moduleRoot),
		logger_domain.String("moduleName", mc.ModuleName))

	return mc, nil
}

// ModuleContextOption configures a ModuleContext during construction.
type ModuleContextOption func(*ModuleContext)

// GetEntryPoints returns the cached entry points for this module, discovering them if
// necessary.
//
// Returns []annotator_dto.EntryPoint which contains all .pk files in the module's pages,
// emails, and partials directories.
// Returns error when entry point discovery fails.
//
// Safe for concurrent use.
func (mc *ModuleContext) GetEntryPoints(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	ctx, l := logger_domain.From(ctx, log)

	mc.mu.RLock()
	if mc.entryPointsValid {
		eps := mc.entryPoints
		mc.mu.RUnlock()
		return eps, nil
	}
	mc.mu.RUnlock()

	mc.mu.Lock()
	defer mc.mu.Unlock()

	if mc.entryPointsValid {
		return mc.entryPoints, nil
	}

	eps, err := mc.discoverEntryPoints(ctx)
	if err != nil {
		return nil, fmt.Errorf("discovering entry points for module %s: %w", mc.ModuleRoot, err)
	}

	mc.entryPoints = eps
	mc.entryPointsValid = true

	l.Debug("Discovered entry points for module",
		logger_domain.String("moduleRoot", mc.ModuleRoot),
		logger_domain.Int("count", len(eps)))

	return mc.entryPoints, nil
}

// InvalidateEntryPoints marks the cached entry points as stale, forcing rediscovery on
// the next call to GetEntryPoints.
//
// Safe for concurrent use.
func (mc *ModuleContext) InvalidateEntryPoints() {
	mc.mu.Lock()
	defer mc.mu.Unlock()
	mc.entryPointsValid = false
	mc.entryPoints = nil
}

// discoverEntryPoints walks the module's source directories and collects all .pk entry
// points.
//
// Returns []annotator_dto.EntryPoint which contains all entry points found.
// Returns error when walking the directory fails.
func (mc *ModuleContext) discoverEntryPoints(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	tree := sourceset_adapters.NewDiskTree(mc.ModuleRoot, mc.openModuleRootSandbox)
	discoverer := sourceset_domain.NewDiscoverer(sourceset_domain.NewClassifier(mc.sourceLayout()), tree)
	return discoverer.DiscoverForEditor(ctx)
}

// sourceLayout maps module paths to the directories the editor analyses.
//
// Editor analysis excludes end-to-end templates.
//
// Returns sourceset_dto.Layout which names the module's source directories.
func (mc *ModuleContext) sourceLayout() sourceset_dto.Layout {
	layout := sourceset_dto.DefaultLayout(mc.ModuleRoot, mc.ModuleName)
	paths := mc.PathsConfig
	overrideDir(&layout.Pages, paths.PagesSourceDir)
	overrideDir(&layout.Partials, paths.PartialsSourceDir)
	overrideDir(&layout.Emails, paths.EmailsSourceDir)
	overrideDir(&layout.Pdfs, paths.PdfsSourceDir)
	overrideDir(&layout.Components, paths.ComponentsSourceDir)
	overrideDir(&layout.Assets, paths.AssetsSourceDir)
	overrideDir(&layout.I18n, paths.I18nSourceDir)
	return layout
}

// openModuleRootSandbox creates a read-only sandbox rooted at the module root, using the
// configured factory when one is set and a kernel-backed sandbox otherwise.
//
// Returns safedisk.Sandbox which gives read-only access to the module root.
// Returns error when the sandbox cannot be created.
func (mc *ModuleContext) openModuleRootSandbox() (safedisk.Sandbox, error) {
	if mc.sandboxFactory != nil {
		return mc.sandboxFactory.Create("lsp-module-source", mc.ModuleRoot, safedisk.ModeReadOnly)
	}
	return safedisk.NewSandbox(mc.ModuleRoot, safedisk.ModeReadOnly)
}

// overrideDir applies a configured directory when present. An explicitly empty directory
// disables that source kind.
//
// Takes directory (*string) which is the layout field to update.
// Takes configured (*string) which is the configured directory, possibly nil.
func overrideDir(directory *string, configured *string) {
	if configured != nil {
		*directory = *configured
	}
}

// WithModuleSandbox sets a custom sandbox for the module context, letting mock sandboxes
// stand in for testing filesystem operations.
//
// Takes sandbox (safedisk.Sandbox) which provides filesystem access for the module root
// directory.
//
// Returns ModuleContextOption which configures the context with the given sandbox.
func WithModuleSandbox(sandbox safedisk.Sandbox) ModuleContextOption {
	return func(mc *ModuleContext) {
		mc.rootSandbox = sandbox
	}
}

// WithModuleSandboxFactory sets a factory for creating sandboxes in the module context.
//
// Takes factory (safedisk.Factory) which creates sandboxes for filesystem access.
//
// Returns ModuleContextOption which configures the context with the given factory.
func WithModuleSandboxFactory(factory safedisk.Factory) ModuleContextOption {
	return func(mc *ModuleContext) {
		mc.sandboxFactory = factory
	}
}

// FindGoModRoot searches upward from the given file path to find the nearest go.mod file.
//
// Takes filePath (string) which is the starting point for the search.
// Takes factory (safedisk.Factory) which creates the sandbox each go.mod is read through.
// When nil, or when it does not allow the module directory, a kernel-backed read-only
// sandbox rooted at that directory is used.
//
// Returns string which is the absolute path to the folder containing go.mod.
// Returns error when no go.mod file is found or the path is not valid.
func FindGoModRoot(ctx context.Context, filePath string, factory safedisk.Factory) (string, error) {
	directory, err := filepath.Abs(filePath)
	if err != nil {
		return "", fmt.Errorf("invalid path for go.mod search: %w", err)
	}

	info, err := os.Stat(directory)
	if err != nil {
		return "", fmt.Errorf("cannot stat path '%s': %w", directory, err)
	}
	if !info.IsDir() {
		directory = filepath.Dir(directory)
	}

	for {
		found, walkErr := tryReadGoMod(ctx, directory, factory)
		if walkErr != nil {
			return "", walkErr
		}
		if found {
			return directory, nil
		}

		parent := filepath.Dir(directory)
		if parent == directory {
			return "", ErrNoModuleFound
		}
		directory = parent
	}
}

// clonePathsConfigForModule creates a copy of the base path settings with BaseDir set for
// a given module root folder.
//
// Takes basePaths (*config.PathsConfig) which is the path settings to copy.
// Takes moduleRoot (string) which is the root folder for the new configuration.
//
// Returns *config.PathsConfig which is a new path configuration set up for this module.
func clonePathsConfigForModule(basePaths *config.PathsConfig, moduleRoot string) *config.PathsConfig {
	return &config.PathsConfig{
		BaseDir:             &moduleRoot,
		ComponentsSourceDir: basePaths.ComponentsSourceDir,
		PagesSourceDir:      basePaths.PagesSourceDir,
		PartialsSourceDir:   basePaths.PartialsSourceDir,
		EmailsSourceDir:     basePaths.EmailsSourceDir,
		AssetsSourceDir:     basePaths.AssetsSourceDir,
		PdfsSourceDir:       basePaths.PdfsSourceDir,
		E2ESourceDir:        nil,
		I18nSourceDir:       nil,
		BaseServePath:       nil,
		PartialServePath:    nil,
		ActionServePath:     nil,
		LibServePath:        nil,
		DistServePath:       nil,
		ArtefactServePath:   nil,
	}
}

// tryReadGoMod checks whether a go.mod file exists in directory and can be parsed. It
// returns true when a valid go.mod was found, false when the directory does not contain
// one, and a non-nil error for unexpected failures.
//
// Takes directory (string) which is the directory to check for a go.mod file.
// Takes factory (safedisk.Factory) which creates the sandbox the go.mod is read through;
// see resolver_adapters.ReadModuleName.
//
// Returns bool which is true when a valid go.mod was found.
// Returns error when an unexpected failure occurs.
func tryReadGoMod(ctx context.Context, directory string, factory safedisk.Factory) (bool, error) {
	modPath := filepath.Join(directory, "go.mod")
	modInfo, statErr := os.Stat(modPath) //nolint:gosec // upward walk for go.mod

	if statErr != nil {
		if os.IsNotExist(statErr) {
			return false, nil
		}
		return false, fmt.Errorf("checking for go.mod in %s: %w", directory, statErr)
	}

	if modInfo.IsDir() {
		return false, nil
	}

	moduleName, err := resolver_adapters.ReadModuleName(ctx, modPath, factory)
	if err != nil {
		return false, fmt.Errorf("cannot parse go.mod at %s: %w", modPath, err)
	}
	_, l := logger_domain.From(ctx, log)
	l.Debug("Found go.mod",
		logger_domain.String("path", modPath),
		logger_domain.String("module", moduleName))
	return true, nil
}
