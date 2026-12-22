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

package monitoring_transport_grpc

import (
	"google.golang.org/grpc"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

// defaultServiceRegistrar returns a registrar that registers all standard monitoring gRPC
// services based on available dependencies.
//
// Returns serviceRegistrar which registers health, metrics, and inspector services.
func defaultServiceRegistrar() serviceRegistrar {
	return func(server *grpc.Server, dependencies monitoring_domain.MonitoringDependencies) {
		pb.RegisterHealthServiceServer(server, NewHealthService(dependencies.HealthProbeService))
		registerMetricsService(server, dependencies)
		registerInspectorServices(server, dependencies)
	}
}

// registerMetricsService registers the metrics gRPC service when at least one telemetry
// provider is available.
//
// Takes server (*grpc.Server) which is the gRPC server to register the service on.
// Takes dependencies (monitoring_domain.MonitoringDependencies) which provides the
// telemetry, system stats, resource, and render cache dependencies.
func registerMetricsService(server *grpc.Server, dependencies monitoring_domain.MonitoringDependencies) {
	if dependencies.TelemetryProvider != nil || dependencies.SystemStatsProvider != nil || dependencies.ResourceProvider != nil {
		pb.RegisterMetricsServiceServer(server, NewMetricsService(
			dependencies.TelemetryProvider,
			dependencies.SystemStatsProvider,
			dependencies.ResourceProvider,
			dependencies.RenderCacheStatsProvider,
		))
	}
}

// registerInspectorServices registers all optional inspector gRPC services that have
// non-nil dependencies.
//
// Takes server (*grpc.Server) which is the gRPC server to register the services on.
// Takes dependencies (monitoring_domain.MonitoringDependencies) which provides the
// optional inspector dependencies checked for nil before registration.
func registerInspectorServices(server *grpc.Server, dependencies monitoring_domain.MonitoringDependencies) {
	if dependencies.OrchestratorInspector != nil {
		pb.RegisterOrchestratorInspectorServiceServer(server, NewOrchestratorInspectorService(dependencies.OrchestratorInspector))
	}

	if dependencies.RegistryInspector != nil {
		pb.RegisterRegistryInspectorServiceServer(server, NewRegistryInspectorService(dependencies.RegistryInspector))
	}

	if dependencies.DispatcherInspector != nil {
		pb.RegisterDispatcherInspectorServiceServer(server, NewDispatcherInspectorService(dependencies.DispatcherInspector))
	}

	if dependencies.RateLimiterInspector != nil {
		pb.RegisterRateLimiterInspectorServiceServer(server, NewRateLimiterInspectorService(dependencies.RateLimiterInspector))
	}

	if dependencies.ProviderInfoInspector != nil {
		pb.RegisterProviderInfoServiceServer(server, NewProviderInfoService(dependencies.ProviderInfoInspector))
	}

	if dependencies.GoScriptInspector != nil {
		pb.RegisterGoScriptInspectorServiceServer(server, NewGoScriptInspectorService(dependencies.GoScriptInspector))
	}

	if dependencies.ProfilingController != nil {
		pb.RegisterProfilingServiceServer(server, NewProfilingService(dependencies.ProfilingController))
	}

	if dependencies.WatchdogInspector != nil {
		pb.RegisterWatchdogInspectorServiceServer(server, NewWatchdogInspectorService(dependencies.WatchdogInspector))
	}
}
