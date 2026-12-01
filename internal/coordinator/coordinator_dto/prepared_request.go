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
	// resolver overrides the coordinator's default resolver when set.
	resolver resolver_domain.ResolverPort

	// causation identifies the cause of the request for tracing.
	causation string

	// entries lists the entry points to build or annotate.
	entries []annotator_dto.EntryPoint

	// all lists all entry points for targeted introspection and is nil for full builds.
	all []annotator_dto.EntryPoint

	// kind names what the request asks for.
	kind RequestKind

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
		Kind:           r.kind,
		FaultTolerant:  r.faultTolerant,
	}
}
