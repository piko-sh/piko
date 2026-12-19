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
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// MockTypeInspectorBuilder is a test double for TypeInspectorBuilderPort where a nil
// function field returns zero values and calls are counted atomically.
type MockTypeInspectorBuilder struct {
	// PrepareTypesFunc is the function called by PrepareTypes.
	PrepareTypesFunc func(ctx context.Context, request *inspector_dto.TypeBuildRequest) (TypeInspectorPort, error)

	// PrepareTypesCallCount tracks how many times PrepareTypes was called.
	PrepareTypesCallCount atomic.Int64
}

var (
	_ TypeInspectorBuilderPort = (*MockTypeInspectorBuilder)(nil)
)

// PrepareTypes delegates to PrepareTypesFunc if set.
//
// Takes request (*inspector_dto.TypeBuildRequest) which is the type build request.
//
// Returns TypeInspectorPort which is the querier, or nil when PrepareTypesFunc is nil.
// Returns annotator_dto.TypeFacts which is always nil for the mock.
// Returns error when PrepareTypesFunc returns one.
func (m *MockTypeInspectorBuilder) PrepareTypes(
	ctx context.Context,
	request *inspector_dto.TypeBuildRequest,
) (TypeInspectorPort, annotator_dto.TypeFacts, error) {
	m.PrepareTypesCallCount.Add(1)
	if m.PrepareTypesFunc != nil {
		querier, err := m.PrepareTypesFunc(ctx, request)
		return querier, nil, err
	}
	return nil, nil, nil
}
