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

package templater_adapters

import (
	"maps"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/templater/templater_domain"
)

func TestFindErrorPageInEntries(t *testing.T) {
	t.Parallel()

	rootCatchAll := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/", IsCatchAll: true}}
	appCatchAll := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/app/", IsCatchAll: true}}
	exact404 := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/", StatusCode: 404}}
	range4xx := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/", StatusCodeMin: 400, StatusCodeMax: 499}}

	cache := map[string]*PageEntry{
		"pages/!error.pk":     rootCatchAll,
		"pages/app/!error.pk": appCatchAll,
		"pages/!404.pk":       exact404,
		"pages/!400-499.pk":   range4xx,
		"pages/home.pk":       {},
	}
	find := func(entries map[string]*PageEntry, statusCode int, path string) (templater_domain.PageEntryView, bool) {
		return findErrorPageInEntries(maps.Values(entries), statusCode, path)
	}

	t.Run("prefers the longer scope among catch-alls", func(t *testing.T) {
		t.Parallel()
		entry, ok := find(cache, 500, "/app/settings")
		assert.True(t, ok)
		assert.Same(t, appCatchAll, entry)
	})

	t.Run("falls back to the root scope outside a deeper scope", func(t *testing.T) {
		t.Parallel()
		entry, ok := find(cache, 500, "/docs")
		assert.True(t, ok)
		assert.Same(t, rootCatchAll, entry)
	})

	t.Run("an exact status code beats a range and a catch-all", func(t *testing.T) {
		t.Parallel()
		entry, ok := find(cache, 404, "/app/any")
		assert.True(t, ok)
		assert.Same(t, exact404, entry)
	})

	t.Run("a range beats a catch-all", func(t *testing.T) {
		t.Parallel()
		entry, ok := find(cache, 403, "/app/any")
		assert.True(t, ok)
		assert.Same(t, range4xx, entry)
	})

	t.Run("returns not ok when no error page serves the status", func(t *testing.T) {
		t.Parallel()
		_, ok := find(map[string]*PageEntry{"pages/!404.pk": exact404}, 999, "/any")
		assert.False(t, ok)
	})

	t.Run("ignores entries without an error dispatch", func(t *testing.T) {
		t.Parallel()
		_, ok := find(map[string]*PageEntry{"pages/home.pk": {}}, 404, "/home")
		assert.False(t, ok)
	})
}

func TestInterpretedManifestStoreViewFindErrorPage(t *testing.T) {
	t.Parallel()

	rootCatchAll := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/", IsCatchAll: true}}
	appExact404 := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/app/", StatusCode: 404}}
	range4xx := &PageEntry{ErrorDispatch: &ErrorPageDispatch{ScopePath: "/", StatusCodeMin: 400, StatusCodeMax: 499}}

	runner := &InterpretedManifestRunner{
		progCache: map[string]*PageEntry{
			"pages/!error.pk":   rootCatchAll,
			"pages/app/!404.pk": appExact404,
			"pages/!400-499.pk": range4xx,
		},
		cacheLock: sync.RWMutex{},
	}
	view := &interpretedManifestStoreView{r: runner}

	t.Run("prefers exact tier over range and catch-all", func(t *testing.T) {
		t.Parallel()
		entry, ok := view.FindErrorPage(404, "/app/settings/missing")
		assert.True(t, ok)
		assert.Same(t, appExact404, entry)
	})

	t.Run("falls back to range tier when no exact match", func(t *testing.T) {
		t.Parallel()
		entry, ok := view.FindErrorPage(403, "/anything")
		assert.True(t, ok)
		assert.Same(t, range4xx, entry)
	})

	t.Run("falls back to catch-all when no status-specific match", func(t *testing.T) {
		t.Parallel()
		entry, ok := view.FindErrorPage(503, "/anywhere")
		assert.True(t, ok)
		assert.Same(t, rootCatchAll, entry)
	})

	t.Run("returns false when no error page entries exist", func(t *testing.T) {
		t.Parallel()
		empty := &InterpretedManifestRunner{
			progCache: map[string]*PageEntry{"pages/home.pk": {}},
			cacheLock: sync.RWMutex{},
		}
		emptyView := &interpretedManifestStoreView{r: empty}
		_, ok := emptyView.FindErrorPage(404, "/missing")
		assert.False(t, ok)
	})
}
