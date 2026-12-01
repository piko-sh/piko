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

package generator_domain

import (
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// log is the package-level logger for the generator_domain package.
	log = logger_domain.GetLogger("piko/internal/generator/generator_domain")

	// meter is the OpenTelemetry meter for the generator domain.
	meter = otel.Meter("piko/internal/generator/generator_domain")

	// generateProjectCount tracks the number of full project generation operations.
	generateProjectCount metric.Int64Counter

	// generateProjectDuration measures the duration of full project generation operations.
	generateProjectDuration metric.Float64Histogram

	// generateProjectErrorCount tracks the number of errors during full project generation
	// operations.
	generateProjectErrorCount metric.Int64Counter

	// staticNodesHoistedCount counts the nodes the optimisation stage hoisted that generated
	// code builds as an AST in a package-level variable.
	staticNodesHoistedCount metric.Int64Counter

	// prerenderedNodesCount counts the hoisted nodes the optimisation stage rendered to HTML
	// bytes at generation time.
	prerenderedNodesCount metric.Int64Counter
)

func init() {
	var err error

	generateProjectCount, err = meter.Int64Counter(
		"generator.service.generate_project.count",
		metric.WithDescription("Number of full project generation operations."),
		metric.WithUnit("{call}"),
	)
	if err != nil {
		otel.Handle(err)
	}

	generateProjectDuration, err = meter.Float64Histogram(
		"generator.service.generate_project.duration",
		metric.WithDescription("Duration of full project generation operations."),
		metric.WithUnit("ms"),
	)
	if err != nil {
		otel.Handle(err)
	}

	generateProjectErrorCount, err = meter.Int64Counter(
		"generator.service.generate_project.errors",
		metric.WithDescription("Number of errors during full project generation operations."),
		metric.WithUnit("{error}"),
	)
	if err != nil {
		otel.Handle(err)
	}

	staticNodesHoistedCount, err = meter.Int64Counter(
		"piko.generator.emitter.static_nodes_hoisted",
		metric.WithDescription("Total number of static AST nodes hoisted into init() functions for optimisation."),
		metric.WithUnit("{node}"),
	)
	if err != nil {
		otel.Handle(err)
	}

	prerenderedNodesCount, err = meter.Int64Counter(
		"piko.generator.emitter.prerendered_nodes",
		metric.WithDescription("Total number of static nodes prerendered to HTML bytes at generation time."),
		metric.WithUnit("{node}"),
	)
	if err != nil {
		otel.Handle(err)
	}
}
