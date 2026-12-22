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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/analytics/analytics_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

// registeringInterpreterPool stands in for the Go interpreter pool. Running a program
// registers an empty template builder for every compiled package, which is what the init
// functions of the generated code do. A pool made by newRegisteringInterpreterPool also
// fails every compile with compileErr and removes its registrations when the test ends.
type registeringInterpreterPool struct {
	// compileErr fails every compile when set.
	compileErr error

	// registryKeys lists the registry keys the pool's interpreters filled.
	registryKeys []string

	// mu guards registryKeys.
	mu sync.Mutex
}

// registeringInterpreter is one interpreter of a registeringInterpreterPool.
type registeringInterpreter struct {
	pool *registeringInterpreterPool
}

// newRegisteringInterpreterPool returns a pool whose registrations are removed when the
// test ends.
//
// Returns *registeringInterpreterPool which acts as both the pool and the provider.
func newRegisteringInterpreterPool(t *testing.T) *registeringInterpreterPool {
	t.Helper()

	pool := &registeringInterpreterPool{}
	t.Cleanup(func() {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		for _, registryKey := range pool.registryKeys {
			templater_domain.Unregister(registryKey)
		}
	})
	return pool
}

func (*registeringInterpreterPool) LoadModules(context.Context) error { return nil }

func (p *registeringInterpreterPool) Get() (templater_domain.InterpreterPort, error) {
	return &registeringInterpreter{pool: p}, nil
}

func (i *registeringInterpreter) CompileAndExecute(_ context.Context, modulePath string, packages map[string]map[string]string) error {
	if i.pool.compileErr != nil {
		return i.pool.compileErr
	}
	for packagePath := range packages {
		registryKey := modulePath + "/" + packagePath
		templater_domain.RegisterASTFunc(registryKey, func(*templater_dto.RequestData, any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			return &ast_domain.TemplateAST{}, templater_dto.InternalMetadata{}, nil
		})
		i.pool.mu.Lock()
		i.pool.registryKeys = append(i.pool.registryKeys, registryKey)
		i.pool.mu.Unlock()
	}
	return nil
}

func (*registeringInterpreter) HasRegisteredPackage(string) bool { return false }

func (*registeringInterpreter) CompilesFile(string, []byte) (bool, error) { return true, nil }

func TestBuildDevInterpretedDaemon_AssemblesWithAnInterpreterPool(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir, WithDevWidget(), WithDevHotreload())

	daemon, err := Daemon(t.Context(), runModeDevInterpreted, c, &Dependencies{
		AppRouter:       chi.NewRouter(),
		InterpreterPool: &registeringInterpreterPool{},
	})

	require.NoError(t, err)
	assert.NotNil(t, daemon)
}

func TestBuildDevInterpretedDaemon_FailsWhenThePagesCannotBeLinked(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)

	daemon, err := Daemon(t.Context(), runModeDevInterpreted, c, &Dependencies{AppRouter: chi.NewRouter()})

	require.Error(t, err)
	assert.Nil(t, daemon)
	assert.Contains(t, err.Error(), "initial blocking JIT build failed")
}

func TestInterpretedStartupDiscoversConfiguredPDFDirectory(t *testing.T) {
	root, pdfs := t.TempDir(), "invoices"
	require.NoError(t, os.Mkdir(filepath.Join(root, pdfs), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, pdfs, "order.pk"), []byte("<template><p>Invoice</p></template>"), 0600))
	c := NewContainer()
	c.serverConfig.Paths.BaseDir, c.serverConfig.Paths.PdfsSourceDir = &root, &pdfs
	entries, err := c.newSourceDiscoverer("example.local/shop").DiscoverForDevServer(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "example.local/shop/invoices/order.pk", entries[0].Path)
	assert.True(t, entries[0].IsPdf)
	assert.False(t, entries[0].IsPublic || entries[0].IsPage || entries[0].IsEmail)
}

type invalidatingRenderRegistry struct {
	render_domain.MockRegistryPort
}

func (*invalidatingRenderRegistry) InvalidateArtefact(context.Context, string) {}

type noAuthProvider struct{}

func (noAuthProvider) Authenticate(context.Context, *http.Request) (daemon_dto.AuthContext, error) {
	return nil, nil
}

type discardingCollector struct{}

func (discardingCollector) Collect(context.Context, *analytics_dto.Event) error { return nil }

func (discardingCollector) Start(context.Context) {}

func (discardingCollector) Flush(context.Context) error { return nil }

func (discardingCollector) Close(context.Context) error { return nil }

func (discardingCollector) Name() string { return "discarding" }

func TestInterpretedDaemonBuilder_RouterManagerConfigMatchesTheCompiledRouter(t *testing.T) {
	c := NewContainer()
	c.authProvider = noAuthProvider{}
	c.authGuardConfig = &daemon_dto.AuthGuardConfig{LoginPath: "/login"}
	c.releaseIDOverride = "release-override"
	c.SetStorageService(&presignConfiguredStorage{config: newPresignConfig("secret", 0)})
	rateLimitService := &security_domain.MockRateLimitService{}
	c.rateLimitServiceOnce.Do(func() {})
	c.rateLimitService = rateLimitService
	c.cacheOnce.Do(func() {})
	c.cacheErr = errors.New("cache unavailable")
	eventBus := &orchestrator_domain.MockEventBus{}
	c.eventBusOverride = eventBus
	c.SetRenderRegistryOverride(&invalidatingRenderRegistry{})
	c.AddAnalyticsCollector(discardingCollector{})
	analyticsService := c.GetAnalyticsService()
	require.NotNil(t, analyticsService)
	t.Cleanup(func() { _ = analyticsService.Close(context.Background()) })

	stubRequestPathCoreServices(c)

	builder := &interpretedDaemonBuilder{}
	builder.c = c
	builder.dependencies = &Dependencies{AppRouter: chi.NewRouter()}
	services, err := c.resolveRequestPathServices(t.Context())
	require.NoError(t, err)
	builder.services = services

	managerConfig, err := builder.newRouterManagerConfig()
	require.NoError(t, err)

	assert.Equal(t, c.authProvider, managerConfig.AuthProvider)
	assert.Same(t, c.authGuardConfig, managerConfig.AuthGuardConfig)
	assert.Same(t, analyticsService, managerConfig.AnalyticsService)
	assert.Same(t, rateLimitService, managerConfig.RateLimitService)
	assert.Equal(t, NewRateLimitValues(&c.serverConfig.Security.RateLimit), managerConfig.RateLimitConfig)
	assert.NotNil(t, managerConfig.PresignUploadHandler)
	assert.NotNil(t, managerConfig.PresignDownloadHandler)
	assert.NotNil(t, managerConfig.PublicDownloadHandler)
	assert.Equal(t, "release-override", managerConfig.InstanceRelease)
	assert.Same(t, builder.dependencies.AppRouter, managerConfig.AppRouter)
	require.NotNil(t, managerConfig.RouterConfig)
	assert.True(t, managerConfig.RouterConfig.DisableHTTPCache)
	assert.Nil(t, managerConfig.ArtefactCache, "no cache service means no metadata cache")
	assert.Nil(t, managerConfig.ActionResponseCache, "no cache service means no response cache")
	assert.Equal(t, int64(len(registry_domain.ArtefactTopics)), eventBus.SubscribeWithHandlerCallCount.Load(),
		"artefact events must still reach the render registry's caches without a metadata cache")
}

func TestRequestPathServicesNeedTheRateLimitService(t *testing.T) {
	c := NewContainer()
	stubRequestPathCoreServices(c)
	c.rateLimitServiceOnce.Do(func() {})
	c.rateLimitServiceErr = errors.New("limiter unavailable")

	services, err := c.resolveRequestPathServices(t.Context())

	require.Error(t, err)
	assert.Nil(t, services)
}

func TestResolveRenderingServicesFailsWhenCSRFServiceFails(t *testing.T) {
	t.Parallel()

	setupErr := errors.New("csrf setup failed")
	c := NewContainer()
	c.rendererOverride = &stubRenderService{}
	c.renderRegistryOverride = &stubRenderRegistryPort{}
	c.registryOnce.Do(func() {})
	c.registryService = &registry_domain.MockRegistryService{}
	c.capabilityOnce.Do(func() {})
	c.capabilityService = &stubCapabilityService{}
	c.csrfOnce.Do(func() { c.csrfErr = setupErr })

	builder := &interpretedDaemonBuilder{c: c}

	err := builder.resolveRenderingServices(t.Context())

	require.ErrorIs(t, err, setupErr)
	assert.Nil(t, builder.services, "no services are kept from a failed resolution")
}

func TestInterpretedDaemonBuilder_RouterConfigSendsTheCoreRuntimeBuildOfTheContainer(t *testing.T) {
	t.Parallel()

	builds := []daemon_frontend.CoreRuntimeBuild{
		daemon_frontend.CoreRuntimeBuildDevelopment,
		daemon_frontend.CoreRuntimeBuildProduction,
	}

	for _, build := range builds {
		t.Run(build.CoreFileName(), func(t *testing.T) {
			t.Parallel()

			builder := &interpretedDaemonBuilder{c: NewContainer(WithCoreRuntimeBuild(build))}

			assert.Equal(t, build, builder.buildRouterConfig().CoreRuntimeBuild,
				"the router must send the build whose SRI hash the renderer writes")
		})
	}
}

func TestRouterConfigParityBetweenCompiledAndInterpretedOrigins(t *testing.T) {
	t.Parallel()

	container := NewContainer(WithCoreRuntimeBuild(daemon_frontend.CoreRuntimeBuildProduction))
	compiled := (&routerOperation{container: container, disableHTTPCache: false}).buildRouterConfig(t.Context())
	interpreted := (&interpretedDaemonBuilder{c: container}).buildRouterConfig()

	compiledCopy, interpretedCopy := *compiled, *interpreted
	compiledCopy.DisableHTTPCache, interpretedCopy.DisableHTTPCache = false, false
	compiledCopy.DevEventsBroadcaster, interpretedCopy.DevEventsBroadcaster = nil, nil
	compiledCopy.DevAPIHandler, interpretedCopy.DevAPIHandler = nil, nil
	compiledCopy.DevPreviewHandler, interpretedCopy.DevPreviewHandler = nil, nil

	assert.Equal(t, compiledCopy, interpretedCopy, "every router setting must reach both origins")
	assert.True(t, interpreted.DisableHTTPCache, "dev-i never caches")
}

func stubRequestPathCoreServices(c *Container) {
	c.registryOnce.Do(func() {})
	c.registryService = &registry_domain.MockRegistryService{}
	c.capabilityOnce.Do(func() {})
	c.capabilityService = &stubCapabilityService{}
	c.csrfOnce.Do(func() {})
	c.csrfService = &security_domain.MockCSRFTokenService{}
}

func TestRequestPathServicesReachBothRouters(t *testing.T) {
	c := NewContainer()
	stubRequestPathCoreServices(c)
	c.authGuardConfig = &daemon_dto.AuthGuardConfig{LoginPath: "/login"}
	c.rateLimitServiceOnce.Do(func() {})
	c.rateLimitService = &security_domain.MockRateLimitService{}
	c.cacheOnce.Do(func() {})
	c.cacheErr = errors.New("cache unavailable")
	c.eventBusOverride = &orchestrator_domain.MockEventBus{}
	c.renderRegistryOverride = &stubRenderRegistryPort{}
	c.storageOnce.Do(func() {})
	c.storageErr = errors.New("storage unavailable")

	compiled := &routerOperation{container: c}
	require.NoError(t, compiled.resolveServices(t.Context()))
	services := compiled.services

	interpreted := &interpretedDaemonBuilder{c: c, services: services, dependencies: &Dependencies{AppRouter: chi.NewRouter()}}
	managerConfig, err := interpreted.newRouterManagerConfig()
	require.NoError(t, err)

	reachesManager := map[string][2]any{
		"registry":            {services.registry, managerConfig.RegistryService},
		"variantGenerator":    {services.variantGenerator, managerConfig.VariantGenerator},
		"csrf":                {services.csrf, managerConfig.CSRFService},
		"captcha":             {services.captcha, managerConfig.CaptchaService},
		"spamDetect":          {services.spamDetect, managerConfig.SpamDetectService},
		"rateLimit":           {services.rateLimit, managerConfig.RateLimitService},
		"presignUpload":       {services.presignUpload, managerConfig.PresignUploadHandler},
		"presignDownload":     {services.presignDownload, managerConfig.PresignDownloadHandler},
		"publicDownload":      {services.publicDownload, managerConfig.PublicDownloadHandler},
		"artefactCache":       {services.artefactCache, managerConfig.ArtefactCache},
		"actionResponseCache": {services.actionResponseCache, managerConfig.ActionResponseCache},
		"analytics":           {services.analytics, managerConfig.AnalyticsService},
		"authProvider":        {services.authProvider, managerConfig.AuthProvider},
		"authGuardConfig":     {services.authGuardConfig, managerConfig.AuthGuardConfig},
		"instanceRelease":     {services.instanceRelease, managerConfig.InstanceRelease},
	}
	notForTheManager := map[string]string{
		"capability":        "renders asset variants in the compiled cache middleware; dev-i serves sources",
		"stopSubscriptions": "lifecycle of the services themselves, not a request-path service",
	}

	for field := range reflect.TypeFor[requestPathServices]().Fields() {
		if _, excluded := notForTheManager[field.Name]; excluded {
			continue
		}
		pair, mapped := reachesManager[field.Name]
		if assert.True(t, mapped, "request-path service %q must reach the dev-i router manager, or be listed with a reason", field.Name) {
			assert.Equal(t, pair[0], pair[1], "service %q reaches the router manager", field.Name)
		}
	}
}

func TestDaemon_DevInterpretedSeedsCaptchaInitScripts(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)
	c.captchaProviders = map[string]captcha_domain.CaptchaProvider{"client-side": initScriptCaptchaProvider{}}

	_, err := Daemon(t.Context(), runModeDevInterpreted, c, &Dependencies{
		AppRouter:       chi.NewRouter(),
		InterpreterPool: &registeringInterpreterPool{},
	})
	require.NoError(t, err)

	registry, err := c.GetRegistryService()
	require.NoError(t, err)
	assert.Eventually(t, func() bool {
		artefact, getErr := registry.GetArtefact(t.Context(), "captcha/init-client-side.js")
		return getErr == nil && artefact != nil
	}, 5*time.Second, 50*time.Millisecond, "dev-i must seed the provider's init script")
}

func (p *registeringInterpreterPool) RegisterSymbols(templater_domain.SymbolExports) {}

func (p *registeringInterpreterPool) NewInterpreterPool() templater_domain.InterpreterPoolPort {
	return p
}

func TestDaemon_InterpretedModeReportsInitialBuildFailures(t *testing.T) {
	skipFullBuildInShortMode(t)

	testCases := []struct {
		files       map[string]string
		compileErr  error
		name        string
		wantErrText string
	}{
		{
			name:        "interpreter failure",
			files:       map[string]string{"pages/index.pk": buildTestPage},
			compileErr:  errors.New("interpreter exploded"),
			wantErrText: "interpreter exploded",
		},
		{
			name:        "invalid error page name",
			files:       map[string]string{"pages/index.pk": buildTestPage, "pages/!oops.pk": buildTestPage},
			wantErrText: "initial blocking JIT build failed",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := writeBuildTestProject(t, testCase.files)
			pool := newRegisteringInterpreterPool(t)
			pool.compileErr = testCase.compileErr
			deps := &Dependencies{AppRouter: chi.NewRouter(), InterpreterPool: pool, InterpreterProvider: pool}
			container, err := ConfigAndContainer(context.Background(), deps, WithBaseDir(directory))
			require.NoError(t, err)

			daemon, err := Daemon(t.Context(), runModeDevInterpreted, container, deps)

			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantErrText)
			assert.Nil(t, daemon)
		})
	}
}

func TestDaemon_InterpretedModeServesPagesFromTheInitialBuild(t *testing.T) {
	skipFullBuildInShortMode(t)

	directory := writeBuildTestProject(t, map[string]string{
		"pages/index.pk":    buildTestPage,
		"pages/!404.pk":     buildTestPage,
		"pages/readme.md":   "ignored",
		"partials/card.pk":  buildTestPartial,
		"emails/welcome.pk": buildTestEmail,
	})
	pool := newRegisteringInterpreterPool(t)
	deps := &Dependencies{AppRouter: chi.NewRouter(), InterpreterPool: pool, InterpreterProvider: pool}
	container, err := ConfigAndContainer(context.Background(), deps, WithBaseDir(directory), WithDevWidget(), WithDevHotreload())
	require.NoError(t, err)

	daemon, err := Daemon(t.Context(), runModeDevInterpreted, container, deps)

	require.NoError(t, err)
	require.NotNil(t, daemon)
	assert.NotEmpty(t, pool.registryKeys)
	assert.DirExists(t, filepath.Join(directory, "dist", "ts"))
	assert.NotNil(t, container.GetEmailTemplateService())

	recorder := httptest.NewRecorder()
	daemon.GetHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, recorder.Code)
}

func TestDaemon_InterpretedModeWithoutPagesStartsWithNoRoutes(t *testing.T) {
	directory := writeBuildTestProject(t, map[string]string{"pages/.keep": ""})
	pool := newRegisteringInterpreterPool(t)
	deps := &Dependencies{AppRouter: chi.NewRouter(), InterpreterPool: pool, InterpreterProvider: pool}
	container, err := ConfigAndContainer(context.Background(), deps, WithBaseDir(directory))
	require.NoError(t, err)

	daemon, err := Daemon(t.Context(), runModeDevInterpreted, container, deps)

	require.NoError(t, err)
	require.NotNil(t, daemon)
	assert.Empty(t, pool.registryKeys)
}
