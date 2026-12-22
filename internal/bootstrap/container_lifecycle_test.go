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
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
)

func TestContainer_NewLifecycleServiceDependencies(t *testing.T) {
	registryService := &registry_domain.MockRegistryService{}
	resolver := &resolver_domain.MockResolver{}
	mockClock := clock.NewMockClock(time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))

	testCases := []struct {
		configured clock.Clock
		name       string
		wantMock   bool
	}{
		{name: "keeps a configured clock", configured: mockClock, wantMock: true},
		{name: "falls back to the real clock", configured: nil, wantMock: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewContainer()
			c.renderRegistryOverride = &stubRenderRegistryPort{}
			c.rendererOverride = &stubRenderService{}
			serviceConfig := &lifecycleServiceConfig{}
			serviceConfig.Clock = tc.configured
			serviceConfig.PathsConfig = lifecycle_domain.LifecyclePathsConfig{}

			dependencies := c.newLifecycleServiceDependencies(serviceConfig, registryService, resolver)

			require.NotNil(t, dependencies)
			assert.Same(t, registryService, dependencies.RegistryService)
			assert.Nil(t, dependencies.CoordinatorService, "the role decides the coordinator")
			assert.Nil(t, dependencies.AssetPipeline, "the role decides the asset pipeline")
			assert.Same(t, resolver, dependencies.Resolver)
			assert.Same(t, c.renderRegistryOverride, dependencies.RenderRegistryPort)
			assert.Same(t, c.rendererOverride, dependencies.Renderer)
			assert.Nil(t, dependencies.CaptchaService, "the captcha service is attached separately")
			assert.Equal(t, c.isProductionMode(), dependencies.ProductionMode)
			assert.Equal(t, c.registryBlobsReadOnly(), dependencies.RegistryBlobsReadOnly)
			require.NotNil(t, dependencies.Clock)
			_, isMock := dependencies.Clock.(*clock.MockClock)
			assert.Equal(t, tc.wantMock, isMock)
		})
	}
}

func TestContainer_WireLifecycleRole_ProductionServeGetsNoCoordinator(t *testing.T) {
	c := NewContainer()
	coordinator := &coordinator_domain.MockCoordinatorService{}
	c.coordinatorServiceOverride = coordinator
	dependencies := &lifecycle_domain.LifecycleServiceDependencies{}

	require.NoError(t, c.wireLifecycleRole(roleProductionServe, dependencies))

	assert.Nil(t, dependencies.CoordinatorService)
	assert.Nil(t, dependencies.AssetPipeline)
	assert.Nil(t, c.coordinatorService, "production serve must not construct the coordinator")
}

func TestContainer_WireLifecycleRole_DevRolesGetTheCoordinator(t *testing.T) {
	for _, role := range []lifecycleRole{roleCompiledDev, roleInterpretedDev} {
		c := NewContainer()
		coordinator := &coordinator_domain.MockCoordinatorService{}
		c.coordinatorServiceOverride = coordinator
		c.embeddedPikoFS = fstest.MapFS{}
		require.True(t, c.registryBlobsReadOnly(), "read-only blobs keep this test off the asset pipeline")
		dependencies := &lifecycle_domain.LifecycleServiceDependencies{}

		require.NoError(t, c.wireLifecycleRole(role, dependencies))

		assert.Same(t, coordinator, dependencies.CoordinatorService)
		assert.Nil(t, dependencies.AssetPipeline, "read-only registry blobs get no asset pipeline")
		if role == roleCompiledDev {
			assert.NotNil(t, dependencies.SchemaRegenerator, "compiled dev reloads schemas on save")
			assert.NotNil(t, dependencies.DiagnosticOutput)
		} else {
			assert.Nil(t, dependencies.SchemaRegenerator, "interpreted dev does not wire schema reload")
			assert.Nil(t, dependencies.DiagnosticOutput)
		}
	}
}

func TestLifecycleRole_BuildsFromSources(t *testing.T) {
	t.Parallel()

	assert.False(t, roleProductionServe.buildsFromSources())
	assert.True(t, roleCompiledDev.buildsFromSources())
	assert.True(t, roleInterpretedDev.buildsFromSources())
}

func TestContainer_WireLifecycleRole_DevWithWritableBlobsGetsTheAssetPipeline(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)
	c.coordinatorServiceOverride = &coordinator_domain.MockCoordinatorService{}
	require.False(t, c.registryBlobsReadOnly())
	dependencies := &lifecycle_domain.LifecycleServiceDependencies{}

	require.NoError(t, c.wireLifecycleRole(roleCompiledDev, dependencies))

	assert.NotNil(t, dependencies.AssetPipeline, "dev registers template-derived asset profiles as production generate does")
	assert.NotNil(t, dependencies.SchemaRegenerator, "dev reloads schemas on save")
	assert.NotNil(t, dependencies.DiagnosticOutput)
}

func TestContainer_WireSchemaReload_FailsWithoutSchemaGeneration(t *testing.T) {
	c := NewContainer()
	expectedErr := errors.New("no resolver")
	c.schemaGenerationOnce.Do(func() { c.schemaGenerationErr = expectedErr })
	dependencies := &lifecycle_domain.LifecycleServiceDependencies{}

	err := c.wireSchemaReload(dependencies)

	require.ErrorIs(t, err, expectedErr)
	assert.Nil(t, dependencies.SchemaRegenerator)
	assert.Nil(t, dependencies.DiagnosticOutput)
}

func TestContainer_DiagnosticOutput_PrefersTheOverride(t *testing.T) {
	c := NewContainer()
	assert.IsType(t, &coordinator_adapters.CLIDiagnosticOutput{}, c.diagnosticOutput())

	override := &coordinator_adapters.SilentDiagnosticOutput{}
	c.coordinatorDiagnosticOutputOverride = override
	assert.Same(t, override, c.diagnosticOutput())
}

func newLifecycleTestContainer(t *testing.T) *Container {
	t.Helper()
	c := newShutdownScopedContainer(t)
	c.registryServiceOverride = &registry_domain.MockRegistryService{}
	c.coordinatorServiceOverride = &coordinator_domain.MockCoordinatorService{}
	c.resolverOverride = &resolver_domain.MockResolver{}
	c.renderRegistryOverride = &stubRenderRegistryPort{}
	c.rendererOverride = &stubRenderService{}
	return c
}

func TestCreateLifecycleService_PropagatesDependencyFailures(t *testing.T) {
	dependencyErr := errors.New("dependency unavailable")
	testCases := []struct {
		breakDependency func(c *Container)
		name            string
		wantErr         string
	}{
		{
			name: "registry service",
			breakDependency: func(c *Container) {
				c.registryOnce.Do(func() {})
				c.registryErr = dependencyErr
			},
			wantErr: "failed to get registry service for lifecycle",
		},
		{
			name: "coordinator service",
			breakDependency: func(c *Container) {
				c.coordinatorOnce.Do(func() {})
				c.coordinatorErr = dependencyErr
			},
			wantErr: "failed to get coordinator service for lifecycle",
		},
		{
			name: "resolver",
			breakDependency: func(c *Container) {
				c.resolverOnce.Do(func() {})
				c.resolverErr = dependencyErr
			},
			wantErr: "failed to get resolver for lifecycle",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newLifecycleTestContainer(t)
			tc.breakDependency(c)

			service, err := c.createLifecycleService(roleCompiledDev, &lifecycleServiceConfig{})

			require.ErrorIs(t, err, dependencyErr)
			require.ErrorContains(t, err, tc.wantErr)
			assert.Nil(t, service)
		})
	}
}

func TestCreateLifecycleService_ToleratesMissingCaptcha(t *testing.T) {
	c := newLifecycleTestContainer(t)
	c.captchaOnce.Do(func() {})
	c.captchaErr = errors.New("captcha unavailable")

	service, err := c.createLifecycleService(roleCompiledDev, &lifecycleServiceConfig{})

	require.NoError(t, err)
	assert.NotNil(t, service)
}

func TestCreateLifecycleService_WiresDependencies(t *testing.T) {
	c := newLifecycleTestContainer(t)

	service, err := c.createLifecycleService(roleCompiledDev, &lifecycleServiceConfig{})

	require.NoError(t, err)
	assert.NotNil(t, service)
}
