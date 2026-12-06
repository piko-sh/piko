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

package coordinator_domain

import (
	"context"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// markReadyFor records the build's stylesheet imports before notifying subscribers.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the ready build.
// Takes request (*coordinator_dto.BuildRequest) which produced it.
func (s *coordinatorService) markReadyFor(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	request *coordinator_dto.BuildRequest,
) {
	if s.isStaleBuild(ctx) {
		return
	}
	s.styleDependencies.Record(s.getEffectiveResolver(request).GetBaseDir(), result, request.RequestKind().CoversProject())
	if request.Lifetime.UsedOnce() {
		s.markReadyWithoutResult(ctx, nil, request.CausationID)
		return
	}
	if !keepsResult(request) {
		s.markReadyWithoutResult(ctx, result, request.CausationID)
		return
	}
	s.markReady(ctx, result, request.CausationID, request.IsTargeted())
}

// StyleImporters finds components that import a stylesheet.
//
// Callers may hold their own locks during lookup.
//
// Takes stylesheet (string) which is the stylesheet's absolute path.
//
// Returns []string which holds the importers' absolute source paths, sorted.
func (s *coordinatorService) StyleImporters(stylesheet string) []string {
	return s.styleDependencies.importersOf(s.resolver.GetBaseDir(), stylesheet)
}

// ImportedStylesheets lists the module's imported stylesheets.
//
// Callers may hold their own locks during lookup.
//
// Returns []string which holds absolute stylesheet paths, sorted and de-duplicated.
func (s *coordinatorService) ImportedStylesheets() []string {
	return s.styleDependencies.Union(s.resolver.GetBaseDir())
}

// ForgetComponentStyles drops a removed component's stylesheet imports straight away.
//
// Takes component (string) which is the component's absolute source path.
func (s *coordinatorService) ForgetComponentStyles(component string) {
	s.styleDependencies.forget(s.resolver.GetBaseDir(), component)
}
