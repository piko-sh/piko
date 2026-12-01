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

package i18n_domain

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// defaultResolveMessageBufCapacity is the default buffer capacity for message
	// resolution.
	defaultResolveMessageBufCapacity = 256
)

var (
	// resolveMessageBufPool is a package-level buffer pool for message resolution. This
	// avoids allocating a new StrBuf on every ResolveMessage call.
	resolveMessageBufPool = NewStrBufPool(defaultResolveMessageBufCapacity)
)

// Entry represents a single translation entry with pre-parsed template data.
type Entry struct {
	// Template is the raw message string with placeholders.
	Template string

	// Parts holds the parsed template parts for non-plural templates.
	Parts []TemplatePart

	// PluralForms holds the plural form strings split from the template.
	PluralForms []string

	// PluralFormsParts holds pre-parsed plural forms, indexed by form number.
	PluralFormsParts [][]TemplatePart

	// HasPlurals indicates whether this entry has plural forms.
	HasPlurals bool
}

// localeData holds all translations for a single locale.
type localeData struct {
	// entries maps keys to their translated entry values.
	entries map[string]*Entry

	// locale is the language code for translations.
	locale string
}

// Store holds translations for multiple locales with fallback support.
//
// Store methods support concurrent use when callers do not modify maps or entries
// retained by or returned from the store.
type Store struct {
	// snapshot holds the current immutable store state.
	snapshot atomic.Pointer[storeSnapshot]

	// writeMu serialises writers so no update is lost between copy and publish.
	writeMu sync.Mutex
}

// storeSnapshot holds one immutable state of a Store. Writers build and publish a new
// snapshot without changing a published one.
type storeSnapshot struct {
	// locales maps locale codes to their translation data.
	locales map[string]*localeData

	// fallbackChain maps each locale to its ordered list of fallback locales.
	fallbackChain map[string][]string

	// defaultLocale is the fallback locale used when a key is not found in the requested
	// locale.
	defaultLocale string
}

// NewStore creates a new translation store.
//
// Takes defaultLocale (string) which specifies the fallback locale for translations.
//
// Returns *Store which is an empty store ready to have locales added.
func NewStore(defaultLocale string) *Store {
	store := &Store{}
	store.snapshot.Store(&storeSnapshot{
		locales:       make(map[string]*localeData),
		fallbackChain: make(map[string][]string),
		defaultLocale: defaultLocale,
	})
	return store
}

// SetDefaultLocale sets the default locale for fallback.
//
// Takes locale (string) which specifies the locale code to use as fallback.
//
// Safe for concurrent use.
func (s *Store) SetDefaultLocale(locale string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	current := s.snapshot.Load()
	s.snapshot.Store(&storeSnapshot{
		locales:       current.locales,
		fallbackChain: current.fallbackChain,
		defaultLocale: locale,
	})
}

// AddLocale adds or updates translations for a locale.
//
// The store parses expressions before publishing the supplied map and entries. Callers
// must not modify either after the call.
//
// Takes locale (string) which is the locale identifier to add or update.
// Takes entries (map[string]*Entry) which contains the translation entries.
func (s *Store) AddLocale(ctx context.Context, locale string, entries map[string]*Entry) {
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		preparseExpressions(ctx, entry.Parts)
		for _, parts := range entry.PluralFormsParts {
			preparseExpressions(ctx, parts)
		}
	}
	s.addLocales(map[string]map[string]*Entry{locale: entries})
}

// AddTranslations adds raw translation strings for a locale, parsing them into entries. A
// template, or plural form, that cannot be parsed is kept as literal text and returned as
// a problem for the caller to report.
//
// Takes locale (string) which identifies the target locale.
// Takes translations (map[string]string) which provides the raw translation strings to
// parse.
//
// Returns []TemplateProblem which lists the templates that failed to parse, ordered by
// key and plural form, or nil when every template parsed.
func (s *Store) AddTranslations(ctx context.Context, locale string, translations map[string]string) []TemplateProblem {
	entries, problems := parseTranslations(ctx, locale, translations)
	s.addLocales(map[string]map[string]*Entry{locale: entries})
	return problems
}

// AddAllTranslations adds raw translation strings for every locale in translations,
// parsing them into entries. Templates that cannot be parsed are kept as literal text and
// returned as problems for the caller to report.
//
// Takes translations (Translations) which maps locale codes to key-value translation
// pairs.
//
// Returns []TemplateProblem which lists the templates that failed to parse, ordered by
// locale, key and plural form, or nil when every template parsed.
func (s *Store) AddAllTranslations(ctx context.Context, translations Translations) []TemplateProblem {
	locales := slices.Sorted(maps.Keys(translations))
	perLocale := make([][]TemplateProblem, 0, len(locales))
	entriesByLocale := make(map[string]map[string]*Entry, len(locales))
	for _, locale := range locales {
		entries, problems := parseTranslations(ctx, locale, translations[locale])
		entriesByLocale[locale] = entries
		perLocale = append(perLocale, problems)
	}
	s.addLocales(entriesByLocale)
	return slices.Concat(perLocale...)
}

// Get finds a translation entry by locale and key, following the fallback chain when
// needed.
//
// The returned entry is shared with the store and must not be modified.
//
// Takes locale (string) which specifies the preferred locale for the entry.
// Takes key (string) which identifies the translation to retrieve.
//
// Returns *Entry which is the found translation entry, or nil if not found.
// Returns bool which reports whether an entry was found.
func (s *Store) Get(locale, key string) (*Entry, bool) {
	entry, _, found := s.GetWithLocale(locale, key)
	return entry, found
}

// GetWithLocale finds a translation entry like Get and also reports which locale the
// entry was found under, so callers can apply that language's plural rules when the
// lookup fell back to another locale.
//
// The returned entry is shared with the store and must not be modified.
//
// Takes locale (string) which specifies the preferred locale for the entry.
// Takes key (string) which identifies the translation to retrieve.
//
// Returns *Entry which is the found translation entry, or nil if not found.
// Returns string which is the locale the entry was found under, or empty if not found.
// Returns bool which reports whether an entry was found.
func (s *Store) GetWithLocale(locale, key string) (*Entry, string, bool) {
	snapshot := s.snapshot.Load()

	if entry := snapshot.getFromLocale(locale, key); entry != nil {
		return entry, locale, true
	}

	for _, fallbackLocale := range snapshot.fallbackChain[locale] {
		if entry := snapshot.getFromLocale(fallbackLocale, key); entry != nil {
			return entry, fallbackLocale, true
		}
	}

	if locale != snapshot.defaultLocale {
		if entry := snapshot.getFromLocale(snapshot.defaultLocale, key); entry != nil {
			return entry, snapshot.defaultLocale, true
		}
	}

	return nil, "", false
}

// HasLocale returns true if the store has translations for the given locale.
//
// Takes locale (string) which specifies the locale code to check.
//
// Returns bool which reports whether translations exist for the locale.
func (s *Store) HasLocale(locale string) bool {
	_, ok := s.snapshot.Load().locales[locale]
	return ok
}

// Locales returns a list of all available locales.
//
// Returns []string which contains the locale identifiers.
func (s *Store) Locales() []string {
	snapshot := s.snapshot.Load()

	locales := make([]string, 0, len(snapshot.locales))
	for locale := range snapshot.locales {
		locales = append(locales, locale)
	}
	return locales
}

// GetEntriesForLocale finds all entries for a locale.
//
// The returned map and entries are shared with the store and must not be modified.
//
// Takes locale (string) which specifies the locale to retrieve entries for.
//
// Returns map[string]*Entry which contains all entries for the locale, or nil if the
// locale does not exist.
func (s *Store) GetEntriesForLocale(locale string) map[string]*Entry {
	data, ok := s.snapshot.Load().locales[locale]
	if !ok {
		return nil
	}
	return data.entries
}

// DefaultLocale returns the default locale.
//
// Returns string which is the configured default locale identifier.
func (s *Store) DefaultLocale() string {
	return s.snapshot.Load().defaultLocale
}

// ResolveMessage implements the MessageResolver interface for linked message resolution.
//
// The key is a dot-separated path like "common.greeting" which maps directly to
// translation keys.
//
// Takes key (string) which specifies the dot-separated path to the message.
// Takes locale (string) which identifies the target language.
// Takes scope (map[string]any) which provides variables for template rendering.
// Takes depth (int) which tracks recursion level for linked messages.
//
// Returns string which contains the resolved and rendered message.
// Returns bool which indicates whether the message was found and resolved.
func (s *Store) ResolveMessage(key, locale string, scope map[string]any, depth int) (string, bool) {
	if depth >= maxLinkedMessageDepth {
		return "", false
	}

	entry, found := s.Get(locale, key)
	if !found {
		return "", false
	}

	buffer := resolveMessageBufPool.Get()
	defer resolveMessageBufPool.Put(buffer)

	parts := entry.Parts
	if len(parts) == 0 {
		parts = renderTimeParts(entry.Template)
	}

	ctx := &renderContext{
		scope:    scope,
		resolver: s,
		locale:   locale,
		count:    nil,
		buffer:   buffer,
		depth:    depth,
	}

	result := renderTemplate(parts, ctx)
	return result, true
}

// addLocales publishes a new snapshot that adds or replaces the given locales.
//
// The locale maps of the current snapshot are copied once for the whole batch, so a batch
// costs one copy no matter how many locales it holds.
//
// Takes entriesByLocale (map[string]map[string]*Entry) which maps each locale to its
// translation entries.
//
// Safe for concurrent use. Serialised by writeMu.
func (s *Store) addLocales(entriesByLocale map[string]map[string]*Entry) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	current := s.snapshot.Load()
	next := &storeSnapshot{
		locales:       make(map[string]*localeData, len(current.locales)+len(entriesByLocale)),
		fallbackChain: make(map[string][]string, len(current.fallbackChain)+len(entriesByLocale)),
		defaultLocale: current.defaultLocale,
	}
	maps.Copy(next.locales, current.locales)
	maps.Copy(next.fallbackChain, current.fallbackChain)

	for locale, entries := range entriesByLocale {
		next.locales[locale] = &localeData{locale: locale, entries: entries}
		next.fallbackChain[locale] = buildFallbackChain(locale, current.defaultLocale)
	}
	s.snapshot.Store(next)
}

// getFromLocale retrieves an entry from a specific locale.
//
// Takes locale (string) which identifies the locale to search.
// Takes key (string) which specifies the entry key to look up.
//
// Returns *Entry which is the found entry, or nil if the locale or key does not exist.
func (s *storeSnapshot) getFromLocale(locale, key string) *Entry {
	data, ok := s.locales[locale]
	if !ok {
		return nil
	}
	return data.entries[key]
}

var (
	_ messageResolver = (*Store)(nil)
)

// parseTranslations parses the raw translation strings of one locale into entries.
//
// Takes locale (string) which is the locale the strings belong to.
// Takes translations (map[string]string) which maps keys to raw templates.
//
// Returns map[string]*Entry which maps keys to parsed entries.
// Returns []TemplateProblem which lists the parse problems ordered by key and form.
func parseTranslations(ctx context.Context, locale string, translations map[string]string) (map[string]*Entry, []TemplateProblem) {
	entries := make(map[string]*Entry, len(translations))
	var problems []TemplateProblem
	for key, template := range translations {
		entry, entryProblems := parseEntry(ctx, template)
		entries[key] = entry
		for _, problem := range entryProblems {
			problem.Locale = locale
			problem.Key = key
			problems = append(problems, problem)
		}
	}
	slices.SortFunc(problems, func(a, b TemplateProblem) int {
		return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.FormIndex, b.FormIndex))
	})
	return entries, problems
}

// parseEntry parses a template string into an Entry. A template or plural form that
// cannot be parsed is kept as literal text so it renders verbatim.
//
// Takes template (string) which is the translation template to parse.
//
// Returns *Entry which holds the parsed template parts and plural forms.
// Returns []TemplateProblem which lists the parse failures, with the locale and key left
// for the caller to fill in.
func parseEntry(ctx context.Context, template string) (*Entry, []TemplateProblem) {
	hasPlurals := HasPluralForms(template)

	entry := &Entry{
		Template:         template,
		Parts:            nil,
		PluralForms:      nil,
		PluralFormsParts: nil,
		HasPlurals:       hasPlurals,
	}

	if !hasPlurals {
		parts, messages := parseTemplateOrLiteral(template)
		entry.Parts = parts
		preparseExpressions(ctx, entry.Parts)
		if len(messages) == 0 {
			return entry, nil
		}
		problem := TemplateProblem{}
		problem.FormIndex = NoPluralForm
		problem.Messages = messages
		return entry, []TemplateProblem{problem}
	}

	entry.PluralForms = SplitPluralForms(template)
	formsParts, problems := ParsePluralForms(entry.PluralForms)
	entry.PluralFormsParts = formsParts
	for _, parts := range entry.PluralFormsParts {
		preparseExpressions(ctx, parts)
	}
	if len(entry.PluralFormsParts) > 0 {
		entry.Parts = entry.PluralFormsParts[0]
	}
	return entry, problems
}

// preparseExpressions parses all expression ASTs in the given parts at load time rather
// than at render time.
//
// Takes parts ([]TemplatePart) which contains the template parts to process.
func preparseExpressions(ctx context.Context, parts []TemplatePart) {
	for i := range parts {
		if parts[i].Kind == PartExpression && parts[i].Expression == nil {
			parts[i].Expression = getOrParseExpression(ctx, parts[i].ExprSource)
		}
	}
}

// buildFallbackChain creates a list of base language codes to try in order. For example,
// "en-GB" falls back to "en", then to the default locale.
//
// Takes locale (string) which is the main locale to build fallbacks for.
// Takes defaultLocale (string) which is the fallback when the main locale is not found.
//
// Returns []string which contains the base language codes to try in order.
func buildFallbackChain(locale, defaultLocale string) []string {
	var chain []string

	if baseLang, _, found := strings.Cut(locale, "-"); found && baseLang != locale {
		chain = append(chain, baseLang)
	}

	if defaultLocale != "" && defaultLocale != locale {
		if baseLang, _, found := strings.Cut(defaultLocale, "-"); found && baseLang != defaultLocale {
			chain = append(chain, baseLang)
		}
	}

	return chain
}
