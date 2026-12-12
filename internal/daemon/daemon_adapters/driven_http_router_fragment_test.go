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
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func parseFragmentParamWithValues(rawQuery string) bool {
	if rawQuery == "" {
		return false
	}
	if fParam := (&url.URL{RawQuery: rawQuery}).Query().Get("_f"); fParam != "" {
		if value, err := strconv.ParseBool(fParam); err == nil {
			return value
		}
	}
	return false
}

func TestParseFragmentParam_MatchesTheValuesForm(t *testing.T) {
	t.Parallel()

	queries := []string{
		"", "render_only=1", "my_f=1", "foo_f=true", "_f=10", "_f=true_story",
		"_f=false&_f=true", "_f=true&_f=false", "_f=no", "%5Ff=1", "%5Ff=T",
		"page=2&_f=1&sort=up", "_f=T", "_f=TRUE&x=1", "_f=t;x", "_f=%74rue", "_%66=1", "_f",
		"_f=", "a=%zz&_f=t", "_f=yes&_f=t", "_f=true", "_f=1", "_f=false", "_f=0",
	}
	for _, query := range queries {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/page", nil)
		request.URL.RawQuery = query
		assert.Equal(t, parseFragmentParamWithValues(query), parseFragmentParam(request), "query %q", query)
	}
}

func TestParseFragmentParam_RejectsSubstringFalsePositivesAndHonoursFirstValue(t *testing.T) {
	t.Parallel()

	for _, query := range []string{"foo_f=true", "_f=10", "_f=true_story", "_f=false&_f=true", "my_f=1"} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/page", nil)
		request.URL.RawQuery = query
		assert.False(t, parseFragmentParam(request), "query %q must not enable fragment mode", query)
	}
}

func FuzzParseFragmentParam(f *testing.F) {
	for _, seed := range []string{"", "_f=T", "%5Ff=t", "_%66=1", "a=1&_f=F&_f=t", "_f=t;", "foo_f=true", "_f=10", "_f=true_story"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, query string) {
		request := &http.Request{URL: &url.URL{RawQuery: query}}
		assert.Equal(t, parseFragmentParamWithValues(query), parseFragmentParam(request), "query %q", query)
	})
}

func TestParseFragmentParam_QueryWithoutTheParameterDoesNotAllocate(t *testing.T) {
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/page?page=2&sort=name", nil)
	allocations := testing.AllocsPerRun(100, func() {
		_ = parseFragmentParam(request)
	})
	assert.Zero(t, allocations)
}
