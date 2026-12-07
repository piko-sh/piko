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

package daemon_dto

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPageContentLengthAllowed(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		headers map[string][]string
		want    bool
	}{
		{name: "plain page", headers: nil, want: true},
		{name: "cacheable page", headers: map[string][]string{"Cache-Control": {"private, no-cache"}}, want: true},
		{name: "length already set", headers: map[string][]string{"Content-Length": {"12"}}, want: false},
		{name: "encoded page", headers: map[string][]string{"Content-Encoding": {"br"}}, want: false},
		{name: "no-store alone", headers: map[string][]string{"Cache-Control": {"no-store"}}, want: false},
		{name: "no-store among directives", headers: map[string][]string{"Cache-Control": {"private, no-store"}}, want: false},
		{name: "no-store in any case", headers: map[string][]string{"Cache-Control": {"private,  No-Store "}}, want: false},
		{name: "no-store on a later value", headers: map[string][]string{"Cache-Control": {"private", "no-store"}}, want: false},
		{name: "directive that only contains no-store", headers: map[string][]string{"Cache-Control": {"x-no-store-hint"}}, want: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			header := make(http.Header)
			for key, values := range testCase.headers {
				for _, value := range values {
					header.Add(key, value)
				}
			}

			assert.Equal(t, testCase.want, PageContentLengthAllowed(header))
		})
	}
}

func TestForwardWholePage_SendsANoStorePageWithoutALength(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	recorder.Header().Set("Cache-Control", "private, no-store")

	err := ForwardWholePage(recorder, 0, []byte("<h>"), []byte("<b>"), []byte("<f>"))

	require.NoError(t, err)
	assert.Empty(t, recorder.Header().Get("Content-Length"))
	assert.Equal(t, "<h><b><f>", recorder.Body.String())
}
