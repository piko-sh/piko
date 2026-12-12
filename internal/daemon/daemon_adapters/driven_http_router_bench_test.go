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
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkSubstituteRouteParams(b *testing.B) {
	params := map[string]string{"slug": "hello-world", "id": "42"}
	for _, pattern := range []string{"/about/team", "/blog/{slug}/comments/{id:[0-9]+}"} {
		b.Run(pattern, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = substituteRouteParams(pattern, params)
			}
		})
	}
}

func BenchmarkParseFragmentParam(b *testing.B) {
	for _, query := range []string{"page=2&sort=name&filter=red", "page=2&_f=1"} {
		request := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/products?"+query, nil)
		b.Run(query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = parseFragmentParam(request)
			}
		})
	}
}
