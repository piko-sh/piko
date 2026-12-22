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

package gsclient

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProductHandler_PrivateNativeMaps(t *testing.T) {
	directory := t.TempDir()
	store, err := OpenStore(directory)
	require.NoError(t, err)
	generation := strings.Repeat("a", 64)
	require.NoError(t, store.Publish(generation, map[string][]byte{
		"native/module.wasm":              {0, 'a', 's', 'm'},
		"native/module.wasm.map":          []byte(strings.Repeat("private", 100)),
		"native/module.wasm.symbols.json": []byte("{}"),
		"browser/module.wasm.map":         []byte("{}"),
		"native/module.mjs.map":           []byte("{}"),
	}))
	embedded, err := OpenStoreFS(os.DirFS(directory))
	require.NoError(t, err)
	for name, products := range map[string]*Store{"disk": store, "embedded": embedded} {
		t.Run(name, func(t *testing.T) {
			handler := NewHandler(products)
			for file, want := range map[string]int{
				"native/module.wasm.map":          http.StatusNotFound,
				"native/module.wasm.symbols.json": http.StatusNotFound,
				"native/module.wasm":              http.StatusOK,
				"browser/module.wasm.map":         http.StatusOK,
				"native/module.mjs.map":           http.StatusOK,
			} {
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					request := httptest.NewRequestWithContext(t.Context(), method, EntryURL(generation, file), nil)
					request.Header.Set("Accept-Encoding", "gzip, br")
					response := httptest.NewRecorder()
					handler.ServeHTTP(response, request)
					require.Equal(t, want, response.Code, "%s %s", method, file)
				}
			}
		})
	}
}
