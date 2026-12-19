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

package inspector_domain

import (
	"context"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// PrepareForEditor prepares type information for the language server.
//
// Requests with matching cache keys can share a build. A failed build can still update
// the module's session.
//
// Takes request (*inspector_dto.TypeBuildRequest) which supplies the configuration,
// universe key and overlay.
//
// Returns *PreparedTypes which holds the request's immutable type information.
// Returns error when the build fails.
func (m *TypeBuilder) PrepareForEditor(ctx context.Context, request *inspector_dto.TypeBuildRequest) (*PreparedTypes, error) {
	return m.prepare(ctx, request, loadForLongLived)
}
