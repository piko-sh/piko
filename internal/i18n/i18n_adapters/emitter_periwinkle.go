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
	"cmp"
	"context"
	"fmt"
	"slices"

	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
)

// EncodeTranslations serialises raw translations to the binary i18n manifest. Templates
// that cannot be parsed are encoded as literal text and reported once as a warning.
//
// Takes translations (i18n_domain.Translations) which contains the translation entries
// keyed by locale.
// Takes defaultLocale (string) which specifies the fallback locale.
// Takes origin (string) which names the output in the template warning.
//
// Returns []byte which is the encoded Periwinkle frame.
// Returns error when the translations cannot be encoded or the manifest would exceed the
// limits readers apply.
func EncodeTranslations(ctx context.Context, translations i18n_domain.Translations, defaultLocale, origin string) ([]byte, error) {
	store := i18n_domain.NewStore(defaultLocale)
	i18n_domain.ReportTemplateProblems(ctx, origin, store.AddAllTranslations(ctx, translations))
	return encodeStore(ctx, store, defaultLocale)
}

// encodeStore encodes a checksummed translation manifest sorted by locale and key.
//
// The encoder parses plural forms that lack parsed parts. It stores each invalid form as
// literal text and logs a warning. The encoded frame is verified against the limits
// readers apply, so a manifest that could not be loaded is never written.
//
// Takes store (*i18n_domain.Store) which contains the translations to serialise.
// Takes defaultLocale (string) which specifies the fallback locale.
//
// Returns []byte which is the encoded Periwinkle frame.
// Returns error when a string is not valid UTF-8 or the frame exceeds the reader limits.
func encodeStore(ctx context.Context, store *i18n_domain.Store, defaultLocale string) ([]byte, error) {
	manifest, problems := buildManifest(ctx, store, defaultLocale)
	i18n_domain.ReportTemplateProblems(ctx, "i18n manifest", problems)
	i18nManifestDefault.Ensure()
	encoded, err := i18n_pwk.EncodeI18nManifest(
		nil,
		&manifest,
		wire.WithChecksum(true),
	)
	if err != nil {
		return nil, fmt.Errorf("encoding i18n manifest: %w", err)
	}
	return encoded, nil
}

// buildManifest converts the locale store into the generated manifest record.
//
// Takes store (*i18n_domain.Store) which contains the locale data to convert.
// Takes defaultLocale (string) which specifies the default locale identifier.
//
// Returns i18n_pwk.I18nManifest which holds every locale of the store, unsorted.
// Returns []i18n_domain.TemplateProblem which lists the plural forms that had to be
// parsed here and failed, sorted by locale, key and form.
func buildManifest(ctx context.Context, store *i18n_domain.Store, defaultLocale string) (i18n_pwk.I18nManifest, []i18n_domain.TemplateProblem) {
	locales := store.Locales()
	manifest := i18n_pwk.I18nManifest{DefaultLocale: defaultLocale, Locales: nil}
	if len(locales) == 0 {
		return manifest, nil
	}
	var problems []i18n_domain.TemplateProblem
	manifest.Locales = make([]i18n_pwk.LocaleData, len(locales))
	for index, locale := range locales {
		entries, localeProblems := buildEntries(store.GetEntriesForLocale(ctx, locale))
		manifest.Locales[index] = i18n_pwk.LocaleData{
			Locale:  locale,
			Entries: entries,
		}
		for problemIndex := range localeProblems {
			localeProblems[problemIndex].Locale = locale
		}
		problems = append(problems, localeProblems...)
	}
	slices.SortFunc(problems, compareTemplateProblems)
	return manifest, problems
}

// compareTemplateProblems orders problems by locale, key and plural form.
//
// Takes a (i18n_domain.TemplateProblem) which is the first problem.
// Takes b (i18n_domain.TemplateProblem) which is the second problem.
//
// Returns int which is negative, zero or positive as a sorts before, with or after b.
func compareTemplateProblems(a, b i18n_domain.TemplateProblem) int {
	return cmp.Or(cmp.Compare(a.Locale, b.Locale), cmp.Compare(a.Key, b.Key), cmp.Compare(a.FormIndex, b.FormIndex))
}

// buildEntries converts the translation entries of one locale into generated records.
//
// Takes entries (map[string]*i18n_domain.Entry) which maps keys to their entries.
//
// Returns []i18n_pwk.TranslationEntry which holds one record per non-nil entry, or nil
// when there are none.
// Returns []i18n_domain.TemplateProblem which lists the plural forms that had to be
// parsed here and failed, with the locale left for the caller to fill in.
func buildEntries(entries map[string]*i18n_domain.Entry) ([]i18n_pwk.TranslationEntry, []i18n_domain.TemplateProblem) {
	if len(entries) == 0 {
		return nil, nil
	}
	var problems []i18n_domain.TemplateProblem
	records := make([]i18n_pwk.TranslationEntry, 0, len(entries))
	for key, entry := range entries {
		if entry == nil {
			continue
		}
		parts, pluralForms, entryProblems := buildEntryParts(entry)
		for _, problem := range entryProblems {
			problem.Key = key
			problems = append(problems, problem)
		}
		records = append(records, i18n_pwk.TranslationEntry{
			Key:         key,
			Template:    entry.Template,
			Parts:       buildTemplateParts(parts),
			PluralForms: pluralForms,
		})
	}
	return records, problems
}

// buildEntryParts prepares an entry's template parts and plural forms for storage.
//
// Only plural entries store forms, because readers treat an entry with forms as a plural
// entry. Unparsed forms are parsed here, with literal text as the fallback. When the
// entry shares its first form's parts, readers reuse that form.
//
// Takes entry (*i18n_domain.Entry) which is the entry to convert.
//
// Returns []i18n_domain.TemplatePart which holds the entry parts to store.
// Returns []i18n_pwk.PluralForm which holds the plural form records, or nil for an entry
// without plural forms.
// Returns []i18n_domain.TemplateProblem which lists the forms that failed to parse here,
// with the locale and key left for the caller to fill in.
func buildEntryParts(entry *i18n_domain.Entry) ([]i18n_domain.TemplatePart, []i18n_pwk.PluralForm, []i18n_domain.TemplateProblem) {
	if !entry.HasPlurals || len(entry.PluralForms) == 0 {
		return entry.Parts, nil, nil
	}

	parts := entry.Parts
	formsParts := entry.PluralFormsParts
	var problems []i18n_domain.TemplateProblem
	if len(formsParts) != len(entry.PluralForms) {
		formsParts, problems = i18n_domain.ParsePluralForms(entry.PluralForms)
		firstFormFailed := slices.ContainsFunc(problems, func(problem i18n_domain.TemplateProblem) bool {
			return problem.FormIndex == 0
		})
		if !firstFormFailed {
			parts = formsParts[0]
		}
	}

	forms := make([]i18n_pwk.PluralForm, len(entry.PluralForms))
	for index, text := range entry.PluralForms {
		forms[index] = i18n_pwk.PluralForm{Text: text, Parts: buildTemplateParts(formsParts[index])}
	}
	if sameTemplateParts(parts, formsParts[0]) {
		parts = nil
	}
	return parts, forms, problems
}

// sameTemplateParts reports whether two lists of parts would be stored identically.
//
// Takes first ([]i18n_domain.TemplatePart) which is one list of parts.
// Takes second ([]i18n_domain.TemplatePart) which is the other list of parts.
//
// Returns bool which is true when both lists hold the same kinds and stored text.
func sameTemplateParts(first, second []i18n_domain.TemplatePart) bool {
	return slices.EqualFunc(first, second, func(a, b i18n_domain.TemplatePart) bool {
		return a.Kind == b.Kind && storedPartText(&a) == storedPartText(&b)
	})
}

// buildTemplateParts converts pre-parsed template parts into generated union values.
//
// Takes parts ([]i18n_domain.TemplatePart) which contains the template parts to convert.
//
// Returns []i18n_pwk.TemplatePart which holds the converted parts, or nil when parts is
// empty.
func buildTemplateParts(parts []i18n_domain.TemplatePart) []i18n_pwk.TemplatePart {
	if len(parts) == 0 {
		return nil
	}
	records := make([]i18n_pwk.TemplatePart, len(parts))
	for index := range parts {
		records[index] = buildTemplatePart(&parts[index])
	}
	return records
}

// buildTemplatePart converts one domain part into the matching union arm.
//
// Takes part (*i18n_domain.TemplatePart) which is the part to convert.
//
// Returns i18n_pwk.TemplatePart which holds only the text that matches the part's kind.
func buildTemplatePart(part *i18n_domain.TemplatePart) i18n_pwk.TemplatePart {
	switch part.Kind {
	case i18n_domain.PartExpression:
		return i18n_pwk.TemplatePartExpression{Value: part.ExprSource}
	case i18n_domain.PartLinkedMessage:
		return i18n_pwk.TemplatePartLinkedMessage{Value: part.LinkedKey}
	default:
		return i18n_pwk.TemplatePartLiteral{Value: part.Literal}
	}
}

// storedPartText returns the text a part stores for its kind.
//
// Takes part (*i18n_domain.TemplatePart) which is the part to read.
//
// Returns string which is the expression source, linked key or literal text.
func storedPartText(part *i18n_domain.TemplatePart) string {
	switch part.Kind {
	case i18n_domain.PartExpression:
		return part.ExprSource
	case i18n_domain.PartLinkedMessage:
		return part.LinkedKey
	default:
		return part.Literal
	}
}
