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

package piko

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/wdk/telemetry/readiness"
)

// fakeMonitoringService is a monitoring service that only serves a readiness probe and a
// provider info inspector.
type fakeMonitoringService struct {
	monitoring_domain.MonitoringService

	// probe is what HealthProbe returns.
	probe monitoring_domain.HealthProbeService

	// inspector is what ProviderInfoInspector returns.
	inspector monitoring_domain.ProviderInfoInspector
}

func (f *fakeMonitoringService) HealthProbe() monitoring_domain.HealthProbeService {
	return f.probe
}

func (f *fakeMonitoringService) ProviderInfoInspector() monitoring_domain.ProviderInfoInspector {
	return f.inspector
}

// fakeReadinessProbe is a health probe service whose readiness check returns status.
type fakeReadinessProbe struct {
	monitoring_domain.HealthProbeService

	// status is what CheckReadiness returns.
	status monitoring_domain.HealthProbeStatus
}

func (f *fakeReadinessProbe) CheckReadiness(_ context.Context) monitoring_domain.HealthProbeStatus {
	return f.status
}

func TestHealthProbeWithoutMonitoringIsUnhealthy(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		server *SSRServer
		name   string
	}{
		{name: "no server", server: nil},
		{name: "no container yet", server: New()},
		{name: "a container without monitoring", server: serverWithContainer(bootstrap.NewContainer())},
		{name: "monitoring without a probe", server: serverWithContainer(containerWithMonitoring(&fakeMonitoringService{}))},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			probe := &ssrReadinessProbe{server: testCase.server}
			snapshot := probe.CheckReadiness(t.Context())

			assert.Equal(t, readiness.StateUnhealthy, snapshot.State)
			assert.Equal(t, "monitoring health probe not configured", snapshot.Message)
		})
	}
}

func TestHealthProbeSamplesTheMonitoringService(t *testing.T) {
	t.Parallel()

	monitoring := &fakeMonitoringService{
		probe:     &fakeReadinessProbe{status: dbReadinessStatus()},
		inspector: databaseInspector(),
	}
	server := serverWithContainer(containerWithMonitoring(monitoring))

	snapshot := server.HealthProbe().CheckReadiness(t.Context())

	assert.Equal(t, readiness.State("HEALTHY"), snapshot.State)
	database, ok := depByName(snapshot, "DatabaseService")
	require.True(t, ok)
	_, ok = findInfo(database, "Configuration", "Host")
	assert.False(t, ok, "the default filter drops sensitive keys")
}

func TestHealthProbeUsesTheConfiguredKeyFilter(t *testing.T) {
	t.Parallel()

	monitoring := &fakeMonitoringService{
		probe:     &fakeReadinessProbe{status: dbReadinessStatus()},
		inspector: databaseInspector(),
	}
	container := containerWithMonitoring(monitoring)
	WithReadinessInfoKeyFilter(func(string) bool { return false })(container)
	server := serverWithContainer(container)

	snapshot := server.HealthProbe().CheckReadiness(t.Context())

	database, ok := depByName(snapshot, "DatabaseService")
	require.True(t, ok)
	host, ok := findInfo(database, "Configuration", "Host")
	require.True(t, ok, "a filter that drops nothing keeps the host")
	assert.NotEmpty(t, host)
}

// containerWithMonitoring returns a container holding monitoring as its monitoring
// service.
//
// Takes monitoring (monitoring_domain.MonitoringService) which is the service to hold.
//
// Returns *bootstrap.Container which holds the service.
func containerWithMonitoring(monitoring monitoring_domain.MonitoringService) *bootstrap.Container {
	container := bootstrap.NewContainer()
	container.SetMonitoringService(monitoring)
	return container
}
