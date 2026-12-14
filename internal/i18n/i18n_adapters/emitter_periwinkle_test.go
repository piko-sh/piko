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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
)

func TestEncodeStoreRejectsManifestsReadersWouldRefuse(t *testing.T) {
	t.Cleanup(i18nManifestDefault.Reset)

	store := i18n_domain.NewStore("en")
	store.AddTranslations(t.Context(), "en", map[string]string{"long": strings.Repeat("x", 4096)})

	encoded, err := encodeStore(t.Context(), store, "en")
	require.NoError(t, err)
	assert.Greater(t, len(encoded), 1024)

	ConfigureFrameLimits(FrameLimits{MaxManifestBytes: 1024})
	_, err = encodeStore(t.Context(), store, "en")
	require.ErrorIs(t, err, wire.ErrLimitExceeded)
	_, err = i18n_pwk.OpenI18nManifest(encoded, nil)
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "readers apply the same limit")
}

func TestBuildManifestSortsTemplateProblems(t *testing.T) {
	t.Parallel()

	store := i18n_domain.NewStore("en")
	for _, locale := range []string{"fr", "en"} {
		store.AddLocale(t.Context(), locale, map[string]*i18n_domain.Entry{
			"b": {Template: "x|${broken", PluralForms: []string{"x", "${broken"}, HasPlurals: true},
			"a": {Template: "${broken|y", PluralForms: []string{"${broken", "y"}, HasPlurals: true},
		})
	}

	_, problems := buildManifest(t.Context(), store, "en")

	require.Len(t, problems, 4)
	got := make([]string, 0, len(problems))
	for _, problem := range problems {
		got = append(got, problem.Locale+":"+problem.Key)
	}
	assert.Equal(t, []string{"en:a", "en:b", "fr:a", "fr:b"}, got)
}

func TestBuildEntryPartsStoresFormsOnlyForPluralEntries(t *testing.T) {
	t.Parallel()

	parts := []i18n_domain.TemplatePart{{Kind: i18n_domain.PartLiteral, Literal: "a|b"}}
	stored, forms, problems := buildEntryParts(&i18n_domain.Entry{
		Template:    "a|b",
		Parts:       parts,
		PluralForms: []string{"a", "b"},
		HasPlurals:  false,
	})

	assert.Equal(t, parts, stored)
	assert.Nil(t, forms, "readers treat an entry with forms as plural")
	assert.Empty(t, problems)
}

func TestBuildTemplatePartsStoresOnlyTheTextForTheKind(t *testing.T) {
	t.Parallel()

	got := buildTemplateParts([]i18n_domain.TemplatePart{
		{Kind: i18n_domain.PartLiteral, Literal: "Hello ", ExprSource: "ignored"},
		{Kind: i18n_domain.PartExpression, ExprSource: "name", Literal: "ignored"},
		{Kind: i18n_domain.PartLinkedMessage, LinkedKey: "common.bye", Literal: "ignored"},
	})

	assert.Equal(t, []i18n_pwk.TemplatePart{
		i18n_pwk.TemplatePartLiteral{Value: "Hello "},
		i18n_pwk.TemplatePartExpression{Value: "name"},
		i18n_pwk.TemplatePartLinkedMessage{Value: "common.bye"},
	}, got)
	assert.Nil(t, buildTemplateParts(nil))
}

func TestSameTemplatePartsIgnoresTextOutsideTheKind(t *testing.T) {
	t.Parallel()

	first := []i18n_domain.TemplatePart{{Kind: i18n_domain.PartExpression, ExprSource: "n", Literal: "a"}}
	second := []i18n_domain.TemplatePart{{Kind: i18n_domain.PartExpression, ExprSource: "n", Literal: "b"}}
	third := []i18n_domain.TemplatePart{{Kind: i18n_domain.PartLinkedMessage, LinkedKey: "n"}}

	assert.True(t, sameTemplateParts(first, second))
	assert.False(t, sameTemplateParts(first, third))
}
