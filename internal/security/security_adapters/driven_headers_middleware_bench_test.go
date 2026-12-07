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

package security_adapters

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"piko.sh/piko/internal/security/security_dto"
)

func BenchmarkSecurityHeadersMiddleware(b *testing.B) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, strip := range []bool{true, false} {
		name := "strip"
		if !strip {
			name = "no-strip"
		}
		middleware := NewSecurityHeadersMiddleware(SecurityHeadersValues{
			Enabled:              true,
			StripServerHeader:    strip,
			StripPoweredByHeader: strip,
		}, false, security_dto.CSPRuntimeConfig{}, ReportingValues{})
		handler := middleware.Handler(next)
		request := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/", nil)
		b.Run(name, func(b *testing.B) {
			recorder := httptest.NewRecorder()
			b.ReportAllocs()
			for b.Loop() {
				clear(recorder.Header())
				handler.ServeHTTP(recorder, request)
			}
		})
	}
}
