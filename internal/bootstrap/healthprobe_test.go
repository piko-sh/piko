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
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/healthprobe/healthprobe_adapters"
	"piko.sh/piko/internal/healthprobe/healthprobe_domain"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/wdk/clock"
)

func TestRegisterDirectProbesRegistersTheCSRFProbe(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithCSRFSecret([]byte("0123456789abcdef0123456789abcdef")))
	c.rendererOverride = &stubRenderService{}
	registry := healthprobe_adapters.NewInMemoryRegistry()

	registerDirectProbes(c, registry)

	names := make([]string, 0, len(registry.GetAll()))
	for _, probe := range registry.GetAll() {
		names = append(names, probe.Name())
	}
	assert.Contains(t, names, "CSRFService")
}

func TestRegisterDirectProbesSkipsAFailedCSRFService(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.rendererOverride = &stubRenderService{}
	c.csrfOnce.Do(func() { c.csrfErr = errors.New("csrf setup failed") })
	registry := healthprobe_adapters.NewInMemoryRegistry()

	registerDirectProbes(c, registry)

	require.Empty(t, registry.GetAll())
}

func TestFailedServiceProbe_ReportsTheServiceAsUnhealthy(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	probe := &failedServiceProbe{
		err:   errors.New("duplicate column name: build_tag"),
		clock: clock.NewMockClock(now),
		name:  "OrchestratorService",
	}

	status := probe.Check(t.Context(), healthprobe_dto.CheckTypeReadiness)

	assert.Equal(t, "OrchestratorService", probe.Name())
	assert.Equal(t, healthprobe_dto.StateUnhealthy, status.State)
	assert.Contains(t, status.Message, "duplicate column name: build_tag")
	assert.Equal(t, now, status.Timestamp)
}

type stubHealthProbe struct {
	name  string
	state healthprobe_dto.State
}

func (p *stubHealthProbe) Name() string { return p.name }

func (p *stubHealthProbe) Check(_ context.Context, _ healthprobe_dto.CheckType) healthprobe_dto.Status {
	return healthprobe_dto.Status{Name: p.name, State: p.state, Timestamp: time.Unix(0, 0)}
}

type probingRenderService struct {
	render_domain.RenderService
	stubHealthProbe
}

type probingCSRFService struct {
	security_domain.CSRFTokenService
	probe stubHealthProbe
}

func (s *probingCSRFService) Name() string { return s.probe.Name() }

func (s *probingCSRFService) Check(ctx context.Context, checkType healthprobe_dto.CheckType) healthprobe_dto.Status {
	return s.probe.Check(ctx, checkType)
}

type probingRegistryService struct {
	stubRegistryService
	stubHealthProbe
}

type stubMetricsHandlerExporter struct {
	monitoring_domain.MetricsExporter
}

func (*stubMetricsHandlerExporter) Handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("metrics"))
	})
}

func newConfiguredTestContainer(t *testing.T, opts ...Option) *Container {
	t.Helper()

	t.Cleanup(func() {
		shutdown.Cleanup(context.Background(), 10*time.Second)
	})
	deps := &Dependencies{AppRouter: chi.NewRouter()}
	c, err := ConfigAndContainer(context.Background(), deps, append([]Option{WithBaseDir(t.TempDir())}, opts...)...)
	require.NoError(t, err)
	return c
}

func probeNames(registry healthprobe_domain.Registry) []string {
	names := make([]string, 0)
	for _, probe := range registry.GetAll() {
		names = append(names, probe.Name())
	}
	return names
}

func TestRegisterServiceProbes_RegistersServicesThatAreProbes(t *testing.T) {
	c := NewContainer()
	registry := healthprobe_adapters.NewInMemoryRegistry()
	probing := &probingRegistryService{name: "registry"}
	registrations := []probeRegistration{
		{name: "probing", getter: func(*Container) (any, error) { return probing, nil }},
		{name: "plain", getter: func(*Container) (any, error) { return &stubRegistryService{}, nil }},
		{name: "failing", getter: func(*Container) (any, error) { return nil, assert.AnError }},
	}

	registerServiceProbes(c, registry, registrations)

	assert.Equal(t, []string{"registry"}, probeNames(registry))
}

func TestRegisterDirectProbes_RegistersRendererAndCSRFProbes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		newContainer func() *Container
		name         string
		wantNames    []string
	}{
		{
			name: "renderer and CSRF services that are probes",
			newContainer: func() *Container {
				c := NewContainer()
				c.rendererOverride = &probingRenderService{name: "renderer"}
				c.csrfServiceOverride = &probingCSRFService{probe: stubHealthProbe{name: "csrf"}}
				return c
			},
			wantNames: []string{"renderer", "csrf"},
		},
		{
			name: "the built-in CSRF service",
			newContainer: func() *Container {
				c := NewContainer(WithCSRFSecret([]byte("0123456789abcdef0123456789abcdef")))
				c.rendererOverride = &stubRenderService{}
				return c
			},
			wantNames: []string{"CSRFService"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			registry := healthprobe_adapters.NewInMemoryRegistry()

			registerDirectProbes(tc.newContainer(), registry)

			assert.ElementsMatch(t, tc.wantNames, probeNames(registry))
		})
	}
}

func TestRegisterCustomProbes_RegistersEveryCustomProbe(t *testing.T) {
	c := NewContainer()
	c.AddCustomHealthProbe(&stubHealthProbe{name: "first"})
	c.AddCustomHealthProbe(&stubHealthProbe{name: "second"})
	registry := healthprobe_adapters.NewInMemoryRegistry()

	registerCustomProbes(c, registry)

	assert.Equal(t, []string{"first", "second"}, probeNames(registry))
}

func TestSetupHealthProbeServer_DisabledReturnsNothing(t *testing.T) {
	c := NewContainer()
	c.serverConfig.HealthProbe.Enabled = new(false)

	server, handler, drainSignaller, err := setupHealthProbeServer(c)

	require.NoError(t, err)
	assert.Nil(t, server)
	assert.Nil(t, handler)
	assert.Nil(t, drainSignaller)
}

func TestSetupHealthProbeServer_ServesProbeAndMetricsEndpoints(t *testing.T) {
	c := newConfiguredTestContainer(t,
		WithHealthLivePath("/alive"),
		WithHealthReadyPath("/ready-now"),
		WithHealthMetricsPath("/stats"),
	)
	c.SetMetricsExporter(&stubMetricsHandlerExporter{})
	c.AddCustomHealthProbe(&stubHealthProbe{name: "custom", state: healthprobe_dto.StateHealthy})

	server, handler, drainSignaller, err := setupHealthProbeServer(c)

	require.NoError(t, err)
	assert.NotNil(t, server)
	assert.NotNil(t, drainSignaller)
	require.NotNil(t, handler)

	for _, path := range []string{"/alive", "/ready-now"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, recorder.Code, path)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/stats", nil))
	assert.Equal(t, "metrics", recorder.Body.String())
}

func TestSetupHealthProbeServer_ReportsUnhealthyCustomProbe(t *testing.T) {
	c := newConfiguredTestContainer(t)
	c.AddCustomHealthProbe(&stubHealthProbe{name: "broken", state: healthprobe_dto.StateUnhealthy})

	_, handler, _, err := setupHealthProbeServer(c)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/ready", nil))
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "broken")
}

func TestNewTLSRedirectServerIfConfigured(t *testing.T) {
	assert.Nil(t, newTLSRedirectServerIfConfigured(&daemon_domain.DaemonConfig{}))
	assert.NotNil(t, newTLSRedirectServerIfConfigured(&daemon_domain.DaemonConfig{TLSRedirectHTTPPort: "8080"}))
}

func TestRegisterDirectProbes_SkipsAFailedCSRFService(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.rendererOverride = &stubRenderService{}
	c.csrfOnce.Do(func() { c.csrfErr = errors.New("csrf setup failed") })
	registry := healthprobe_adapters.NewInMemoryRegistry()

	registerDirectProbes(c, registry)

	require.Empty(t, registry.GetAll())
}
