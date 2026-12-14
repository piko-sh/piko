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
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

func TestManifest_PluralFormParseFailuresAreReportedAtBuild(t *testing.T) {
	t.Parallel()

	storedParts := []i18n_domain.TemplatePart{{Kind: i18n_domain.PartLiteral, Literal: "stored"}}

	testCases := []struct {
		name          string
		wantPartsText string
		wantWarning   string
		pluralForms   []string
		wantFormKinds [][]i18n_domain.PartKind
	}{
		{
			name:          "a failing first form keeps the stored parts and renders literally",
			pluralForms:   []string{"one ${broken", "${count} items"},
			wantPartsText: "stored",
			wantFormKinds: [][]i18n_domain.PartKind{
				{i18n_domain.PartLiteral},
				{i18n_domain.PartExpression, i18n_domain.PartLiteral},
			},
			wantWarning: "en-GB:items[0]: Unterminated expression",
		},
		{
			name:          "a failing later form renders literally and the first form becomes the entry parts",
			pluralForms:   []string{"one item", "${count"},
			wantPartsText: "one item",
			wantFormKinds: [][]i18n_domain.PartKind{
				{i18n_domain.PartLiteral},
				{i18n_domain.PartLiteral},
			},
			wantWarning: "en-GB:items[1]: Unterminated expression",
		},
		{
			name:          "forms that all parse replace the stored parts without a warning",
			pluralForms:   []string{"one item", "many items"},
			wantPartsText: "one item",
			wantFormKinds: [][]i18n_domain.PartKind{
				{i18n_domain.PartLiteral},
				{i18n_domain.PartLiteral},
			},
			wantWarning: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
			require.NoError(t, err)
			defer func() { _ = sandbox.Close() }()

			store := i18n_domain.NewStore("en-GB")
			store.AddLocale(t.Context(), "en-GB", map[string]*i18n_domain.Entry{
				"items": {
					Template:         "unused",
					Parts:            storedParts,
					PluralForms:      tc.pluralForms,
					PluralFormsParts: nil,
					HasPlurals:       true,
				},
			})
			buildContext, buildLogOutput := captureLogs()
			require.NoError(t, newTestEmitter(sandbox).Emit(buildContext, store, "en-GB", "i18n.bin"))

			loadContext, loadLogOutput := captureLogs()

			loadedStore, err := newManifestProvider(sandbox, "i18n.bin", ManifestMaxBytes).load(loadContext)
			require.NoError(t, err)

			entry, found := loadedStore.Get(t.Context(), "en-GB", "items")
			require.True(t, found)
			require.Len(t, entry.Parts, 1)
			assert.Equal(t, tc.wantPartsText, entry.Parts[0].Literal)
			require.Len(t, entry.PluralFormsParts, len(tc.wantFormKinds))
			for index, wantKinds := range tc.wantFormKinds {
				assert.Equal(t, wantKinds, partKinds(entry.PluralFormsParts[index]), "plural form %d", index)
			}
			for index, form := range tc.pluralForms {
				if strings.Contains(tc.wantWarning, fmt.Sprintf("[%d]", index)) {
					assert.Equal(t, form, entry.PluralFormsParts[index][0].Literal, "a failing form renders its own text")
				}
			}

			assert.NotContains(t, loadLogOutput.String(), "could not be parsed", "problems are reported when the manifest is built, not when it loads")
			if tc.wantWarning == "" {
				assert.NotContains(t, buildLogOutput.String(), "could not be parsed")
				return
			}
			assert.Contains(t, buildLogOutput.String(), "could not be parsed")
			assert.Contains(t, buildLogOutput.String(), tc.wantWarning)
		})
	}
}

func captureLogs() (context.Context, *bytes.Buffer) {
	logOutput := new(bytes.Buffer)
	ctx := logger_domain.WithLogger(context.Background(),
		logger_domain.New(slog.New(slog.NewTextHandler(logOutput, nil)), "i18n-test"))
	return ctx, logOutput
}

func partKinds(parts []i18n_domain.TemplatePart) []i18n_domain.PartKind {
	kinds := make([]i18n_domain.PartKind, 0, len(parts))
	for _, part := range parts {
		kinds = append(kinds, part.Kind)
	}
	return kinds
}

func TestManifestProvider_Load_ParsesEveryExpressionBeforeRendering(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		template    string
		parts       func(entry *i18n_domain.Entry) [][]i18n_domain.TemplatePart
		wantSources []string
	}{
		{
			name:     "the parts of a plain entry",
			template: "Hello, ${name}! You have ${count} messages.",
			parts: func(entry *i18n_domain.Entry) [][]i18n_domain.TemplatePart {
				return [][]i18n_domain.TemplatePart{entry.Parts}
			},
			wantSources: []string{"name", "count"},
		},
		{
			name:        "every plural form of a plural entry",
			template:    "one ${thing}|${count} ${things}",
			parts:       func(entry *i18n_domain.Entry) [][]i18n_domain.TemplatePart { return entry.PluralFormsParts },
			wantSources: []string{"thing", "count", "things"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
			require.NoError(t, err)
			defer func() { _ = sandbox.Close() }()

			store := i18n_domain.NewStore("en-GB")
			store.AddTranslations(t.Context(), "en-GB", map[string]string{"key": tc.template})
			require.NoError(t, newTestEmitter(sandbox).Emit(t.Context(), store, "en-GB", "i18n.bin"))

			loadedStore, err := newManifestProvider(sandbox, "i18n.bin", ManifestMaxBytes).load(t.Context())
			require.NoError(t, err)

			entry, found := loadedStore.Get(t.Context(), "en-GB", "key")
			require.True(t, found)
			var sources []string
			for _, parts := range tc.parts(entry) {
				for _, part := range parts {
					if part.Kind != i18n_domain.PartExpression {
						continue
					}
					sources = append(sources, part.ExprSource)
					assert.NotNil(t, part.Expression, "expression %q is parsed when the manifest loads", part.ExprSource)
				}
			}
			assert.Equal(t, tc.wantSources, sources)
		})
	}
}

func loadManifestBytes(t *testing.T, data []byte) (*i18n_domain.Store, error) {
	t.Helper()
	sandbox := safedisk.NewMockSandbox("/dist", safedisk.ModeReadOnly)
	sandbox.AddFile("i18n.bin", data)
	return newManifestProvider(sandbox, "i18n.bin", ManifestMaxBytes).load(t.Context())
}

func TestManifestProvider_Load_ClassifiesBadManifests(t *testing.T) {
	t.Parallel()

	store := i18n_domain.NewStore("en-GB")
	store.AddAllTranslations(t.Context(), syntheticTranslations(2, 40))
	valid, err := encodeStore(t.Context(), store, "en-GB")
	require.NoError(t, err)

	manifest, _ := buildManifest(t.Context(), store, "en-GB")
	otherSchema, err := i18n_pwk.EncodeI18nManifest(nil, &manifest, wire.WithChecksum(true), wire.WithFingerprintSalt([]byte("other")))
	require.NoError(t, err)

	flatBuffersEra := append(bytes.Repeat([]byte{0xab}, 32), bytes.Repeat([]byte{0x10, 0x00, 0x00, 0x00}, 16)...)

	corrupt := bytes.Clone(valid)
	corrupt[len(corrupt)-1] ^= 0xff

	testCases := []struct {
		want error
		name string
		data []byte
	}{
		{name: "other schema", data: otherSchema, want: errI18nSchemaVersionMismatch},
		{name: "flatbuffers era", data: flatBuffersEra, want: errI18nSchemaVersionMismatch},
		{name: "truncated", data: valid[:len(valid)/2], want: errI18nManifestTruncated},
		{name: "shorter than a header", data: valid[:10], want: errI18nManifestTruncated},
		{name: "corrupt", data: corrupt, want: errI18nManifestCorrupt},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := loadManifestBytes(t, testCase.data)
			require.ErrorIs(t, err, testCase.want)
		})
	}
}

func TestManifestProvider_Load_ByteFlipSweepNeverPanics(t *testing.T) {
	t.Parallel()

	store := i18n_domain.NewStore("en-GB")
	store.AddAllTranslations(t.Context(), syntheticTranslations(2, 20))
	valid, err := encodeStore(t.Context(), store, "en-GB")
	require.NoError(t, err)

	for index := range valid {
		flipped := bytes.Clone(valid)
		flipped[index] ^= 0x5a
		assert.NotPanics(t, func() {
			store, err := loadManifestBytes(t, flipped)
			if err != nil {
				return
			}
			for _, locale := range store.Locales() {
				_ = store.GetEntriesForLocale(t.Context(), locale)
			}
		}, "flipping byte %d", index)
	}
}

func TestManifestProvider_Load_StopsWhenContextIsCancelled(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/dist", safedisk.ModeReadOnly)
	sandbox.AddFile("i18n.bin", []byte("unused"))
	cause := errors.New("shutting down")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	store, err := newManifestProvider(sandbox, "i18n.bin", ManifestMaxBytes).load(ctx)
	require.ErrorIs(t, err, cause)
	assert.Nil(t, store)
}

func TestEncodeStore_RejectsInvalidUTF8(t *testing.T) {
	t.Parallel()

	store := i18n_domain.NewStore("en-GB")
	store.AddTranslations(t.Context(), "en-GB", map[string]string{
		"bad": "hello \xff world",
	})

	encoded, err := encodeStore(t.Context(), store, "en-GB")
	require.Error(t, err)
	assert.Nil(t, encoded)
}

func FuzzOpenI18nManifest(f *testing.F) {
	store := i18n_domain.NewStore("en-GB")
	store.AddAllTranslations(context.Background(), syntheticTranslations(2, 10))
	valid, err := encodeStore(context.Background(), store, "en-GB")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(valid)
	f.Add([]byte{})
	f.Add([]byte("not a periwinkle manifest"))

	f.Fuzz(func(t *testing.T, data []byte) {
		view, openErr := i18n_pwk.OpenI18nManifest(data, nil)
		if openErr != nil {
			return
		}
		loaded := newManifestStore(&view)
		for _, locale := range loaded.Locales() {
			_ = loaded.GetEntriesForLocale(t.Context(), locale)
		}
	})
}
