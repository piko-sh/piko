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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/orchestrator/orchestrator_adapters"
	"piko.sh/piko/internal/orchestrator/orchestrator_dal"
	orchestrator_querier_postgres "piko.sh/piko/internal/orchestrator/orchestrator_dal/querier_postgres"
	orchestrator_querier_sqlite "piko.sh/piko/internal/orchestrator/orchestrator_dal/querier_sqlite"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/safedisk"
)

func TestScheduleGCTasks(t *testing.T) {
	testCases := []struct {
		scheduleErr error
		name        string
	}{
		{name: "a running orchestrator receives the hints task", scheduleErr: nil},
		{name: "a shutting down orchestrator refusal is tolerated", scheduleErr: orchestrator_domain.ErrOrchestratorShuttingDown},
		{name: "any other scheduling failure is tolerated", scheduleErr: errors.New("task insertion queue is full")},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var scheduled *orchestrator_domain.Task
			orchestrator := &orchestrator_domain.MockOrchestratorService{}
			orchestrator.ScheduleFunc = func(_ context.Context, task *orchestrator_domain.Task, _ time.Time) (*orchestrator_domain.WorkflowReceipt, error) {
				scheduled = task
				return nil, testCase.scheduleErr
			}
			container := NewContainer()
			container.orchestratorService = orchestrator

			container.ScheduleGCTasks()

			assert.EqualValues(t, 1, orchestrator.ScheduleCallCount.Load())
			require.NotNil(t, scheduled)
			assert.Equal(t, orchestrator_adapters.ExecutorNameBlobGC, scheduled.Executor)
			assert.Equal(t, "blob.gc.hints", scheduled.DeduplicationKey)
		})
	}
}

func TestScheduleGCTasks_WithoutOrchestrator(t *testing.T) {
	container := NewContainer()

	assert.NotPanics(t, container.ScheduleGCTasks)
}

func TestOrchestratorDALOptions_ApplyTheConfiguredTaskDataLimits(t *testing.T) {
	t.Parallel()

	payload := map[string]any{"body": strings.Repeat("x", 1024)}
	_, err := orchestrator_domain.TaskDataCodec{}.EncodeData(payload)
	require.NoError(t, err, "the payload fits the default limits")

	c := NewContainer()
	c.serverConfig.Build.TaskDataMaxBytes = new(int64(64))

	testCases := []struct {
		dal  orchestrator_dal.OrchestratorDALWithTx
		name string
	}{
		{name: "sqlite", dal: orchestrator_querier_sqlite.NewObserved(nil, nil, c.orchestratorDALOptions()...)},
		{name: "postgres", dal: orchestrator_querier_postgres.NewObserved(nil, nil, c.orchestratorDALOptions()...)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := testCase.dal.CreateTask(t.Context(), &orchestrator_domain.Task{ID: "oversized", Payload: payload})
			require.ErrorIs(t, err, wire.ErrLimitExceeded, "the DAL uses the configured payload limit")
		})
	}
}

type distributedEventBus struct{ orchestrator_domain.EventBus }

func (*distributedEventBus) NodeLocal() bool { return false }

func newModuleResolver() *resolver_domain.MockResolver {
	return &resolver_domain.MockResolver{GetModuleNameFunc: func() string { return "example.com/app" }}
}

func TestGetOrchestratorService_BuildsDefaultService(t *testing.T) {
	c := newShutdownScopedContainer(t)

	service, err := c.GetOrchestratorService()

	require.NoError(t, err)
	require.NotNil(t, service)
	bridge := c.GetArtefactBridge()
	require.NotNil(t, bridge)
	assert.NotNil(t, c.GetOrchestratorInspector())

	reconciler := c.startupArtefactReconciler()
	require.NotNil(t, reconciler)
	reconciled, err := reconciler.ReconcileArtefacts(t.Context(), nil)
	require.NoError(t, err)
	assert.Zero(t, reconciled)
	unbuilt, err := reconciler.UnbuiltProfiles(t.Context(), nil)
	require.NoError(t, err)
	assert.Empty(t, unbuilt)
}

func TestGetOrchestratorService_BuildTimeUsesProviderStore(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.isBuildTime = true

	service, err := c.GetOrchestratorService()

	require.NoError(t, err)
	assert.NotNil(t, service)
	dispatcherConfig := c.orchestratorDispatcherConfig()
	assert.Equal(t, buildMaxRetryBackoff, dispatcherConfig.MaxRetryBackoff)
}

func TestGetOrchestratorService_EmbeddedModeUsesFreshStore(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.embeddedPikoFS = fstest.MapFS{}

	service, err := c.GetOrchestratorService()

	require.NoError(t, err)
	assert.NotNil(t, service)
	assert.Nil(t, c.startupArtefactReconciler())
}

func TestGetOrchestratorService_PropagatesDependencyFailures(t *testing.T) {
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
			wantErr: "getting registry service for orchestrator",
		},
		{
			name: "capability service",
			breakDependency: func(c *Container) {
				c.capabilityOnce.Do(func() {})
				c.capabilityErr = dependencyErr
			},
			wantErr: "getting capability service for orchestrator",
		},
		{
			name: "event bus",
			breakDependency: func(c *Container) {
				c.registryServiceOverride = &registry_domain.MockRegistryService{}
				c.eventBusOnce.Do(func() {})
				c.eventBusErr = dependencyErr
			},
			wantErr: "getting event bus for orchestrator",
		},
		{
			name: "task store",
			breakDependency: func(c *Container) {
				c.registryServiceOverride = &registry_domain.MockRegistryService{}
				c.dbProviderOnce.Do(func() {})
				c.dbProviderErr = dependencyErr
			},
			wantErr: "creating orchestrator task store",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			tc.breakDependency(c)

			service, err := c.GetOrchestratorService()

			require.ErrorIs(t, err, dependencyErr)
			require.ErrorContains(t, err, tc.wantErr)
			assert.Nil(t, service)
			assert.Nil(t, c.GetArtefactBridge())
		})
	}
}

func TestGetOrchestratorService_RejectsDistributedBusWithLocalStore(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.eventBusOverride = &distributedEventBus{}

	service, err := c.GetOrchestratorService()

	require.ErrorIs(t, err, errOrchestratorTopology)
	assert.Nil(t, service)
}

func TestSetupOrchestratorBridge_FailsWithoutEventBus(t *testing.T) {
	c := newShutdownScopedContainer(t)
	busErr := errors.New("bus unavailable")
	c.eventBusOnce.Do(func() {})
	c.eventBusErr = busErr

	bridge, err := c.setupOrchestratorBridge(nil, nil)

	require.ErrorIs(t, err, busErr)
	assert.Nil(t, bridge)
}

func TestStartupReconciler_SkipsOnSecondary(t *testing.T) {
	owner := newShutdownScopedContainer(t)
	_, err := owner.getOtterProvider()
	require.NoError(t, err)
	secondary := newShutdownScopedContainer(t)
	secondary.serverConfig.Paths.BaseDir = owner.serverConfig.Paths.BaseDir
	_, err = secondary.getOtterProvider()
	require.NoError(t, err)

	reconciler := startupReconciler{container: secondary}
	reconciled, err := reconciler.ReconcileArtefacts(t.Context(), []string{"artefact"})
	require.NoError(t, err)
	assert.Zero(t, reconciled)
	unbuilt, err := reconciler.UnbuiltProfiles(t.Context(), []string{"artefact"})
	require.NoError(t, err)
	assert.Nil(t, unbuilt)
	assert.True(t, secondary.orchestratorDispatcherConfig().SkipRecovery)
}

func TestCreateQuerierOrchestratorDAL_ChecksSchema(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddDatabase(DatabaseNameOrchestrator, newQuerierTestRegistration(t))

	store, err := c.createOrchestratorTaskStore()

	require.Error(t, err)
	assert.Nil(t, store)
}

func TestCreateQuerierOrchestratorDAL_FailsForUnknownDatabase(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddDatabase(DatabaseNameOrchestrator, &DatabaseRegistration{})

	store, err := c.createQuerierOrchestratorDAL()

	require.ErrorIs(t, err, ErrNoDriverConfigured)
	assert.Nil(t, store)
}

func TestGetCapabilityService(t *testing.T) {
	t.Run("builds built-in capabilities without components", func(t *testing.T) {
		c := newShutdownScopedContainer(t)

		service, err := c.GetCapabilityService()

		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("builds a compiler for a local components directory", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		require.NoError(t, os.MkdirAll(filepath.Join(*c.serverConfig.Paths.BaseDir, "components"), 0o750))
		c.resolverOverride = newModuleResolver()

		service, err := c.GetCapabilityService()

		require.NoError(t, err)
		assert.NotNil(t, service)
	})

	t.Run("builds a compiler for external module components", func(t *testing.T) {
		c := newShutdownScopedContainer(t)
		c.resolverOverride = newModuleResolver()
		c.AddExternalComponents(component_dto.ComponentDefinition{TagName: "ext-widget", ModulePath: "example.com/widgets"})

		service, err := c.GetCapabilityService()

		require.NoError(t, err)
		assert.NotNil(t, service)
	})
}

func TestGetCapabilityService_PropagatesDependencyFailures(t *testing.T) {
	dependencyErr := errors.New("dependency unavailable")
	testCases := []struct {
		breakDependency func(c *Container)
		name            string
		wantErr         string
	}{
		{
			name: "image service",
			breakDependency: func(c *Container) {
				c.imageOnce.Do(func() {})
				c.imageErr = dependencyErr
			},
			wantErr: "failed to get image service",
		},
		{
			name: "video service",
			breakDependency: func(c *Container) {
				c.videoOnce.Do(func() {})
				c.videoErr = dependencyErr
			},
			wantErr: "failed to get video service",
		},
		{
			name: "resolver",
			breakDependency: func(c *Container) {
				c.AddExternalComponents(component_dto.ComponentDefinition{TagName: "ext-widget", ModulePath: "example.com/widgets"})
				c.resolverOnce.Do(func() {})
				c.resolverErr = dependencyErr
			},
			wantErr: "failed to get resolver for compiler",
		},
		{
			name: "source sandbox",
			breakDependency: func(c *Container) {
				require.NoError(t, os.MkdirAll(filepath.Join(*c.serverConfig.Paths.BaseDir, "components"), 0o750))
				c.resolverOverride = newModuleResolver()
				c.sandboxFactory = func(string, string, safedisk.Mode) (safedisk.Sandbox, error) {
					return nil, dependencyErr
				}
			},
			wantErr: "failed to create source sandbox",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			tc.breakDependency(c)

			service, err := c.GetCapabilityService()

			require.ErrorIs(t, err, dependencyErr)
			require.ErrorContains(t, err, tc.wantErr)
			assert.Nil(t, service)
		})
	}
}
