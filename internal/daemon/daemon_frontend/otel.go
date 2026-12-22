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

package daemon_frontend

import (
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// loggerOnce guards creating packageLogger.
	loggerOnce sync.Once

	// packageLogger is the package-level logger; read it through logger.
	packageLogger *logger_domain.Logger

	// metricsOnce guards building frontendMetrics.
	metricsOnce sync.Once

	// frontendMetricsValue holds the package's instruments once metrics has built them.
	frontendMetricsValue frontendMetrics
)

// frontendMetrics holds the daemon frontend's OpenTelemetry instruments.
type frontendMetrics struct {
	// assetCacheInitCount tracks how many times the asset cache has been set up.
	assetCacheInitCount metric.Int64Counter

	// assetCacheInitErrorCount counts errors that occur when the asset cache starts up.
	assetCacheInitErrorCount metric.Int64Counter

	// assetCacheSize tracks the number of assets held in the cache.
	assetCacheSize metric.Int64Counter

	// assetCacheReadCount tracks the total number of asset reads.
	assetCacheReadCount metric.Int64Counter

	// assetCacheReadErrorCount counts errors that occur when reading from the asset cache.
	assetCacheReadErrorCount metric.Int64Counter

	// assetCacheMissCount tracks cache misses when an asset is not found.
	assetCacheMissCount metric.Int64Counter
}

// logger returns the package-level logger, created on first use so that package
// initialisation allocates nothing: every piko binary links this package.
//
// Returns logger_domain.Logger which is the package's logger.
func logger() *logger_domain.Logger {
	loggerOnce.Do(func() { packageLogger = logger_domain.GetLogger("piko/internal/daemon/daemon_frontend") })
	return packageLogger
}

// metrics returns the package's instruments, building them on first use rather than at
// package initialisation: every piko binary links this package, and the instruments are
// first needed when the asset store is set up. The global meter delegates to whatever
// provider is installed later, so building them late changes nothing they record.
//
// Returns *frontendMetrics which holds the instruments.
func metrics() *frontendMetrics {
	metricsOnce.Do(buildMetrics)
	return &frontendMetricsValue
}

// buildMetrics creates the package's instruments on the global meter.
func buildMetrics() {
	meter := otel.Meter("piko/internal/daemon/daemon_frontend")
	instruments := &frontendMetricsValue
	instruments.assetCacheInitCount = int64Counter(meter, "daemon.frontend.asset_cache_init_count",
		"Number of times the asset cache is initialised")
	instruments.assetCacheInitErrorCount = int64Counter(meter, "daemon.frontend.asset_cache_init_error_count",
		"Number of errors during asset cache initialisation")
	instruments.assetCacheSize = int64Counter(meter, "daemon.frontend.asset_cache_size",
		"Size of the asset cache (number of assets)")
	instruments.assetCacheReadCount = int64Counter(meter, "daemon.frontend.asset_cache_read_count",
		"Number of asset reads")
	instruments.assetCacheReadErrorCount = int64Counter(meter, "daemon.frontend.asset_cache_read_error_count",
		"Number of asset read errors")
	instruments.assetCacheMissCount = int64Counter(meter, "daemon.frontend.asset_cache_miss_count",
		"Number of asset cache misses")
}

// int64Counter creates one counter, handing a creation error to OpenTelemetry.
//
// Takes meter (metric.Meter) which creates the counter.
// Takes name (string) which is the instrument name.
// Takes description (string) which describes it.
//
// Returns metric.Int64Counter which is the counter; a no-op one when creation failed.
func int64Counter(meter metric.Meter, name, description string) metric.Int64Counter {
	counter, err := meter.Int64Counter(name, metric.WithDescription(description))
	if err != nil {
		otel.Handle(err)
	}
	return counter
}
