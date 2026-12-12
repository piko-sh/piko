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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/templater/templater_domain"
)

func BenchmarkParseRequestData_Query(b *testing.B) {
	for _, query := range []string{"", "page=2&sort=name&locale=fr-FR", "q=caf%C3%A9+au+lait&tags=a&tags=b&page=3"} {
		request := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/products?"+query, nil)
		request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, chi.NewRouteContext()))
		b.Run("parse/"+query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				data, err := templater_domain.ParseRequestData(request, "en-GB")
				if err != nil {
					require.NoError(b, err)
				}
				data.Release()
			}
		})
	}
}
