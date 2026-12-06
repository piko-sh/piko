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

package annotator_domain

import (
	"sync/atomic"
)

// BuildAnalysisStats counts the work performed by one run's analysis context.
type BuildAnalysisStats struct {
	// ScopedStyleBlocks counts style blocks scoped to their component. It equals the number
	// of distinct (component, block) pairs the run scoped.
	ScopedStyleBlocks int

	// PropSchemas counts components whose props were collected from their Props type.
	PropSchemas int
}

// buildAnalysisContext caches partial prop schemas and scoped style blocks for one
// annotation run.
//
// Concurrency: safe for concurrent use by the run's annotation workers.
type buildAnalysisContext struct {
	// propSchemas maps a component's hashed name to its prop schema.
	propSchemas onceMemo[string, propSchema]

	// scopedStyles maps a component's style block to its scoped CSS.
	scopedStyles onceMemo[scopedStyleKey, scopedStyleResult]

	// propSchemaComputations counts prop schemas computed.
	propSchemaComputations atomic.Int64

	// scopedStyleComputations counts style blocks scoped.
	scopedStyleComputations atomic.Int64
}

// newBuildAnalysisContext creates an empty analysis context for one run.
//
// Returns *buildAnalysisContext which is ready for use.
func newBuildAnalysisContext() *buildAnalysisContext {
	return &buildAnalysisContext{}
}

// stats reports the work the context did so far.
//
// Returns BuildAnalysisStats which holds the counts.
func (a *buildAnalysisContext) stats() BuildAnalysisStats {
	return BuildAnalysisStats{
		ScopedStyleBlocks: int(a.scopedStyleComputations.Load()),
		PropSchemas:       int(a.propSchemaComputations.Load()),
	}
}

// reportAnalysisStats delivers the analysis context's stats to the request's sink.
//
// Takes analysis (*buildAnalysisContext) which did the run's work.
func (o *annotationOptions) reportAnalysisStats(analysis *buildAnalysisContext) {
	if o == nil || o.analysisStatsSink == nil || analysis == nil {
		return
	}
	o.analysisStatsSink(analysis.stats())
}

// WithBuildAnalysisStatsSink reports analysis statistics to sink when component
// annotation finishes.
//
// Takes sink (func(BuildAnalysisStats)) which receives the stats, or nil to disable it.
//
// Returns AnnotationOption which sets the sink.
func WithBuildAnalysisStatsSink(sink func(BuildAnalysisStats)) AnnotationOption {
	return func(o *annotationOptions) {
		o.analysisStatsSink = sink
	}
}
