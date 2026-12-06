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

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// annotationCounters accumulates the service's work counters.
type annotationCounters struct {
	// componentsVirtualised counts components produced by full virtualisations.
	componentsVirtualised atomic.Uint64

	// editorScopeFramesRecorded counts the scope frames recorded during annotation.
	editorScopeFramesRecorded atomic.Uint64

	// typeResolverBuilds counts type resolvers built.
	typeResolverBuilds atomic.Uint64

	// phase2Entries counts the components annotated during the run.
	phase2Entries atomic.Uint64
}

// AnnotationStats returns the service's work counters.
//
// Returns annotator_dto.AnnotationStats which holds the counters since the service
// started.
func (s *AnnotatorService) AnnotationStats() annotator_dto.AnnotationStats {
	parses := s.ParseStats()
	return annotator_dto.AnnotationStats{
		ParsePKCalls:                 parses.ParsePKCalls,
		Phase1ProjectionComputations: parses.FactsComputed,
		ComponentsVirtualised:        s.counters.componentsVirtualised.Load(),
		EditorScopeFramesRecorded:    s.counters.editorScopeFramesRecorded.Load(),
		TypeResolverBuilds:           s.counters.typeResolverBuilds.Load(),
		Phase2Entries:                s.counters.phase2Entries.Load(),
	}
}

// recordPhase2 counts the components annotated and editor scope frames recorded in one
// run.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the run's result.
// Takes entries (int) which is the number of components annotated.
func (s *AnnotatorService) recordPhase2(result *annotator_dto.ProjectAnnotationResult, entries int) {
	s.counters.phase2Entries.Add(uint64(max(entries, 0)))
	var frames int
	for _, componentResult := range result.ComponentResults {
		if componentResult != nil && componentResult.EditorScopes != nil {
			frames += componentResult.EditorScopes.Len()
		}
	}
	s.counters.editorScopeFramesRecorded.Add(uint64(frames))
}
