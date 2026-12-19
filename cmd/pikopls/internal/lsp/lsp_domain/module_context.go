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
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_adapters"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
	"piko.sh/safedisk"
)

const (
	// schemaSandboxPurpose names the sandboxes opened on the schemas directory.
	schemaSandboxPurpose = "schemas"
)

var (
	// errNoModuleFound is returned when no go.mod file is found while searching up the
	// directory tree from a file path.
	errNoModuleFound = errors.New("no go.mod file found")

	// errNoSchemasDirectory is returned when the module's schemas directory is turned off.
	errNoSchemasDirectory = errors.New("the schemas directory is turned off")
)

// ModuleContext holds the resolver and cached entry points for a single Go module. Each
// module (identified by its go.mod location) gets its own context to ensure correct
// import resolution.
type ModuleContext struct {
	// Resolver provides import path resolution for this module.
	Resolver resolver_domain.ResolverPort

	// sandboxFactory creates sandboxes for filesystem access. If nil, a kernel-backed
	// read-only sandbox rooted at the module root is created directly.
	sandboxFactory safedisk.Factory

	// rootSandbox provides file system access for the module root folder. If nil, a sandbox
	// is created when needed.
	rootSandbox safedisk.Sandbox

	// PathsConfig holds the path settings used for entry point discovery.
	PathsConfig *config.PathsConfig

	// discovery is the entry point discovery in progress, shared by concurrent callers, or
	// nil.
	discovery *entryPointDiscovery

	// schemaService checks and generates the module's schemas.
	schemaService *schemagen_domain.Service

	// schemaFactory creates sandboxes confined to the schemas directory, or is nil until the
	// schema service is set up.
	schemaFactory safedisk.Factory

	// schemaServiceErr records any failure to initialise schemaService.
	schemaServiceErr error

	// ModuleRoot is the absolute path to the directory that contains go.mod.
	ModuleRoot string

	// ModuleName is the module path declared in go.mod.
	ModuleName string

	// entryPoints caches the entry points found for this module.
	entryPoints []annotator_dto.EntryPoint

	// entryPointsEpoch counts invalidations so an obsolete discovery cannot populate the
	// cache.
	entryPointsEpoch uint64

	// entryPointsValid indicates whether the cached entry points are still valid.
	entryPointsValid bool

	// mu guards the entry points cache and the discovery in progress. It is never held
	// across the disk walk.
	mu sync.Mutex

	// schemaOnce guards initialisation of the schema service.
	schemaOnce sync.Once
}

// entryPointDiscovery shares the result of one source directory walk among waiting
// callers.
type entryPointDiscovery struct {
	// done closes when the walk has finished and entryPoints and err are set.
	done chan struct{}

	// err is the walk's failure, if any.
	err error

	// entryPoints are the entry points the walk found.
	entryPoints []annotator_dto.EntryPoint

	// epoch is the module context's invalidation count when the walk started.
	epoch uint64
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
		discovery:        nil,
		entryPointsEpoch: 0,
		entryPointsValid: false,
		mu:               sync.Mutex{},
		schemaService:    nil,
		schemaFactory:    nil,
		schemaServiceErr: nil,
		schemaOnce:       sync.Once{},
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

	l.Debug(ctx, "Created module context",
		logger_domain.String("moduleRoot", moduleRoot),
		logger_domain.String("moduleName", mc.ModuleName))

	return mc, nil
}

// ModuleContextOption configures a ModuleContext during construction.
type ModuleContextOption func(*ModuleContext)

// GetEntryPoints finds the module's editor entry points and caches them until
// invalidation. A cache hit returns immediately, even if the caller has cancelled.
//
// Returns []annotator_dto.EntryPoint which lists the entry points in path order. Callers
// share the cached slice and must treat it as read-only.
// Returns error when discovery fails or the caller observes cancellation after a cache
// miss.
//
// Concurrency: Callers share one directory walk per cache generation. The caller that
// starts the walk finishes it before checking cancellation. Other callers may stop
// waiting without cancelling the walk.
func (mc *ModuleContext) GetEntryPoints(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	mc.mu.Lock()
	if mc.entryPointsValid {
		entryPoints := mc.entryPoints
		mc.mu.Unlock()
		return entryPoints, nil
	}
	discovery := mc.discovery
	leader := discovery == nil || discovery.epoch != mc.entryPointsEpoch
	if leader {
		discovery = &entryPointDiscovery{done: make(chan struct{}), err: nil, entryPoints: nil, epoch: mc.entryPointsEpoch}
		mc.discovery = discovery
	}
	mc.mu.Unlock()

	if leader {
		mc.runDiscovery(context.WithoutCancel(ctx), discovery)
	}

	select {
	case <-discovery.done:
	case <-ctx.Done():
	}
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	if discovery.err != nil {
		return nil, discovery.err
	}
	return discovery.entryPoints, nil
}

// InvalidateEntryPoints marks the cached entry points as stale, forcing rediscovery on
// the next call to GetEntryPoints. A discovery already running when it is called does not
// store its result.
//
// Concurrency: Safe for concurrent use.
func (mc *ModuleContext) InvalidateEntryPoints() {
	mc.mu.Lock()
	defer mc.mu.Unlock()
	mc.entryPointsValid = false
	mc.entryPoints = nil
	mc.entryPointsEpoch++
}

// SchemaService returns the module's schema service.
//
// All callers share the first result, including any error. A changed schemas directory
// setting takes effect when the module context is created again. The service can only
// access the schemas directory and regenerates only packages with usable recorded
// options.
//
// Returns *schemagen_domain.Service which checks and generates the schemas.
// Returns error which is errNoSchemasDirectory when schemas are disabled or wraps a
// sandbox setup failure.
func (mc *ModuleContext) SchemaService() (*schemagen_domain.Service, error) {
	mc.schemaOnce.Do(func() {
		layout := mc.sourceLayout()
		if layout.Schemas == "" {
			mc.schemaServiceErr = errNoSchemasDirectory
			return
		}
		schemasRoot := layout.Schemas
		if !filepath.IsAbs(schemasRoot) {
			schemasRoot = filepath.Join(mc.ModuleRoot, filepath.FromSlash(schemasRoot))
		}
		factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
			CWD:               schemasRoot,
			AllowedPaths:      []string{schemasRoot},
			Enabled:           true,
			RequireSingleLink: false,
			NoSymlinks:        false,
		})
		if err != nil {
			mc.schemaServiceErr = fmt.Errorf("creating the schemas sandbox factory for %s: %w", schemasRoot, err)
			return
		}
		mc.schemaFactory = factory
		mc.schemaService = schemagen_domain.NewService(factory, &schemagen_domain.Config{
			BaseDirectory:      mc.ModuleRoot,
			SchemasDirectory:   layout.Schemas,
			ModuleName:         mc.ModuleName,
			Options:            schemagen_dto.Options{},
			Clock:              nil,
			UseRecordedOptions: true,
		})
	})
	return mc.schemaService, mc.schemaServiceErr
}

// schemaSandbox opens a read-only sandbox confined to the module's schemas directory.
//
// Returns safedisk.Sandbox which reads the schemas directory, or is nil when the
// directory does not exist yet. The caller closes it.
// Returns error which is errNoSchemasDirectory when schemas are disabled, or wraps a
// sandbox setup failure.
func (mc *ModuleContext) schemaSandbox() (safedisk.Sandbox, error) {
	service, err := mc.SchemaService()
	if err != nil {
		return nil, err
	}
	sandbox, err := mc.schemaFactory.Create(schemaSandboxPurpose, service.SchemasRoot(), safedisk.ModeReadOnly)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("opening the schemas directory %s: %w", service.SchemasRoot(), err)
	}
	return sandbox, nil
}

// runDiscovery walks the module's source directories for a shared discovery and caches
// the result unless the entry points were invalidated meanwhile.
//
// Takes discovery (*entryPointDiscovery) which receives the result before its done
// channel closes.
//
// Concurrency: Takes mu only to store the result, never across the walk.
func (mc *ModuleContext) runDiscovery(ctx context.Context, discovery *entryPointDiscovery) {
	defer close(discovery.done)
	ctx, l := logger_domain.From(ctx, log)

	entryPoints, err := mc.discoverEntryPoints(ctx)
	if err != nil {
		discovery.err = fmt.Errorf("discovering entry points for module %s: %w", mc.ModuleRoot, err)
	}
	discovery.entryPoints = entryPoints

	mc.mu.Lock()
	if err == nil && discovery.epoch == mc.entryPointsEpoch {
		mc.entryPoints = entryPoints
		mc.entryPointsValid = true
	}
	if mc.discovery == discovery {
		mc.discovery = nil
	}
	mc.mu.Unlock()

	if err == nil {
		l.Debug(ctx, "Discovered entry points for module",
			logger_domain.String("moduleRoot", mc.ModuleRoot),
			logger_domain.Int("count", len(entryPoints)))
	}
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
	overrideDir(&layout.Schemas, paths.SchemasSourceDir)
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
			return "", errNoModuleFound
		}
		directory = parent
	}
}

// clonePathsConfigForModule builds path settings for a module.
//
// The new configuration owns its SVG project root slice and shares template, schema and
// asset directory pointers with basePaths. Serve paths use defaults.
//
// Takes basePaths (*config.PathsConfig) which supplies the source path settings.
// Takes moduleRoot (string) which is the root directory of the module.
//
// Returns *config.PathsConfig which holds the module's path settings.
func clonePathsConfigForModule(basePaths *config.PathsConfig, moduleRoot string) *config.PathsConfig {
	return &config.PathsConfig{
		BaseDir:             &moduleRoot,
		ComponentsSourceDir: basePaths.ComponentsSourceDir,
		PagesSourceDir:      basePaths.PagesSourceDir,
		PartialsSourceDir:   basePaths.PartialsSourceDir,
		EmailsSourceDir:     basePaths.EmailsSourceDir,
		AssetsSourceDir:     basePaths.AssetsSourceDir,
		PdfsSourceDir:       basePaths.PdfsSourceDir,
		SchemasSourceDir:    basePaths.SchemasSourceDir,
		E2ESourceDir:        nil,
		I18nSourceDir:       nil,
		BaseServePath:       nil,
		PartialServePath:    nil,
		ActionServePath:     nil,
		LibServePath:        nil,
		DistServePath:       nil,
		ArtefactServePath:   nil,
		SVGProjectRoots:     slices.Clone(basePaths.SVGProjectRoots),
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
	l.Debug(ctx, "Found go.mod",
		logger_domain.String("path", modPath),
		logger_domain.String("module", moduleName))
	return true, nil
}
