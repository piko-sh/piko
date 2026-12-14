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
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
)

type benchmarkFormat struct {
	encode        func(tb testing.TB, store *i18n_domain.Store) []byte
	load          func(tb testing.TB, data []byte) *i18n_domain.Store
	prepareLookup func(tb testing.TB, data []byte) func(locale, key string) bool
	name          string
}

var (
	benchmarkFormats = []benchmarkFormat{
		{
			name: "Periwinkle",
			encode: func(tb testing.TB, store *i18n_domain.Store) []byte {
				tb.Helper()
				encoded, err := encodeStore(context.Background(), store, "en-GB")
				require.NoError(tb, err)
				return encoded
			},
			load: benchmarkLoadStore,
			prepareLookup: func(tb testing.TB, data []byte) func(locale, key string) bool {
				tb.Helper()
				view, err := i18n_pwk.OpenI18nManifest(data, nil)
				require.NoError(tb, err)
				return func(locale, key string) bool {
					localeData, found := view.FindLocales(locale)
					if !found {
						return false
					}
					_, found = localeData.FindEntries(key)
					return found
				}
			},
		},
	}
)

type benchmarkCase struct {
	name    string
	locales int
	keys    int
}

var (
	benchmarkCases = []benchmarkCase{{"2x200", 2, 200}, {"6x1500", 6, 1500}, {"10x5000", 10, 5000}}
)

func benchmarkLoadStore(tb testing.TB, data []byte) *i18n_domain.Store {
	tb.Helper()
	view, err := i18n_pwk.OpenI18nManifest(data, nil)
	require.NoError(tb, err)
	return newManifestStore(&view)
}

func benchmarkKey(keyIndex int) string {
	return fmt.Sprintf("%s.%s_%d",
		[]string{"nav", "cart", "checkout", "account", "product", "blog", "footer", "errors"}[keyIndex%8],
		[]string{"title", "label", "hint", "body"}[keyIndex%4], keyIndex)
}

func benchmarkLocales(testCase benchmarkCase) []string {
	return slices.Sorted(maps.Keys(syntheticTranslations(testCase.locales, 1)))
}

func benchmarkStore(testCase benchmarkCase) *i18n_domain.Store {
	store := i18n_domain.NewStore("en-GB")
	store.AddAllTranslations(context.Background(), syntheticTranslations(testCase.locales, testCase.keys))
	return store
}

func BenchmarkI18nEncode(b *testing.B) {
	for _, testCase := range benchmarkCases {
		store := benchmarkStore(testCase)
		for _, format := range benchmarkFormats {
			b.Run(testCase.name+"/format="+format.name, func(b *testing.B) {
				b.ReportAllocs()
				var size int
				for b.Loop() {
					size = len(format.encode(b, store))
				}
				b.ReportMetric(float64(size), "file-B")
			})
		}
	}
}

func BenchmarkI18nLoad(b *testing.B) {
	for _, testCase := range benchmarkCases {
		store := benchmarkStore(testCase)
		for _, format := range benchmarkFormats {
			data := format.encode(b, store)
			b.Run(testCase.name+"/format="+format.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					_ = format.load(b, data)
				}
				pwkframetest.ReportRetainedHeap(b, func() any {
					copied := append([]byte(nil), data...)
					return format.load(b, copied)
				})
			})
		}
	}
}

func BenchmarkI18nLookup(b *testing.B) {
	for _, testCase := range benchmarkCases {
		store := benchmarkStore(testCase)
		lookupIndex := testCase.keys - 11
		key := benchmarkKey(lookupIndex)
		for _, format := range benchmarkFormats {
			lookup := format.prepareLookup(b, format.encode(b, store))
			b.Run(testCase.name+"/format="+format.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if !lookup("en-GB", key) {
						b.Fatal("missing key")
					}
				}
			})
		}
	}
}

func BenchmarkI18nFirstHit(b *testing.B) {
	for _, testCase := range benchmarkCases {
		data := benchmarkEncode(b, testCase)
		key := benchmarkKey(testCase.keys - 15)
		scope := map[string]any{"user": map[string]any{"name": "Ada"}, "date": "today"}
		b.Run(testCase.name+"/first_resolve", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				store := benchmarkLoadStore(b, data)
				b.StartTimer()
				if _, found := store.ResolveMessage(b.Context(), key, "en-GB", scope, 0); !found {
					b.Fatal("missing key")
				}
			}
		})
		b.Run(testCase.name+"/load_and_first_resolve", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				store := benchmarkLoadStore(b, data)
				if _, found := store.ResolveMessage(b.Context(), key, "en-GB", scope, 0); !found {
					b.Fatal("missing key")
				}
			}
		})
	}
}

func BenchmarkI18nStoreGet(b *testing.B) {
	for _, testCase := range benchmarkCases {
		store := benchmarkLoadStore(b, benchmarkEncode(b, testCase))
		locales := benchmarkLocales(testCase)
		type lookup struct{ locale, key string }
		lookups := make([]lookup, 0, 64)
		for index := range 64 {
			lookups = append(lookups, lookup{locale: locales[index%len(locales)], key: benchmarkKey((index * 37) % testCase.keys)})
		}
		for _, item := range lookups {
			if _, found := store.Get(b.Context(), item.locale, item.key); !found {
				b.Fatal("missing key")
			}
		}
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			index := 0
			for b.Loop() {
				item := lookups[index%len(lookups)]
				if _, found := store.Get(b.Context(), item.locale, item.key); !found {
					b.Fatal("missing key")
				}
				index++
			}
		})
	}
}

func BenchmarkI18nStoreResolve(b *testing.B) {
	for _, testCase := range benchmarkCases {
		store := benchmarkLoadStore(b, benchmarkEncode(b, testCase))
		scope := map[string]any{"user": map[string]any{"name": "Ada"}, "date": "today", "size": 3, "n": 4}
		keys := []string{benchmarkKey(testCase.keys - 15), benchmarkKey(testCase.keys - 18), benchmarkKey(testCase.keys - 9)}
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			index := 0
			for b.Loop() {
				if _, found := store.ResolveMessage(b.Context(), keys[index%len(keys)], "fr-FR", scope, 0); !found {
					b.Fatal("missing key")
				}
				index++
			}
		})
	}
}

func BenchmarkI18nIterateAll(b *testing.B) {
	for _, testCase := range benchmarkCases {
		data := benchmarkEncode(b, testCase)
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				store := benchmarkLoadStore(b, data)
				b.StartTimer()
				if benchmarkReadAll(b.Context(), store) != testCase.locales*testCase.keys {
					b.Fatal("entry count mismatch")
				}
			}
			pwkframetest.ReportRetainedHeap(b, func() any {
				store := benchmarkLoadStore(b, append([]byte(nil), data...))
				benchmarkReadAll(b.Context(), store)
				return store
			})
		})
	}
}

func benchmarkReadAll(ctx context.Context, store *i18n_domain.Store) int {
	count := 0
	for _, locale := range store.Locales() {
		for _, entry := range store.GetEntriesForLocale(ctx, locale) {
			if entry != nil {
				count++
			}
		}
	}
	return count
}

func benchmarkEncode(tb testing.TB, testCase benchmarkCase) []byte {
	tb.Helper()
	encoded, err := encodeStore(context.Background(), benchmarkStore(testCase), "en-GB")
	require.NoError(tb, err)
	return encoded
}
