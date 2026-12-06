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
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/go-chi/chi/v5"
	"piko.sh/piko/internal/analytics/analytics_domain"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/spamdetect/spamdetect_domain"
	"piko.sh/piko/internal/templater/templater_domain"
)

// RouterManagerConfig bundles the configuration parameters for creating a RouterManager.
type RouterManagerConfig struct {
	// ArtefactCache provides the cache hexagon instance for artefact metadata. May be nil to
	// disable metadata caching.
	ArtefactCache cache_domain.Cache[string, *registry_dto.ArtefactMeta]

	// CaptchaService verifies captcha tokens. Nil when captcha is disabled.
	CaptchaService captcha_domain.CaptchaServicePort

	// SpamDetectService analyses form content for spam. Nil when disabled.
	SpamDetectService spamdetect_domain.SpamDetectServicePort

	// RegistryService provides access to the service registry.
	RegistryService registry_domain.RegistryService

	// VariantGenerator creates resource variants when they are requested.
	VariantGenerator daemon_domain.OnDemandVariantGenerator

	// PresignDownloadHandler handles presigned URL downloads; may be nil.
	PresignDownloadHandler http.Handler

	// PresignUploadHandler handles presigned URL uploads; nil disables this feature.
	PresignUploadHandler http.Handler

	// PublicDownloadHandler serves public storage downloads; nil disables the route.
	PublicDownloadHandler http.Handler

	// RateLimitService provides rate limiting for the rate limiting middleware and the
	// per-action limits; required when rate limiting is enabled.
	RateLimitService security_domain.RateLimitService

	// AuthProvider resolves the authentication state of each request. Nil when no provider
	// is configured, in which case the auth guard is not installed.
	AuthProvider daemon_dto.AuthProvider

	// CSRFService creates and validates CSRF tokens.
	CSRFService security_domain.CSRFTokenService

	// ActionResponseCache caches action responses for actions that opt in; nil disables
	// response caching.
	ActionResponseCache cache_domain.Cache[string, []byte]

	// Actions maps action names to their handler entries.
	Actions map[string]ActionHandlerEntry

	// SiteSettings holds the website settings used by the router.
	SiteSettings *config.WebsiteConfig

	// AppRouter is the main HTTP router for the application.
	AppRouter *chi.Mux

	// RouterConfig provides the router-specific settings for BuildRouter.
	RouterConfig *daemon_domain.RouterConfig

	// AuthGuardConfig holds auth guard settings for page-level AuthPolicy enforcement. Nil
	// when no auth guard is configured.
	AuthGuardConfig *daemon_dto.AuthGuardConfig

	// AnalyticsService receives page view and action events. Nil when analytics is disabled.
	AnalyticsService *analytics_domain.Service

	// CacheMiddleware wraps handlers with HTTP caching behaviour.
	CacheMiddleware func(next http.Handler) http.Handler

	// Dependencies holds shared dependencies used by HTTP handlers.
	Dependencies *daemon_domain.HTTPHandlerDependencies

	// InstanceRelease is this running binary's release identifier.
	InstanceRelease string

	// CSPConfig holds the Content Security Policy settings for security headers.
	CSPConfig security_dto.CSPRuntimeConfig

	// RouteSettings provides typed route settings for route mounting.
	RouteSettings RouteSettings

	// RateLimitConfig holds the per-action rate limit settings applied to action routes.
	RateLimitConfig security_dto.RateLimitValues
}

// RouterManager serves requests through the currently committed router.
//
// Replacing the router lets requests already in progress finish on their original router.
type RouterManager struct {
	// spamdetectService analyses form content for spam. Nil when disabled.
	spamdetectService spamdetect_domain.SpamDetectServicePort

	// presignDownloadHandler handles presigned URL downloads; may be nil.
	presignDownloadHandler http.Handler

	// registryService provides access to the artefact registry.
	registryService registry_domain.RegistryService

	// variantGenerator builds image variants when routes are set up.
	variantGenerator daemon_domain.OnDemandVariantGenerator

	// current holds the active router and the builder that created it. Requests load it
	// without locking.
	//
	// Reloads publish a new value.
	current atomic.Pointer[activeRouter]

	// presignUploadHandler provides presigned URL uploads; nil disables this feature.
	presignUploadHandler http.Handler

	// publicDownloadHandler serves public storage downloads; nil disables the route.
	publicDownloadHandler http.Handler

	// rateLimitService controls request rate limits for the rate limiting middleware.
	rateLimitService security_domain.RateLimitService

	// authProvider resolves the authentication state of each request; nil when none is
	// configured.
	authProvider daemon_dto.AuthProvider

	// captchaService verifies captcha tokens. Nil when captcha is disabled.
	captchaService captcha_domain.CaptchaServicePort

	// actionResponseCache caches responses of actions that opt in; nil disables it.
	actionResponseCache cache_domain.Cache[string, []byte]

	// artefactCache provides the cache hexagon instance for artefact metadata.
	artefactCache cache_domain.Cache[string, *registry_dto.ArtefactMeta]

	// csrfService creates and checks CSRF tokens.
	csrfService security_domain.CSRFTokenService

	// cacheMiddleware wraps handlers to add response caching.
	cacheMiddleware func(next http.Handler) http.Handler

	// dependencies holds shared dependencies used when setting up HTTP routes.
	dependencies *daemon_domain.HTTPHandlerDependencies

	// appRouter is the main HTTP router for application routes.
	appRouter *chi.Mux

	// routerConfig stores router-specific settings used when building routers.
	routerConfig *daemon_domain.RouterConfig

	// authGuardConfig holds auth guard settings for page-level AuthPolicy enforcement. Nil
	// when no auth guard is configured.
	authGuardConfig *daemon_dto.AuthGuardConfig

	// analyticsService receives page view and action events; nil when disabled.
	analyticsService *analytics_domain.Service

	// actions maps action names to handlers for route processing.
	actions map[string]ActionHandlerEntry

	// siteSettings holds the website settings that route handlers use.
	siteSettings *config.WebsiteConfig

	// instanceRelease is this running binary's release identifier.
	instanceRelease string

	// cspConfig holds the CSP settings from startup; read-only after start.
	cspConfig security_dto.CSPRuntimeConfig

	// routeSettings stores typed route settings used when mounting routes.
	routeSettings RouteSettings

	// rateLimitConfig holds the per-action rate limit settings.
	rateLimitConfig security_dto.RateLimitValues

	// reloadMu serialises Commit and Close, so concurrent commits publish in call order and
	// every builder is closed exactly once.
	reloadMu sync.Mutex

	// closed is set by Close so later reloads publish nothing. Guarded by reloadMu.
	closed bool
}

// NewRouterManager creates a new RouterManager that is not yet set up.
//
// Takes routerManagerConfig (*RouterManagerConfig) which provides all dependencies and
// settings for the router manager.
//
// Returns *RouterManager which is ready for use after setup.
func NewRouterManager(routerManagerConfig *RouterManagerConfig) *RouterManager {
	return &RouterManager{
		csrfService:            routerManagerConfig.CSRFService,
		registryService:        routerManagerConfig.RegistryService,
		variantGenerator:       routerManagerConfig.VariantGenerator,
		cspConfig:              routerManagerConfig.CSPConfig,
		dependencies:           routerManagerConfig.Dependencies,
		siteSettings:           routerManagerConfig.SiteSettings,
		actions:                routerManagerConfig.Actions,
		cacheMiddleware:        routerManagerConfig.CacheMiddleware,
		appRouter:              routerManagerConfig.AppRouter,
		routerConfig:           routerManagerConfig.RouterConfig,
		routeSettings:          routerManagerConfig.RouteSettings,
		presignUploadHandler:   routerManagerConfig.PresignUploadHandler,
		presignDownloadHandler: routerManagerConfig.PresignDownloadHandler,
		rateLimitService:       routerManagerConfig.RateLimitService,
		publicDownloadHandler:  routerManagerConfig.PublicDownloadHandler,
		authProvider:           routerManagerConfig.AuthProvider,
		analyticsService:       routerManagerConfig.AnalyticsService,
		actionResponseCache:    routerManagerConfig.ActionResponseCache,
		rateLimitConfig:        routerManagerConfig.RateLimitConfig,
		instanceRelease:        routerManagerConfig.InstanceRelease,
		authGuardConfig:        routerManagerConfig.AuthGuardConfig,
		artefactCache:          routerManagerConfig.ArtefactCache,
		captchaService:         routerManagerConfig.CaptchaService,
		spamdetectService:      routerManagerConfig.SpamDetectService,
		current:                atomic.Pointer[activeRouter]{},
		reloadMu:               sync.Mutex{},
		closed:                 false,
	}
}

var (
	// routeContextPool recycles the route contexts the application route matcher uses for
	// lookups, so serving a request allocates none.
	routeContextPool = sync.Pool{New: func() any { return chi.NewRouteContext() }}

	// errRouterManagerClosed is returned by PrepareRoutes and Commit after Close has run.
	errRouterManagerClosed = errors.New("router manager is closed")

	// errPreparedRouterUsed is returned by Commit on a router already committed or
	// discarded.
	errPreparedRouterUsed = errors.New("prepared router was already committed or discarded")
)

// activeRouter pairs a built router with the builder that owns its resources. A value is
// never changed after it is published.
type activeRouter struct {
	// handler is the router that serves requests.
	handler http.Handler

	// builder created handler. The builder is closed when the router is replaced.
	builder daemon_domain.RouterBuilder
}

// ServeHTTP passes each request to the router active when handling starts.
//
// A request stays with that router during a route reload. Before a router is installed,
// ServeHTTP responds with HTTP 503.
//
// Takes w (http.ResponseWriter) which receives the HTTP response.
// Takes r (*http.Request) which contains the incoming HTTP request.
func (rm *RouterManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if active := rm.current.Load(); active != nil {
		active.handler.ServeHTTP(w, r)
	} else {
		http.Error(w, "Service is initialising, please try again shortly.", http.StatusServiceUnavailable)
	}
}

// PrepareRoutes builds a replacement router without installing it.
//
// Preparation can overlap a commit. The caller must commit or discard the prepared
// router.
//
// Takes store (templater_domain.ManifestStoreView) which provides the manifest data for
// the routes.
//
// Returns *PreparedRouter which can be committed or discarded.
// Returns error when the manager is closed or the router cannot be built.
func (rm *RouterManager) PrepareRoutes(ctx context.Context, store templater_domain.ManifestStoreView) (*PreparedRouter, error) {
	if rm.isClosed() {
		return nil, errRouterManagerClosed
	}
	prepared, err := rm.buildRouter(ctx, store)
	if err != nil {
		return nil, err
	}
	return &PreparedRouter{manager: rm, router: prepared, used: atomic.Bool{}}, nil
}

// PreparedRouter is a router built by PrepareRoutes and not yet serving.
type PreparedRouter struct {
	// manager is the router manager the router belongs to.
	manager *RouterManager

	// router is the built router and the builder that owns its resources.
	router *activeRouter

	// used makes Commit and Discard take effect at most once between them.
	used atomic.Bool
}

// Commit installs the prepared router for new requests.
//
// The caller must order commits by generation. Requests already running keep their
// original router.
//
// Returns error which is errRouterManagerClosed after Close, in which case the prepared
// router is released, or errPreparedRouterUsed when it was already committed or
// discarded.
//
// Concurrency: The reload lock serialises commits.
func (p *PreparedRouter) Commit(_ context.Context) error {
	if !p.used.CompareAndSwap(false, true) {
		return errPreparedRouterUsed
	}
	rm := p.manager
	rm.reloadMu.Lock()
	defer rm.reloadMu.Unlock()
	if rm.closed {
		p.router.builder.Close()
		return errRouterManagerClosed
	}
	rm.swapLocked(p.router)
	return nil
}

// Discard releases a prepared router that will never be committed.
func (p *PreparedRouter) Discard() {
	if p.used.CompareAndSwap(false, true) {
		p.router.builder.Close()
	}
}

// Close stops background goroutines owned by the current builder.
//
// This includes resources such as the artefact metadata cache. Call during application
// shutdown.
//
// Safe for concurrent use. Close waits for a reload in progress, closes the current
// builder once, and stops later reloads from publishing a router whose builder would
// never be closed. Calling Close again does nothing.
func (rm *RouterManager) Close() {
	rm.reloadMu.Lock()
	defer rm.reloadMu.Unlock()

	if rm.closed {
		return
	}
	rm.closed = true

	if active := rm.current.Load(); active != nil {
		active.builder.Close()
	}
}

// isClosed reports whether Close has run.
//
// Returns bool which is true once the manager is closed.
//
// Concurrency: Shutdown and this check share the reload lock.
func (rm *RouterManager) isClosed() bool {
	rm.reloadMu.Lock()
	defer rm.reloadMu.Unlock()
	return rm.closed
}

// buildRouter builds the full router for a manifest.
//
// Takes store (templater_domain.ManifestStoreView) which provides the manifest data.
//
// Returns *activeRouter which pairs the router with its builder.
// Returns error when the router build fails.
func (rm *RouterManager) buildRouter(ctx context.Context, store templater_domain.ManifestStoreView) (*activeRouter, error) {
	newAppRouter, notFoundHandler := rm.buildReloadedAppRouter(ctx, store)

	builder := NewHTTPRouterBuilder(rm.artefactCache, rm.instanceRelease)
	finalRouter, err := builder.BuildRouter(
		ctx,
		rm.routerConfig,
		daemon_domain.RouterDependencies{
			RegistryService:        rm.registryService,
			UserRouter:             newAppRouter,
			NotFoundHandler:        notFoundHandler,
			VariantGenerator:       rm.variantGenerator,
			CSPConfig:              rm.cspConfig,
			PresignUploadHandler:   rm.presignUploadHandler,
			PresignDownloadHandler: rm.presignDownloadHandler,
			RateLimitService:       rm.rateLimitService,
			PublicDownloadHandler:  rm.publicDownloadHandler,
			AuthProvider:           rm.authProvider,
			AuthGuardConfig:        rm.authGuardConfig,
			AnalyticsService:       rm.analyticsService,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to build new router during reload: %w", err)
	}
	return &activeRouter{handler: finalRouter, builder: builder}, nil
}

// swapLocked makes a router current and releases the one it replaces.
//
// Callers must hold reloadMu.
//
// Takes next (*activeRouter) which is the router to serve.
func (rm *RouterManager) swapLocked(next *activeRouter) {
	previous := rm.current.Swap(next)
	if previous != nil {
		previous.builder.Close()
	}
}

// buildReloadedAppRouter combines manifest and application routes with a not-found
// handler for the new store.
//
// Takes store (templater_domain.ManifestStoreView) which provides the new manifest data.
//
// Returns router (http.Handler) which combines generated and application routes.
// Returns notFound (http.Handler) which is the not-found handler resolving custom error
// pages against store.
func (rm *RouterManager) buildReloadedAppRouter(ctx context.Context, store templater_domain.ManifestStoreView) (router, notFound http.Handler) {
	newAppRouter := chi.NewRouter()
	newAppRouter.Use(rm.appRouter.Middlewares()...)

	MountRoutesFromManifest(ctx, &MountRoutesConfig{
		Router:              newAppRouter,
		Dependencies:        rm.dependencies,
		Store:               store,
		CSRFService:         rm.csrfService,
		RouteSettings:       rm.routeSettings,
		SiteSettings:        rm.siteSettings,
		Actions:             rm.actions,
		CacheMiddleware:     rm.cacheMiddleware,
		AuthGuardConfig:     rm.authGuardConfig,
		CaptchaService:      rm.captchaService,
		SpamDetectService:   rm.spamdetectService,
		RateLimitService:    rm.rateLimitService,
		ActionResponseCache: rm.actionResponseCache,
		RateLimitConfig:     rm.rateLimitConfig,
	})

	notFoundHandler := createNotFoundHandler(newAppRouter, pageErrorContext{
		Dependencies:  rm.dependencies,
		Store:         store,
		WebsiteConfig: rm.siteSettings,
		Entry:         nil,
		Span:          nil,
	})
	return retainApplicationRoutes(newAppRouter, rm.appRouter), notFoundHandler
}

// applicationRouteMatcher identifies registrations without invoking middleware or
// handlers.
//
// Find records the outer route in RoutePatterns even when a mounted child will return its
// own 404 or 405. This also retains exact mount roots, which Chi omits from Routes. The
// flat path matcher handles method refusals.
type applicationRouteMatcher struct {
	// router holds the original registrations, including mounted handlers.
	router *chi.Mux

	// paths matches registered paths independently of the request method.
	paths *chi.Mux
}

// find identifies the outer registered route for a request method and path.
//
// Takes method (string) which is the HTTP request method.
// Takes path (string) which is the request path to match.
//
// Returns string which is the outer route pattern, or an empty string if none matches.
func (matcher applicationRouteMatcher) find(method, path string) string {
	routeContext := acquireRouteContext()
	defer releaseRouteContext(routeContext)
	matcher.router.Find(routeContext, method, path)
	if len(routeContext.RoutePatterns) == 0 {
		return ""
	}
	return routeContext.RoutePatterns[0]
}

// findPath returns the pattern registered for a path regardless of method.
//
// Takes path (string) which is the request path to match.
//
// Returns string which is the pattern, or an empty string if none matches.
func (matcher applicationRouteMatcher) findPath(path string) string {
	routeContext := acquireRouteContext()
	defer releaseRouteContext(routeContext)
	return matcher.paths.Find(routeContext, http.MethodGet, path)
}

// newApplicationRouteMatcher builds a matcher for application registrations and paths.
//
// Takes router (*chi.Mux) which contains the original route registrations.
//
// Returns applicationRouteMatcher which supports method and path lookups.
func newApplicationRouteMatcher(router *chi.Mux) applicationRouteMatcher {
	matcher := applicationRouteMatcher{router: router, paths: chi.NewRouter()}
	for _, route := range router.Routes() {
		matcher.paths.Handle(route.Pattern, http.NotFoundHandler())
	}
	return matcher
}

// preferGeneratedRoute applies Chi's precedence to generated and application patterns.
//
// Static segments precede parameters and wildcards, and generated registrations win equal
// patterns. Only overlapping, distinct patterns need a comparison.
//
// Takes priorities (*routePriorities) which stores the precedence router for each pair of
// overlapping patterns.
// Takes generated (string) which is the matching generated pattern, or an empty string.
// Takes application (string) which is the matching application pattern, or an empty
// string.
// Takes path (string) which is the request path used to compare route precedence.
//
// Returns bool which is true when the generated route takes precedence.
func preferGeneratedRoute(priorities *routePriorities, generated, application, path string) bool {
	if generated == "" {
		return false
	}
	if application == "" || generated == application {
		return true
	}
	routeContext := acquireRouteContext()
	defer releaseRouteContext(routeContext)
	return priorities.router(generated, application).Find(routeContext, http.MethodGet, path) == generated
}

// routePatternPair identifies one overlapping generated and application pattern.
type routePatternPair struct {
	// generated is the generated route's pattern.
	generated string

	// application is the application route's pattern.
	application string
}

// routePriorities caches, per overlapping pattern pair, the two-route router that applies
// Chi's precedence, so a request never builds one.
type routePriorities struct {
	// routers maps each routePatternPair to its *chi.Mux.
	routers sync.Map
}

// router returns the precedence router for a pattern pair, building it once.
//
// Takes generated (string) which is the generated pattern.
// Takes application (string) which is the application pattern.
//
// Returns *chi.Mux which has both patterns registered.
func (p *routePriorities) router(generated, application string) *chi.Mux {
	key := routePatternPair{generated: generated, application: application}
	if cached, ok := p.routers.Load(key); ok {
		if mux, isMux := cached.(*chi.Mux); isMux {
			return mux
		}
	}
	priority := chi.NewRouter()
	priority.Handle(application, http.NotFoundHandler())
	priority.Handle(generated, http.NotFoundHandler())
	actual, _ := p.routers.LoadOrStore(key, priority)
	if mux, isMux := actual.(*chi.Mux); isMux {
		return mux
	}
	return priority
}

// retainApplicationRoutes composes a generated router with the original application
// router.
//
// Takes generated (*chi.Mux) which contains this reload's framework routes.
// Takes application (*chi.Mux) which contains the original application registrations.
//
// Returns http.Handler which dispatches to the router owning the requested route.
func retainApplicationRoutes(generated, application *chi.Mux) http.Handler {
	generatedRoutes := newApplicationRouteMatcher(generated)
	applicationRoutes := newApplicationRouteMatcher(application)
	priorities := &routePriorities{routers: sync.Map{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		if routeContext := chi.RouteContext(r.Context()); routeContext != nil && routeContext.RoutePath != "" {
			path = routeContext.RoutePath
		}
		generatedPattern := generatedRoutes.find(r.Method, path)
		applicationPattern := applicationRoutes.find(r.Method, path)
		if generatedPattern == "" && applicationPattern == "" {
			generatedPattern = generatedRoutes.findPath(path)
			applicationPattern = applicationRoutes.findPath(path)
		}
		if applicationPattern != "" && !preferGeneratedRoute(priorities, generatedPattern, applicationPattern, path) {
			application.ServeHTTP(w, r)
			return
		}
		generated.ServeHTTP(w, r)
	})
}

// acquireRouteContext takes a reset route context from the pool.
//
// Returns *chi.Context which is ready for a Find.
func acquireRouteContext() *chi.Context {
	routeContext, ok := routeContextPool.Get().(*chi.Context)
	if !ok {
		return chi.NewRouteContext()
	}
	routeContext.Reset()
	return routeContext
}

// releaseRouteContext returns a route context to the pool.
//
// Takes routeContext (*chi.Context) which is no longer used.
func releaseRouteContext(routeContext *chi.Context) {
	routeContextPool.Put(routeContext)
}
