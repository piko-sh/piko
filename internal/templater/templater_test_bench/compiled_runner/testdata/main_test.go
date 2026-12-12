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

package main_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_adapters"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/security/security_adapters"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/templater/templater_adapters"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/safedisk"

	_ "example.org/piko-fixture/dist"
)

type renderFixture struct {
	service templater_domain.TemplaterService
	request templater_domain.RenderRequest
}

func newRenderFixture(tb testing.TB) renderFixture {
	tb.Helper()
	ctx := tb.Context()
	page := os.Getenv("PIKO_BENCH_TARGET_PAGE")
	require.NotEmpty(tb, page)
	store, err := templater_adapters.LoadManifestStore(ctx, pagecontract_adapters.NewFlatBufferManifestProvider(filepath.Join("dist", "manifest.bin")))
	require.NoError(tb, err)
	sandbox, err := safedisk.NewNoOpSandbox(".", safedisk.ModeReadOnly)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = sandbox.Close() })
	i18n, err := i18n_adapters.NewFSService(ctx, sandbox, "en", "")
	require.NoError(tb, err)

	writer := security_adapters.NewSecureCookieWriter(security_adapters.CookieSecurityValues{}, false)
	csrf, err := security_domain.NewCSRFTokenService(security_domain.SecurityConfig{HMACSecretKey: []byte("test-secret-key-32-bytes-long")}, security_adapters.NewIPBinderAdapter(), security_adapters.NewCookieCSRFSourceAdapter(writer, 0))
	require.NoError(tb, err)
	registry := &registry_domain.MockRegistryService{GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
		return nil, registry_domain.ErrArtefactNotFound
	}}
	renderRegistry := render_adapters.NewDataLoaderRegistryAdapter(registry, nil, "")
	renderer := render_domain.NewRenderOrchestrator(nil, nil, renderRegistry, csrf)
	compiled := templater_adapters.NewCompiledManifestRunner(store, i18n, "en")
	cache, err := ast_adapters.NewASTCacheService(ast_adapters.ASTCacheConfig{L1CacheCapacity: 100, L1CacheTTL: 5 * time.Minute, L2CacheBaseDir: tb.TempDir()})
	require.NoError(tb, err)
	tb.Cleanup(func() { cache.Shutdown(context.Background()) })
	service := templater_domain.NewTemplaterService(templater_adapters.NewCachingManifestRunner(compiled, cache), templater_adapters.NewDrivenRenderer(renderer), i18n)
	request := httptest.NewRequest("GET", "/test-path", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, chi.NewRouteContext()))
	response := httptest.NewRecorder()
	r := templater_domain.RenderRequest{Request: request, Response: response, Page: templater_dto.PageDefinition{OriginalPath: page}, WebsiteConfig: &config.WebsiteConfig{}}
	var first bytes.Buffer
	r.Writer = &first
	require.NoError(tb, service.RenderPage(ctx, r))
	require.Contains(tb, first.String(), os.Getenv("PIKO_BENCH_EXPECT_TEXT"))
	r.Writer = io.Discard
	return renderFixture{service: service, request: r}
}

func BenchmarkCompiledRender(b *testing.B) {
	fixture := newRenderFixture(b)
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		if err := fixture.service.RenderPage(ctx, fixture.request); err != nil {
			require.NoError(b, err)
		}
	}
}

func TestCompiledRenderAllocationBudget(t *testing.T) {
	budgetText := os.Getenv("PIKO_RENDER_ALLOCATION_BUDGET")
	if budgetText == "" {
		t.Skip("PIKO_RENDER_ALLOCATION_BUDGET is not set")
	}
	budget, err := strconv.ParseFloat(budgetText, 64)
	require.NoError(t, err)
	fixture := newRenderFixture(t)
	ctx := t.Context()
	var renderErr error
	allocations := testing.AllocsPerRun(200, func() {
		if err := fixture.service.RenderPage(ctx, fixture.request); err != nil {
			renderErr = err
		}
	})
	require.NoError(t, renderErr)
	fmt.Printf("PIKO_RENDER_ALLOCATIONS=%.0f\n", allocations)
	require.LessOrEqual(t, allocations, budget, "render allocations per request exceed the budget")
}
