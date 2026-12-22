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

package daemon_domain

import (
	"context"
	"crypto/tls"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"piko.sh/piko/internal/analytics/analytics_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/piko/internal/templater/templater_domain"
)

// DaemonService defines the interface for the main daemon that manages the HTTP server
// lifecycle, file watching, and asset processing.
type DaemonService interface {
	// RunDev runs the application in development mode.
	//
	// Returns error when the development server fails to start or stops with an error.
	RunDev(parentCtx context.Context) error

	// RunProd runs the application in production mode.
	//
	// Returns error when the application fails to start or encounters a fatal error.
	RunProd(parentCtx context.Context) error

	// Stop halts the running process and releases its resources.
	//
	// Returns error when the shutdown fails or the context is cancelled.
	Stop(ctx context.Context) error

	// GetHandler returns the raw final router, without the per-request carrier or trace
	// extraction the network server adds. Use it to test without starting the full
	// server; embedders use InProcessHandler instead.
	//
	// Returns http.Handler which processes incoming HTTP requests.
	GetHandler() http.Handler

	// InProcessHandler prepares the daemon to serve requests without a network listener and
	// returns the final router wrapped with trace-context extraction and the pooled
	// PikoRequestCtx carrier, the same wrapping the main server uses.
	//
	// Production daemons turn watch mode off, as RunProd does. Development daemons subscribe
	// to coordinator build notifications for the daemon's lifetime, as RunDev does; Stop
	// ends the subscription. Calling it again returns the same handler and changes nothing.
	// The handler implements InProcessGate, so a host can refuse new requests and wait for
	// the admitted ones before it calls Stop.
	//
	// Returns http.Handler which serves requests in-process and is safe for concurrent use.
	InProcessHandler(ctx context.Context) http.Handler
}

// ServerAdapter defines an interface for HTTP server operations. It allows different
// server types to be used for testing.
type ServerAdapter interface {
	// ListenAndServe starts the HTTP server on the given address.
	//
	// Takes address (string) which specifies the TCP address to listen on.
	// Takes handler (http.Handler) which processes incoming HTTP requests.
	//
	// Returns error when the server fails to start or encounters a fatal error.
	ListenAndServe(ctx context.Context, address string, handler http.Handler) error

	// Bound reports when the listener is accepting connections.
	//
	// It may be called before ListenAndServe and from any goroutine.
	//
	// Returns <-chan struct{} which closes once the listener is bound.
	Bound() <-chan struct{}

	// Shutdown stops the service in a controlled way.
	//
	// Returns error when the shutdown fails or the context is cancelled.
	Shutdown(ctx context.Context) error

	// SetOnBound registers an optional callback that runs once the server has bound a port.
	//
	// The callback is invoked after the server successfully binds to a port, before it
	// starts serving requests. The callback receives the resolved listen address.
	//
	// Takes callback (func(address string)) which is invoked with the resolved listen
	// address.
	SetOnBound(func(address string))
}

// ServerOptions holds the engine-neutral settings for building a ServerAdapter.
//
// It uses only standard library types, so an HTTP engine provider in a separate module
// (such as fasthttp) can read it without depending on piko internals. The bootstrap layer
// resolves TLS into a *tls.Config with GetCertificate wired for hot reload. A nil
// TLSConfig means plain HTTP. A zero duration or size selects the engine's default.
type ServerOptions struct {
	// TLSConfig is the resolved TLS configuration, or nil for plain HTTP. Providers must not
	// modify it; clone it to change engine-specific fields such as NextProtos.
	TLSConfig *tls.Config

	// Purpose names the server role ("main" or "health") for logging.
	Purpose string

	// ReadTimeout limits the time to read a whole request.
	ReadTimeout time.Duration

	// WriteTimeout limits the time to write a response.
	WriteTimeout time.Duration

	// IdleTimeout limits how long a keep-alive connection waits for the next request.
	IdleTimeout time.Duration

	// ReadHeaderTimeout limits the time to read request headers.
	ReadHeaderTimeout time.Duration

	// MaxHeaderBytes is the largest request header size allowed.
	MaxHeaderBytes int

	// MaxRequestBodyBytes is the largest request body an engine accepts before the handler
	// runs.
	//
	// The net/http engine ignores it because per-route limits apply there. Engines that need
	// a fixed limit per connection (such as fasthttp) use it.
	MaxRequestBodyBytes int
}

// HTTPServerProvider builds the main ServerAdapter for a chosen HTTP engine.
//
// The default provider serves on net/http. An opt-in provider, set with the application's
// WithHTTPServerProvider option, may serve on another engine such as fasthttp. The
// adapter is given a standard http.Handler in ListenAndServe, so the chi router,
// middleware chain and render path are the same on every engine.
type HTTPServerProvider interface {
	// NewServerAdapter builds a ServerAdapter configured from opts.
	//
	// Takes opts (ServerOptions) which holds the server settings and resolved TLS.
	//
	// Returns ServerAdapter which serves requests using the chosen HTTP engine.
	NewServerAdapter(opts ServerOptions) ServerAdapter
}

// RouterDependencies groups all dependencies needed to build the HTTP router. This
// reduces parameter count and makes the BuildRouter signature more maintainable.
type RouterDependencies struct {
	// RegistryService provides access to the asset registry.
	RegistryService registry_domain.RegistryService

	// UserRouter handles user-defined routes.
	UserRouter http.Handler

	// NotFoundHandler responds to requests that match no registered route; nil falls back to
	// the standard plain 404 response.
	NotFoundHandler http.Handler

	// VariantGenerator creates image variants on demand.
	VariantGenerator OnDemandVariantGenerator

	// PresignUploadHandler handles presigned URL uploads; may be nil if not enabled.
	PresignUploadHandler http.Handler

	// PresignDownloadHandler handles presigned URL downloads. May be nil if not enabled.
	PresignDownloadHandler http.Handler

	// PublicDownloadHandler handles public file downloads without authentication; may be nil
	// if not enabled.
	PublicDownloadHandler http.Handler

	// RateLimitService provides rate limiting for the rate limiting middleware.
	RateLimitService security_domain.RateLimitService

	// AuthProvider resolves authentication state from requests. Nil means no auth middleware
	// is installed.
	AuthProvider daemon_dto.AuthProvider

	// AuthGuardConfig controls route-level authentication enforcement. Nil means no route
	// protection middleware is installed.
	AuthGuardConfig *daemon_dto.AuthGuardConfig

	// AnalyticsService distributes analytics events to registered collectors. Nil means no
	// analytics middleware is installed.
	AnalyticsService *analytics_domain.Service

	// CSPConfig provides the computed CSP settings for security headers middleware.
	CSPConfig security_dto.CSPRuntimeConfig
}

// RouterConfig holds the exact fields the HTTP router needs from the server
// configuration. This replaces passing the full ServerConfig to BuildRouter, making the
// router's requirements explicit and decoupled.
type RouterConfig struct {
	FrameworkAssets *daemon_frontend.FrameworkAssets
	// DevAPIHandler serves the /_piko/dev/api/* REST endpoints for the dev tools overlay
	// widget. Nil in production mode.
	DevAPIHandler DevAPIHandlerPort

	// DevEventsBroadcaster serves the /_piko/dev/events SSE endpoint for dev-mode build
	// notifications. Nil in production mode.
	DevEventsBroadcaster http.Handler

	// DevPreviewHandler serves the /_piko/dev/preview/* endpoints for dev-mode template
	// previewing. Nil in production mode.
	DevPreviewHandler DevPreviewHandlerPort

	// GoScriptProducts serves compiled GoScript client-script products under
	// /_piko/gs/*. Nil when the project has no product store.
	GoScriptProducts http.Handler

	// GoScriptCatalogue serves the GoScript catalogue (generation, target and
	// diagnostics of each lang="gs" script) at /_piko/dev/gs for the dev widget and the
	// inspector. Nil in production mode.
	GoScriptCatalogue http.Handler

	// RobotsTxtBlock holds a pre-rendered robots.txt that blocks every crawler, served in
	// place of the stored artefact so a deploy can withhold itself from search without a
	// rebuild. Nil serves the artefact from the registry as usual.
	//
	// It is also the signal that this deploy is withheld from search at all, so the
	// X-Robots-Tag response header follows it rather than being configured separately.
	RobotsTxtBlock []byte

	// PublicDomain is the public-facing domain for CORS origins.
	PublicDomain string

	// DistServePath is the URL path prefix for serving the embedded frontend.
	DistServePath string

	// ArtefactServePath is the URL path prefix for serving artefacts.
	ArtefactServePath string

	// Reporting holds the Reporting-Endpoints header configuration.
	Reporting security_dto.ReportingValues

	// Port is the server port, used in log messages.
	Port string

	// SecurityHeaders holds the security headers middleware configuration.
	SecurityHeaders security_dto.SecurityHeadersValues

	// RateLimit holds the rate limiting configuration.
	RateLimit security_dto.RateLimitValues

	// RequestTimeoutSeconds sets the per-request timeout; 0 means no timeout.
	RequestTimeoutSeconds int

	// MaxConcurrentRequests is the maximum concurrent in-flight requests (default: 10000).
	// Set to 0 to disable.
	MaxConcurrentRequests int

	// ForceHTTPS enables HTTPS-only CORS origins, HSTS and the HTTP to HTTPS redirect for
	// requests that did not arrive over TLS (directly or via a proxy).
	ForceHTTPS bool

	// DisableHTTPCache forces all static asset responses to use no-cache, requiring ETag
	// revalidation on every request. Development builders set it; it is expressed
	// as a separate flag to clarify intent.
	DisableHTTPCache bool

	// CoreRuntimeBuild is the build of the core runtime served at the core module URL. It is
	// the minified build in production and the unminified one in the dev modes.
	CoreRuntimeBuild daemon_frontend.CoreRuntimeBuild

	// SitemapCacheMaxAgeSeconds is the max-age (in seconds) applied to the Cache-Control
	// header of /sitemap.xml, its chunks, and /robots.txt.
	SitemapCacheMaxAgeSeconds int
}

// DevAPIHandlerPort defines the interface for mounting dev API routes.
type DevAPIHandlerPort interface {
	// Mount registers the dev API routes on the given router.
	//
	// Takes router (chi.Router) which receives the route registrations.
	Mount(router chi.Router)
}

// DevPreviewHandlerPort defines the interface for mounting dev preview routes.
type DevPreviewHandlerPort interface {
	// Mount registers the preview API and render routes on the given router.
	//
	// Takes router (chi.Router) which receives the route registrations.
	Mount(router chi.Router)
}

// RouterBuilder defines how to build the final HTTP router. It is implemented by
// daemon_adapters.HTTPRouterBuilder.
type RouterBuilder interface {
	// BuildRouter constructs an HTTP router with the given configuration and dependencies.
	//
	// Takes config (*RouterConfig) which provides the router-specific settings.
	// Takes dependencies (RouterDependencies) which groups all router dependencies.
	//
	// Returns http.Handler which is the configured router ready to serve requests.
	// Returns error when router construction fails.
	BuildRouter(
		ctx context.Context,
		config *RouterConfig,
		dependencies RouterDependencies,
	) (http.Handler, error)

	// Close stops background goroutines owned by the builder. Call when the router is no
	// longer needed.
	Close()
}

// HTTPHandlerDependencies contains shared dependencies required by HTTP handlers.
//
// Struct validation is not among them: `validate:"..."` tags are enforced by the binder
// as each action input is bound, so a handler that binds an input receives an already
// validated destination. The SSE transport is the exception, since it streams from the
// action rather than invoking it with bound arguments and so binds nothing.
type HTTPHandlerDependencies struct {
	// Templater probes and renders pages and partials for HTTP requests.
	Templater templater_domain.TemplaterService
}

// SEOServicePort defines the contract for generating SEO artefacts such as sitemap.xml
// and robots.txt from a project view. This is an optional dependency; if nil, SEO
// artefact generation is skipped during hot-reload.
type SEOServicePort interface {
	// GenerateArtefacts creates SEO artefacts for the given project view.
	//
	// Takes view (*seo_dto.ProjectView) which contains the project data to process.
	//
	// Returns error when artefact generation fails.
	GenerateArtefacts(ctx context.Context, view *seo_dto.ProjectView) error
}

// AssetPipelinePort processes build results to create transformation profiles. It allows
// tests to inject mock implementations.
type AssetPipelinePort interface {
	// ProcessBuildResult handles the annotation result from a build operation.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the build
	// annotations to process.
	//
	// Returns error when processing the result fails.
	ProcessBuildResult(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) error
}

// DrainSignaller marks a service as draining so that readiness probes return unhealthy
// before the HTTP servers shut down. This allows load balancers to deregister the
// instance during the drain period.
type DrainSignaller interface {
	// SignalDrain marks the service as draining. After this call, readiness checks should
	// return unhealthy.
	SignalDrain()
}

// SignalNotifier provides an interface for receiving OS shutdown signals. In production,
// it uses signal.NotifyContext to listen for SIGINT/SIGTERM; in tests, it can be mocked
// to control shutdown timing.
type SignalNotifier interface {
	// NotifyContext returns a context that is cancelled when a shutdown signal is received.
	// The returned cancel function should be called to release resources.
	//
	// Takes parent (context.Context) which is the parent context to derive from.
	//
	// Returns ctx (context.Context) which is cancelled on shutdown.
	// Returns cancel (context.CancelFunc) which releases associated resources.
	NotifyContext(parent context.Context) (ctx context.Context, cancel context.CancelFunc)
}

// BuildEventSource delivers build notifications to the daemon.
type BuildEventSource interface {
	// Subscribe registers a listener for build notifications.
	//
	// Takes name (string) which identifies the subscriber.
	//
	// Returns <-chan coordinator_domain.BuildNotification which yields notifications.
	// Returns coordinator_domain.UnsubscribeFunc which must be called to stop them.
	Subscribe(name string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc)
}
