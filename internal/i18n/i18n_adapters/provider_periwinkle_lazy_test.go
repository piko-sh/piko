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

package i18n_adapters

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
)

func differentialTranslations() i18n_domain.Translations {
	translations := syntheticTranslations(3, 300)
	maps.Copy(translations["en-GB"], map[string]string{
		"common.brand":        "Piko",
		"common.tagline":      "@common.brand, fast by default",
		"common.chain":        "@common.tagline (@common.brand)",
		"common.missing_link": "See @common.nowhere",
		"cart.items":          "Your cart is empty|One item for ${user.name}|${count} items for ${user.name}",
		"cart.total":          "Total: ${total} (${count * 2} halves)",
		"cart.broken_plural":  "${count|One|${count} things",
		"cart.broken":         "Hello ${name",
		"unicode.mixed":       "Größe ${size} été 日本語 😀 @common.brand",
		"empty":               "",
		"fallback.only_en":    "English only ${name}",
	})
	translations["en"] = map[string]string{
		"fallback.base_only": "Base English ${name}",
		"cart.items":         "No items|One item|${count} items",
	}
	translations["ru-RU"] = map[string]string{
		"cart.items":   "${count} товар|${count} товара|${count} товаров",
		"common.brand": "Пико",
		"common.link":  "@common.brand и @cart.items",
	}
	translations["ar"] = map[string]string{
		"cart.items": "صفر|واحد|اثنان|${count} قليل|${count} كثير|${count} آخر",
	}
	translations["fr-FR"]["cart.items"] = "Aucun article|Un article|${count} articles"
	return translations
}

func differentialStores(t *testing.T, translations i18n_domain.Translations) (source, eager, lazy *i18n_domain.Store) {
	t.Helper()

	source = i18n_domain.NewStore("en-GB")
	source.AddAllTranslations(t.Context(), translations)
	data, err := encodeStore(t.Context(), source, "en-GB")
	require.NoError(t, err)

	view, err := i18n_pwk.OpenI18nManifest(data, nil)
	require.NoError(t, err)

	eager = i18n_domain.NewStore(view.DefaultLocalePinned())
	for localeView := range view.Locales() {
		entries := make(map[string]*i18n_domain.Entry, localeView.EntriesLen())
		for entryView := range localeView.Entries() {
			entries[entryView.KeyPinned()] = decodeEntry(entryView)
		}
		eager.AddLocale(t.Context(), localeView.LocalePinned(), entries)
	}

	lazy = newManifestStore(&view)
	return source, eager, lazy
}

func differentialKeys(translations i18n_domain.Translations) []string {
	keys := map[string]struct{}{"no.such.key": {}}
	for _, entries := range translations {
		for key := range entries {
			keys[key] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(keys))
}

func TestManifestStore_LazyMatchesEagerAndSource(t *testing.T) {
	t.Parallel()

	translations := differentialTranslations()
	source, eager, lazy := differentialStores(t, translations)

	locales := append(slices.Sorted(maps.Keys(translations)), "en-AU", "ru", "zz-ZZ")
	keys := differentialKeys(translations)
	counts := []int{0, 1, 2, 3, 4, 5, 11, 12, 21, 22, 25, 100, 101, 111}
	scope := map[string]any{"user": map[string]any{"name": "Ada"}, "name": "Grace", "size": 42, "total": "9.99"}

	assert.ElementsMatch(t, source.Locales(), lazy.Locales())
	for _, locale := range locales {
		for _, key := range keys {
			want, wantFound := source.ResolveMessage(t.Context(), key, locale, scope, 0)
			eagerGot, eagerFound := eager.ResolveMessage(t.Context(), key, locale, scope, 0)
			lazyGot, lazyFound := lazy.ResolveMessage(t.Context(), key, locale, scope, 0)
			require.Equal(t, wantFound, lazyFound, "found %s/%s", locale, key)
			require.Equal(t, eagerFound, lazyFound, "found %s/%s", locale, key)
			require.Equal(t, want, lazyGot, "resolve %s/%s", locale, key)
			require.Equal(t, eagerGot, lazyGot, "resolve %s/%s", locale, key)

			eagerEntry, eagerLocale, _ := eager.GetWithLocale(t.Context(), locale, key)
			lazyEntry, lazyLocale, _ := lazy.GetWithLocale(t.Context(), locale, key)
			require.Equal(t, eagerLocale, lazyLocale, "locale %s/%s", locale, key)
			require.Equal(t, eagerEntry, lazyEntry, "entry %s/%s", locale, key)
			if lazyEntry == nil || !lazyEntry.HasPlurals {
				continue
			}
			sourceEntry, sourceLocale, _ := source.GetWithLocale(t.Context(), locale, key)
			for _, count := range counts {
				want := renderCount(t, sourceEntry, scope, count, sourceLocale)
				require.Equal(t, want, renderCount(t, eagerEntry, scope, count, eagerLocale), "count %d %s/%s", count, locale, key)
				require.Equal(t, want, renderCount(t, lazyEntry, scope, count, lazyLocale), "count %d %s/%s", count, locale, key)
			}
		}
	}

	for _, locale := range lazy.Locales() {
		assert.Equal(t, eager.GetEntriesForLocale(t.Context(), locale), lazy.GetEntriesForLocale(t.Context(), locale), "entries of %s", locale)
	}
}

func TestManifestStore_ConcurrentFirstLookupsShareOneEntry(t *testing.T) {
	t.Parallel()

	translations := differentialTranslations()
	_, _, lazy := differentialStores(t, translations)
	keys := differentialKeys(translations)
	scope := map[string]any{"user": map[string]any{"name": "Ada"}, "name": "Grace"}

	const workers = 16
	seen := make([]map[string]*i18n_domain.Entry, workers)
	var start sync.WaitGroup
	start.Add(1)
	var done sync.WaitGroup
	for worker := range workers {
		done.Go(func() {
			start.Wait()
			entries := make(map[string]*i18n_domain.Entry, len(keys))
			for offset := range keys {
				position := (offset + worker*len(keys)/workers) % len(keys)
				if worker%2 == 1 {
					position = len(keys) - 1 - position
				}
				key := keys[position]
				_, _ = lazy.ResolveMessage(t.Context(), key, "en-GB", scope, 0)
				if entry, found := lazy.Get(t.Context(), "en-GB", key); found {
					entries[key] = entry
				}
			}
			seen[worker] = entries
		})
	}
	start.Done()
	done.Wait()

	for worker := 1; worker < workers; worker++ {
		require.Len(t, seen[worker], len(seen[0]))
		for key, entry := range seen[0] {
			assert.Same(t, entry, seen[worker][key], "worker %d key %s", worker, key)
		}
	}
}

func TestManifestLocaleEntries_PoisonsAnEntryWhoseConversionPanics(t *testing.T) {
	t.Parallel()

	source := i18n_domain.NewStore("en-GB")
	source.AddTranslations(t.Context(), "en-GB", map[string]string{"bad": "Hello ${name}", "good": "Fine"})
	data, err := encodeStore(t.Context(), source, "en-GB")
	require.NoError(t, err)
	view, err := i18n_pwk.OpenI18nManifest(data, nil)
	require.NoError(t, err)
	localeView, found := view.FindLocales("en-GB")
	require.True(t, found)

	ctx, logOutput := captureLogs()
	entries := newManifestLocaleEntries(localeView)
	var conversions atomic.Int32
	entries.prepareEntry = func(_ context.Context, entry *i18n_domain.Entry) {
		conversions.Add(1)
		if entry.Template == "Hello ${name}" {
			panic("simulated conversion failure")
		}
	}

	for range 3 {
		entry, found := entries.Lookup(ctx, "bad")
		assert.False(t, found)
		assert.Nil(t, entry)
	}
	entry, found := entries.Lookup(ctx, "good")
	require.True(t, found)
	assert.Equal(t, "Fine", entry.Template)
	assert.Equal(t, int32(2), conversions.Load(), "a poisoned entry is not converted again")
	assert.Equal(t, 2, entries.Len())
	assert.Len(t, slices.Collect(maps.Keys(maps.Collect(entries.All(ctx)))), 1, "All skips the poisoned entry")
	logged := logOutput.String()
	assert.Equal(t, 1, strings.Count(logged, "simulated conversion failure"), "the panic is logged once")
	assert.Contains(t, logged, "level=WARN")
	assert.Contains(t, logged, "stack=")
}

func renderCount(t *testing.T, entry *i18n_domain.Entry, scope map[string]any, count int, locale string) string {
	t.Helper()
	buffer := i18n_domain.NewStrBuf(64)
	return i18n_domain.Render(context.Background(), entry, maps.Clone(scope), &count, locale, buffer) + fmt.Sprintf("#%d", count)
}
