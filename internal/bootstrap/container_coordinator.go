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

// This file contains coordinator, annotator, generator, and resolver container methods.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/bootstrap/runtimeservices"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_literal"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_stream"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_adapters"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/seo/seo_adapters"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/safedisk"
)

// GetAnnotatorService returns the code annotation service, creating it if necessary.
//
// Returns annotator_domain.AnnotatorPort which provides code annotation functionality.
// Returns error when service creation fails.
func (c *Container) GetAnnotatorService() (annotator_domain.AnnotatorPort, error) {
	c.annotatorOnce.Do(func() {
		ctx, l := logger_domain.From(c.GetAppContext(), log)
		if c.annotatorServiceOverride != nil {
			l.Internal(ctx, "Using provided AnnotatorService override.")
			c.annotatorService = c.annotatorServiceOverride
			return
		}
		c.createDefaultAnnotatorService()
	})
	return c.annotatorService, c.annotatorErr
}

// createDefaultAnnotatorService sets up the default annotator service.
//
// Stores any error in c.annotatorErr rather than returning it.
func (c *Container) createDefaultAnnotatorService() {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Internal(ctx, "Creating default AnnotatorService...")
	baseDir := deref(c.serverConfig.Paths.BaseDir, ".")

	resolver, err := c.GetResolver()
	if err != nil {
		c.annotatorErr = err
		return
	}

	fsReader, err := c.createAnnotatorFSReader(baseDir)
	if err != nil {
		c.annotatorErr = err
		return
	}

	service, err := c.createAnnotatorServiceInstance(resolver, fsReader, c.annotatorProfile())
	if err != nil {
		c.annotatorErr = err
		return
	}
	c.annotatorService, c.annotatorComponentFacts = service, service
}

// createAnnotatorFSReader creates the file system reader for the annotator service.
//
// Takes baseDir (string) which provides the base folder path for the source sandbox.
//
// Returns annotator_domain.FSReaderPort which provides file system read access for the
// annotator.
// Returns error when the source sandbox cannot be created.
func (c *Container) createAnnotatorFSReader(baseDir string) (annotator_domain.FSReaderPort, error) {
	if c.coordinatorFSReaderOverride != nil {
		return c.coordinatorFSReaderOverride, nil
	}
	sourceSandbox, err := c.createSandbox("annotator-source", baseDir, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("creating annotator source sandbox: %w", err)
	}
	fsReader := generator_adapters.NewFSReader(sourceSandbox)
	c.registerResettableCloser("AnnotatorFSReader", func(_ context.Context) error {
		return fsReader.Close()
	})
	return fsReader, nil
}

// createAnnotatorServiceInstance creates the annotator service with all its dependencies.
//
// Takes resolver (resolver_domain.ResolverPort) which resolves file paths.
// Takes fsReader (annotator_domain.FSReaderPort) which reads files from disk.
// Takes profile (annotator_domain.AnnotatorProfile) which holds the origin's settings.
//
// Returns *annotator_domain.AnnotatorService which is the configured annotator.
// Returns error when a required dependency cannot be obtained.
func (c *Container) createAnnotatorServiceInstance(
	resolver resolver_domain.ResolverPort,
	fsReader annotator_domain.FSReaderPort,
	profile annotator_domain.AnnotatorProfile,
) (*annotator_domain.AnnotatorService, error) {
	typeInspectorManager, err := c.GetTypeInspectorManager()
	if err != nil {
		return nil, fmt.Errorf("getting type inspector manager for annotator: %w", err)
	}

	ctx, l := logger_domain.From(c.GetAppContext(), log)

	collectionService, err := c.GetCollectionService()
	if err != nil {
		l.Warn(ctx, "Collection service not available, GetCollection() calls will fail",
			logger_domain.Error(err))
		collectionService = nil
	}

	sandboxFactory, err := c.GetSandboxFactory()
	if err != nil {
		return nil, fmt.Errorf(errCreateSandboxFactory, err)
	}

	return annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver:              resolver,
		FSReader:              fsReader,
		TypeInspector:         annotator_domain.NewTypeInspectorBuilderAdapter(c.typeOrigin.prepareFunc(typeInspectorManager)),
		CSSProcessor:          profile.NewCSSProcessor(resolver),
		PathsConfig:           NewAnnotatorPathsConfig(&c.serverConfig),
		AssetsConfig:          c.GetAssetsConfig(),
		Cache:                 c.newResettableComponentCache(c.annotatorMemoLimits.componentCacheOptions()...),
		CompilationLogLevel:   profile.CompilationLogLevel,
		EnableDebugLogFiles:   profile.EnableDebugLogFiles,
		DebugLogDir:           profile.DebugLogDir,
		CollectionService:     collectionService,
		ComponentRegistry:     c.GetComponentRegistry(),
		GlobalTranslationKeys: c.loadGlobalTranslationKeys(c.GetAppContext()),
		TypeInspectorConfig:   c.typeInspectorConfig,
		InMemoryMode:          false,
	}, append(c.annotatorMemoLimits.serviceOptions(),
		annotator_domain.WithCompilationLogSandboxFactory(sandboxFactory),
		annotator_domain.WithWorkBudget(c.getWorkBudget()),
		annotator_domain.WithGoSourceTree(c.sourceIndexTree))...), nil
}

// loadGlobalTranslationKeys returns the union of project-level translation keys across
// every locale, which the annotator uses to validate T() calls at compile time. It reads
// the i18n source JSON directly (rather than the built FlatBuffer) so validation always
// reflects the keys the developer authored, never lagging a build behind.
//
// Returns map[string]struct{} which holds the global keys, or nil when no translations
// are available so global key validation is skipped rather than producing false warnings.
func (c *Container) loadGlobalTranslationKeys(ctx context.Context) map[string]struct{} {
	_, l := logger_domain.From(ctx, log)

	baseDir := deref(c.serverConfig.Paths.BaseDir, ".")
	i18nSourceDir := deref(c.serverConfig.Paths.I18nSourceDir, "locales")

	sandbox, err := c.createSandbox("annotator-i18n-keys", baseDir, safedisk.ModeReadOnly)
	if err != nil {
		l.Warn(ctx, "Could not open i18n source for translation-key validation; T() keys will not be checked",
			logger_domain.Error(err))
		return nil
	}
	defer func() { _ = sandbox.Close() }()

	entries, err := sandbox.ReadDir(i18nSourceDir)
	if err != nil {
		return nil
	}

	keys := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		content, readErr := sandbox.ReadFile(filepath.Join(i18nSourceDir, entry.Name()))
		if readErr != nil {
			l.Warn(ctx, "Could not read i18n source file for translation-key validation",
				logger_domain.String("file", entry.Name()), logger_domain.Error(readErr))
			continue
		}
		flattened, flattenErr := i18n_domain.ParseAndFlatten(content)
		if flattenErr != nil {
			l.Warn(ctx, "Could not parse i18n source file for translation-key validation",
				logger_domain.String("file", entry.Name()), logger_domain.Error(flattenErr))
			continue
		}
		for key := range flattened {
			keys[key] = struct{}{}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return keys
}

// GetCoordinatorService returns the build coordination service, creating it if necessary.
//
// Returns coordinator_domain.CoordinatorService which provides build coordination.
// Returns error when the service cannot be created.
//
// Concurrency: Callers share one initialisation and its result.
func (c *Container) GetCoordinatorService() (coordinator_domain.CoordinatorService, error) {
	c.coordinatorOnce.Do(func() {
		ctx, l := logger_domain.From(c.GetAppContext(), log)
		if c.coordinatorServiceOverride != nil {
			l.Internal(ctx, "Using provided CoordinatorService override.")
			c.setCoordinatorService(c.coordinatorServiceOverride)
			return
		}
		c.createDefaultCoordinatorService()
	})
	c.interpretedMu.Lock()
	defer c.interpretedMu.Unlock()
	return c.coordinatorService, c.coordinatorErr
}

// setCoordinatorService stores the coordinator.
//
// Takes service (coordinator_domain.CoordinatorService) which is the new coordinator.
//
// Concurrency: The container locks interpretedMu while replacing the coordinator.
func (c *Container) setCoordinatorService(service coordinator_domain.CoordinatorService) {
	c.interpretedMu.Lock()
	c.coordinatorService = service
	c.interpretedMu.Unlock()
}

// createDefaultCoordinatorService creates the coordinator and records its component facts
// for editor use.
//
// An annotator override uses a standalone source of facts.
//
// Concurrency: The container stores the coordinator and its facts source together under
// interpretedMu.
func (c *Container) createDefaultCoordinatorService() {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Internal(ctx, "Creating default CoordinatorService...")
	annotator, err := c.GetAnnotatorService()
	if err != nil {
		c.coordinatorErr = err
		return
	}

	fsReader, err := c.createCoordinatorFSReader()
	if err != nil {
		c.coordinatorErr = err
		return
	}

	resolver, err := c.GetResolver()
	if err != nil {
		c.coordinatorErr = err
		return
	}

	buildCache, introspectionCache, err := c.coordinatorCaches()
	if err != nil {
		c.coordinatorErr = err
		return
	}

	facts := c.annotatorComponentFacts
	if facts == nil {
		facts = annotator_domain.NewComponentFactsSource(nil, annotator_domain.AnnotatorPathsConfig{})
	}
	service := coordinator_domain.NewService(
		c.GetAppContext(),
		annotator,
		buildCache,
		introspectionCache,
		fsReader,
		resolver,
		append(c.getCoordinatorOptions(), coordinator_domain.WithComponentFacts(facts))...,
	)
	c.interpretedMu.Lock()
	c.coordinatorService, c.coordinatorComponentFacts = service, facts
	c.interpretedMu.Unlock()
}

// coordinatorCaches initialises and returns the container's annotation and introspection
// caches.
//
// Replacing the coordinator retains the cache objects. The container closes both at
// shutdown.
//
// Returns coordinator_domain.BuildResultCachePort which is the build result cache.
// Returns coordinator_domain.IntrospectionCachePort which is the introspection cache.
// Returns error when a cache cannot be created.
func (c *Container) coordinatorCaches() (coordinator_domain.BuildResultCachePort, coordinator_domain.IntrospectionCachePort, error) {
	if c.coordinatorBuildCache != nil {
		return c.coordinatorBuildCache, c.coordinatorIntrospectionCache, nil
	}
	buildCache, introspectionCache, err := c.createCoordinatorCaches()
	if err != nil {
		return nil, nil, err
	}
	c.coordinatorBuildCache, c.coordinatorIntrospectionCache = buildCache, introspectionCache

	shutdown.Register(c.GetAppContext(), "CoordinatorService", func(ctx context.Context) error {
		if service := c.takeCoordinatorService(); service != nil {
			service.Shutdown(ctx)
		}
		if closer, ok := buildCache.(interface{ Close() }); ok {
			closer.Close()
		}
		if closer, ok := introspectionCache.(interface{ Close() }); ok {
			closer.Close()
		}
		return nil
	})
	return buildCache, introspectionCache, nil
}

// ResetInterpretedServices closes and clears services owned by the interpreted daemon.
//
// The reset keeps cached introspection and clears cached annotation results. Call only
// while no daemon uses those services. If the exit hook overlaps the reset, only one
// caller shuts the coordinator down.
func (c *Container) ResetInterpretedServices(ctx context.Context) {
	if service := c.takeCoordinatorService(); service != nil && c.coordinatorServiceOverride == nil {
		service.Shutdown(ctx)
	}
	logResettableCloseError(ctx, c.closeResettableResources(ctx))
	if c.coordinatorBuildCache != nil {
		if err := c.coordinatorBuildCache.Clear(ctx); err != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Failed to clear the annotation cache between dev-i daemons", logger_domain.Error(err))
		}
	}
	c.coordinatorOnce = sync.Once{}
	c.coordinatorErr = nil
	c.annotatorOnce = sync.Once{}
	c.annotatorService = nil
	c.annotatorErr = nil
	c.annotatorServiceOverride = nil
	c.annotatorComponentFacts = nil
	c.generatorOnce = sync.Once{}
	c.generatorService = nil
	c.generatorErr = nil
	c.generationCommitterOnce = sync.Once{}
	c.generationCommitter = nil
	c.generationCommitterErr = nil
}

// createCoordinatorCaches creates the build result and introspection caches, using
// overrides when provided and falling back to defaults otherwise.
//
// Returns coordinator_domain.BuildResultCachePort which is the build result cache.
// Returns coordinator_domain.IntrospectionCachePort which is the introspection cache.
// Returns error when a cache cannot be created.
func (c *Container) createCoordinatorCaches() (coordinator_domain.BuildResultCachePort, coordinator_domain.IntrospectionCachePort, error) {
	cacheService, err := c.GetCacheService()
	if err != nil {
		return nil, nil, fmt.Errorf("creating coordinator cache service: %w", err)
	}

	var buildCache coordinator_domain.BuildResultCachePort
	if c.coordinatorCacheOverride != nil {
		buildCache = c.coordinatorCacheOverride
	} else {
		buildCache, err = coordinator_adapters.NewBuildResultCache(c.GetAppContext(), cacheService, c.buildResultCacheOptions()...)
		if err != nil {
			return nil, nil, fmt.Errorf("creating coordinator build result cache: %w", err)
		}
	}

	var introspectionCache coordinator_domain.IntrospectionCachePort
	if c.introspectionCacheOverride != nil {
		introspectionCache = c.introspectionCacheOverride
	} else {
		introspectionCache, err = coordinator_adapters.NewIntrospectionCache(c.GetAppContext(), cacheService)
		if err != nil {
			return nil, nil, fmt.Errorf("creating coordinator introspection cache: %w", err)
		}
	}

	return buildCache, introspectionCache, nil
}

// buildResultCacheOptions configures a short result history for the editor or one result
// for other builds.
//
// Returns []coordinator_adapters.BuildResultCacheOption which holds the origin's
// settings.
func (c *Container) buildResultCacheOptions() []coordinator_adapters.BuildResultCacheOption {
	if c.typeOrigin == typeOriginEditor {
		return []coordinator_adapters.BuildResultCacheOption{
			coordinator_adapters.WithBuildResultCacheEntries(coordinator_adapters.EditorBuildResultCacheEntries),
		}
	}
	return nil
}

// createCoordinatorFSReader creates the file system reader for the coordinator service.
//
// Returns annotator_domain.FSReaderPort which provides file system access.
// Returns error when the sandbox cannot be created.
func (c *Container) createCoordinatorFSReader() (annotator_domain.FSReaderPort, error) {
	if c.coordinatorFSReaderOverride != nil {
		return c.coordinatorFSReaderOverride, nil
	}
	sourceSandbox, err := c.createSandbox("coordinator-source", deref(c.serverConfig.Paths.BaseDir, "."), safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("creating coordinator source sandbox: %w", err)
	}
	fsReader := generator_adapters.NewFSReader(sourceSandbox)
	c.registerResettableCloser("CoordinatorFSReader", func(_ context.Context) error {
		return fsReader.Close()
	})
	return fsReader, nil
}

// recentContentsBytes sets the source byte cache size for the editor or build process.
//
// Returns int64 which is the bound in bytes.
func (c *Container) recentContentsBytes() int64 {
	if c.typeOrigin == typeOriginEditor {
		return coordinator_domain.EditorRecentContentsBytes
	}
	return coordinator_domain.DefaultRecentContentsBytes
}

// entryResultCacheBytes sets the annotation result cache bound for the editor or build
// process, with any configured override taking precedence.
//
// Returns int64 which is the bound in bytes.
func (c *Container) entryResultCacheBytes() int64 {
	if c.entryResultCacheBytesOverride > 0 {
		return c.entryResultCacheBytesOverride
	}
	if c.typeOrigin == typeOriginEditor {
		return coordinator_domain.EditorEntryResultCacheBytes
	}
	return coordinator_domain.DefaultEntryResultCacheBytes
}

// getCoordinatorOptions returns the functional options for the coordinator service.
//
// Returns []coordinator_domain.CoordinatorOption which contains the configured options
// including any overrides for file hash cache and diagnostic output.
func (c *Container) getCoordinatorOptions() []coordinator_domain.CoordinatorOption {
	var opts []coordinator_domain.CoordinatorOption

	if c.scriptFactsMemoLimitOverride > 0 {
		opts = append(opts, coordinator_domain.WithScriptFactsMemoLimit(c.scriptFactsMemoLimitOverride))
	}

	if c.coordinatorFileHashCacheOverride != nil {
		opts = append(opts, coordinator_domain.WithFileHashCache(c.coordinatorFileHashCacheOverride))
	}

	if c.sourceIndex != nil {
		opts = append(opts, coordinator_domain.WithSourceIndex(c.sourceIndex))
	}

	opts = append(opts,
		coordinator_domain.WithTypeUniverseFingerprint(c.newTypeUniverseFingerprinter()),
		coordinator_domain.WithVerifyFileHashesOnHit(deref(c.serverConfig.Build.VerifyFileHashesOnHit, false)),
		coordinator_domain.WithShutdownTimeout(time.Duration(deref(c.serverConfig.Build.CoordinatorShutdownTimeout,
			int(coordinator_domain.DefaultShutdownTimeout/time.Second)))*time.Second),
		coordinator_domain.WithContentVersion(coordinator_adapters.NewDiskContentVersion(c.openProjectSandbox,
			coordinator_adapters.WithContentVersionFileLimit(int64(deref(c.serverConfig.Build.CollectionContentMaxFileBytes,
				coordinator_adapters.DefaultContentVersionFileLimit))))),
		coordinator_domain.WithRecentContentsBytes(c.recentContentsBytes()),
		coordinator_domain.WithEntryResultCacheBytes(c.entryResultCacheBytes()),
	)

	serverConfig := c.serverConfig
	baseDir := deref(serverConfig.Paths.BaseDir, ".")
	baseDirSandbox, err := c.createSandbox("coordinator-basedir", baseDir, safedisk.ModeReadOnly)
	if err == nil {
		opts = append(opts, coordinator_domain.WithBaseDirSandbox(baseDirSandbox))
	}
	opts = append(opts, coordinator_domain.WithAnnotationPersistence(c.annotationPersistence(baseDir)))

	diagnosticOutput := c.coordinatorDiagnosticOutputOverride
	if diagnosticOutput == nil {
		diagnosticOutput = coordinator_adapters.NewCLIDiagnosticOutput()
	}
	opts = append(opts,
		coordinator_domain.WithDiagnosticOutput(diagnosticOutput),
	)

	return opts
}

// GetGeneratorService returns the code generation service, creating it if necessary.
//
// Returns generator_domain.GeneratorService which provides code generation.
// Returns error when the service cannot be created.
func (c *Container) GetGeneratorService() (generator_domain.GeneratorService, error) {
	c.generatorOnce.Do(func() {
		if c.generatorServiceOverride != nil {
			c.generatorService = c.generatorServiceOverride
			return
		}
		c.createDefaultGeneratorService()
	})
	return c.generatorService, c.generatorErr
}

// SetIntrospectionCacheOverride sets the Tier 1 introspection cache override, which must
// be called before GetCoordinatorService to take effect and replaces the default
// introspection cache created during coordinator service initialisation.
//
// Takes cache (IntrospectionCachePort) which provides the cache to use.
func (c *Container) SetIntrospectionCacheOverride(cache coordinator_domain.IntrospectionCachePort) {
	c.introspectionCacheOverride = cache
}

// SetCoordinatorCacheOverride sets the Tier 2 build result cache override, which must be
// called before GetCoordinatorService to take effect and replaces the default build
// result cache created during coordinator service initialisation.
//
// Takes cache (BuildResultCachePort) which provides the cache to use.
func (c *Container) SetCoordinatorCacheOverride(cache coordinator_domain.BuildResultCachePort) {
	c.coordinatorCacheOverride = cache
}

// SetCoordinatorDiagnosticOutputOverride sets the diagnostic output strategy for the
// coordinator.
//
// This must be called before GetCoordinatorService() to take effect. Use
// SilentDiagnosticOutput for LSP contexts to prevent stderr pollution.
//
// Takes output (DiagnosticOutputPort) which specifies the output strategy.
func (c *Container) SetCoordinatorDiagnosticOutputOverride(output coordinator_domain.DiagnosticOutputPort) {
	c.coordinatorDiagnosticOutputOverride = output
}

// SetFSReaderOverride sets the file system reader for the coordinator.
//
// This must be called before GetCoordinatorService() to take effect. Use lspFSReader for
// LSP contexts to prioritise in-memory content for open documents.
//
// Takes fsReader (annotator_domain.FSReaderPort) which provides the file system reader to
// use for document access.
func (c *Container) SetFSReaderOverride(fsReader annotator_domain.FSReaderPort) {
	c.coordinatorFSReaderOverride = fsReader
}

// SetResolverOverride sets a custom resolver for module path resolution.
//
// Takes resolver (resolver_domain.ResolverPort) which specifies the resolver to use
// instead of the default.
//
// Must be called before GetResolver() to take effect. Use InMemoryModuleResolver for
// tests or contexts without go.mod.
func (c *Container) SetResolverOverride(resolver resolver_domain.ResolverPort) {
	c.resolverOverride = resolver
}

// GetResolver returns the module resolution service, creating it if necessary.
//
// Returns resolver_domain.ResolverPort which provides module path resolution.
// Returns error when the Go module cannot be detected.
func (c *Container) GetResolver() (resolver_domain.ResolverPort, error) {
	c.resolverOnce.Do(func() {
		if c.resolverOverride != nil {
			c.resolver = c.resolverOverride
			return
		}
		resolver, err := c.newChainedModuleResolver()
		if err != nil {
			c.resolverErr = fmt.Errorf("creating module resolver: %w", err)
			return
		}
		if err := resolver.DetectLocalModule(c.GetAppContext()); err != nil {
			c.resolverErr = fmt.Errorf("could not detect Go module: %w", err)
			return
		}
		c.resolver = resolver
	})
	return c.resolver, c.resolverErr
}

// newChainedModuleResolver creates a resolver that tries the local module first and then
// the Go module cache, reading go.mod through the container's sandbox factory.
//
// Returns *resolver_adapters.ChainedResolver which has not yet detected the module.
// Returns error when the sandbox factory cannot be created.
func (c *Container) newChainedModuleResolver() (*resolver_adapters.ChainedResolver, error) {
	factory, err := c.GetSandboxFactory()
	if err != nil {
		return nil, fmt.Errorf(errCreateSandboxFactory, err)
	}
	localResolver := resolver_adapters.NewLocalModuleResolver(
		deref(c.serverConfig.Paths.BaseDir, "."),
		resolver_adapters.WithSandboxFactory(factory),
	)
	cacheResolver := resolver_adapters.NewGoModuleCacheResolver()
	return resolver_adapters.NewChainedResolver(localResolver, cacheResolver), nil
}

// createDefaultGeneratorService sets up the generator service with default settings.
func (c *Container) createDefaultGeneratorService() {
	serverConfig := &c.serverConfig

	sandboxes, err := c.createGeneratorSandboxes(serverConfig)
	if err != nil {
		c.generatorErr = err
		return
	}

	generatorService, err := c.newDefaultGeneratorService(serverConfig, sandboxes)
	if err != nil {
		c.generatorErr = errors.Join(err, sandboxes.close())
		return
	}
	c.registerResettableCloser("generator sandboxes", func(context.Context) error { return sandboxes.close() })
	c.generatorService = generatorService
}

// newDefaultGeneratorService builds the generator and prepares its dist package.
//
// Takes serverConfig (*ServerConfig) which provides server settings.
// Takes sandboxes (*generatorSandboxes) which the caller owns and closes.
//
// Returns generator_domain.GeneratorService which is ready to generate.
// Returns error when the generation sequence, ports, service or dist package cannot be
// prepared.
func (c *Container) newDefaultGeneratorService(serverConfig *ServerConfig, sandboxes *generatorSandboxes) (generator_domain.GeneratorService, error) {
	ports, err := c.createGeneratorPorts(serverConfig, sandboxes)
	if err != nil {
		return nil, err
	}
	generations, err := c.getGenerationSequence()
	if err != nil {
		return nil, err
	}
	resolver, err := c.GetResolver()
	if err != nil {
		return nil, fmt.Errorf("getting resolver for generator: %w", err)
	}
	svgCatalogueLoader, err := generator_adapters.NewSVGCatalogueAdapter(
		sandboxes.source,
		generator_adapters.WithSVGModuleName(resolver.GetModuleName()),
		generator_adapters.WithSVGProjectRoots(c.svgProjectRoots()...),
		generator_adapters.WithSVGSourceDirectories(c.svgSourceDirectories()...),
	)
	if err != nil {
		return nil, fmt.Errorf("creating the svg catalogue loader: %w", err)
	}
	if err := c.validateOptimisationKinds(); err != nil {
		return nil, fmt.Errorf("creating the generator service: %w", err)
	}
	generatorService, err := generator_domain.NewGeneratorService(NewGeneratorPathsConfig(serverConfig), deref(serverConfig.I18nDefaultLocale, "en"), ports,
		generator_dto.ProductionPolicy(c.emissionSettings()),
		generator_domain.WithGenerationSequence(generations),
		generator_domain.WithWorkBudget(c.getWorkBudget()),
		generator_domain.WithWebsiteConfig(c.websiteConfig),
		generator_domain.WithWebsiteConfigFingerprint(c.websiteConfigFingerprint),
		generator_domain.WithMaxStagedBytes(deref(serverConfig.Build.GenerationMaxStagedBytes, generator_domain.DefaultMaxStagedBytes)),
		generator_domain.WithSVGCatalogueLoader(svgCatalogueLoader),
		generator_domain.WithSVGCatalogueHelperEmitter(driven_code_emitter_go_stream.EmitSVGCatalogueHelper),
	)
	if err != nil {
		return nil, err
	}
	if err := generatorService.EnsureDistPackage(c.GetAppContext()); err != nil {
		return nil, err
	}
	return generatorService, nil
}

// generatorSandboxes holds the sandboxes for the generator service.
type generatorSandboxes struct {
	// source is the sandbox for reading source files.
	source safedisk.Sandbox

	// base is the read-write sandbox rooted at the project base directory, used by the
	// generator for the dist package placeholder.
	base safedisk.Sandbox

	// pageOutputs is the read-write sandbox over the page output cache, or nil when the
	// generator regenerates every page.
	pageOutputs safedisk.Sandbox
}

// close releases every sandbox the generator opened.
//
// Returns error which joins every close failure.
func (s *generatorSandboxes) close() error {
	closeErrs := []error{s.source.Close(), s.base.Close()}
	if s.pageOutputs != nil {
		closeErrs = append(closeErrs, s.pageOutputs.Close())
	}
	return errors.Join(closeErrs...)
}

// createGeneratorSandboxes creates the source and base sandboxes for the generator.
//
// Takes serverConfig (*ServerConfig) which provides the paths configuration.
//
// Returns *generatorSandboxes which holds the source and base sandboxes for the caller to
// close.
// Returns error when either sandbox cannot be opened, including any cleanup failure.
func (c *Container) createGeneratorSandboxes(serverConfig *ServerConfig) (*generatorSandboxes, error) {
	sourceSandbox, err := c.createSandbox("generator-source", deref(serverConfig.Paths.BaseDir, "."), safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("creating generator source sandbox: %w", err)
	}
	baseSandbox, err := c.createSandbox("generator-base", deref(serverConfig.Paths.BaseDir, "."), safedisk.ModeReadWrite)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("creating generator base sandbox: %w", err), sourceSandbox.Close())
	}
	return &generatorSandboxes{source: sourceSandbox, base: baseSandbox, pageOutputs: nil}, nil
}

// createGeneratorPorts creates all the ports for the generator service.
//
// Takes serverConfig (*ServerConfig) which provides server settings.
// Takes sandboxes (*generatorSandboxes) which read the project and write under it.
//
// Returns generator_domain.GeneratorPorts which contains all configured ports.
// Returns error when any port dependency fails to initialise.
func (c *Container) createGeneratorPorts(serverConfig *ServerConfig, sandboxes *generatorSandboxes) (generator_domain.GeneratorPorts, error) {
	generatedFiles, err := generator_adapters.NewSandboxGenerationFileStore(sandboxes.source)
	if err != nil {
		return generator_domain.GeneratorPorts{}, fmt.Errorf("creating the generated file lister: %w", err)
	}
	coordinator, err := c.GetCoordinatorService()
	if err != nil {
		return generator_domain.GeneratorPorts{}, fmt.Errorf("getting coordinator service for generator: %w", err)
	}
	resolver, err := c.GetResolver()
	if err != nil {
		return generator_domain.GeneratorPorts{}, fmt.Errorf("getting resolver for generator: %w", err)
	}
	pkJSEmitter, err := c.getProductionScriptSink()
	if err != nil {
		return generator_domain.GeneratorPorts{}, err
	}
	_, seoViewTranslator, err := c.createGeneratorSEO()
	if err != nil {
		return generator_domain.GeneratorPorts{}, err
	}
	outputReuse, err := c.createPageOutputReuse(serverConfig, sandboxes)
	if err != nil {
		return generator_domain.GeneratorPorts{}, err
	}
	return generator_domain.GeneratorPorts{
		GeneratedFiles:     generatedFiles,
		BaseSandbox:        sandboxes.base,
		Coordinator:        coordinator,
		Resolver:           resolver,
		RegisterEmitter:    generator_adapters.NewRegisterEmitter(),
		CodeEmitterFactory: driven_code_emitter_go_literal.NewEmitterFactory(),
		StaticRenderer:     newStaticRenderer(),
		SVGCatalogue:       nil,
		CollectionEmitter:  c.createCollectionEmitter(resolver),
		SearchIndexEmitter: c.createSearchIndexEmitter(resolver),
		PKJSEmitter:        pkJSEmitter,
		I18nEmitter: generator_adapters.NewDrivenI18nEmitter(generator_adapters.I18nEmitterConfig{
			BaseDir:       deref(serverConfig.Paths.BaseDir, "."),
			I18nSourceDir: deref(serverConfig.Paths.I18nSourceDir, "locales"),
			DefaultLocale: deref(serverConfig.I18nDefaultLocale, "en"),
		}, sandboxes.source),
		ActionGenerator:   generator_adapters.NewActionGeneratorAdapter(),
		SEOViewTranslator: seoViewTranslator,
		OutputReuse:       outputReuse,
		SandboxFactory:    nil,
	}, nil
}

// createPageOutputReuse configures reuse of generated files for production builds.
//
// Without a build identity, every page is regenerated. When reuse is enabled, the caller
// owns the cache sandbox along with the source and base sandboxes.
//
// Takes serverConfig (*ServerConfig) which provides the project root.
// Takes sandboxes (*generatorSandboxes) which receives the cache sandbox on success.
//
// Returns *generator_domain.PageOutputReuse which controls reuse for this build.
// Returns error when cache setup fails, including any error closing the cache sandbox.
func (c *Container) createPageOutputReuse(serverConfig *ServerConfig, sandboxes *generatorSandboxes) (*generator_domain.PageOutputReuse, error) {
	identity := generator_adapters.RunningBuildIdentity()
	if identity == "" {
		ctx, l := logger_domain.From(c.GetAppContext(), log)
		l.Warn(ctx, "The running binary has no build identity; every page is regenerated on each build")
		return generator_domain.NewAlwaysRegenerate(), nil
	}
	cacheDir := filepath.Join(config.PikoInternalPath, "cache", "generator")
	if err := sandboxes.base.MkdirAll(cacheDir, generator_domain.DirectoryPermission); err != nil {
		return nil, fmt.Errorf("creating the page output cache directory: %w", err)
	}
	cache, err := c.createSandbox("generator-page-outputs", filepath.Join(deref(serverConfig.Paths.BaseDir, "."), cacheDir), safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating the page output cache sandbox: %w", err)
	}
	store, err := generator_adapters.NewSandboxPageOutputStore(sandboxes.source, cache,
		generator_adapters.WithMaxPageOutputFileBytes(deref(serverConfig.Build.PageOutputMaxFileBytes, 0)))
	if err != nil {
		return nil, errors.Join(fmt.Errorf("creating the page output store: %w", err), cache.Close())
	}
	reuse, err := generator_domain.NewPageOutputReuse(store, identity,
		generator_domain.WithMaxPageOutputRecords(deref(c.serverConfig.Build.PageOutputMaxRecords, generator_domain.DefaultMaxPageOutputRecords)))
	if err != nil {
		return nil, errors.Join(fmt.Errorf("creating page output reuse: %w", err), cache.Close())
	}
	sandboxes.pageOutputs = cache
	return reuse, nil
}

// createCollectionEmitter creates the collection emitter for the generator.
//
// Takes resolver (resolver_domain.ResolverPort) which resolves module names.
//
// Returns generator_domain.CollectionEmitterPort which stages collection data files.
func (*Container) createCollectionEmitter(resolver resolver_domain.ResolverPort) generator_domain.CollectionEmitterPort {
	return generator_adapters.NewDrivenCollectionEmitter(
		collection_adapters.NewFlatBufferEncoder(),
		resolver.GetModuleName(),
	)
}

// createSearchIndexEmitter creates the search index emitter for the generator.
//
// Takes resolver (resolver_domain.ResolverPort) which provides the module name.
//
// Returns generator_domain.SearchIndexEmitterPort which stages search index data.
func (*Container) createSearchIndexEmitter(resolver resolver_domain.ResolverPort) generator_domain.SearchIndexEmitterPort {
	return generator_adapters.NewDrivenSearchIndexEmitter(
		search_domain.NewIndexBuilder(),
		resolver.GetModuleName(),
		config.ManifestFormat,
	)
}

// createPKJSEmitter creates a client script compiler and registry sink for one build
// origin.
//
// Returns *generator_adapters.PKJSEmitter which compiles and stores client scripts.
// Returns error when the registry service the scripts are stored in is unavailable.
// Emission never silently drops client scripts.
func (c *Container) createPKJSEmitter() (*generator_adapters.PKJSEmitter, error) {
	registryService, err := c.GetRegistryService()
	if err != nil {
		return nil, fmt.Errorf("getting the registry service for client scripts: %w", err)
	}
	emitter, err := generator_adapters.NewPKJSEmitter(registryService, generator_domain.WithCompileMemoBytes(
		int64(deref(c.serverConfig.Build.ClientScriptCompileMemoBytes, generator_domain.DefaultCompileMemoBytes))))
	if err != nil {
		return nil, fmt.Errorf("creating the client script emitter: %w", err)
	}
	return emitter, nil
}

// getProductionScriptSink returns the production script sink shared across generations.
//
// Returns *generator_adapters.PKJSEmitter which compiles and stores client scripts.
// Returns error when the sink cannot be created.
func (c *Container) getProductionScriptSink() (*generator_adapters.PKJSEmitter, error) {
	c.productionScriptSinkOnce.Do(func() {
		c.productionScriptSink, c.productionScriptSinkErr = c.createPKJSEmitter()
	})
	return c.productionScriptSink, c.productionScriptSinkErr
}

// getGenerationSequence returns the project's shared generation counter.
//
// The counter continues from the committed generation in dist and survives generator
// resets.
//
// Returns *generator_domain.GenerationSequence which issues generation numbers.
// Returns error when the sandbox or the sequence cannot be created.
func (c *Container) getGenerationSequence() (*generator_domain.GenerationSequence, error) {
	c.generationSequenceOnce.Do(func() {
		c.generationSequence, c.generationSequenceErr = c.createGenerationSequence()
	})
	return c.generationSequence, c.generationSequenceErr
}

// createGenerationSequence creates the generation sequence over a project-root sandbox.
//
// Returns *generator_domain.GenerationSequence which issues generation numbers.
// Returns error when the sandbox or the sequence cannot be created.
func (c *Container) createGenerationSequence() (*generator_domain.GenerationSequence, error) {
	sandbox, err := c.createSandbox("generation-sequence", deref(c.serverConfig.Paths.BaseDir, "."), safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating the generation sequence sandbox: %w", err)
	}
	files, err := generator_adapters.NewSandboxGenerationFileStore(sandbox)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("creating the generation sequence file store: %w", err), sandbox.Close())
	}
	sequence, err := generator_domain.PersistedGenerationSequence(files)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("creating the generation sequence: %w", err), sandbox.Close())
	}
	shutdown.Register(c.GetAppContext(), "GenerationSequenceSandbox", func(context.Context) error { return sandbox.Close() })
	return sequence, nil
}

// getGenerationCommitter returns the committer for project files, client scripts and SEO
// artefacts.
//
// It rejects generations at or below the last committed number in dist. Reset and
// shutdown close its sandbox.
//
// Returns *generator_domain.GenerationCommitter which applies generations.
// Returns error when the sandbox or a commit port cannot be created.
func (c *Container) getGenerationCommitter() (*generator_domain.GenerationCommitter, error) {
	c.generationCommitterOnce.Do(func() {
		c.generationCommitter, c.generationCommitterErr = c.createGenerationCommitter()
	})
	return c.generationCommitter, c.generationCommitterErr
}

// createGenerationCommitter creates the generation committer and the project-root sandbox
// it writes through.
//
// Returns *generator_domain.GenerationCommitter which applies generations.
// Returns error when the sandbox or a commit port cannot be created.
func (c *Container) createGenerationCommitter() (*generator_domain.GenerationCommitter, error) {
	sandbox, err := c.createSandbox("generation-commit", deref(c.serverConfig.Paths.BaseDir, "."), safedisk.ModeReadWrite)
	if err != nil {
		return nil, fmt.Errorf("creating the generation commit sandbox: %w", err)
	}
	committer, err := c.newGenerationCommitter(sandbox)
	if err != nil {
		return nil, errors.Join(err, sandbox.Close())
	}
	c.registerResettableCloser("generation commit sandbox", func(context.Context) error { return sandbox.Close() })
	return committer, nil
}

// newGenerationCommitter creates a committer over a project-root sandbox.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the project root. The caller owns
// and closes it.
//
// Returns *generator_domain.GenerationCommitter which applies the generation.
// Returns error when a commit port cannot be created.
func (c *Container) newGenerationCommitter(sandbox safedisk.Sandbox) (*generator_domain.GenerationCommitter, error) {
	files, err := generator_adapters.NewSandboxGenerationFileStore(sandbox)
	if err != nil {
		return nil, fmt.Errorf("creating the generation file store: %w", err)
	}
	scripts, err := c.getProductionScriptSink()
	if err != nil {
		return nil, err
	}
	seoService, _, err := c.createGeneratorSEO()
	if err != nil {
		return nil, err
	}
	committer, err := generator_domain.NewGenerationCommitter(generator_domain.GenerationCommitPorts{
		Files:   files,
		Scripts: scripts,
		SEO:     seoService,
	}, generator_domain.WithMaxJournalEntries(deref(c.serverConfig.Build.GenerationCommitMaxFiles, generator_domain.DefaultMaxJournalEntries)),
		generator_domain.WithMaxJournalBytes(deref(c.serverConfig.Build.GenerationCommitMaxJournalBytes, generator_domain.DefaultMaxJournalBytes)))
	if err != nil {
		return nil, fmt.Errorf("creating the generation committer: %w", err)
	}
	return committer, nil
}

// createGeneratorSEO selects the configured SEO service and translator or their disabled
// equivalents.
//
// Returns generator_domain.SEOServicePort which writes the SEO artefacts.
// Returns generator_domain.SEOViewTranslatorPort which builds the view it reads.
// Returns error when the SEO service is configured but cannot be initialised.
func (c *Container) createGeneratorSEO() (generator_domain.SEOServicePort, generator_domain.SEOViewTranslatorPort, error) {
	seoService, err := c.GetSEOService()
	if err != nil {
		return nil, nil, fmt.Errorf("initialising the SEO service for the generator: %w", err)
	}
	if seoService == nil {
		return generator_domain.DisabledSEOService(), generator_domain.DisabledSEOViewTranslator(), nil
	}
	return seoService, seo_adapters.NewProjectViewTranslator(c.GetWebsiteConfig().I18n.Locales), nil
}

// SetTypeInspectorMaxCachedBuilds sets the default inspector's cache limit before the
// inspector is first requested.
//
// Takes maxBuilds (int) which is the number of builds to keep; zero or less uses the
// inspector's default.
func (c *Container) SetTypeInspectorMaxCachedBuilds(maxBuilds int) {
	c.typeInspectorMaxCachedBuilds = maxBuilds
}

// SetTypeInspectorMaxResidentModules sets how many modules the default inspector keeps a
// resident type session for, before the inspector is first requested.
//
// Takes count (int) which is the number of modules. Zero or less uses the inspector's
// default.
func (c *Container) SetTypeInspectorMaxResidentModules(count int) {
	c.typeInspectorMaxResidentModules = count
}

// ReleaseTypeSessions drops the type inspector's resident type sessions, keeping its
// cached builds.
//
// Returns int which is the number of sessions dropped, or zero when the inspector cannot
// be created.
func (c *Container) ReleaseTypeSessions(ctx context.Context) int {
	builder, err := c.GetTypeInspectorManager()
	if err != nil || builder == nil {
		return 0
	}
	return builder.ReleaseTypeSessions(ctx)
}

// GetTypeInspectorManager returns the type inspection manager, creating it if needed.
//
// Returns *inspector_domain.TypeBuilder which provides type inspection.
// Returns error when the manager cannot be created.
func (c *Container) GetTypeInspectorManager() (*inspector_domain.TypeBuilder, error) {
	c.typeInspectorBuilderOnce.Do(func() {
		ctx, l := logger_domain.From(c.GetAppContext(), log)
		if c.typeInspectorBuilderOverride != nil {
			l.Internal(ctx, "Using provided TypeInspectorManager override.")
			c.typeInspectorBuilder = c.typeInspectorBuilderOverride
			return
		}
		c.createDefaultTypeInspectorManager()
	})
	return c.typeInspectorBuilder, c.typeInspectorBuilderErr
}

// createDefaultTypeInspectorManager sets up the type inspector builder with default
// settings.
func (c *Container) createDefaultTypeInspectorManager() {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Internal(ctx, "Creating default TypeInspectorManager...")
	serverConfig := c.serverConfig
	cacheDir, cacheDirErr := resolveTypeInspectorCacheDir(deref(serverConfig.Paths.BaseDir, "."))
	if cacheDirErr != nil {
		c.typeInspectorBuilderErr = fmt.Errorf("resolving type inspector cache directory: %w", cacheDirErr)
		return
	}

	var provider inspector_domain.TypeDataProvider
	cacheSandbox, err := c.createSandbox("type-inspector-cache", cacheDir, safedisk.ModeReadWrite)
	if err != nil {
		l.Warn(ctx, "Type inspector disk cache unavailable (read-only filesystem?); continuing without it, so type inspection recomputes instead of caching",
			logger_domain.String("cacheDir", cacheDir), logger_domain.Error(err))
	} else if c.typeDataProvider != nil {
		provider = c.typeDataProvider(cacheSandbox)
	} else {
		provider, err = createTypeDataProviderFromConfig(cacheSandbox, c.typeCacheRetentionPolicy(), c.typeCacheMaxFileBytes())
		if err != nil {
			c.typeInspectorBuilderErr = fmt.Errorf("creating type data provider: %w", err)
			return
		}
	}

	resolver, err := c.newChainedModuleResolver()
	if err != nil {
		c.typeInspectorBuilderErr = fmt.Errorf("creating module resolver for type inspector: %w", err)
		return
	}
	if err := resolver.DetectLocalModule(c.GetAppContext()); err != nil {
		c.typeInspectorBuilderErr = fmt.Errorf("could not detect Go module for type inspector: %w", err)
		return
	}
	var builderOptions []inspector_domain.TypeBuilderOption
	if sandboxFactory, factoryErr := c.GetSandboxFactory(); factoryErr == nil {
		builderOptions = append(builderOptions, inspector_domain.WithBuilderSandboxFactory(sandboxFactory))
	}
	if provider != nil {
		builderOptions = append(builderOptions, inspector_domain.WithProvider(provider))
	}
	if c.typeInspectorMaxCachedBuilds > 0 {
		builderOptions = append(builderOptions, inspector_domain.WithMaxCachedBuilds(c.typeInspectorMaxCachedBuilds))
	}
	if c.typeInspectorMaxResidentModules > 0 {
		builderOptions = append(builderOptions, inspector_domain.WithMaxResidentModules(c.typeInspectorMaxResidentModules))
	}
	builderOptions = append(builderOptions,
		inspector_domain.WithUniverseFingerprinter(c.getUniverseFingerprinter()),
		inspector_domain.WithWorkBudget(c.getWorkBudget()),
	)
	c.typeInspectorBuilder = inspector_domain.NewTypeBuilder(
		c.typeInspectorConfig(c.defaultTypeInspectorBaseDir(), resolver.GetModuleName()),
		builderOptions...,
	)
}

// typeInspectorConfig supplies common package loading settings for type inspection and
// universe keys.
//
// Takes baseDir (string) which is the module root.
// Takes moduleName (string) which is the module path.
//
// Returns inspector_dto.Config which is the configuration.
func (c *Container) typeInspectorConfig(baseDir string, moduleName string) inspector_dto.Config {
	return inspector_dto.Config{
		BaseDir:              baseDir,
		ModuleName:           moduleName,
		BuildFlags:           inspector_dto.AnalysisBuildFlags,
		UseStandardLoader:    c.useStandardLoader,
		TolerateTypeErrors:   true,
		MaxParseWorkers:      nil,
		GOOS:                 "",
		GOARCH:               "",
		GOCACHE:              "",
		GOMODCACHE:           "",
		ExportCacheDirectory: cmp.Or(c.typeExportCacheDirectory, deref(c.serverConfig.Build.TypeExportCacheDirectory, "")),
		GoListTimeout:        time.Duration(deref(c.serverConfig.Build.TypeLoadGoListTimeout, 0)) * time.Second,
		MaxGoListOutputBytes: deref(c.serverConfig.Build.TypeLoadMaxGoListOutputBytes, 0),
		LoadWorkers:          deref(c.serverConfig.Build.TypeLoadWorkers, 0),
		MaxExportCacheBytes:  deref(c.serverConfig.Build.TypeExportCacheMaxBytes, 0),
		DisableListingCache:  deref(c.serverConfig.Build.TypeLoadDisableListingCache, false),
	}
}

// defaultTypeInspectorBaseDir returns the configured project base directory.
//
// Returns string which is the base directory, "." when unset.
func (c *Container) defaultTypeInspectorBaseDir() string {
	return deref(c.serverConfig.Paths.BaseDir, ".")
}

// GetCollectionService returns the collection service, initialising it if needed. The
// collection service is responsible for processing GetCollection() calls detected by the
// type resolver during template annotation.
//
// Returns collection_domain.CollectionService which handles collection processing for
// template annotation.
// Returns error when the service fails to initialise.
func (c *Container) GetCollectionService() (collection_domain.CollectionService, error) {
	c.collectionServiceOnce.Do(func() {
		c.createDefaultCollectionService()
	})
	return c.collectionService, c.collectionServiceErr
}

// createDefaultCollectionService sets up the collection service with default settings and
// stores any error in the container.
func (c *Container) createDefaultCollectionService() {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Internal(ctx, "Creating default CollectionService...")
	service, err := createCollectionService(c)
	if err != nil {
		c.collectionServiceErr = err
		l.Error(ctx, "Failed to create collection service", logger_domain.Error(err))
		return
	}
	c.collectionService = service
	shutdown.Register(c.GetAppContext(), "CollectionService", func(_ context.Context) error {
		return service.Close()
	})
	initHybridCache(c)
}

// GetSearchService returns the search service, initialising it if needed. The search
// service provides full-text search functionality for static collections using pre-built
// FlatBuffer search indexes.
//
// Returns collection_domain.SearchServicePort which is the search service.
// Returns error when the search service cannot be initialised.
func (c *Container) GetSearchService() (collection_domain.SearchServicePort, error) {
	c.searchServiceOnce.Do(func() {
		c.markServiceResolved(serviceNameSearch)
		c.createDefaultSearchService()
	})
	return c.searchService, c.searchServiceErr
}

// createDefaultSearchService sets up the search service with default settings, or uses an
// override if one has been provided.
func (c *Container) createDefaultSearchService() {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	if c.searchServiceOverride != nil {
		c.searchService = c.searchServiceOverride
		l.Internal(ctx, "Using overridden SearchService")
		return
	}

	l.Internal(ctx, "Creating default SearchService...")
	c.searchService = collection_domain.NewSearchService()
}

// SetSearchService sets a custom search service implementation. This is typically used
// for testing with mock implementations.
//
// Takes service (collection_domain.SearchServicePort) which is the search service to use.
func (c *Container) SetSearchService(service collection_domain.SearchServicePort) {
	if !c.applyServiceOverride(serviceNameSearch, service, func() { c.searchServiceOverride = service }) {
		return
	}
}

// publishRuntimeServices publishes the global container's search service for generated
// code, and its renderer for tools such as layout position extraction that render page
// bodies outside a request.
//
// The renderer is withdrawn when the container shuts down, so no tool renders with
// dependencies that have been closed.
func (c *Container) publishRuntimeServices() {
	if globalContainer.Load() != c {
		return
	}
	runtimeservices.SetSearchServiceSource(c.GetSearchService)
	runtimeservices.SetBodyRendererSource(c.appBodyRenderer)
	shutdown.Register(c.GetAppContext(), "RuntimeBodyRenderer", c.withdrawRuntimeBodyRenderer)
}

// withdrawRuntimeBodyRenderer withdraws the renderer that publishRuntimeServices
// published, when this container is still the global one.
//
// Returns error which is always nil; the signature matches a shutdown cleanup function.
func (c *Container) withdrawRuntimeBodyRenderer(context.Context) error {
	if globalContainer.Load() == c {
		runtimeservices.SetBodyRendererSource(nil)
	}
	return nil
}

// appBodyRenderer returns the container's renderer as a body renderer.
//
// Returns runtimeservices.BodyRenderer which is the renderer, or nil when the renderer
// cannot render compiled bodies to a string.
func (c *Container) appBodyRenderer() runtimeservices.BodyRenderer {
	renderer, ok := c.GetRenderer().(runtimeservices.BodyRenderer)
	if !ok {
		return nil
	}
	return renderer
}

// resolveTypeInspectorCacheDir resolves a writable directory for the type inspector's
// on-disk cache.
//
// The cache normally lives under the project base directory at .piko/cache/types. When
// the base directory resolves to a filesystem root, which happens when an editor launches
// the language server with a working directory of "/" while the base directory keeps its
// relative default, that location is not writable for an unprivileged process. The
// per-user cache directory is used as a fallback in that case.
//
// Takes baseDir (string) which is the configured project base directory.
//
// Returns string which is the absolute directory to use for the type inspector cache.
// Returns error when the base directory cannot be made absolute or no fallback cache
// directory is available.
func resolveTypeInspectorCacheDir(baseDir string) (string, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("making base directory %q absolute: %w", baseDir, err)
	}

	if !isFilesystemRoot(absBase) {
		return filepath.Join(absBase, ".piko", "cache", "types"), nil
	}

	userCacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("base directory %q is a filesystem root and no user cache directory is available: %w", absBase, err)
	}
	return filepath.Join(userCacheDir, "piko", "cache", "types"), nil
}

// isFilesystemRoot reports whether dir is a filesystem root such as "/" or "C:\\".
//
// Takes dir (string) which is the directory path to test.
//
// Returns bool which is true when dir is its own parent, which marks it as a root.
func isFilesystemRoot(dir string) bool {
	cleaned := filepath.Clean(dir)
	return filepath.Dir(cleaned) == cleaned
}

// typeCacheRetentionPolicy returns the persisted type cache's retention budget, with the
// configured bounds over the defaults.
//
// Returns inspector_adapters.TypeCacheRetentionPolicy which holds the bounds.
func (c *Container) typeCacheRetentionPolicy() inspector_adapters.TypeCacheRetentionPolicy {
	policy := inspector_adapters.DefaultTypeCacheRetentionPolicy()
	policy.MaxTotalBytes = int64(deref(c.serverConfig.Build.TypeCacheMaxBytes, int(policy.MaxTotalBytes)))
	policy.MaxEntriesPerModule = deref(c.serverConfig.Build.TypeCacheMaxEntriesPerModule, policy.MaxEntriesPerModule)
	return policy
}

// typeCacheMaxFileBytes returns the largest persisted type cache file read back.
//
// Returns int64 which is the configured bound, or zero to keep the cache's default.
func (c *Container) typeCacheMaxFileBytes() int64 {
	return deref(c.serverConfig.Build.TypeCacheMaxFileBytes, 0)
}

// createTypeDataProviderFromConfig creates a FlatBuffer type data provider.
//
// Takes sandbox (safedisk.Sandbox) which provides safe file system access.
// Takes policy (inspector_adapters.TypeCacheRetentionPolicy) which bounds the cache
// directory.
// Takes maxFileBytes (int64) which limits the bytes read from each cache file. A
// non-positive limit keeps the default.
//
// Returns inspector_domain.TypeDataProvider which is the configured provider.
// Returns error when creation fails.
func createTypeDataProviderFromConfig(sandbox safedisk.Sandbox, policy inspector_adapters.TypeCacheRetentionPolicy, maxFileBytes int64) (inspector_domain.TypeDataProvider, error) {
	return inspector_adapters.NewFlatBufferCache(sandbox, inspector_adapters.WithFlatBufferCacheRetention(policy),
		inspector_adapters.WithFlatBufferCacheMaxFileBytes(maxFileBytes)), nil
}
