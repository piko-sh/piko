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

package templater_domain

import (
	"context"
	"sync/atomic"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

// MockDirectBodyExecutor is a test double for DirectBodyExecutor where nil function
// fields return zero values and call counts are tracked atomically.
type MockDirectBodyExecutor struct {
	// BeginDirectBodyFunc is the function called by BeginDirectBody.
	BeginDirectBodyFunc func(ctx context.Context, params RenderPageParams) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error)

	// FinishDirectBodyFunc is the function called by FinishDirectBody.
	FinishDirectBodyFunc func(ctx context.Context, body *render_dto.RenderedBody, pageID string) error

	// BeginDirectBodyCallCount tracks how many times BeginDirectBody was called.
	BeginDirectBodyCallCount atomic.Int64

	// FinishDirectBodyCallCount tracks how many times FinishDirectBody was called.
	FinishDirectBodyCallCount atomic.Int64
}

var (
	_ DirectBodyExecutor = (*MockDirectBodyExecutor)(nil)
)

// BeginDirectBody delegates to the mock's configured body setup function.
//
// Takes params (RenderPageParams) which supplies the page, request and response.
//
// Returns *ast_domain.DirectEmitContext which receives the body bytes, or nil without a
// mock.
// Returns *render_dto.RenderedBody which owns the body buffer, or nil without a mock.
// Returns error when the configured function fails.
func (m *MockDirectBodyExecutor) BeginDirectBody(
	ctx context.Context,
	params RenderPageParams,
) (*ast_domain.DirectEmitContext, *render_dto.RenderedBody, error) {
	m.BeginDirectBodyCallCount.Add(1)
	if m.BeginDirectBodyFunc != nil {
		return m.BeginDirectBodyFunc(ctx, params)
	}
	return nil, nil, nil
}

// FinishDirectBody delegates to FinishDirectBodyFunc if set.
//
// Takes body (*render_dto.RenderedBody) which was returned by BeginDirectBody.
// Takes pageID (string) which identifies the page for diagnostics.
//
// Returns nil if FinishDirectBodyFunc is nil.
func (m *MockDirectBodyExecutor) FinishDirectBody(ctx context.Context, body *render_dto.RenderedBody, pageID string) error {
	m.FinishDirectBodyCallCount.Add(1)
	if m.FinishDirectBodyFunc != nil {
		return m.FinishDirectBodyFunc(ctx, body, pageID)
	}
	return nil
}
