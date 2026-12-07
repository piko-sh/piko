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

package templater_domain_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/templater/templater_domain"
)

func TestMockDirectBodyExecutor_ZeroValueIsUsable(t *testing.T) {
	t.Parallel()

	var mock templater_domain.MockDirectBodyExecutor

	emitContext, body, err := mock.BeginDirectBody(t.Context(), templater_domain.RenderPageParams{})
	require.NoError(t, err)
	assert.Nil(t, emitContext)
	assert.Nil(t, body)
	require.NoError(t, mock.FinishDirectBody(t.Context(), nil, "pages/index.pk"))

	assert.Equal(t, int64(1), mock.BeginDirectBodyCallCount.Load())
	assert.Equal(t, int64(1), mock.FinishDirectBodyCallCount.Load())
}

func TestMockDirectBodyExecutor_DelegatesToFunctions(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("aborted")
	emitContext := &ast_domain.DirectEmitContext{}
	body := &render_dto.RenderedBody{}
	mock := &templater_domain.MockDirectBodyExecutor{
		BeginDirectBodyFunc: func(context.Context, templater_domain.RenderPageParams) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error) {
			return emitContext, body, nil
		},
		FinishDirectBodyFunc: func(_ context.Context, gotBody *render_dto.RenderedBody, pageID string) error {
			assert.Same(t, body, gotBody)
			assert.Equal(t, "pages/index.pk", pageID)
			return expectedErr
		},
	}

	gotContext, gotBody, err := mock.BeginDirectBody(t.Context(), templater_domain.RenderPageParams{})
	require.NoError(t, err)
	assert.Same(t, emitContext, gotContext)
	assert.Same(t, body, gotBody)
	require.ErrorIs(t, mock.FinishDirectBody(t.Context(), body, "pages/index.pk"), expectedErr)
}
