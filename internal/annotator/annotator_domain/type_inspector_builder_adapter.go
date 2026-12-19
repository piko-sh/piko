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
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// TypePrepareFunc prepares type facts for a build, development server, editor or
// lightweight inspector.
type TypePrepareFunc func(ctx context.Context, request *inspector_dto.TypeBuildRequest) (*inspector_domain.PreparedTypes, error)

// TypeInspectorBuilderAdapter adapts a type builder's named operation to the
// TypeInspectorBuilderPort.
type TypeInspectorBuilderAdapter struct {
	// prepare is the origin's named type operation.
	prepare TypePrepareFunc
}

var (
	_ TypeInspectorBuilderPort = (*TypeInspectorBuilderAdapter)(nil)
)

// NewTypeInspectorBuilderAdapter binds the port to one named type operation.
//
// Takes prepare (TypePrepareFunc) which is the origin's operation, such as
// builder.PrepareForDev.
//
// Returns *TypeInspectorBuilderAdapter which implements TypeInspectorBuilderPort.
func NewTypeInspectorBuilderAdapter(prepare TypePrepareFunc) *TypeInspectorBuilderAdapter {
	return &TypeInspectorBuilderAdapter{prepare: prepare}
}

// PrepareTypes builds or reuses the type facts for a request.
//
// Takes request (*inspector_dto.TypeBuildRequest) which carries the configuration,
// universe key and overlay.
//
// Returns TypeInspectorPort which queries the request's own type facts.
// Returns annotator_dto.TypeFacts which is the handle results carry.
// Returns error when the build fails.
func (a *TypeInspectorBuilderAdapter) PrepareTypes(
	ctx context.Context,
	request *inspector_dto.TypeBuildRequest,
) (TypeInspectorPort, annotator_dto.TypeFacts, error) {
	prepared, err := a.prepare(ctx, request)
	if err != nil {
		return nil, nil, fmt.Errorf("preparing type facts: %w", err)
	}
	return prepared.Querier(), newPreparedTypeFacts(prepared), nil
}
