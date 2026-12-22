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

package daemon_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"
	"piko.sh/piko/internal/analytics/analytics_adapters"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/security/security_adapters"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// presignUploadPath is the route a presigned upload is sent to.
	presignUploadPath = "/_piko/storage/upload"

	// presignDownloadPath is the route a presigned download is fetched from.
	presignDownloadPath = "/_piko/storage/download"
)

// HTTPRouterBuilder builds the main HTTP router with all system middleware and route
// handlers. It implements the RouterBuilder interface.
type HTTPRouterBuilder struct {
	// artefactCache is the cache hexagon instance for artefact metadata. Set before
	// BuildRouter is called; used by serveArtefact to create the metadataCache wrapper.
	artefactCache cache_domain.Cache[string, *registry_dto.ArtefactMeta]

	// variantGenerationGroup deduplicates concurrent background variant generation for the
	// same artefact. Without this, N concurrent requests for a pending artefact would each
	// spawn a goroutine that loops over missing profiles - only the first does real work
	// while the rest short-circuit, but the goroutine burst is unnecessary.
	variantGenerationGroup singleflight.Group

	// metadataCache holds the artefact metadata cache created during route setup. Stored
	// here so Close() can release its resources.
	metadataCache *artefactMetadataCache

	// instanceRelease is this running binary's release identifier.
	instanceRelease string
}

// BuildRouter constructs the final HTTP handler with all middleware and routes
// configured. It sets up CORS, logging, recovery, timeouts, and mounts asset and page
// handlers.
//
// Takes routerConfig (*daemon_domain.RouterConfig) which provides the router-specific
// settings.
// Takes dependencies (daemon_domain.RouterDependencies) which groups all router
// dependencies.
//
// Returns http.Handler which is the fully configured router ready to serve.
// Returns error when router construction fails.
func (builder *HTTPRouterBuilder) BuildRouter(
	ctx context.Context,
	routerConfig *daemon_domain.RouterConfig,
	dependencies daemon_domain.RouterDependencies,
) (http.Handler, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "BuildRouter",
		logger_domain.String("port", routerConfig.Port),
	)
	defer span.End()

	l.Internal(ctx, "Building router")
	mainRouter := chi.NewRouter()

	if err := builder.setupBaseMiddleware(mainRouter, routerConfig, dependencies.CSPConfig); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("setting up base middleware: %w", err)
	}
	builder.setupStaticRoutes(mainRouter, routerConfig, dependencies.RegistryService, dependencies.VariantGenerator, dependencies.PublicDownloadHandler)
	if err := builder.setupDynamicRoutes(ctx, mainRouter, routerConfig, dependencies); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, fmt.Errorf("setting up dynamic routes: %w", err)
	}

	mainRouter.NotFound(notFoundWithRuntimeVersion(dependencies.NotFoundHandler, routerConfig.CoreRuntimeBuild).ServeHTTP)

	span.SetStatus(codes.Ok, "Router built successfully")
	return mainRouter, nil
}

// Close drops the builder's reference to the caller-owned metadata cache.
func (builder *HTTPRouterBuilder) Close() {
	builder.metadataCache = nil
}

// setupBaseMiddleware adds middleware that applies to all routes.
//
// Takes router (*chi.Mux) which is the router to add middleware to.
// Takes routerConfig (*daemon_domain.RouterConfig) which provides security and network
// settings.
// Takes cspConfig (security_dto.CSPRuntimeConfig) which provides the computed CSP
// settings.
//
// Returns error when the trusted proxy list or public domain used by the HTTPS redirect
// is invalid.
func (*HTTPRouterBuilder) setupBaseMiddleware(
	router *chi.Mux,
	routerConfig *daemon_domain.RouterConfig,
	cspConfig security_dto.CSPRuntimeConfig,
) error {
	if routerConfig.SecurityHeaders.Enabled {
		securityMiddleware := security_adapters.NewSecurityHeadersMiddleware(
			routerConfig.SecurityHeaders,
			routerConfig.ForceHTTPS,
			cspConfig,
			routerConfig.Reporting,
		)
		router.Use(securityMiddleware.Handler)
	}

	if len(routerConfig.RobotsTxtBlock) > 0 {
		router.Use(withheldFromSearchMiddleware)
	}

	router.Use(middleware.Recoverer)

	router.Use(headAsGetMiddleware)

	router.Use(middleware.Heartbeat("/ping"))

	if routerConfig.ForceHTTPS {
		redirect, err := newHTTPSRedirectMiddleware(routerConfig.RateLimit.TrustedProxies, routerConfig.PublicDomain)
		if err != nil {
			return err
		}
		router.Use(redirect)
	}
	return nil
}

// setupStaticRoutes adds routes for static files without CORS, logging, or timeouts.
//
// Takes router (*chi.Mux) which is the router to add routes to.
// Takes routerConfig (*daemon_domain.RouterConfig) which provides path settings.
// Takes registryService (registry_domain.RegistryService) which provides access to
// registry data.
// Takes variantGenerator (daemon_domain.OnDemandVariantGenerator) which creates image
// variants on demand.
// Takes publicDownloadHandler (http.Handler) which handles public file downloads without
// authentication; may be nil if not enabled.
func (builder *HTTPRouterBuilder) setupStaticRoutes(
	router *chi.Mux,
	routerConfig *daemon_domain.RouterConfig,
	registryService registry_domain.RegistryService,
	variantGenerator daemon_domain.OnDemandVariantGenerator,
	publicDownloadHandler http.Handler,
) {
	noCache := routerConfig.DisableHTTPCache
	sitemapCacheControl := cacheControlForMode(noCache, sitemapCacheControlValue(routerConfig.SitemapCacheMaxAgeSeconds))
	frontendHandler := newEmbeddedFrontendHandler(
		daemon_frontend.RuntimeVersion(),
		cacheControlForMode(noCache, cacheControlImmutable),
		routerConfig.CoreRuntimeBuild,
		routerConfig.FrameworkAssets,
	)
	mountFrameworkRoutes(router, routerConfig.DistServePath, frontendHandler)
	router.Get(daemon_frontend.RuntimeRecoveryURL, frontendHandler.serveRuntimeRecovery)
	router.Get("/theme.css", builder.serveTheme(registryService))
	router.Get("/sitemap.xml", builder.serveSitemapArtefact(registryService, "sitemap.xml", sitemapCacheControl))
	router.Get("/sitemap-{number}.xml", builder.serveSitemapChunk(registryService, sitemapCacheControl))
	router.Get("/robots.txt", builder.serveRobotsTxt(registryService, sitemapCacheControl, routerConfig.RobotsTxtBlock))
	router.Get(fmt.Sprintf("%s/*", routerConfig.ArtefactServePath), builder.serveArtefact(registryService, variantGenerator, noCache))

	router.Get("/_piko/video/{artefactID}/master.m3u8", builder.serveVideoMasterPlaylist(registryService, noCache))
	router.Get("/_piko/video/{artefactID}/{quality}/manifest.m3u8", builder.serveVideoVariantPlaylist(registryService, noCache))
	router.Get("/_piko/video/{artefactID}/{quality}/{chunk}", builder.serveVideoChunk(registryService))

	if routerConfig.GoScriptProducts != nil {
		router.Get("/_piko/gs/*", routerConfig.GoScriptProducts.ServeHTTP)
	}
	if routerConfig.GoScriptCatalogue != nil {
		router.Get("/_piko/dev/gs", routerConfig.GoScriptCatalogue.ServeHTTP)
	}

	if publicDownloadHandler != nil {
		router.Get("/_piko/storage/public/*", publicDownloadHandler.ServeHTTP)
		router.Head("/_piko/storage/public/*", publicDownloadHandler.ServeHTTP)
	}

	if routerConfig.DevEventsBroadcaster != nil {
		router.Get("/_piko/dev/events", routerConfig.DevEventsBroadcaster.ServeHTTP)
	}

	if routerConfig.DevAPIHandler != nil {
		routerConfig.DevAPIHandler.Mount(router)
	}

	if routerConfig.DevPreviewHandler != nil {
		routerConfig.DevPreviewHandler.Mount(router)
	}
}

// setupDynamicRoutes adds routes with the full middleware stack including CORS and
// logging.
//
// Takes router (*chi.Mux) which is the router to configure.
// Takes routerConfig (*daemon_domain.RouterConfig) which provides timeout and CORS
// settings.
// Takes dependencies (daemon_domain.RouterDependencies) which groups all router
// dependencies including auth, rate limiting, and user routes.
//
// Returns error when the trusted proxy configuration is invalid, or rate limiting is
// enabled without a rate limit service.
func (builder *HTTPRouterBuilder) setupDynamicRoutes(
	ctx context.Context,
	router *chi.Mux,
	routerConfig *daemon_domain.RouterConfig,
	dependencies daemon_domain.RouterDependencies,
) error {
	var setupErr error
	router.Group(func(r chi.Router) {
		r.Use(runtimeVersionMiddleware(routerConfig.CoreRuntimeBuild.RuntimeVersion()))

		if err := builder.setupRealIP(r, routerConfig); err != nil {
			setupErr = err
			return
		}

		if dependencies.AuthProvider != nil {
			authMiddleware := security_adapters.NewAuthMiddleware(dependencies.AuthProvider)
			r.Use(authMiddleware.Handler)
		}

		if dependencies.AnalyticsService != nil {
			analyticsMw := analytics_adapters.NewAnalyticsMiddleware(dependencies.AnalyticsService)
			r.Use(analyticsMw.Handler)
		}

		if err := builder.setupRateLimiting(r, routerConfig, dependencies.RateLimitService); err != nil {
			setupErr = err
			return
		}
		builder.setupCORS(ctx, r, routerConfig)

		r.Use(streamAwareThrottle(
			routerConfig.MaxConcurrentRequests,
			time.Duration(routerConfig.RequestTimeoutSeconds)*time.Second,
		))

		builder.setupPresignRoutes(r, dependencies)

		builder.setupAuthGuard(ctx, r, dependencies)

		if dependencies.UserRouter != nil {
			r.Handle("/*", dependencies.UserRouter)
		}
	})
	return setupErr
}

// staticArtefactConfig holds settings for serving static files.
type staticArtefactConfig struct {
	// artefactID is the unique identifier for the static artefact to serve.
	artefactID string

	// defaultMimeType is the MIME type to use when the variant does not specify one.
	defaultMimeType string

	// cacheMaxAge is the Cache-Control header value for static responses.
	cacheMaxAge string

	// preferredType specifies which variant type to prefer, such as "minified" or "source";
	// an empty string allows compressed variants with fallback to source.
	preferredType string

	// useCompression enables the selection of compressed variants when set to true.
	useCompression bool
}

// serveTheme returns a handler that serves the theme CSS file.
//
// Pages pin theme.css with SRI under a URL that stays the same across releases, so the
// browser must revalidate it before every reuse in every mode. Otherwise a copy cached
// before a deploy would fail the new page's integrity check and the page would render
// without its styles.
//
// Takes registryService (registry_domain.RegistryService) which provides access to static
// assets.
//
// Returns http.HandlerFunc which serves the minified, compressed theme CSS.
func (*HTTPRouterBuilder) serveTheme(registryService registry_domain.RegistryService) http.HandlerFunc {
	return serveStaticArtefactHandler(registryService, staticArtefactConfig{
		artefactID:      "theme.css",
		defaultMimeType: contentTypeCSS,
		cacheMaxAge:     cacheControlNoCache,
		preferredType:   "minified",
		useCompression:  true,
	}, "serveTheme")
}

// serveSitemapArtefact returns a handler that serves a sitemap file by its ID (e.g.,
// "sitemap.xml", "sitemap-1.xml").
//
// Takes registryService (registry_domain.RegistryService) which provides access to stored
// files.
// Takes artefactID (string) which is the name of the sitemap file to serve.
// Takes cacheControl (string) which is the Cache-Control value sent with the sitemap.
//
// Returns http.HandlerFunc which serves the sitemap with XML content type and a one-hour
// cache duration.
func (*HTTPRouterBuilder) serveSitemapArtefact(registryService registry_domain.RegistryService, artefactID string, cacheControl string) http.HandlerFunc {
	return serveStaticArtefactHandler(registryService, staticArtefactConfig{
		artefactID:      artefactID,
		defaultMimeType: contentTypeXML,
		cacheMaxAge:     cacheControl,
		preferredType:   variantSource,
		useCompression:  true,
	}, "serveSitemapArtefact")
}

// serveSitemapChunk serves numbered sitemap chunk files such as /sitemap-1.xml or
// /sitemap-2.xml.
//
// Takes registryService (registry_domain.RegistryService) which provides access to stored
// sitemap files.
// Takes cacheControl (string) which is the Cache-Control value sent with each chunk.
//
// Returns http.HandlerFunc which handles requests for sitemap chunks.
func (builder *HTTPRouterBuilder) serveSitemapChunk(registryService registry_domain.RegistryService, cacheControl string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		number := chi.URLParam(r, "number")
		artefactID := fmt.Sprintf("sitemap-%s.xml", number)
		builder.serveSitemapArtefact(registryService, artefactID, cacheControl)(w, r)
	}
}

// serveRobotsTxt returns a handler that serves the robots.txt file.
//
// When block is non-empty those bytes are served instead of the stored artefact, so a
// deploy can withhold itself from search without regenerating anything. The block is also
// served when no artefact exists, because a missing robots.txt answers 404 and crawlers
// read that as permission to crawl everything.
//
// Takes registryService (RegistryService) which provides access to static files.
// Takes cacheControl (string) which is the Cache-Control header value to send.
// Takes block ([]byte) which is a pre-rendered blocking robots.txt, or nil to serve the
// stored artefact.
//
// Returns http.HandlerFunc which serves the robots.txt file.
func (*HTTPRouterBuilder) serveRobotsTxt(
	registryService registry_domain.RegistryService,
	cacheControl string,
	block []byte,
) http.HandlerFunc {
	if len(block) > 0 {
		return serveFixedRobotsTxt(block, cacheControl)
	}

	return serveStaticArtefactHandler(registryService, staticArtefactConfig{
		artefactID:      "robots.txt",
		defaultMimeType: "text/plain; charset=utf-8",
		cacheMaxAge:     cacheControl,
		preferredType:   variantSource,
		useCompression:  false,
	}, "serveRobotsTxt")
}

// artefactLookupResult holds the result of finding an artefact by its key.
type artefactLookupResult struct {
	// err holds any error that occurred during artefact lookup.
	err error

	// artefact holds the metadata for the resolved artefact.
	artefact *registry_dto.ArtefactMeta

	// httpStatus is the HTTP status code to return; 0 means success.
	httpStatus int

	// foundByStorageKey indicates whether the artefact was found using its storage key
	// rather than its main identifier.
	foundByStorageKey bool
}

// variantResolutionContext bundles the dependencies and state needed for variant
// resolution.
type variantResolutionContext struct {
	// span is the trace span for reporting errors and status changes.
	span trace.Span

	// w is the HTTP response writer for sending responses to the client.
	w http.ResponseWriter

	// r is the HTTP request used to check client content encoding preferences.
	r *http.Request

	// registryService provides access to artefact and variant data.
	registryService registry_domain.RegistryService

	// variantGenerator creates image variants when they are needed.
	variantGenerator daemon_domain.OnDemandVariantGenerator

	// disableHTTPCache indicates dev mode; it forces no-cache for every response via
	// cacheControlForMode.
	disableHTTPCache bool

	// foundByStorageKey reports whether the artefact was resolved by its content-addressed
	// storage key (true) rather than its stable logical ID (false). It selects the cache
	// policy: a content-addressed URL is immutable-safe, a stable URL must revalidate.
	foundByStorageKey bool

	// explicitVariant marks a logical URL that names a specific variant.
	explicitVariant bool
}

// serveArtefact returns an HTTP handler that serves artefact content.
//
// Takes registryService (registry_domain.RegistryService) which provides access to
// artefact metadata and storage.
// Takes variantGenerator (daemon_domain.OnDemandVariantGenerator) which creates image
// variants when needed.
// Takes disableHTTPCache (bool) which serves the asset with a revalidating cache policy
// instead of the long-lived one.
//
// Returns http.HandlerFunc which handles artefact requests with optional variant
// selection.
func (builder *HTTPRouterBuilder) serveArtefact(
	registryService registry_domain.RegistryService,
	variantGenerator daemon_domain.OnDemandVariantGenerator,
	disableHTTPCache bool,
) http.HandlerFunc {
	builder.metadataCache = newArtefactMetadataCache(builder.artefactCache, registryService)
	metadataCache := builder.metadataCache

	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		artefactID := chi.URLParam(r, "*")
		variantParam := r.URL.Query().Get("v")

		ctx, span, l := log.Span(ctx, "serveArtefact",
			logger_domain.String(logFieldArtefactID, artefactID),
			logger_domain.String("variantParam", variantParam),
			logger_domain.String(logFieldMethod, r.Method),
			logger_domain.String(logFieldPath, r.URL.Path),
		)
		defer span.End()

		if artefactID == "" {
			l.ReportError(ctx, span, errors.New("empty artefact ID"), "Empty artefact ID")
			http.NotFound(w, r)
			return
		}

		lookup := lookupArtefact(ctx, span, metadataCache, registryService, artefactID)
		if lookup.httpStatus != 0 {
			if lookup.httpStatus == http.StatusNotFound {
				http.NotFound(w, r)
			} else {
				http.Error(w, http.StatusText(lookup.httpStatus), lookup.httpStatus)
			}
			return
		}

		vrc := variantResolutionContext{
			span:              span,
			w:                 w,
			r:                 r,
			registryService:   registryService,
			variantGenerator:  variantGenerator,
			disableHTTPCache:  disableHTTPCache,
			foundByStorageKey: lookup.foundByStorageKey,
			explicitVariant:   variantParam != "",
		}

		variant := builder.resolveVariant(ctx, vrc, lookup, artefactID, variantParam)
		if variant == nil {
			return
		}

		serveVariantResponse(ctx, vrc, lookup.artefact, variant)
	}
}

// resolveVariant finds which variant to serve based on the artefact state and request
// settings.
//
// Takes vrc (variantResolutionContext) which provides the request context.
// Takes lookup (artefactLookupResult) which holds the artefact lookup data.
// Takes artefactID (string) which is the artefact or storage key.
// Takes variantParam (string) which is the requested variant name.
//
// Returns *registry_dto.Variant which is the matched variant, or nil if an error
// occurred.
func (builder *HTTPRouterBuilder) resolveVariant(
	ctx context.Context,
	vrc variantResolutionContext,
	lookup artefactLookupResult,
	artefactID, variantParam string,
) *registry_dto.Variant {
	ctx, l := logger_domain.From(ctx, log)

	artefact := lookup.artefact

	if artefact.Status == registry_dto.VariantStatusPending && !lookup.foundByStorageKey {
		return builder.resolveVariantForPendingArtefact(ctx, vrc, artefact, variantParam)
	}

	if lookup.foundByStorageKey {
		variant := artefact.SelectVariantByStorageKey(artefactID)
		if variant == nil {
			err := fmt.Errorf("variant with storage key %q not found for artefact %s", artefactID, artefact.ID)
			l.ReportError(ctx, vrc.span, err, "Consistency error: Artefact found by storage key but variant missing")
			http.Error(vrc.w, errMessageInternalServer, http.StatusInternalServerError)
			return nil
		}
		return variant
	}

	return builder.resolveVariantByArtefactID(ctx, vrc, artefact, variantParam)
}

// resolveVariantForPendingArtefact creates a variant for an artefact that is still
// pending.
//
// Takes vrc (variantResolutionContext) which provides the request context and
// dependencies.
// Takes artefact (*registry_dto.ArtefactMeta) which specifies the pending artefact to
// create a variant for.
// Takes variantParam (string) which specifies the requested variant, or empty for the
// default source variant.
//
// Returns *registry_dto.Variant which is the created variant, or nil if creation failed.
func (builder *HTTPRouterBuilder) resolveVariantForPendingArtefact(
	ctx context.Context,
	vrc variantResolutionContext,
	artefact *registry_dto.ArtefactMeta,
	variantParam string,
) *registry_dto.Variant {
	ctx, l := logger_domain.From(ctx, log)

	lazyArtefactServeCount.Add(ctx, 1)

	l.Trace(ctx, "Artefact in PENDING state, generating first variant on-demand",
		logger_domain.String(logFieldArtefactID, artefact.ID))

	baseVariantID := variantSource
	if variantParam != "" {
		baseVariantID = variantParam
	}

	startTime := time.Now()
	variant := builder.tryGenerateVariantOnDemand(ctx, vrc.variantGenerator, artefact, baseVariantID)
	lazyVariantGenerationDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))

	if variant == nil {
		err := fmt.Errorf("failed to generate variant %q for pending artefact %s", baseVariantID, artefact.ID)
		l.ReportError(ctx, vrc.span, err, "Lazy variant generation failed")
		http.Error(vrc.w, "Service Unavailable", http.StatusServiceUnavailable)
		return nil
	}

	if remainingCount := len(artefact.DesiredProfiles) - 1; remainingCount > 0 {
		backgroundVariantQueueCount.Add(ctx, int64(remainingCount))
	}
	builder.queueRemainingVariants(ctx, vrc.registryService, vrc.variantGenerator, artefact, baseVariantID)

	return variant
}

// resolveVariantByArtefactID finds a variant using the artefact ID and an optional
// variant parameter.
//
// Takes vrc (variantResolutionContext) which provides the resolution context including
// the HTTP writer and span.
// Takes artefact (*registry_dto.ArtefactMeta) which contains the artefact metadata with
// the available variants.
// Takes variantParam (string) which specifies the requested variant ID, or an empty
// string to use the default source variant.
//
// Returns *registry_dto.Variant which is the found variant, or nil if not found and the
// source fallback also fails.
func (builder *HTTPRouterBuilder) resolveVariantByArtefactID(
	ctx context.Context,
	vrc variantResolutionContext,
	artefact *registry_dto.ArtefactMeta,
	variantParam string,
) *registry_dto.Variant {
	ctx, l := logger_domain.From(ctx, log)

	baseVariantID := variantSource
	if variantParam != "" {
		baseVariantID = variantParam
	} else if builder.selectVariant(artefact, variantTranspiledJS) != nil {
		// A TypeScript asset is registered under its ".js" ID, so a request without a
		// variant parameter gets its JavaScript output and never the TypeScript source,
		// which a browser would refuse to run as a module.
		baseVariantID = variantTranspiledJS
	}

	variant := builder.selectVariant(artefact, baseVariantID)

	if variant == nil && variantParam != "" {
		variant = builder.tryGenerateVariantOnDemand(ctx, vrc.variantGenerator, artefact, variantParam)
	}

	if variant == nil {
		if variantParam != "" {
			l.Trace(ctx, "Variant not found or generation failed, falling back to source",
				logger_domain.String("requestedVariant", variantParam))
		}
		variant = builder.selectVariant(artefact, variantSource)
		if variant == nil {
			l.Internal(ctx, "Variant not found",
				logger_domain.String(logFieldVariantID, baseVariantID),
				logger_domain.String(logFieldArtefactID, artefact.ID))
			vrc.span.SetStatus(codes.Error, "Variant not found")
			http.NotFound(vrc.w, nil)
			return nil
		}
	}

	return variant
}

// tryGenerateVariantOnDemand tries to create an image variant on demand.
//
// Takes generator (daemon_domain.OnDemandVariantGenerator) which creates the variant.
// Takes artefact (*registry_dto.ArtefactMeta) which identifies the source image.
// Takes profileName (string) which specifies which variant profile to create.
//
// Returns *registry_dto.Variant which is the created variant if successful, or nil if the
// generator is not available, the profile name is not valid, or creation fails.
func (*HTTPRouterBuilder) tryGenerateVariantOnDemand(
	ctx context.Context,
	generator daemon_domain.OnDemandVariantGenerator,
	artefact *registry_dto.ArtefactMeta,
	profileName string,
) *registry_dto.Variant {
	ctx, l := logger_domain.From(ctx, log)

	if generator == nil {
		l.Trace(ctx, "On-demand variant generator not available, skipping generation")
		return nil
	}

	if generator.ParseProfileName(profileName) == nil {
		l.Trace(ctx, "Profile name is not a valid on-demand generation profile",
			logger_domain.String("profileName", profileName))
		return nil
	}

	l.Trace(ctx, "Attempting on-demand variant generation",
		logger_domain.String(logFieldArtefactID, artefact.ID),
		logger_domain.String("profileName", profileName),
	)

	variant, err := generator.GenerateVariant(ctx, artefact, profileName)
	if err != nil {
		l.Warn(ctx, "On-demand variant generation failed",
			logger_domain.String(logFieldArtefactID, artefact.ID),
			logger_domain.String("profileName", profileName),
			logger_domain.String(logFieldError, err.Error()),
		)
		return nil
	}

	l.Trace(ctx, "Successfully generated variant on-demand",
		logger_domain.String(logFieldArtefactID, artefact.ID),
		logger_domain.String("variantID", variant.VariantID),
		logger_domain.Int64("sizeBytes", variant.SizeBytes),
	)

	return variant
}

// queueRemainingVariants queues background generation for all variants in DesiredProfiles
// except the one already generated. This enables lazy loading where the first HTTP
// request generates one variant, then the remaining variants are generated in the
// background.
//
// Takes registryService (registry_domain.RegistryService) which fetches fresh artefact
// state.
// Takes variantGenerator (daemon_domain.OnDemandVariantGenerator) which creates the image
// variants.
// Takes artefact (*registry_dto.ArtefactMeta) which identifies the source image.
// Takes alreadyGenerated (string) which names the variant already created.
//
// Concurrency: uses singleflight to deduplicate concurrent calls for the same artefact -
// only the first caller spawns a background goroutine; subsequent callers share the
// in-flight result. The goroutine runs under daemon_dto.DetachRequestContext, which keeps
// the tracing values without the pooled request carrier, and checks for existing variants
// before generating to avoid doing the same work twice.
func (builder *HTTPRouterBuilder) queueRemainingVariants(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	variantGenerator daemon_domain.OnDemandVariantGenerator,
	artefact *registry_dto.ArtefactMeta,
	alreadyGenerated string,
) {
	ctx, l := logger_domain.From(ctx, log)

	profileNames := collectMissingVariantProfiles(artefact, alreadyGenerated)
	if len(profileNames) == 0 {
		l.Trace(ctx, "No additional variants to queue for background generation")
		return
	}

	l.Trace(ctx, "Queueing background variant generation",
		logger_domain.Int("variantCount", len(profileNames)),
		logger_domain.String(logFieldArtefactID, artefact.ID))

	backgroundCtx := daemon_dto.DetachRequestContext(ctx)
	ch := builder.variantGenerationGroup.DoChan(artefact.ID, func() (any, error) {
		defer goroutine.RecoverPanic(backgroundCtx, "daemon.variantGeneration")
		generateMissingVariants(backgroundCtx, registryService, variantGenerator, artefact, profileNames)
		return nil, nil
	})

	go func() { <-ch }()
}

// videoQualityInfo holds resolution and bandwidth details for HLS manifests.
type videoQualityInfo struct {
	// resolution is the video size in WIDTHxHEIGHT format (e.g. 1920x1080).
	resolution string

	// bandwidth is the bit rate in bits per second for this quality level.
	bandwidth int
}

var (
	// hlsQualityConfigs maps quality names to their resolution and bandwidth.
	hlsQualityConfigs = map[string]videoQualityInfo{
		"2160p": {resolution: "3840x2160", bandwidth: 15000000},
		"1440p": {resolution: "2560x1440", bandwidth: 8000000},
		"1080p": {resolution: "1920x1080", bandwidth: 5000000},
		"720p":  {resolution: "1280x720", bandwidth: 2500000},
		"480p":  {resolution: "854x480", bandwidth: 1000000},
		"360p":  {resolution: "640x360", bandwidth: 500000},
	}
)

// serveVideoMasterPlaylist returns an HTTP handler that serves the HLS master playlist
// for a video artefact.
//
// Takes registryService (registry_domain.RegistryService) which provides access to video
// artefact metadata.
// Takes disableHTTPCache (bool) which serves the asset with a revalidating cache policy
// instead of the long-lived one.
//
// Returns http.HandlerFunc which builds and serves the master M3U8 playlist.
func (*HTTPRouterBuilder) serveVideoMasterPlaylist(
	registryService registry_domain.RegistryService,
	disableHTTPCache bool,
) http.HandlerFunc {
	playlistCacheControl := []string{cacheControlForMode(disableHTTPCache, cacheControlMutableAsset)}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		artefactID := chi.URLParam(r, "artefactID")

		ctx, span, l := log.Span(ctx, "serveVideoMasterPlaylist",
			logger_domain.String(logFieldArtefactID, artefactID),
		)
		defer span.End()

		if artefactID == "" {
			l.ReportError(ctx, span, errors.New("empty artefact ID"), "Empty video artefact ID")
			http.NotFound(w, r)
			return
		}

		artefact, err := registryService.GetArtefact(ctx, artefactID)
		if err != nil {
			l.ReportError(ctx, span, err, "Failed to find video artefact")
			http.NotFound(w, r)
			return
		}

		playlist := buildMasterPlaylist(artefact)

		h := w.Header()
		h[headerContentType] = headerValContentTypeMPEGURL
		h[headerCacheControl] = playlistCacheControl
		_, _ = w.Write([]byte(playlist))
	}
}

// serveVideoVariantPlaylist returns an HTTP handler that serves an HLS variant playlist
// for a specific quality level.
//
// Takes registryService (registry_domain.RegistryService) which provides access to video
// variant chunks.
// Takes disableHTTPCache (bool) which serves the asset with a revalidating cache policy
// instead of the long-lived one.
//
// Returns http.HandlerFunc which builds and serves the variant M3U8 playlist.
func (builder *HTTPRouterBuilder) serveVideoVariantPlaylist(
	registryService registry_domain.RegistryService,
	disableHTTPCache bool,
) http.HandlerFunc {
	playlistCacheControl := []string{cacheControlForMode(disableHTTPCache, cacheControlMutableAsset)}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		artefactID := chi.URLParam(r, "artefactID")
		quality := chi.URLParam(r, "quality")

		ctx, span, l := log.Span(ctx, "serveVideoVariantPlaylist",
			logger_domain.String(logFieldArtefactID, artefactID),
			logger_domain.String(logFieldQuality, quality),
		)
		defer span.End()

		if artefactID == "" || quality == "" {
			l.ReportError(ctx, span, errors.New("missing parameters"), "Missing artefact ID or quality")
			http.NotFound(w, r)
			return
		}

		variantID := hlsVariantPrefix + quality
		artefact, err := registryService.GetArtefact(ctx, artefactID)
		if err != nil {
			l.ReportError(ctx, span, err, "Failed to find video artefact")
			http.NotFound(w, r)
			return
		}

		variant := artefact.ServableVariantByID(variantID, builder.instanceRelease)
		if variant == nil {
			l.Warn(ctx, msgVariantNotFound, logger_domain.String("variantID", variantID))
			http.NotFound(w, r)
			return
		}

		playlist := buildVariantPlaylist(variant)

		h := w.Header()
		h[headerContentType] = headerValContentTypeMPEGURL
		h[headerCacheControl] = playlistCacheControl
		_, _ = w.Write([]byte(playlist))
	}
}

// serveVideoChunk returns an HTTP handler that serves a single HLS video chunk.
//
// Takes registryService (registry_domain.RegistryService) which provides access to the
// chunk data.
//
// Returns http.HandlerFunc which sends the chunk data to the client.
func (builder *HTTPRouterBuilder) serveVideoChunk(
	registryService registry_domain.RegistryService,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		artefactID := chi.URLParam(r, "artefactID")
		quality := chi.URLParam(r, "quality")
		chunkID := chi.URLParam(r, "chunk")

		ctx, span, l := log.Span(ctx, "serveVideoChunk",
			logger_domain.String(logFieldArtefactID, artefactID),
			logger_domain.String(logFieldQuality, quality),
			logger_domain.String(logFieldChunkID, chunkID),
		)
		defer span.End()

		if artefactID == "" || quality == "" || chunkID == "" {
			l.ReportError(ctx, span, errors.New("missing parameters"), "Missing chunk parameters")
			http.NotFound(w, r)
			return
		}

		variant, chunk, err := lookupArtefactChunk(ctx, registryService, artefactID, quality, chunkID, builder.instanceRelease)
		if err != nil {
			http.NotFound(w, r)
			return
		}

		chunkData, err := registryService.GetVariantChunk(ctx, variant, chunkID)
		if err != nil {
			l.ReportError(ctx, span, err, "Failed to get chunk data")
			http.Error(w, "Failed to load video chunk", http.StatusInternalServerError)
			return
		}

		streamChunkToResponse(ctx, w, chunkData, chunk)
	}
}

// setupPresignRoutes registers token-authenticated upload and download endpoints.
//
// These routes use the client IP, rate-limit and CORS middleware. They accept preflight
// requests and use the URL token for authentication. A nested group lets the caller add
// its auth middleware after registering the routes.
//
// Takes router (chi.Router) which is the middleware group to register on.
// Takes dependencies (daemon_domain.RouterDependencies) which supplies the handlers.
func (*HTTPRouterBuilder) setupPresignRoutes(router chi.Router, dependencies daemon_domain.RouterDependencies) {
	if dependencies.PresignUploadHandler == nil && dependencies.PresignDownloadHandler == nil {
		return
	}

	router.Group(func(presign chi.Router) {
		if dependencies.PresignUploadHandler != nil {
			presign.Put(presignUploadPath, dependencies.PresignUploadHandler.ServeHTTP)
			presign.Post(presignUploadPath, dependencies.PresignUploadHandler.ServeHTTP)
		}

		if dependencies.PresignDownloadHandler != nil {
			presign.Get(presignDownloadPath, dependencies.PresignDownloadHandler.ServeHTTP)
			presign.Head(presignDownloadPath, dependencies.PresignDownloadHandler.ServeHTTP)
		}
	})
}

// NewHTTPRouterBuilder creates a new HTTP router builder.
//
// Takes artefactCache (cache_domain.Cache) which provides the backing store for artefact
// metadata caching. May be nil to disable caching.
// Takes instanceRelease (string) which is this running binary's release identifier, used
// to prefer the variants built for it.
//
// Returns daemon_domain.RouterBuilder which is the configured builder ready for use.
func NewHTTPRouterBuilder(artefactCache cache_domain.Cache[string, *registry_dto.ArtefactMeta], instanceRelease string) daemon_domain.RouterBuilder {
	return &HTTPRouterBuilder{
		artefactCache:          artefactCache,
		instanceRelease:        instanceRelease,
		variantGenerationGroup: singleflight.Group{},
		metadataCache:          nil,
	}
}

// buildAllowedOrigins builds the list of allowed CORS origins from the router settings.
//
// When no public domain is set, returns an empty slice so that cross-origin requests are
// rejected by default. This is the safe default - deployments that need CORS must
// configure PublicDomain explicitly.
//
// Takes routerConfig (*daemon_domain.RouterConfig) which provides the public domain and
// HTTPS setting.
//
// Returns []string which contains the allowed origins.
func buildAllowedOrigins(ctx context.Context, routerConfig *daemon_domain.RouterConfig) []string {
	if routerConfig.PublicDomain == "" {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "PublicDomain is not configured - cross-origin requests will be rejected. Set PublicDomain to enable CORS.")
		return nil
	}
	origins := []string{
		fmt.Sprintf("https://%s", routerConfig.PublicDomain),
	}
	if !routerConfig.ForceHTTPS {
		origins = append(origins, fmt.Sprintf("http://%s", routerConfig.PublicDomain))
	}
	return origins
}

// fetchStaticArtefact gets an artefact from the registry and handles not-found errors.
//
// Takes registryService (registry_domain.RegistryService) which provides access to the
// artefact registry.
// Takes artefactID (string) which is the unique identifier of the artefact.
// Takes span (trace.Span) which records error status when fetching fails.
//
// Returns *registry_dto.ArtefactMeta which holds the artefact metadata.
// Returns bool which is true if the artefact was found, false otherwise.
func fetchStaticArtefact(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	artefactID string,
	span trace.Span,
) (*registry_dto.ArtefactMeta, bool) {
	ctx, l := logger_domain.From(ctx, log)

	artefact, err := registryService.GetArtefact(ctx, artefactID)
	if err != nil {
		if errors.Is(err, registry_domain.ErrArtefactNotFound) {
			l.Internal(ctx, "Artefact not found in registry",
				logger_domain.String(logFieldArtefactID, artefactID))
			span.SetStatus(codes.Error, "Artefact not found")
			return nil, false
		}
		l.ReportError(ctx, span, err, "Failed to get artefact from registry",
			logger_domain.String(logFieldArtefactID, artefactID))
		return nil, false
	}
	return artefact, true
}

// selectStaticVariant picks the best variant from an artefact based on the given
// settings.
//
// The base is the preferred type's variant when one exists, otherwise the source. With
// compression enabled, the base's own encoding is chosen for the request (see
// findBestCompressedVariant), so a compressed body always matches the base.
//
// Takes r (*http.Request) which provides Accept-Encoding headers for choosing a
// compressed variant.
// Takes artefact (*registry_dto.ArtefactMeta) which holds the available variants.
// Takes config (staticArtefactConfig) which sets compression and type options.
//
// Returns *registry_dto.Variant which is the best matching variant, or nil when the
// artefact has neither the preferred type nor a source.
func selectStaticVariant(
	r *http.Request,
	artefact *registry_dto.ArtefactMeta,
	config staticArtefactConfig,
) *registry_dto.Variant {
	base := selectStaticBaseVariant(artefact, config.preferredType)
	if config.useCompression {
		return findBestCompressedVariant(r, artefact, base)
	}
	return base
}

// selectStaticBaseVariant returns the uncompressed variant a static artefact serves.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the available variants.
// Takes preferredType (string) which is the type tag to prefer, or empty or "source" for
// the source.
//
// Returns *registry_dto.Variant which is the preferred type's servable variant, else the
// servable source, or nil when neither exists.
func selectStaticBaseVariant(artefact *registry_dto.ArtefactMeta, preferredType string) *registry_dto.Variant {
	if preferredType != "" && preferredType != variantSource {
		if v := findVariantByTag(artefact, "type", preferredType); v != nil {
			return v
		}
	}
	return artefact.ServableVariantByID(variantSource, "")
}

// writeStaticVariantResponse writes a variant to the response with the correct headers.
//
// Takes w (http.ResponseWriter) which receives the response data and headers.
// Takes registryService (registry_domain.RegistryService) which provides access to
// variant data.
// Takes variant (*registry_dto.Variant) which is the variant to serve.
// Takes config (staticArtefactConfig) which holds the default MIME type and cache
// settings.
// Takes span (trace.Span) which receives status updates for tracing.
func writeStaticVariantResponse(
	ctx context.Context,
	w http.ResponseWriter,
	registryService registry_domain.RegistryService,
	variant *registry_dto.Variant,
	config staticArtefactConfig,
	span trace.Span,
) {
	ctx, l := logger_domain.From(ctx, log)

	blobStream, err := registryService.GetVariantData(ctx, variant)
	if err != nil {
		writeVariantDataError(ctx, w, span, err, "", variant.VariantID)
		return
	}
	defer func() { _ = blobStream.Close() }()

	httpResponseSize.Record(ctx, variant.SizeBytes)

	contentType := config.defaultMimeType
	if mt := variant.MetadataTags.Get(registry_dto.TagMimeType); mt != "" {
		contentType = mt
	}

	h := w.Header()
	h[headerContentType] = []string{contentType}
	setVariantCacheHeaders(h, variant.MetadataTags.Get(registry_dto.TagEtag), config.cacheMaxAge)

	if encoding := variant.MetadataTags.Get(registry_dto.TagContentEncoding); encoding != "" {
		h[headerContentEncoding] = []string{encoding}
	}
	if variant.SizeBytes > 0 {
		h[headerContentLength] = []string{strconv.FormatInt(variant.SizeBytes, 10)}
	}

	w.WriteHeader(http.StatusOK)
	span.SetStatus(codes.Ok, "Artefact served successfully")

	if _, err := io.Copy(w, blobStream); err != nil {
		l.Warn(ctx, "Error while streaming artefact to client",
			logger_domain.String(logFieldError, err.Error()))
	}
}

// withheldFromSearchMiddleware marks every response as not for indexing.
//
// Takes next (http.Handler) which is the next handler in the chain.
//
// Returns http.Handler which sets the header before delegating.
func withheldFromSearchMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header()[headerXRobotsTag] = headerValNoIndexNoFollow
		next.ServeHTTP(w, r)
	})
}

// headAsGetMiddleware serves HEAD requests through the GET route for the same path.
//
// RFC 9110 requires a server that supports GET on a resource to also support HEAD, and
// crawlers, uptime monitors and link checkers rely on it. Pages and static routes are
// registered for GET only, so without this every HEAD request is refused with 405. The
// handler runs as a GET, and net/http (HTTP/1.1 and HTTP/2) discards the body because the
// connection still sees the original HEAD request, while headers, status and
// Content-Length match the GET response.
//
// Takes next (http.Handler) which is the next handler in the chain.
//
// Returns http.Handler which rewrites HEAD to GET before delegating.
func headAsGetMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			getRequest := r.WithContext(r.Context())
			getRequest.Method = http.MethodGet
			r = getRequest
		}
		next.ServeHTTP(w, r)
	})
}

// serveFixedRobotsTxt returns a handler that writes a fixed robots.txt body computed at
// startup rather than reading the stored artefact.
//
// Takes content ([]byte) which is the robots.txt body to serve.
// Takes cacheControl (string) which is the Cache-Control header value to send.
//
// Returns http.HandlerFunc which serves the fixed body.
func serveFixedRobotsTxt(content []byte, cacheControl string) http.HandlerFunc {
	body := bytes.Clone(content)
	etag := []string{formatJITETag(xxhash.Sum64(body))}
	contentType := []string{"text/plain; charset=utf-8"}
	cacheControlValue := []string{cacheControl}

	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h[headerETag] = etag
		h[headerCacheControl] = cacheControlValue

		if ifNoneMatchSatisfied(r.Header.Get(headerIfNoneMatch), etag[0]) {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		h[headerContentType] = contentType
		http.ServeContent(w, r, "robots.txt", time.Time{}, bytes.NewReader(body))
	}
}

// serveStaticArtefactHandler creates a handler for serving static artefacts with the
// given settings.
//
// Takes registryService (registry_domain.RegistryService) which provides access to the
// artefact registry.
// Takes config (staticArtefactConfig) which sets the artefact options.
// Takes spanName (string) which names the tracing span.
//
// Returns http.HandlerFunc which serves the static artefact with content type selection
// and caching.
func serveStaticArtefactHandler(
	registryService registry_domain.RegistryService,
	config staticArtefactConfig,
	spanName string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, span, l := log.Span(r.Context(), spanName,
			logger_domain.String(logFieldArtefactID, config.artefactID),
			logger_domain.String("method", r.Method),
			logger_domain.String(logFieldPath, r.URL.Path),
		)
		defer span.End()

		artefact, ok := fetchStaticArtefact(ctx, registryService, config.artefactID, span)
		if !ok {
			http.NotFound(w, r)
			return
		}

		artefactServeCount.Add(ctx, 1)
		bestVariant := selectStaticVariant(r, artefact, config)
		if bestVariant == nil {
			err := fmt.Errorf("no suitable variant found for artefact %s", artefact.ID)
			l.ReportError(ctx, span, err, "Consistency error: artefact exists but has no suitable variant")
			http.Error(w, errMessageInternalServer, http.StatusInternalServerError)
			return
		}

		etag := bestVariant.MetadataTags.Get(registry_dto.TagEtag)
		if ifNoneMatchSatisfied(r.Header.Get(headerIfNoneMatch), etag) {
			setVariantCacheHeaders(w.Header(), etag, config.cacheMaxAge)
			w.WriteHeader(http.StatusNotModified)
			return
		}

		writeStaticVariantResponse(ctx, w, registryService, bestVariant, config, span)
	}
}

// lookupArtefact finds an artefact by its ID, checking the cache first, then loading from
// storage. If the artefact is not found by ID, it tries to find it using the storage key
// as a fallback.
//
// Takes span (trace.Span) which provides tracing context for error reports.
// Takes cache (*artefactMetadataCache) which holds cached artefact metadata.
// Takes registryService (registry_domain.RegistryService) which provides access to the
// registry for the storage key fallback.
// Takes artefactID (string) which is the artefact ID or storage key to find.
//
// Returns artefactLookupResult which contains the artefact, any error, the HTTP status
// code, and whether it was found by storage key.
func lookupArtefact(
	ctx context.Context,
	span trace.Span,
	cache *artefactMetadataCache,
	registryService registry_domain.RegistryService,
	artefactID string,
) artefactLookupResult {
	ctx, l := logger_domain.From(ctx, log)

	if cached, hit := cache.Get(ctx, artefactID); hit {
		artefactMetadataCacheHitCount.Add(ctx, 1)
		return artefactLookupResult{err: nil, artefact: cached, httpStatus: 0, foundByStorageKey: false}
	}

	artefactMetadataCacheMissCount.Add(ctx, 1)

	artefact, err := cache.GetOrLoad(ctx, artefactID)
	if err == nil {
		return artefactLookupResult{err: nil, artefact: artefact, httpStatus: 0, foundByStorageKey: false}
	}

	if !errors.Is(err, registry_domain.ErrArtefactNotFound) {
		l.ReportError(ctx, span, err, "Failed to find artefact by ID")
		return artefactLookupResult{err: err, artefact: nil, httpStatus: http.StatusInternalServerError, foundByStorageKey: false}
	}

	return lookupArtefactByStorageKey(ctx, span, registryService, artefactID)
}

// lookupArtefactByStorageKey attempts to find an artefact by its storage key as a
// fallback.
//
// Takes span (trace.Span) which records the operation status.
// Takes registryService (registry_domain.RegistryService) which provides artefact lookup.
// Takes artefactID (string) which is the storage key to search for.
//
// Returns artefactLookupResult which contains the artefact if found, or error details
// with the appropriate HTTP status code.
func lookupArtefactByStorageKey(
	ctx context.Context,
	span trace.Span,
	registryService registry_domain.RegistryService,
	artefactID string,
) artefactLookupResult {
	ctx, l := logger_domain.From(ctx, log)

	l.Trace(ctx, "Artefact not found by ID, trying storage key lookup", logger_domain.String(logFieldPath, artefactID))

	artefact, err := registryService.FindArtefactByVariantStorageKey(ctx, artefactID)
	if err != nil {
		if errors.Is(err, registry_domain.ErrArtefactNotFound) {
			l.Internal(ctx, "Asset not found in registry by artefact ID or storage key")
			span.SetStatus(codes.Error, "Asset not found")
			return artefactLookupResult{err: err, artefact: nil, httpStatus: http.StatusNotFound, foundByStorageKey: false}
		}
		l.ReportError(ctx, span, err, "Failed to find artefact by storage key")
		return artefactLookupResult{err: err, artefact: nil, httpStatus: http.StatusInternalServerError, foundByStorageKey: false}
	}

	return artefactLookupResult{err: nil, artefact: artefact, httpStatus: 0, foundByStorageKey: true}
}

// serveVariantResponse writes the variant data to the HTTP response.
//
// It finds the best compressed variant for the request, checks for ETag matches to return
// 304 Not Modified when possible, and streams the variant data to the client with proper
// cache headers.
//
// Takes vrc (variantResolutionContext) which holds the response writer and registry
// service.
// Takes artefact (*registry_dto.ArtefactMeta) which holds the artefact details.
// Takes requestedVariant (*registry_dto.Variant) which is the variant to serve.
func serveVariantResponse(
	ctx context.Context,
	vrc variantResolutionContext,
	artefact *registry_dto.ArtefactMeta,
	requestedVariant *registry_dto.Variant,
) {
	ctx, l := logger_domain.From(ctx, log)

	bestVariant := findBestCompressedVariant(vrc.r, artefact, requestedVariant)

	etag := bestVariant.MetadataTags.Get(registry_dto.TagEtag)
	cacheControl := cacheControlForArtefact(vrc.disableHTTPCache, vrc.foundByStorageKey, bestVariant)
	if ifNoneMatchSatisfied(vrc.r.Header.Get(headerIfNoneMatch), etag) {
		setVariantCacheHeaders(vrc.w.Header(), etag, cacheControl)
		vrc.w.WriteHeader(http.StatusNotModified)
		return
	}

	blobStream, servedVariant, err := openVariantData(ctx, vrc.registryService, bestVariant, requestedVariant)
	if err != nil {
		writeVariantDataError(ctx, vrc.w, vrc.span, err, artefact.ID, bestVariant.VariantID)
		return
	}
	defer func() { _ = blobStream.Close() }()
	if servedVariant != bestVariant {
		bestVariant = servedVariant
		etag = bestVariant.MetadataTags.Get(registry_dto.TagEtag)
	}

	httpResponseSize.Record(ctx, bestVariant.SizeBytes)

	h := vrc.w.Header()
	h[headerContentType] = []string{bestVariant.MimeType}
	setVariantCacheHeaders(h, etag, cacheControl)

	if encoding := bestVariant.MetadataTags.Get(registry_dto.TagContentEncoding); encoding != "" {
		h[headerContentEncoding] = []string{encoding}
	}
	if bestVariant.SizeBytes > 0 {
		h[headerContentLength] = []string{strconv.FormatInt(bestVariant.SizeBytes, 10)}
	}

	vrc.w.WriteHeader(http.StatusOK)
	vrc.span.SetStatus(codes.Ok, "Artefact served successfully")
	artefactServeCount.Add(ctx, 1)

	if _, err := io.Copy(vrc.w, blobStream); err != nil {
		l.Warn(ctx, "Error while streaming artefact to client", logger_domain.String(logFieldError, err.Error()))
	}
}

// openVariantData opens the bytes of preferred, falling back to fallback when the
// preferred variant's blob is missing. A compressed sibling whose blob was collected (by
// a dev rebuild, or a blob store pruned under a running server) must not fail a request
// the uncompressed variant can still answer.
//
// Takes registryService (registry_domain.RegistryService) which reads blobs.
// Takes preferred (*registry_dto.Variant) which is the variant chosen for the request.
// Takes fallback (*registry_dto.Variant) which is served when preferred's blob is
// missing; it may equal preferred.
//
// Returns io.ReadCloser which streams the served variant.
// Returns *registry_dto.Variant which is the variant that is served.
// Returns error which wraps registry_domain.ErrBlobNotFound when neither blob exists.
func openVariantData(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	preferred *registry_dto.Variant,
	fallback *registry_dto.Variant,
) (io.ReadCloser, *registry_dto.Variant, error) {
	stream, err := registryService.GetVariantData(ctx, preferred)
	if err == nil {
		return stream, preferred, nil
	}
	if !errors.Is(err, registry_domain.ErrBlobNotFound) || fallback == nil || fallback == preferred {
		return nil, nil, err
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "A variant's blob is missing; serving the uncompressed variant instead",
		logger_domain.String(logFieldVariantID, preferred.VariantID),
		logger_domain.String("fallbackVariantID", fallback.VariantID))
	stream, fallbackErr := registryService.GetVariantData(ctx, fallback)
	if fallbackErr != nil {
		return nil, nil, errors.Join(err, fallbackErr)
	}
	return stream, fallback, nil
}

// writeVariantDataError answers a request whose variant bytes cannot be read: 404 with
// no-store when the blob is missing, which a reload after the next build recovers from,
// and 500 for any other failure.
//
// Takes w (http.ResponseWriter) which receives the error.
// Takes span (trace.Span) which records it.
// Takes err (error) which is the read failure.
// Takes artefactID (string) which names the artefact, or "".
// Takes variantID (string) which names the variant.
func writeVariantDataError(ctx context.Context, w http.ResponseWriter, span trace.Span, err error, artefactID, variantID string) {
	_, l := logger_domain.From(ctx, log)
	if errors.Is(err, registry_domain.ErrBlobNotFound) {
		l.Warn(ctx, "A variant's blob is missing; answering 404 until it is rebuilt",
			logger_domain.String(logFieldArtefactID, artefactID),
			logger_domain.String(logFieldVariantID, variantID))
		span.SetStatus(codes.Error, "variant blob missing")
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	l.ReportError(ctx, span, err, "Failed to get blob stream for variant",
		logger_domain.String(logFieldArtefactID, artefactID),
		logger_domain.String(logFieldVariantID, variantID))
	http.Error(w, errMessageInternalServer, http.StatusInternalServerError)
}

// findBestCompressedVariant selects the encoding of base to serve for the client's
// Accept-Encoding header, preferring brotli over gzip.
//
// A compressed variant is only chosen when it carries base's bytes, by the registry's
// lineage rule (registry_dto.ArtefactMeta.SelectEncodedVariant). An artefact can hold
// several chains at once, such as the previous build's and the one the dev server
// compiled after an edit, and a content-addressed URL must get its own bytes in every
// encoding. When base has no acceptable encoding, base itself is served.
//
// Takes r (*http.Request) which provides the Accept-Encoding header.
// Takes artefact (*registry_dto.ArtefactMeta) which contains available variants.
// Takes base (*registry_dto.Variant) which is the variant being served.
//
// Returns *registry_dto.Variant which is the encoded variant, base when none applies, or
// nil when base is nil.
func findBestCompressedVariant(r *http.Request, artefact *registry_dto.ArtefactMeta, base *registry_dto.Variant) *registry_dto.Variant {
	if base == nil {
		return nil
	}
	acceptEncoding := r.Header.Get(headerAcceptEncoding)

	if strings.Contains(acceptEncoding, encodingBrotli) {
		if v := artefact.SelectEncodedVariant(base, encodingBrotli); v != nil {
			return v
		}
	}

	if strings.Contains(acceptEncoding, encodingGzip) {
		if v := artefact.SelectEncodedVariant(base, encodingGzip); v != nil {
			return v
		}
	}

	return base
}

// generateMissingVariants generates each named profile that the registry does not yet
// hold a valid variant for (registry_dto.ArtefactMeta.SelectVariant). A variant made from
// a source that has since been replaced does not count, so it is regenerated.
//
// Takes registryService (registry_domain.RegistryService) which fetches fresh artefact
// state.
// Takes variantGenerator (daemon_domain.OnDemandVariantGenerator) which creates the
// variants.
// Takes artefact (*registry_dto.ArtefactMeta) which identifies the source artefact.
// Takes profileNames ([]string) which lists the profiles to generate.
func generateMissingVariants(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	variantGenerator daemon_domain.OnDemandVariantGenerator,
	artefact *registry_dto.ArtefactMeta,
	profileNames []string,
) {
	ctx, l := logger_domain.From(ctx, log)

	for _, profileName := range profileNames {
		freshArtefact, err := registryService.GetArtefact(ctx, artefact.ID)
		if err == nil && freshArtefact.SelectVariant(profileName, "") != nil {
			l.Trace(ctx, "Valid variant already exists, skipping background generation",
				logger_domain.String(logFieldProfileName, profileName))
			continue
		}
		generateBackgroundVariant(ctx, variantGenerator, artefact, profileName)
	}
}

// generateBackgroundVariant creates a single variant and logs the result.
//
// Takes variantGenerator (daemon_domain.OnDemandVariantGenerator) which creates the
// variant.
// Takes artefact (*registry_dto.ArtefactMeta) which identifies the source artefact.
// Takes profileName (string) which specifies the variant profile to create.
func generateBackgroundVariant(
	ctx context.Context,
	variantGenerator daemon_domain.OnDemandVariantGenerator,
	artefact *registry_dto.ArtefactMeta,
	profileName string,
) {
	ctx, l := logger_domain.From(ctx, log)

	startTime := time.Now()
	_, err := variantGenerator.GenerateVariant(ctx, artefact, profileName)
	duration := time.Since(startTime).Milliseconds()

	if err != nil {
		l.Warn(ctx, "Background variant generation failed",
			logger_domain.String(logFieldArtefactID, artefact.ID),
			logger_domain.String(logFieldProfileName, profileName),
			logger_domain.Error(err))
		return
	}
	l.Trace(ctx, "Background variant generated successfully",
		logger_domain.String(logFieldArtefactID, artefact.ID),
		logger_domain.String(logFieldProfileName, profileName),
		logger_domain.Int64("durationMs", duration))
}

// buildMasterPlaylist creates an HLS master playlist from video profiles.
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the video profiles to
// include in the playlist.
//
// Returns string which is the complete m3u8 master playlist content.
func buildMasterPlaylist(artefact *registry_dto.ArtefactMeta) string {
	var buffer bytes.Buffer
	_, _ = buffer.WriteString("#EXTM3U\n")

	for i := range artefact.DesiredProfiles {
		np := &artefact.DesiredProfiles[i]
		quality, isVariant := strings.CutPrefix(np.Name, hlsVariantPrefix)
		if !isVariant {
			continue
		}
		qualityInfo, ok := hlsQualityConfigs[quality]
		if !ok {
			continue
		}

		_, _ = fmt.Fprintf(&buffer, "#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%s\n",
			qualityInfo.bandwidth, qualityInfo.resolution)
		_, _ = fmt.Fprintf(&buffer, "%s/manifest.m3u8\n", quality)
	}

	return buffer.String()
}

// buildVariantPlaylist creates an HLS variant playlist from video chunks.
//
// Takes variant (*registry_dto.Variant) which holds the video chunks to include.
//
// Returns string which is the complete M3U8 playlist content.
func buildVariantPlaylist(variant *registry_dto.Variant) string {
	var buffer bytes.Buffer
	_, _ = buffer.WriteString("#EXTM3U\n")
	_, _ = buffer.WriteString("#EXT-X-VERSION:3\n")

	maxDuration := 0.0
	for i := range variant.Chunks {
		chunk := &variant.Chunks[i]
		if chunk.DurationSeconds != nil && *chunk.DurationSeconds > maxDuration {
			maxDuration = *chunk.DurationSeconds
		}
	}
	if maxDuration == 0 {
		maxDuration = hlsDefaultSegmentDuration
	}

	_, _ = fmt.Fprintf(&buffer, "#EXT-X-TARGETDURATION:%d\n", int(math.Round(maxDuration)))
	_, _ = buffer.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")

	for i := range variant.Chunks {
		chunk := &variant.Chunks[i]
		if chunk.MimeType != "video/mp2t" && chunk.MimeType != "video/MP2T" {
			continue
		}

		duration := hlsDefaultSegmentDuration
		if chunk.DurationSeconds != nil {
			duration = *chunk.DurationSeconds
		}

		_, _ = fmt.Fprintf(&buffer, "#EXTINF:%.6f,\n", duration)
		_, _ = fmt.Fprintf(&buffer, "%s\n", chunk.ChunkID)
	}

	_, _ = buffer.WriteString("#EXT-X-ENDLIST\n")
	return buffer.String()
}

// lookupArtefactChunk finds the variant and chunk for a video artefact.
//
// Takes registryService (registry_domain.RegistryService) which provides access to stored
// artefacts.
// Takes artefactID (string) which identifies the video artefact.
// Takes quality (string) which identifies the quality variant to find.
// Takes chunkID (string) which identifies the chunk to find.
// Takes preferRelease (string) which is this instance's release, preferred when set.
//
// Returns *registry_dto.Variant which is the servable quality variant, chosen by the
// registry's rule (registry_dto.ArtefactMeta.ServableVariantByID) so a segment request
// resolves to the same rendition the variant playlist listed.
// Returns *registry_dto.VariantChunk which is the requested chunk.
// Returns error when the artefact, variant, or chunk cannot be found.
func lookupArtefactChunk(
	ctx context.Context,
	registryService registry_domain.RegistryService,
	artefactID, quality, chunkID, preferRelease string,
) (*registry_dto.Variant, *registry_dto.VariantChunk, error) {
	ctx, l := logger_domain.From(ctx, log)

	variantID := hlsVariantPrefix + quality
	artefact, err := registryService.GetArtefact(ctx, artefactID)
	if err != nil {
		l.Warn(ctx, "Failed to find video artefact", logger_domain.Error(err))
		return nil, nil, fmt.Errorf("getting video artefact %q: %w", artefactID, err)
	}

	variant := artefact.ServableVariantByID(variantID, preferRelease)
	if variant == nil {
		l.Warn(ctx, msgVariantNotFound, logger_domain.String("variantID", variantID))
		return nil, nil, fmt.Errorf("variant not found: %s", variantID)
	}

	chunk := findChunkByID(variant, chunkID)
	if chunk == nil {
		l.Warn(ctx, "Chunk not found", logger_domain.String(logFieldChunkID, chunkID))
		return nil, nil, fmt.Errorf("chunk not found: %s", chunkID)
	}

	return variant, chunk, nil
}

// streamChunkToResponse writes chunk data to an HTTP response.
//
// Takes w (http.ResponseWriter) which receives the streamed data.
// Takes chunkData (io.ReadCloser) which provides the content to stream.
// Takes chunk (*registry_dto.VariantChunk) which provides metadata for headers.
func streamChunkToResponse(
	ctx context.Context,
	w http.ResponseWriter,
	chunkData io.ReadCloser,
	chunk *registry_dto.VariantChunk,
) {
	ctx, l := logger_domain.From(ctx, log)

	defer func() {
		if closeErr := chunkData.Close(); closeErr != nil {
			l.Warn(ctx, "Failed to close chunk data", logger_domain.Error(closeErr))
		}
	}()

	h := w.Header()
	h[headerContentType] = []string{chunk.MimeType}
	h[headerCacheControl] = headerValCacheImmutable
	h[headerContentLength] = []string{strconv.FormatInt(chunk.SizeBytes, 10)}

	if _, err := io.Copy(w, chunkData); err != nil {
		l.Warn(ctx, "Error streaming chunk", logger_domain.Error(err))
	}
}

// findChunkByID finds a chunk with the given ID within a variant.
//
// Takes variant (*registry_dto.Variant) which contains the chunks to search.
// Takes chunkID (string) which is the ID of the chunk to find.
//
// Returns *registry_dto.VariantChunk which is the matching chunk, or nil if not found.
func findChunkByID(variant *registry_dto.Variant, chunkID string) *registry_dto.VariantChunk {
	for i := range variant.Chunks {
		if variant.Chunks[i].ChunkID == chunkID {
			return &variant.Chunks[i]
		}
	}
	return nil
}

// notFoundWithRuntimeVersion builds the handler for requests that match no route.
//
// It names the runtime version like every other dynamic response, so a tab that navigates
// to a missing page still learns that the server runs a different build.
//
// Takes notFoundHandler (http.Handler) which renders the not found page, or nil for the
// plain 404 response.
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the core runtime build the
// server sends.
//
// Returns http.Handler which sets the runtime version header and then answers 404.
func notFoundWithRuntimeVersion(notFoundHandler http.Handler, build daemon_frontend.CoreRuntimeBuild) http.Handler {
	if notFoundHandler == nil {
		notFoundHandler = http.HandlerFunc(http.NotFound)
	}
	return runtimeVersionMiddleware(build.RuntimeVersion())(notFoundHandler)
}
