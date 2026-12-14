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

// This file contains lifecycle service related container methods. The lifecycle service
// manages asset seeding, file watching, and build notification handling.

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/wdk/clock"
)

// lifecycleServiceConfig holds configuration for creating a lifecycle service. Some
// dependencies like WatcherAdapter and RouterManager are daemon-specific and must be
// provided when building the service.
type lifecycleServiceConfig struct {
	// WatcherAdapter monitors file system changes; nil turns off file watching.
	WatcherAdapter lifecycle_domain.FileSystemWatcher

	// InterpretedOrchestrator manages interpreted builds; nil for compiled modes.
	InterpretedOrchestrator lifecycle_domain.InterpretedBuildOrchestrator

	// DevEventNotifier broadcasts build-complete events to connected browsers via SSE. Nil
	// in production mode.
	DevEventNotifier lifecycle_domain.RebuildNotifier

	// SchemaDiagnosticNotifier reports schema diagnostics to browsers and is nil in
	// production.
	SchemaDiagnosticNotifier lifecycle_domain.SchemaDiagnosticNotifier

	// Publisher applies builds to the interpreted runner and router when configured.
	Publisher *lifecycle_domain.GenerationPublisher

	// Clock provides time functions; nil uses the real system clock.
	Clock clock.Clock

	// InitialEntryPoints lists discovered entry points, or is nil for production serving.
	InitialEntryPoints []annotator_dto.EntryPoint

	// PathsConfig holds the resolved source directory paths for the lifecycle service,
	// projected from the source layout by NewLifecyclePathsConfig.
	PathsConfig lifecycle_domain.LifecyclePathsConfig
}

// createLifecycleService creates a new lifecycle service with the container's services
// and the provided configuration.
//
// The lifecycle service is responsible for:
//   - Initial asset seeding and config loading
//   - File system watching (in dev modes)
//   - Build notification handling
//   - Post-startup garbage collection scheduling
//
// Takes role (lifecycleRole) which selects the services required by the run mode.
// Takes config (*lifecycleServiceConfig) which provides daemon-specific dependencies.
//
// Returns lifecycle_domain.LifecycleService which manages the build-to-runtime lifecycle.
// Returns error when required services cannot be resolved.
func (c *Container) createLifecycleService(role lifecycleRole, config *lifecycleServiceConfig) (lifecycle_domain.LifecycleService, error) {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Internal(ctx, "Creating LifecycleService...")

	registryService, err := c.GetRegistryService()
	if err != nil {
		return nil, fmt.Errorf("failed to get registry service for lifecycle: %w", err)
	}

	resolver, err := c.GetResolver()
	if err != nil {
		return nil, fmt.Errorf("failed to get resolver for lifecycle: %w", err)
	}

	dependencies := c.newLifecycleServiceDependencies(config, registryService, resolver)
	if err := c.wireLifecycleRole(role, dependencies); err != nil {
		return nil, err
	}

	if captchaService, captchaErr := c.GetCaptchaService(); captchaErr == nil {
		dependencies.CaptchaService = captchaService
	} else {
		l.Internal(ctx, "Captcha service not available for lifecycle", logger_domain.Error(captchaErr))
	}

	service := lifecycle_domain.NewLifecycleService(dependencies)

	shutdown.Register(c.GetAppContext(), "LifecycleService", func(ctx context.Context) error {
		return service.Stop(ctx)
	})

	l.Internal(ctx, "LifecycleService created and registered for shutdown")
	return service, nil
}

// newLifecycleServiceDependencies assembles the lifecycle service dependencies from the
// container's services and the daemon-specific configuration.
//
// Takes serviceConfig (*lifecycleServiceConfig) which provides the daemon-specific
// dependencies.
// Takes registryService (registry_domain.RegistryService) which manages artefacts.
// Takes resolver (resolver_domain.ResolverPort) which resolves import paths.
//
// Returns *lifecycle_domain.LifecycleServiceDependencies which holds the common
// dependencies before role-specific services are added.
func (c *Container) newLifecycleServiceDependencies(
	serviceConfig *lifecycleServiceConfig,
	registryService registry_domain.RegistryService,
	resolver resolver_domain.ResolverPort,
) *lifecycle_domain.LifecycleServiceDependencies {
	renderRegistry := c.GetRenderRegistry()
	renderer := c.GetRenderer()
	lifecycleClock := serviceConfig.Clock
	if lifecycleClock == nil {
		lifecycleClock = clock.RealClock()
	}

	return &lifecycle_domain.LifecycleServiceDependencies{
		PathsConfig:              serviceConfig.PathsConfig,
		RegistryService:          registryService,
		CoordinatorService:       nil,
		Resolver:                 resolver,
		RenderRegistryPort:       renderRegistry,
		Renderer:                 renderer,
		Clock:                    lifecycleClock,
		WebsiteConfig:            c.websiteConfig,
		WatcherAdapter:           serviceConfig.WatcherAdapter,
		ProductionMode:           c.isProductionMode(),
		RegistryBlobsReadOnly:    c.registryBlobsReadOnly(),
		InterpretedOrchestrator:  serviceConfig.InterpretedOrchestrator,
		DevEventNotifier:         serviceConfig.DevEventNotifier,
		SchemaDiagnosticNotifier: serviceConfig.SchemaDiagnosticNotifier,
		SchemaRegenerator:        nil,
		SchemaReloadLimits:       c.schemaReloadLimits(),
		DiagnosticOutput:         nil,
		Publisher:                serviceConfig.Publisher,
		StyleDependencies:        nil,
		ArtefactReconciler:       c.startupArtefactReconciler(),
		ComponentRegistry:        c.GetComponentRegistry(),
		ExternalComponents:       c.externalComponents,
		AssetPipeline:            nil,
		InitialEntryPoints:       serviceConfig.InitialEntryPoints,
		FileSystem:               nil,
		CaptchaService:           nil,
	}
}

// wireLifecycleRole configures build coordination and asset processing for a lifecycle
// role.
//
// Development roles use the coordinator and process assets when blobs are writable.
// Production serving ignores sources beside the binary.
//
// Takes role (lifecycleRole) which names the origin.
// Takes dependencies (*lifecycle_domain.LifecycleServiceDependencies) which receives the
// collaborators.
//
// Returns error when the coordinator or the asset pipeline cannot be built.
func (c *Container) wireLifecycleRole(role lifecycleRole, dependencies *lifecycle_domain.LifecycleServiceDependencies) error {
	if !role.buildsFromSources() {
		c.logIgnoredSourcesInServe()
		return nil
	}

	coordinatorService, err := c.GetCoordinatorService()
	if err != nil {
		return fmt.Errorf("failed to get coordinator service for lifecycle: %w", err)
	}
	dependencies.CoordinatorService = coordinatorService
	dependencies.StyleDependencies = coordinatorService
	if role == roleCompiledDev {
		if err := c.wireSchemaReload(dependencies); err != nil {
			return err
		}
	}

	if c.registryBlobsReadOnly() {
		return nil
	}
	pipeline, err := c.newAssetPipeline(c.GetAppContext())
	if err != nil {
		return fmt.Errorf("failed to create asset pipeline for lifecycle: %w", err)
	}
	dependencies.AssetPipeline = pipeline
	return nil
}

// wireSchemaReload enables schema regeneration on save for compiled dev mode.
//
// Takes dependencies (*lifecycle_domain.LifecycleServiceDependencies) which receives the
// schema regenerator and the diagnostic output.
//
// Returns error when the schema generation service cannot be created.
func (c *Container) wireSchemaReload(dependencies *lifecycle_domain.LifecycleServiceDependencies) error {
	service, err := c.GetSchemaGenerationService()
	if err != nil {
		return fmt.Errorf("failed to get schema generation service for lifecycle: %w", err)
	}
	dependencies.SchemaRegenerator = lifecycle_adapters.NewSchemaRegenerator(service, dependencies.PathsConfig.BaseDir)
	dependencies.DiagnosticOutput = c.diagnosticOutput()
	return nil
}
