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
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"go.opentelemetry.io/otel/codes"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/captcha/captcha_dto"
	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/storage/storage_adapters/presign_http"
	"piko.sh/piko/internal/storage/storage_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// defaultActionMaxBodyBytes is the fallback limit for action request bodies (1 MiB).
	defaultActionMaxBodyBytes = int64(1_048_576)

	// defaultMaxMultipartFormBytes is the fallback limit for multipart form data (32 MiB).
	defaultMaxMultipartFormBytes = int64(33_554_432)

	// defaultMaxSSEDurationSeconds is the default maximum lifetime for SSE connections (30
	// minutes), preventing indefinite connection holding while being generous for
	// long-running streams.
	defaultMaxSSEDurationSeconds = 1800

	// defaultActionResponseCacheMaxBytes is the default byte cap on the action-response
	// cache.
	defaultActionResponseCacheMaxBytes = uint64(256 << 20)

	// defaultActionResponseCacheMaxTTL is the upper-bound write expiration for the action
	// response cache. Individual actions override this with their own TTL via
	// SetExpiresAfter, but otter requires a non-nil ExpiryCalculator for per-entry
	// expiration to function.
	defaultActionResponseCacheMaxTTL = 1 * time.Hour

	// defaultArtefactMetadataCacheMaxEntries is the maximum number of entries in the
	// artefact metadata cache.
	defaultArtefactMetadataCacheMaxEntries = 500

	// defaultArtefactMetadataCacheTTL is how long artefact metadata stays cached before
	// expiring (5 minutes).
	defaultArtefactMetadataCacheTTL = 5 * time.Minute

	// defaultCacheWriteConcurrency is how many cache writes the page cache middleware runs
	// at once.
	defaultCacheWriteConcurrency = 5
)

// routerOperation holds state and dependencies for a single router build.
type routerOperation struct {
	// store provides read-only access to manifests for cache middleware and routing.
	store templater_domain.ManifestStoreView

	// templaterService renders HTML templates for HTTP responses.
	templaterService templater_domain.TemplaterService

	// renderRegistry provides template rendering for HTTP responses.
	renderRegistry render_domain.RegistryPort

	// services holds the request-path services, resolved once.
	services *requestPathServices

	// devEventsBroadcaster serves the /_piko/dev/events SSE endpoint; nil in production
	// mode.
	devEventsBroadcaster http.Handler

	// devAPIHandler serves the /_piko/dev/api/* REST endpoints; nil in production mode.
	devAPIHandler daemon_domain.DevAPIHandlerPort

	// devPreviewHandler serves the /_piko/dev/preview/* endpoints; nil in production mode.
	devPreviewHandler daemon_domain.DevPreviewHandlerPort

	// container provides access to application services.
	container *Container

	// dependencies holds the external dependencies needed to build the router.
	dependencies *Dependencies

	// cspConfig holds the CSP settings defined at startup; these do not change.
	cspConfig security_dto.CSPRuntimeConfig

	// disableHTTPCache disables aggressive HTTP caching on static assets. Set to true in dev
	// mode so that ETags are revalidated on every request.
	disableHTTPCache bool
}

// execute runs the steps to build the router.
//
// Returns http.Handler which is the fully set up router ready to serve requests.
// Returns error when service resolution or router building fails.
func (op *routerOperation) execute(ctx context.Context) (http.Handler, error) {
	spanCtx, span, l := log.Span(ctx, "bootstrap.routerOperation.execute")
	defer span.End()

	l.Internal(spanCtx, "Starting to build the main HTTP router...")

	if err := op.resolveServices(ctx); err != nil {
		return nil, fmt.Errorf("resolving router services: %w", err)
	}

	finalRouter, err := op.buildFinalRouter(ctx)
	if err != nil {
		return nil, fmt.Errorf("building final router: %w", err)
	}

	span.SetStatus(codes.Ok, "Router built successfully")
	l.Internal(spanCtx, "HTTP router built")
	return finalRouter, nil
}

// resolveServices fetches all required service dependencies from the DI container and
// sets up the variant generator.
//
// Returns error when any required service cannot be resolved.
func (op *routerOperation) resolveServices(ctx context.Context) error {
	_, l := logger_domain.From(ctx, log)

	services, err := op.container.resolveRequestPathServices(ctx)
	if err != nil {
		return fmt.Errorf("resolving request-path services for router: %w", err)
	}
	shutdown.Register(op.container.GetAppContext(), "RequestPathServices", services.Close)
	op.services = services
	op.renderRegistry = op.container.GetRenderRegistry()

	l.Internal(ctx, "All core services for router resolved successfully.")
	return nil
}

// buildFinalRouter builds the complete HTTP handler with all middleware and routes.
//
// Returns http.Handler which is the fully set up router ready for use.
// Returns error when the router fails to build.
func (op *routerOperation) buildFinalRouter(ctx context.Context) (http.Handler, error) {
	ctx, l := logger_domain.From(ctx, log)

	cacheMiddleware := op.createCacheMiddleware(ctx)
	op.mountApplicationRoutes(ctx, cacheMiddleware)

	notFoundHandler := daemon_adapters.NewNotFoundHandler(
		op.dependencies.AppRouter,
		&daemon_domain.HTTPHandlerDependencies{
			Templater: op.templaterService,
		},
		op.store,
		&op.container.websiteConfig,
	)

	builder := daemon_adapters.NewHTTPRouterBuilder(op.services.artefactCache, op.services.instanceRelease)
	finalRouter, err := builder.BuildRouter(
		ctx,
		op.buildRouterConfig(ctx),
		daemon_domain.RouterDependencies{
			RegistryService:        op.services.registry,
			UserRouter:             op.dependencies.AppRouter,
			NotFoundHandler:        notFoundHandler,
			VariantGenerator:       op.services.variantGenerator,
			CSPConfig:              op.cspConfig,
			PresignUploadHandler:   op.services.presignUpload,
			PresignDownloadHandler: op.services.presignDownload,
			PublicDownloadHandler:  op.services.publicDownload,
			RateLimitService:       op.services.rateLimit,
			AuthProvider:           op.services.authProvider,
			AuthGuardConfig:        op.services.authGuardConfig,
			AnalyticsService:       op.services.analytics,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to build the final top-level router: %w", err)
	}
	shutdown.Register(ctx, "RouterBuilder", func(_ context.Context) error {
		builder.Close()
		return nil
	})
	l.Internal(ctx, "Top-level router with system middleware and routes has been built.")

	return finalRouter, nil
}

// subscribeArtefactInvalidation connects lifecycle events to artefact metadata and
// derived caches.
//
// Takes artefactMetaCache (cache_domain.Cache) which is the artefact-metadata cache, or
// nil when it is unavailable.
func (c *Container) subscribeArtefactInvalidation(ctx context.Context, artefactMetaCache cache_domain.Cache[string, *registry_dto.ArtefactMeta]) {
	ctx, l := logger_domain.From(ctx, log)

	eventBus, err := c.GetEventBus()
	if err != nil {
		l.Warn(ctx, "Failed to get event bus, artefact cache invalidation disabled",
			logger_domain.Error(err))
		return
	}

	if subscribeErr := daemon_adapters.SubscribeArtefactMetadataInvalidation(ctx, eventBus, artefactMetaCache, c.artefactInvalidators()...); subscribeErr != nil {
		l.Warn(ctx, "Failed to subscribe artefact cache invalidation",
			logger_domain.Error(subscribeErr))
	}
}

// artefactInvalidators returns the components outside the artefact-metadata cache that
// cache artefact-derived data, so the artefact event subscriber can tell them when an
// artefact changes. Today that is the render registry, which caches parsed SVGs and serve
// paths.
//
// Returns []daemon_adapters.ArtefactInvalidator which lists the invalidators, or nil when
// the render registry keeps no such cache.
func (c *Container) artefactInvalidators() []daemon_adapters.ArtefactInvalidator {
	if invalidator, ok := c.GetRenderRegistry().(daemon_adapters.ArtefactInvalidator); ok {
		return []daemon_adapters.ArtefactInvalidator{invalidator}
	}
	return nil
}

// createCacheMiddleware creates and returns the cache middleware.
//
// Returns *daemon_adapters.CacheMiddleware which handles caching for requests.
func (op *routerOperation) createCacheMiddleware(ctx context.Context) *daemon_adapters.CacheMiddleware {
	_, l := logger_domain.From(ctx, log)

	cacheMiddleware := daemon_adapters.NewCacheMiddleware(
		buildCacheMiddlewareConfig(op.cspConfig, op.container.registryBlobsReadOnly(), op.container.coreRuntimeBuild,
			deref(op.container.serverConfig.Network.MaxCacheablePageBytes, 0), op.container.FrameworkAssets().PageCacheKey()),
		op.store,
		op.services.registry,
		op.services.capability,
		deref(op.container.serverConfig.Paths.PartialServePath, "/_piko/partials"),
	)
	if staticPageCacheTurnedOffByCSP(op.cspConfig, op.store) {
		l.Info(ctx, "Static page cache is off because the Content Security Policy uses per-request tokens")
	}
	l.Internal(ctx, "Cache middleware initialised.")
	return cacheMiddleware
}

// mountApplicationRoutes mounts all application routes from the manifest.
//
// Takes cacheMiddleware (*daemon_adapters.CacheMiddleware) which provides caching for
// route handlers.
func (op *routerOperation) mountApplicationRoutes(ctx context.Context, cacheMiddleware *daemon_adapters.CacheMiddleware) {
	ctx, l := logger_domain.From(ctx, log)

	daemon_adapters.MountRoutesFromManifest(ctx, &daemon_adapters.MountRoutesConfig{
		Router: op.dependencies.AppRouter,
		Dependencies: &daemon_domain.HTTPHandlerDependencies{
			Templater: op.templaterService,
		},
		Store:               op.store,
		CSRFService:         op.services.csrf,
		RouteSettings:       buildRouteSettings(&op.container.serverConfig),
		SiteSettings:        &op.container.websiteConfig,
		Actions:             op.container.GetActionRegistry(),
		CacheMiddleware:     cacheMiddleware.Handle,
		RateLimitService:    op.services.rateLimit,
		RateLimitConfig:     NewRateLimitValues(&op.container.serverConfig.Security.RateLimit),
		AuthGuardConfig:     op.services.authGuardConfig,
		ActionResponseCache: op.services.actionResponseCache,
		CaptchaService:      op.services.captcha,
		SpamDetectService:   op.services.spamDetect,
	})
	l.Internal(ctx, "All dynamic application routes from manifest have been mounted.")
}

// buildRouterConfig constructs the typed RouterConfig from the server configuration with
// any container-level overrides applied.
//
// Returns *daemon_domain.RouterConfig which contains exactly the fields the router needs.
func (op *routerOperation) buildRouterConfig(ctx context.Context) *daemon_domain.RouterConfig {
	return op.container.newRouterConfig(ctx, devRouterHandlers{
		eventsBroadcaster: op.devEventsBroadcaster,
		apiHandler:        op.devAPIHandler,
		previewHandler:    op.devPreviewHandler,
	}, op.disableHTTPCache)
}

// devRouterHandlers holds optional dev-mode handlers passed to buildRouter.
type devRouterHandlers struct {
	// eventsBroadcaster serves the /_piko/dev/events SSE endpoint.
	eventsBroadcaster http.Handler

	// apiHandler serves the /_piko/dev/api/* REST endpoints.
	apiHandler daemon_domain.DevAPIHandlerPort

	// previewHandler serves the /_piko/dev/preview/* endpoints.
	previewHandler daemon_domain.DevPreviewHandlerPort
}

// actionResponseWeigher returns the byte cost of an action response cache entry as the
// sum of key and value lengths.
//
// Takes key (string) which is the cache key.
// Takes value ([]byte) which is the cached response payload.
//
// Returns uint32 which is the entry weight in bytes, clamped to the maximum uint32 value
// when the total would overflow.
func actionResponseWeigher(key string, value []byte) uint32 {
	total := len(key) + len(value)
	return safeconv.IntToUint32(total)
}

// buildRouter creates the HTTP router for the application.
//
// This is the main entry point for building the router. It creates a routerOperation with
// the given settings and runs it to produce the final handler.
//
// Takes dependencies (*Dependencies) which provides the application dependencies.
// Takes c (*Container) which holds the dependency injection container.
// Takes store (ManifestStoreView) which provides access to manifest data.
// Takes templaterService (TemplaterService) which handles template rendering.
// Takes disableHTTPCache (bool) which serves static assets with a revalidating cache
// policy instead of the long-lived one.
// Takes devHandlers (*devRouterHandlers) which provides optional dev-mode handlers; nil
// in production mode.
//
// Returns http.Handler which is the configured router ready to serve requests.
// Returns error when the router operation fails to run.
func buildRouter(
	ctx context.Context,
	dependencies *Dependencies,
	c *Container,
	store templater_domain.ManifestStoreView,
	templaterService templater_domain.TemplaterService,
	disableHTTPCache bool,
	devHandlers *devRouterHandlers,
) (http.Handler, error) {

	cspConfig := buildCSPRuntimeConfig(c)

	operation := &routerOperation{
		services:             nil,
		dependencies:         dependencies,
		container:            c,
		store:                store,
		templaterService:     templaterService,
		cspConfig:            cspConfig,
		disableHTTPCache:     disableHTTPCache,
		renderRegistry:       nil,
		devEventsBroadcaster: nil,
		devAPIHandler:        nil,
		devPreviewHandler:    nil,
	}

	if devHandlers != nil {
		operation.devEventsBroadcaster = devHandlers.eventsBroadcaster
		operation.devAPIHandler = devHandlers.apiHandler
		operation.devPreviewHandler = devHandlers.previewHandler
	}

	return operation.execute(ctx)
}

// buildCacheMiddlewareConfig builds the cache middleware settings. The static page cache
// is off when the Content Security Policy uses per-request tokens, because a stored page
// would carry the token of an earlier response.
//
// Takes cspConfig (security_dto.CSPRuntimeConfig) which is the policy the server sends.
// Takes persistenceDisabled (bool) which is true when rendered pages cannot be stored.
// Takes coreRuntimeBuild (daemon_frontend.CoreRuntimeBuild) which is the core runtime
// build the server sends, whose SRI hash cached pages carry.
// Takes maxCacheablePageBytes (int64) which bounds the raw page bytes the cache buffers;
// zero or less keeps the middleware default.
// Takes frameworkCacheKey (string) which identifies the framework asset selection, so a
// cached page is never served with framework URLs or integrity from another selection.
//
// Returns daemon_adapters.CacheMiddlewareConfig which holds the settings.
func buildCacheMiddlewareConfig(
	cspConfig security_dto.CSPRuntimeConfig,
	persistenceDisabled bool,
	coreRuntimeBuild daemon_frontend.CoreRuntimeBuild,
	maxCacheablePageBytes int64,
	frameworkCacheKey string,
) daemon_adapters.CacheMiddlewareConfig {
	return daemon_adapters.CacheMiddlewareConfig{
		FrameworkCacheKey:           frameworkCacheKey,
		CacheWriteConcurrency:       defaultCacheWriteConcurrency,
		MaxCacheablePageBytes:       maxCacheablePageBytes,
		MaxRememberedOversizedPages: 0,
		PersistenceDisabled:         persistenceDisabled,
		StreamCompressionLevel:      0,
		CSPUsesRequestTokens:        cspConfig.UsesRequestTokens,
		CoreRuntimeBuild:            coreRuntimeBuild,
	}
}

// staticPageCacheTurnedOffByCSP reports whether the Content Security Policy turns off a
// static page cache that some page could use. Only a page with a cache policy can be
// static, so a site without one loses nothing and is not told about it.
//
// Takes cspConfig (security_dto.CSPRuntimeConfig) which is the policy the server sends.
// Takes store (templater_domain.ManifestStoreView) which lists the site's pages.
//
// Returns bool which is true when the policy uses request tokens and a page has a cache
// policy.
func staticPageCacheTurnedOffByCSP(cspConfig security_dto.CSPRuntimeConfig, store templater_domain.ManifestStoreView) bool {
	if !cspConfig.UsesRequestTokens || store == nil {
		return false
	}
	return slices.ContainsFunc(store.GetKeys(), func(key string) bool {
		entry, found := store.GetPageEntry(key)
		return found && entry.GetHasCachePolicy()
	})
}

// buildCSPRuntimeConfig builds the Content Security Policy runtime settings from the
// container's CSP builder, falling back to Piko defaults when needed. Called once at
// startup and the result is passed through the router chain, so the server config stays
// unchanged.
//
// Takes c (*Container) which holds the CSP builder settings and resolved server config.
//
// Returns security_dto.CSPRuntimeConfig which contains the computed CSP settings.
func buildCSPRuntimeConfig(c *Container) security_dto.CSPRuntimeConfig {
	ctx, l := logger_domain.From(c.GetAppContext(), log)

	if builder := c.GetCSPConfig(); builder != nil {
		mergeCaptchaCSPDomains(ctx, c, builder)
		l.Internal(ctx, "Building CSP runtime config from builder",
			logger_domain.Bool("report_only", builder.IsReportOnly()),
			logger_domain.Bool("uses_request_tokens", builder.UsesRequestTokens()))
		return security_domain.RuntimeConfigForFramework(builder, c.FrameworkAssets().ImportMap())
	}

	if policy, wasSet := c.GetCSPPolicyString(); wasSet {
		l.Internal(ctx, "Using raw CSP policy string")
		return security_dto.CSPRuntimeConfig{
			Policy:            policy,
			ReportOnly:        false,
			UsesRequestTokens: false,
		}
	}

	if policy := deref(c.serverConfig.Security.Headers.ContentSecurityPolicy, ""); policy != "" {
		l.Internal(ctx, "Using CSP policy from server config")
		return security_dto.CSPRuntimeConfig{
			Policy:            policy,
			ReportOnly:        false,
			UsesRequestTokens: false,
		}
	}

	builder := security_domain.NewCSPBuilder().WithPikoDefaults()
	mergeCaptchaCSPDomains(ctx, c, builder)
	mergeGoScriptCSP(ctx, c, builder)
	l.Internal(ctx, "Using Piko default CSP policy")
	return security_domain.RuntimeConfigForFramework(builder, c.FrameworkAssets().ImportMap())
}

// mergeGoScriptCSP allows WebAssembly in script-src ('wasm-unsafe-eval') when a
// published lang="gs" component loads a wasm-browser product, and only then, so a site
// without WebAssembly keeps the stricter policy.
//
// Takes c (*Container) which provides the GoScript product store.
// Takes builder (*security_domain.CSPBuilder) which receives the source.
func mergeGoScriptCSP(ctx context.Context, c *Container, builder *security_domain.CSPBuilder) {
	store := c.GoScriptStore(ctx)
	if store == nil || !store.UsesWasm() {
		return
	}
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Allowing WebAssembly in the CSP for lang=\"gs\" components built to wasm-browser")
	allowGoScriptWasm(builder)
}

// allowGoScriptWasm adds 'wasm-unsafe-eval' to script-src while keeping every script the
// policy allowed: under Piko's defaults script-src starts from default-src ('self'), so the
// page's own scripts still load and RuntimeConfigForFramework still authorises the import
// map in script-src-elem.
//
// Takes builder (*security_domain.CSPBuilder) which receives the source.
func allowGoScriptWasm(builder *security_domain.CSPBuilder) {
	builder.ExtendScriptSrc(security_domain.WasmUnsafeEval)
}

// mergeCaptchaCSPDomains adds CSP domains from all registered captcha providers to the
// CSP builder. This allows captcha provider SDKs to load without manual CSP
// configuration.
//
// Takes c (*Container) which provides access to the captcha service and application
// context.
// Takes builder (*security_domain.CSPBuilder) which is the CSP builder to merge provider
// domains into.
func mergeCaptchaCSPDomains(ctx context.Context, c *Container, builder *security_domain.CSPBuilder) {
	ctx, l := logger_domain.From(ctx, log)

	captchaService, err := c.GetCaptchaService()
	if err != nil || !captchaService.IsEnabled() {
		return
	}

	for _, providerInfo := range captchaService.ListProviders(ctx) {
		provider, providerErr := captchaService.GetProviderByName(ctx, providerInfo.Name)
		if providerErr != nil {
			continue
		}

		requirements := provider.RenderRequirements()
		if requirements.ServerSideToken {
			continue
		}

		mergeProviderCSPDomains(builder, requirements)

		l.Internal(ctx, "Merged captcha CSP domains",
			logger_domain.String("provider", providerInfo.Name))
	}
}

// mergeProviderCSPDomains adds the CSP domains from a single captcha provider's render
// requirements to the CSP builder.
//
// Takes builder (*security_domain.CSPBuilder) which is the CSP builder to add directive
// sources to.
// Takes requirements (*captcha_dto.RenderRequirements) which contains the script, frame,
// and connect domains the provider needs.
func mergeProviderCSPDomains(builder *security_domain.CSPBuilder, requirements *captcha_dto.RenderRequirements) {
	if len(requirements.CSPScriptDomains) > 0 {
		scriptSources := make([]security_domain.Source, 0, 1+len(requirements.CSPScriptDomains))
		scriptSources = append(scriptSources, security_domain.Self)
		for _, domain := range requirements.CSPScriptDomains {
			scriptSources = append(scriptSources, security_domain.Source(domain))
		}
		builder.ScriptSrc(scriptSources...)
	}
	if len(requirements.CSPFrameDomains) > 0 {
		frameSources := make([]security_domain.Source, 0, 1+len(requirements.CSPFrameDomains))
		frameSources = append(frameSources, security_domain.Self)
		for _, domain := range requirements.CSPFrameDomains {
			frameSources = append(frameSources, security_domain.Source(domain))
		}
		builder.FrameSrc(frameSources...)
	}
	for _, domain := range requirements.CSPConnectDomains {
		builder.ConnectSrc(security_domain.Source(domain))
	}
}

// createManifestProvider selects a manifest loader that warns when the build and startup
// website configurations differ.
//
// Takes c (*Container) which provides configuration and sandbox creation.
//
// Returns pagecontract_domain.ManifestProviderPort which is the selected manifest loader.
// Returns error when the manifest format is not recognised or the manifest directory
// cannot be opened.
func createManifestProvider(ctx context.Context, c *Container) (pagecontract_domain.ManifestProviderPort, error) {
	_, l := logger_domain.From(ctx, log)

	if len(c.embeddedManifest) > 0 {
		l.Internal(ctx, "Loading component manifest from embedded bytes (embedded mode)")
		return c.checkWebsiteConfigFingerprint(pagecontract_adapters.NewPeriwinkleManifestProviderFromBytes(c.embeddedManifest,
			pagecontract_adapters.WithPeriwinkleManifestMaxBytes(c.manifestMaxBytes()))), nil
	}

	if c.embeddedPikoFS != nil {
		return nil, errors.New("WithEmbeddedPikoFolder requires WithEmbeddedManifest: the compiled manifest (dist/manifest.bin) lives outside the embedded .piko tree and must be embedded separately")
	}

	serverConfig := c.serverConfig

	distDir := filepath.Join(deref(serverConfig.Paths.BaseDir, "."), distDirName)
	manifestPath := filepath.Join(distDir, manifestFilenameBinary)
	l.Internal(ctx, "Loading component manifest", logger_domain.String("path", manifestPath))

	sandbox, err := c.createServiceSandbox("manifest-read", distDir, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("opening manifest directory %q: %w", distDir, err)
	}

	return c.checkWebsiteConfigFingerprint(pagecontract_adapters.NewPeriwinkleManifestProvider(manifestPath,
		pagecontract_adapters.WithPeriwinkleManifestMaxBytes(c.manifestMaxBytes()),
		pagecontract_adapters.WithPeriwinkleManifestSandbox(sandbox))), nil
}

// manifestMaxBytes returns the configured size limit for the compiled manifest.
//
// Returns int64 which is the limit in bytes, shared by the build and the server.
func (c *Container) manifestMaxBytes() int64 {
	return int64(deref(c.serverConfig.Build.ManifestMaxBytes, int(pagecontract_adapters.DefaultManifestMaxBytes)))
}

// buildRouteSettings constructs a RouteSettings from the server configuration,
// dereferencing pointer fields with sensible defaults that match the config struct tags.
//
// Takes serverConfig (ServerConfig) which is the loaded server configuration to extract
// route settings from.
//
// Returns daemon_adapters.RouteSettings which holds the resolved route configuration
// values.
func buildRouteSettings(serverConfig *ServerConfig) daemon_adapters.RouteSettings {
	return daemon_adapters.RouteSettings{
		E2EMode:                      deref(serverConfig.Build.E2EMode, false),
		ActionMaxBodyBytes:           deref(serverConfig.Network.ActionMaxBodyBytes, defaultActionMaxBodyBytes),
		DefaultMaxSSEDurationSeconds: deref(serverConfig.Network.DefaultMaxSSEDurationSeconds, defaultMaxSSEDurationSeconds),
		MaxMultipartFormBytes:        deref(serverConfig.Network.MaxMultipartFormBytes, defaultMaxMultipartFormBytes),
		RequestTimeoutSeconds:        deref(serverConfig.Network.RequestTimeoutSeconds, defaultRequestTimeoutSeconds),
		ActionServePath:              deref(serverConfig.Paths.ActionServePath, "/_piko/actions"),
		CSRFSecFetchSiteEnforcement:  deref(serverConfig.Security.CSRF.SecFetchSiteEnforcement, true),
		ActionCompression:            deref(serverConfig.Network.ActionCompression, true),
		MaxParallelBatchWorkers:      deref(serverConfig.Network.MaxParallelBatchWorkers, 0),
		MaxActionQueryArguments:      deref(serverConfig.Network.MaxActionQueryArguments, 0),
	}
}

// newActionResponseCache builds the cache that holds the responses of actions that opt
// into response caching.
//
// Takes c (*Container) which provides the cache service and the configured size limit.
//
// Returns cache_domain.Cache[string, []byte] which is the response cache, or nil when no
// cache service is available or the cache cannot be built, which disables response
// caching.
func newActionResponseCache(ctx context.Context, c *Container) cache_domain.Cache[string, []byte] {
	ctx, l := logger_domain.From(ctx, log)

	cacheService, err := c.GetCacheService()
	if err != nil {
		return nil
	}

	actionResponseCache, err := cache_domain.NewCacheBuilder[string, []byte](cacheService).
		Namespace("action_responses").
		MaximumWeight(c.resolveActionResponseCacheMaxBytes()).
		Weigher(actionResponseWeigher).
		WriteExpiration(defaultActionResponseCacheMaxTTL).
		Build(ctx)
	if err != nil {
		l.Warn(ctx, "Failed to create action response cache, response caching disabled",
			logger_domain.Error(err))
		return nil
	}

	return actionResponseCache
}

// newPresignHandlers creates the presigned upload, download, and public download HTTP
// handlers if the storage service is available.
//
// Takes c (*Container) which provides the storage service.
// Takes rateLimitService (security_domain.RateLimitService) which limits presign
// requests; nil leaves a configured presign rate limit unenforced, which is logged.
//
// Returns uploadHandler (http.Handler) which handles authenticated uploads, or nil if not
// available.
// Returns downloadHandler (http.Handler) which handles authenticated downloads, or nil if
// not available.
// Returns publicDownloadHandler (http.Handler) which handles public downloads, or nil if
// not available.
func newPresignHandlers(
	ctx context.Context,
	c *Container,
	rateLimitService security_domain.RateLimitService,
) (uploadHandler, downloadHandler, publicDownloadHandler http.Handler) {
	_, l := logger_domain.From(ctx, log)

	storageService, err := c.GetStorageService()
	if err != nil {
		l.Internal(ctx, "Storage service not available, presigned uploads/downloads disabled",
			logger_domain.Error(err))
		return nil, nil, nil
	}

	presignConfig := presignConfigFor(storageService)
	presignConfig.RateLimitIPv6PrefixBits = resolveIPv6PrefixBits(c.serverConfig.Security.RateLimit.IPv6PrefixBits)

	if rateLimitService != nil {
		presignConfig.RateLimiter = rateLimitService
	} else if presignConfig.RateLimitPerMinute > 0 {
		l.Warn(ctx, "Presign rate limit is configured but no rate limit service is available, so it is not enforced",
			logger_domain.Int("rate_limit_per_minute", presignConfig.RateLimitPerMinute))
	}

	publicDownloadHandler = presign_http.NewPublicDownloadHandler(storageService)
	l.Internal(ctx, "Public download handler configured at /_piko/storage/public")

	if len(presignConfig.Secret) == 0 {
		l.Warn(ctx, "Presign secret not available, presigned uploads/downloads disabled")
		return nil, nil, publicDownloadHandler
	}

	uploadHandler = presign_http.NewHandler(storageService, presignConfig)
	downloadHandler = presign_http.NewDownloadHandler(storageService, presignConfig)
	l.Internal(ctx, "Presigned handlers configured at /_piko/storage/upload and /_piko/storage/download")
	return uploadHandler, downloadHandler, publicDownloadHandler
}

// presignConfigFor retrieves the presign configuration from the storage service. If the
// storage service provides a GetPresignConfig method, use it; otherwise return defaults.
//
// Takes storageService (storage_domain.Service) which provides the storage configuration.
//
// Returns storage_domain.PresignConfig which contains the presign settings.
func presignConfigFor(storageService storage_domain.Service) storage_domain.PresignConfig {
	if configProvider, ok := storageService.(interface {
		GetPresignConfig() storage_domain.PresignConfig
	}); ok {
		return configProvider.GetPresignConfig()
	}
	return storage_domain.DefaultPresignConfig()
}
