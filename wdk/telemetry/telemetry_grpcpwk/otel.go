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

package telemetry_grpcpwk

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

var (
	// log is the package-level logger for the telemetry_grpcpwk package.
	log = logger_domain.GetLogger("piko/wdk/telemetry/telemetry_grpcpwk")

	// meter provides OpenTelemetry metrics for the telemetry_grpcpwk package.
	meter = otel.Meter("piko/wdk/telemetry/telemetry_grpcpwk")
)

func init() {
	_, err := meter.Int64ObservableCounter(
		"telemetry.strings_truncated_count",
		metric.WithDescription("Number of telemetry values shortened to fit their cap"),
		metric.WithInt64Callback(func(_ context.Context, observer metric.Int64Observer) error {
			observer.Observe(safeconv.Uint64ToInt64(TruncatedStrings()))
			return nil
		}),
	)
	if err != nil {
		otel.Handle(err)
	}
}
