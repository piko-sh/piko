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
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/captcha/captcha_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
)

func TestBuildProdDaemon_AssemblesFromABuiltManifest(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	buildTestProject(t, baseDir)
	c := newResolvedContainer(t, baseDir, WithMonitoring())

	daemon, err := Daemon(t.Context(), runModeProd, c, &Dependencies{AppRouter: chi.NewRouter()})

	require.NoError(t, err)
	assert.NotNil(t, daemon)
	waitForInitialTasks(t, c)
	require.NotNil(t, c.seoProductionMode)
	assert.True(t, *c.seoProductionMode)
}

func TestBuildProdDaemon_FailsWithoutABuiltManifest(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)

	daemon, err := Daemon(t.Context(), runModeProd, c, &Dependencies{AppRouter: chi.NewRouter()})

	require.Error(t, err)
	assert.Nil(t, daemon)
	assert.Contains(t, err.Error(), "manifest")
}

func TestProdDaemonBuilder_NewDaemonConfigDefaultsTheDrainDelay(t *testing.T) {
	t.Parallel()

	builder := &prodDaemonBuilder{c: NewContainer()}
	assert.Equal(t, defaultShutdownDrainDelay, builder.newDaemonConfig().ShutdownDrainDelay)

	configured := NewContainer()
	configured.serverConfig.HealthProbe.ShutdownDrainDelay = new(7)
	builder = &prodDaemonBuilder{c: configured}
	assert.Equal(t, 7*time.Second, builder.newDaemonConfig().ShutdownDrainDelay)
}

type initScriptCaptchaProvider struct {
	captcha_domain.CaptchaProvider
}

func (initScriptCaptchaProvider) RenderRequirements() *captcha_dto.RenderRequirements {
	return &captcha_dto.RenderRequirements{
		InitScript: func() (string, error) { return "window.clientSideCaptcha = true;", nil },
	}
}

func (initScriptCaptchaProvider) Type() captcha_dto.ProviderType { return "client-side" }

func (initScriptCaptchaProvider) SiteKey() string { return "client-side-site-key" }

func (initScriptCaptchaProvider) ScriptURL() string { return "" }

func (initScriptCaptchaProvider) HealthCheck(context.Context) error { return nil }

func TestDaemon_ProductionServeBuildsNoCoordinator(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	buildTestProject(t, baseDir)
	c := newResolvedContainer(t, baseDir)
	coordinator := &coordinator_domain.MockCoordinatorService{}
	c.coordinatorServiceOverride = coordinator

	_, err := Daemon(t.Context(), runModeProd, c, &Dependencies{AppRouter: chi.NewRouter()})
	require.NoError(t, err)
	waitForInitialTasks(t, c)

	assert.Never(t, func() bool { return coordinator.LastResultOrBuildCallCount.Load() > 0 },
		time.Second, 20*time.Millisecond, "production serve must not ask the coordinator for a build")
	c.interpretedMu.Lock()
	defer c.interpretedMu.Unlock()
	assert.Nil(t, c.coordinatorService, "production serve must not construct the coordinator")
}

func TestDaemon_ProductionSeedsCaptchaInitScripts(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	buildTestProject(t, baseDir)
	c := newResolvedContainer(t, baseDir)
	c.captchaProviders = map[string]captcha_domain.CaptchaProvider{"client-side": initScriptCaptchaProvider{}}

	_, err := Daemon(t.Context(), runModeProd, c, &Dependencies{AppRouter: chi.NewRouter()})
	require.NoError(t, err)
	waitForInitialTasks(t, c)

	registry, err := c.GetRegistryService()
	require.NoError(t, err)
	artefact, err := registry.GetArtefact(t.Context(), "captcha/init-client-side.js")
	require.NoError(t, err)
	assert.NotNil(t, artefact)
}

func TestDaemon_ProductionModeAssemblesFromABuiltProject(t *testing.T) {
	skipFullBuildInShortMode(t)

	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, deps := newBuildTestContainer(t, directory)
	require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, container))

	daemon, err := Daemon(t.Context(), runModeProd, container, deps)

	require.NoError(t, err)
	require.NotNil(t, daemon)
	require.NoError(t, AwaitInitialTasks(t.Context(), container))
	assert.True(t, container.daemonAssembled)
	require.NotNil(t, container.seoProductionMode)
	assert.True(t, *container.seoProductionMode)
	assert.NotNil(t, container.GetEmailTemplateService())
	assert.NotNil(t, container.GetPdfWriterService())
	assert.DirExists(t, filepath.Join(directory, ".piko"))

	recorder := httptest.NewRecorder()
	daemon.GetHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/no-such-page", nil))
	assert.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestDaemon_ProductionModeNeedsAManifest(t *testing.T) {
	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, deps := newBuildTestContainer(t, directory)

	daemon, err := Daemon(t.Context(), runModeProd, container, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "building production templater")
	assert.Nil(t, daemon)
	assert.False(t, container.daemonAssembled)
}

func TestDaemon_ProductionModeRejectsUnreadableTLSFiles(t *testing.T) {
	skipFullBuildInShortMode(t)

	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, deps := newBuildTestContainer(t, directory,
		WithTLS(
			WithTLSCertFile(filepath.Join(directory, "missing.crt")),
			WithTLSKeyFile(filepath.Join(directory, "missing.key")),
		),
	)
	require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, container))

	daemon, err := Daemon(t.Context(), runModeProd, container, deps)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "initialising server TLS")
	assert.Nil(t, daemon)
}

func TestProdDaemonBuilder_NewDaemonConfigDrainDelay(t *testing.T) {
	t.Parallel()

	builder := &prodDaemonBuilder{c: NewContainer()}
	assert.Equal(t, defaultShutdownDrainDelay, builder.newDaemonConfig().ShutdownDrainDelay)

	configured := &prodDaemonBuilder{c: NewContainer()}
	configured.c.serverConfig.HealthProbe.ShutdownDrainDelay = new(7)
	assert.Equal(t, 7*time.Second, configured.newDaemonConfig().ShutdownDrainDelay)

	disabled := &prodDaemonBuilder{c: NewContainer()}
	disabled.c.serverConfig.HealthProbe.ShutdownDrainDelay = new(0)
	assert.Zero(t, disabled.newDaemonConfig().ShutdownDrainDelay)
}
