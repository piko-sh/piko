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

package coordinator_dto

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// RequestKind names what a build request asks the coordinator to do.
type RequestKind uint8

const (
	// RequestFull builds the whole entry point set and becomes the last result.
	RequestFull RequestKind = iota + 1

	// RequestTargeted rebuilds selected entry points using project-wide introspection and
	// preserves the last full result.
	RequestTargeted

	// RequestEditor selects fault-tolerant analysis of all entry points with the editor's
	// module resolver.
	RequestEditor

	// RequestEditorTargeted selects fault-tolerant editor analysis of a subset of entry
	// points.
	RequestEditorTargeted
)

// IsEditor reports whether the request comes from the language server, which needs each
// annotated node's editor scope.
//
// Returns bool which is true for the editor kinds.
func (k RequestKind) IsEditor() bool {
	return k == RequestEditor || k == RequestEditorTargeted
}

// CoversProject reports whether a request of this kind annotates the whole project rather
// than a targeted subset.
//
// Returns bool which is true for full and editor builds.
func (k RequestKind) CoversProject() bool {
	return k == RequestFull || k == RequestEditor
}

// PreparedRequest describes the scope, resolver and error policy for a build.
//
// The request retains the caller's entry-point slices. Treat them as read-only while the
// request is in use.
type PreparedRequest struct {
	// treeDemand says which persisted trees a used-once build needs, or nil to request all
	// trees.
	treeDemand TreeDemand

	// statsSink receives the build's stats, or nil to disable it.
	statsSink BuildStatsSink

	// changeSet names the files changed since the caller's previous analysis, or nil when
	// the caller does not know.
	changeSet *ChangeSet

	// resolver overrides the coordinator's default resolver when set.
	resolver resolver_domain.ResolverPort

	// causation identifies the cause of the request for tracing.
	causation string

	// entries lists the entry points to build or annotate.
	entries []annotator_dto.EntryPoint

	// all lists all entry points for targeted introspection and is nil for full builds.
	all []annotator_dto.EntryPoint

	// treeRetention chooses the annotated trees a full editor analysis keeps. The zero value
	// keeps every tree.
	treeRetention annotator_dto.TreeRetention

	// parseRetention keeps the parsed templates of further components once the build has
	// annotated. The zero value keeps only those other components import.
	parseRetention annotator_dto.ParseRetention

	// componentSink receives an event per annotated component. A nil Deliver disables it.
	componentSink annotator_dto.AnnotatedComponentSink

	// kind names what the request asks for.
	kind RequestKind

	// lifetime says whether the coordinator keeps the build's result.
	lifetime ResultLifetime

	// faultTolerant lets annotation continue after errors.
	faultTolerant bool
}

// EntryPoints returns the entry points to build or annotate.
//
// Returns []annotator_dto.EntryPoint which shares the request's entry-point slice.
func (r PreparedRequest) EntryPoints() []annotator_dto.EntryPoint { return r.entries }

// BuildRequest creates a queue record that shares the prepared request's entry-point
// slices.
//
// Returns *BuildRequest which carries the request's semantics.
func (r PreparedRequest) BuildRequest() *BuildRequest {
	return &BuildRequest{
		Resolver:       r.resolver,
		CausationID:    r.causation,
		EntryPoints:    r.entries,
		AllEntryPoints: r.all,
		ComponentSink:  r.componentSink,
		TreeDemand:     r.treeDemand,
		TreeRetention:  r.treeRetention,
		ParseRetention: r.parseRetention,
		StatsSink:      r.statsSink,
		ChangeSet:      r.changeSet,
		Kind:           r.kind,
		Lifetime:       r.lifetime,
		FaultTolerant:  r.faultTolerant,
	}
}

// WithAnnotatedComponentSink returns a copy of the request whose build delivers an event
// per annotated component to sink.
//
// Events arrive only when the build annotates. A cached result produces none.
//
// Takes sink (annotator_dto.AnnotatedComponentSink) which receives the events.
//
// Returns PreparedRequest which is the request with the sink.
func (r PreparedRequest) WithAnnotatedComponentSink(sink annotator_dto.AnnotatedComponentSink) PreparedRequest {
	r.componentSink = sink
	return r
}

// AnnotatedComponentSink returns the request's per-component event sink.
//
// Returns annotator_dto.AnnotatedComponentSink which has a nil Deliver when none was set.
func (r PreparedRequest) AnnotatedComponentSink() annotator_dto.AnnotatedComponentSink {
	return r.componentSink
}

// WithTreeDemand returns a copy of the request whose used-once build decodes a persisted
// entry's annotated tree only when demand says the tree is needed.
//
// Only single-use builds can skip decoding these trees because the result is never
// cached.
//
// Takes demand (TreeDemand) which decides per component.
//
// Returns PreparedRequest which carries the demand.
func (r PreparedRequest) WithTreeDemand(demand TreeDemand) PreparedRequest {
	r.treeDemand = demand
	return r
}

// WithTreeRetention copies the request with the given retention policy.
//
// A full editor analysis releases unretained trees after delivering their component
// events. Other requests keep every tree for cached results.
//
// Takes retention (annotator_dto.TreeRetention) which chooses the trees kept.
//
// Returns PreparedRequest which is the request with the retention.
func (r PreparedRequest) WithTreeRetention(retention annotator_dto.TreeRetention) PreparedRequest {
	r.treeRetention = retention
	return r
}

// WithParseRetention returns a copy of the request whose build keeps, besides the parsed
// templates of the components other components import, those retention keeps.
//
// Takes retention (annotator_dto.ParseRetention) which chooses the further templates
// kept.
//
// Returns PreparedRequest which is the request with the retention.
func (r PreparedRequest) WithParseRetention(retention annotator_dto.ParseRetention) PreparedRequest {
	r.parseRetention = retention
	return r
}

// WithBuildStatsSink returns a copy of the request whose build reports its stats to sink.
//
// When requests coalesce into one build, the request that runs it reports.
//
// Takes sink (BuildStatsSink) which receives the stats.
//
// Returns PreparedRequest which carries the sink.
func (r PreparedRequest) WithBuildStatsSink(sink BuildStatsSink) PreparedRequest {
	r.statsSink = sink
	return r
}

// WithChangeSet copies the request with the files changed since the previous analysis.
//
// A build uses the change set only when its base matches the cached state. It does not
// affect request coalescing or cache keys.
//
// Takes changeSet (ChangeSet) which names the changed files and the versions they span.
//
// Returns PreparedRequest which carries the change set.
func (r PreparedRequest) WithChangeSet(changeSet ChangeSet) PreparedRequest {
	r.changeSet = &changeSet
	return r
}
