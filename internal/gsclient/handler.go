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
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const (
	// ServePath is the URL prefix products are served under:
	// /_piko/gs/<generation>/<file>.
	ServePath = "/_piko/gs"

	// CataloguePath serves the catalogue as JSON in development, for the dev widget and
	// the inspector.
	CataloguePath = "/_piko/dev/gs"

	// immutableCache is the Cache-Control of a product file; its URL names its content.
	immutableCache = "public, max-age=31536000, immutable"
)

// EntryURL returns the URL of a product file.
func EntryURL(generation, file string) string {
	escaped := make([]string, 0, strings.Count(file, "/")+1)
	for segment := range strings.SplitSeq(file, "/") {
		escaped = append(escaped, strings.ReplaceAll(segment, "%", "%25"))
	}
	return ServePath + "/" + generation + "/" + strings.Join(escaped, "/")
}

// ProductHandler serves product files from a store: content-addressed and immutable, with the
// WebAssembly media type, precompressed bodies and a 404 (never a 500) for a missing
// generation or file.
type ProductHandler struct {
	store *Store
}

// NewHandler returns a handler for store.
func NewHandler(store *Store) *ProductHandler {
	return &ProductHandler{store: store}
}

// ServeHTTP serves GET and HEAD for ServePath/<generation>/<file>.
func (h *ProductHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, ServePath+"/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	generation, file, ok := strings.Cut(rest, "/")
	if !ok || !generationPattern.MatchString(generation) || ValidFileName(file) != nil {
		http.NotFound(w, r)
		return
	}
	private, err := PrivateDebugFile(rest, h.store.stat)
	if err != nil {
		http.Error(w, "goscript product unavailable", http.StatusServiceUnavailable)
		return
	}
	if private {
		http.NotFound(w, r)
		return
	}
	mediaType, ok := mediaTypeOf(file)
	if !ok {
		http.NotFound(w, r)
		return
	}
	encoding, data, err := h.read(generation, file, r.Header.Get("Accept-Encoding"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "goscript product unavailable", http.StatusServiceUnavailable)
		return
	}
	header := w.Header()
	header.Set("Content-Type", mediaType)
	header.Set("Cache-Control", immutableCache)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Vary", "Accept-Encoding")
	header.Set("ETag", strconv.Quote(generation[:16]+"-"+encoding+"-"+Digest([]byte(file))[:16]))
	if encoding != "" {
		header.Set("Content-Encoding", encoding)
	}
	header.Set("Content-Length", strconv.Itoa(len(data)))
	if match := r.Header.Get("If-None-Match"); match != "" && match == header.Get("ETag") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

// read returns a product file, preferring a precompressed sibling the client accepts.
func (h *ProductHandler) read(generation, file, accept string) (string, []byte, error) {
	for _, candidate := range []struct{ name, suffix string }{{"br", ".br"}, {"gzip", ".gz"}} {
		if !acceptsEncoding(accept, candidate.name) {
			continue
		}
		if data, err := h.store.readFile(generation, file+candidate.suffix); err == nil {
			return candidate.name, data, nil
		}
	}
	data, err := h.store.readFile(generation, file)
	return "", data, err
}

// CatalogueHandler serves the store's catalogue as JSON.
func (h *ProductHandler) CatalogueHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"schema": catalogueSchema, "entries": h.store.Entries()})
	})
}

// mediaTypeOf returns the media type of a servable product file. Build-only files
// (declarations, the C ABI, the manifest) are not served.
func mediaTypeOf(file string) (string, bool) {
	switch {
	case strings.HasSuffix(file, ".d.mts"), strings.HasSuffix(file, ".d.ts"):
		return "", false
	}
	switch path.Ext(file) {
	case ".mjs", ".js":
		return "text/javascript; charset=utf-8", true
	case ".wasm":
		return "application/wasm", true
	case ".map":
		return "application/json; charset=utf-8", true
	}
	return "", false
}

// acceptsEncoding reports whether an Accept-Encoding header allows coding.
func acceptsEncoding(header, coding string) bool {
	for part := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), coding) {
			continue
		}
		params = strings.ReplaceAll(strings.TrimSpace(params), " ", "")
		return params != "q=0" && params != "q=0.0" && params != "q=0.00" && params != "q=0.000"
	}
	return false
}
