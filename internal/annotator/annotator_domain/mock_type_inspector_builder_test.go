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
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestMockTypeInspectorBuilder(t *testing.T) {
	t.Parallel()

	t.Run("nil PrepareTypesFunc returns zero values", func(t *testing.T) {
		t.Parallel()
		mock := &MockTypeInspectorBuilder{}

		querier, _, err := mock.PrepareTypes(t.Context(), &inspector_dto.TypeBuildRequest{})

		require.NoError(t, err)
		assert.Nil(t, querier)
		assert.Equal(t, int64(1), mock.PrepareTypesCallCount.Load())
	})

	t.Run("delegates to PrepareTypesFunc", func(t *testing.T) {
		t.Parallel()
		want := errors.New("test: prepare failed")
		var seen *inspector_dto.TypeBuildRequest
		mock := &MockTypeInspectorBuilder{
			PrepareTypesFunc: func(_ context.Context, request *inspector_dto.TypeBuildRequest) (TypeInspectorPort, error) {
				seen = request
				return &inspector_domain.MockTypeQuerier{}, want
			},
		}

		querier, _, err := mock.PrepareTypes(t.Context(), &inspector_dto.TypeBuildRequest{Config: inspector_dto.Config{BaseDir: "/a"}})

		require.ErrorIs(t, err, want)
		assert.NotNil(t, querier)
		assert.Equal(t, "/a", seen.Config.BaseDir)
	})

	t.Run("counts concurrent calls", func(t *testing.T) {
		t.Parallel()
		mock := &MockTypeInspectorBuilder{}
		const goroutines = 50
		var wg sync.WaitGroup
		for range goroutines {
			wg.Go(func() {
				_, _, _ = mock.PrepareTypes(t.Context(), &inspector_dto.TypeBuildRequest{})
			})
		}
		wg.Wait()
		assert.Equal(t, int64(goroutines), mock.PrepareTypesCallCount.Load())
	})
}
