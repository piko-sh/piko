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

package daemon_adapters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

func BenchmarkExtractOTelContextFromRequest(b *testing.B) {
	previous := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	b.Cleanup(func() { otel.SetTextMapPropagator(previous) })

	request := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/products/42", nil)
	for _, name := range []string{"Accept", "Accept-Encoding", "Accept-Language", "Cache-Control", "Cookie", "User-Agent", "Referer", "Sec-Fetch-Mode", "Sec-Fetch-Site", "Upgrade-Insecure-Requests"} {
		request.Header.Set(name, "value-for-"+name)
	}
	request.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	b.ReportAllocs()
	for b.Loop() {
		_, _ = extractOTelContextFromRequest(request)
	}
}

func BenchmarkCacheMiddlewarePolicyLookup(b *testing.B) {
	entry := &templater_domain.MockPageEntryView{
		GetRoutePatternFunc:   func() string { return "/products/{id}" },
		GetIsPageFunc:         func() bool { return true },
		GetHasCachePolicyFunc: func() bool { return false },
		GetCachePolicyFunc:    func(*templater_dto.RequestData) templater_dto.CachePolicy { return templater_dto.CachePolicy{} },
	}
	manifest := &templater_domain.MockManifestStoreView{
		GetKeysFunc:      func() []string { return []string{"pages/products.pk"} },
		GetPageEntryFunc: func(string) (templater_domain.PageEntryView, bool) { return entry, true },
	}
	middleware := NewCacheMiddleware(CacheMiddlewareConfig{}, manifest, &registry_domain.MockRegistryService{}, nil, "")

	routeCtx := chi.NewRouteContext()
	routeCtx.RoutePatterns = []string{"/*", "/products/{id}"}
	routeCtx.URLParams.Add("id", "42")
	request := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/products/42?page=2&sort=name", nil)
	request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, routeCtx))
	ctx := request.Context()

	b.ReportAllocs()
	for b.Loop() {
		key, ok := middleware.lookupManifestKey(ctx)
		if !ok {
			require.FailNow(b, "route not mapped")
		}
		_, _ = middleware.getCachePolicy(request, key)
	}
}
