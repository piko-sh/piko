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
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/testutil/allocbudget"
)

func namedRunner(name string, served *[]string, mu *sync.Mutex) *MockManifestRunnerPort {
	return &MockManifestRunnerPort{
		RunPageFunc: func(context.Context, templater_dto.PageDefinition, *http.Request) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			mu.Lock()
			*served = append(*served, name)
			mu.Unlock()
			return &ast_domain.TemplateAST{}, templater_dto.InternalMetadata{}, "", nil
		},
	}
}

func renderRequest() RenderRequest {
	return RenderRequest{
		Page:     templater_dto.PageDefinition{OriginalPath: "pages/home.pk"},
		Writer:   &bytes.Buffer{},
		Response: httptest.NewRecorder(),
		Request:  httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil),
	}
}

func TestTemplaterService_APinnedRequestKeepsItsRunnerAcrossASwap(t *testing.T) {
	t.Parallel()

	var served []string
	var mu sync.Mutex
	service := NewTemplaterService(namedRunner("generation-1", &served, &mu), &MockRendererPort{}, nil)

	ctx := service.PinRunner(t.Context())
	service.SetRunner(namedRunner("generation-2", &served, &mu))

	require.NoError(t, service.RenderPage(ctx, renderRequest()))
	require.NoError(t, service.RenderPage(t.Context(), renderRequest()))

	assert.Equal(t, []string{"generation-1", "generation-2"}, served,
		"the request pinned before the swap renders with the runner it probed; a new request gets the new one")
}

func TestTemplaterService_WithoutARunnerReturnsAnError(t *testing.T) {
	t.Parallel()

	service := NewTemplaterService(nil, &MockRendererPort{}, nil)

	assert.ErrorIs(t, service.RenderPage(t.Context(), renderRequest()), errNoRunner)
	assert.ErrorIs(t, service.RenderPartial(t.Context(), renderRequest()), errNoRunner)
	_, err := service.ProbePage(t.Context(), templater_dto.PageDefinition{OriginalPath: "pages/home.pk"}, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), nil)
	assert.ErrorIs(t, err, errNoRunner)
}

func TestTemplaterService_SetRunnerRacesRendersSafely(t *testing.T) {
	t.Parallel()

	var served []string
	var mu sync.Mutex
	service := NewTemplaterService(namedRunner("initial", &served, &mu), &MockRendererPort{}, nil)

	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 50 {
				service.SetRunner(namedRunner("swapped", &served, &mu))
			}
		})
		group.Go(func() {
			for range 50 {
				assert.NoError(t, service.RenderPage(service.PinRunner(t.Context()), renderRequest()))
			}
		})
	}
	group.Wait()

	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, served, 8*50)
}

func TestTemplaterService_PinsOnTheRequestCarrierWithoutAllocating(t *testing.T) {
	t.Parallel()

	var served []string
	var mu sync.Mutex
	service := NewTemplaterService(namedRunner("generation-1", &served, &mu), &MockRendererPort{}, nil)
	carrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(carrier)
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)

	pinned := service.PinRunner(ctx)
	service.SetRunner(namedRunner("generation-2", &served, &mu))
	require.NoError(t, service.RenderPage(pinned, renderRequest()))

	assert.Same(t, ctx, pinned, "the carrier holds the pin, so no new context is made")
	assert.Equal(t, []string{"generation-1"}, served)
	allocbudget.Assert(t, allocbudget.Budget{Allocs: 0, Runs: 100}, func() { _ = service.PinRunner(ctx) })
}

func TestTemplaterService_AReleasedCarrierForgetsItsPin(t *testing.T) {
	t.Parallel()

	var served []string
	var mu sync.Mutex
	service := NewTemplaterService(namedRunner("generation-1", &served, &mu), &MockRendererPort{}, nil)
	carrier := daemon_dto.AcquirePikoRequestCtx()
	service.PinRunner(daemon_dto.WithPikoRequestCtx(t.Context(), carrier))
	daemon_dto.ReleasePikoRequestCtx(carrier)

	service.SetRunner(namedRunner("generation-2", &served, &mu))
	reused := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(reused)
	require.NoError(t, service.RenderPage(daemon_dto.WithPikoRequestCtx(t.Context(), reused), renderRequest()))

	assert.Equal(t, []string{"generation-2"}, served, "a pooled carrier does not carry one request's runner into the next")
}
