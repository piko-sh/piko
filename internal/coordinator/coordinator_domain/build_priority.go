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
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/workbudget"
)

// requestPriority returns the work budget priority a build runs at, derived from its
// request kind.
//
// Editor analyses (full and targeted) run at editor priority so they are served before
// dev and production builds sharing the process budget. Every other kind runs in the
// background.
//
// Takes request (*coordinator_dto.BuildRequest) which is the queued request.
//
// Returns workbudget.Priority which is the priority for every pool the build uses.
func requestPriority(request *coordinator_dto.BuildRequest) workbudget.Priority {
	kind := request.RequestKind()
	if kind == coordinator_dto.RequestEditor || kind == coordinator_dto.RequestEditorTargeted {
		return workbudget.PriorityEditor
	}
	return workbudget.PriorityBackground
}
