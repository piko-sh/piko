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

// BuildRequest is the build loop's queue record for one request, made from a
// PreparedRequest by PreparedRequest.BuildRequest.
//
// Actions are auto-discovered from the actions/ directory during annotation.
type BuildRequest struct {
	// Resolver provides path resolution for this build. When set, it overrides the
	// coordinator's default resolver, enabling per-module resolution in LSP contexts where
	// files from different Go modules may be analysed.
	Resolver resolver_domain.ResolverPort

	// CausationID is the identifier used to trace the cause of status updates.
	CausationID string

	// EntryPoints lists the files where the build should start. For a targeted build these
	// are the only components annotated and generated.
	EntryPoints []annotator_dto.EntryPoint

	// AllEntryPoints supplies the full project entry points for introspection during a
	// targeted build, or is nil for other builds.
	AllEntryPoints []annotator_dto.EntryPoint

	// Kind identifies the full, targeted or editor request.
	Kind RequestKind

	// FaultTolerant enables processing to continue when errors occur.
	FaultTolerant bool
}

// RequestKind returns the build kind, defaulting to RequestFull.
//
// Returns RequestKind which identifies the requested build scope.
func (r *BuildRequest) RequestKind() RequestKind {
	if r == nil || r.Kind == 0 {
		return RequestFull
	}
	return r.Kind
}

// IsTargeted reports whether the request rebuilds a subset of a larger entry point set.
//
// Returns bool which is true for targeted and editor-targeted requests.
func (r *BuildRequest) IsTargeted() bool {
	return r != nil && (r.Kind == RequestTargeted || r.Kind == RequestEditorTargeted)
}

// IntrospectionEntryPoints returns EntryPoints, including AllEntryPoints for targeted
// requests.
//
// Returns []annotator_dto.EntryPoint which lists each path once, in a stable order.
func (r *BuildRequest) IntrospectionEntryPoints() []annotator_dto.EntryPoint {
	if !r.IsTargeted() {
		return r.EntryPoints
	}
	union := make([]annotator_dto.EntryPoint, 0, len(r.AllEntryPoints)+len(r.EntryPoints))
	seen := make(map[string]struct{}, cap(union))
	for _, group := range [][]annotator_dto.EntryPoint{r.AllEntryPoints, r.EntryPoints} {
		for _, entryPoint := range group {
			if _, duplicate := seen[entryPoint.Path]; duplicate {
				continue
			}
			seen[entryPoint.Path] = struct{}{}
			union = append(union, entryPoint)
		}
	}
	return union
}
