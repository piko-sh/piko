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
