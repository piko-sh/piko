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
	"iter"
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
	// entries finds the translated entry for each key.
	entries EntrySource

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
		PrepareEntry(ctx, entry)
	}
	s.addLocales(map[string]EntrySource{locale: mapEntrySource(entries)})
}

// AddLocaleSources publishes several locale sources in one snapshot and supports
// concurrent use.
//
// Each source must call PrepareEntry before sharing an entry and leave the entry
// unchanged afterward.
//
// Takes sources (map[string]EntrySource) which maps locale codes to their sources.
func (s *Store) AddLocaleSources(sources map[string]EntrySource) {
	s.addLocales(sources)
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
	s.addLocales(map[string]EntrySource{locale: mapEntrySource(entries)})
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
	entriesByLocale := make(map[string]EntrySource, len(locales))
	for _, locale := range locales {
		entries, problems := parseTranslations(ctx, locale, translations[locale])
		entriesByLocale[locale] = mapEntrySource(entries)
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
func (s *Store) Get(ctx context.Context, locale, key string) (*Entry, bool) {
	entry, _, found := s.GetWithLocale(ctx, locale, key)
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
func (s *Store) GetWithLocale(ctx context.Context, locale, key string) (*Entry, string, bool) {
	snapshot := s.snapshot.Load()

	if entry := snapshot.getFromLocale(ctx, locale, key); entry != nil {
		return entry, locale, true
	}

	for _, fallbackLocale := range snapshot.fallbackChain[locale] {
		if entry := snapshot.getFromLocale(ctx, fallbackLocale, key); entry != nil {
			return entry, fallbackLocale, true
		}
	}

	if locale != snapshot.defaultLocale {
		if entry := snapshot.getFromLocale(ctx, snapshot.defaultLocale, key); entry != nil {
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

// GetEntriesForLocale retrieves all translations for a locale.
//
// Map-backed sources return their original map. Other sources convert all remaining
// entries into a new map. Treat both the map and its entries as read-only.
//
// Takes locale (string) which specifies the locale to retrieve entries for.
//
// Returns map[string]*Entry which contains all entries for the locale, or nil if the
// locale does not exist.
func (s *Store) GetEntriesForLocale(ctx context.Context, locale string) map[string]*Entry {
	data, ok := s.snapshot.Load().locales[locale]
	if !ok {
		return nil
	}
	if entries, isMap := data.entries.(mapEntrySource); isMap {
		return entries
	}
	entries := maps.Collect(data.entries.All(ctx))
	return entries
}

// DefaultLocale returns the default locale.
//
// Returns string which is the configured default locale identifier.
func (s *Store) DefaultLocale() string {
	return s.snapshot.Load().defaultLocale
}

// ResolveMessage renders a translation and resolves its linked messages.
//
// Takes key (string) which specifies the dot-separated path to the message.
// Takes locale (string) which identifies the target language.
// Takes scope (map[string]any) which provides variables for template rendering.
// Takes depth (int) which tracks recursion level for linked messages.
//
// Returns string which contains the resolved and rendered message.
// Returns bool which indicates whether the message was found and resolved.
func (s *Store) ResolveMessage(ctx context.Context, key, locale string, scope map[string]any, depth int) (string, bool) {
	if depth >= maxLinkedMessageDepth {
		return "", false
	}

	entry, found := s.Get(ctx, locale, key)
	if !found {
		return "", false
	}

	buffer := resolveMessageBufPool.Get()
	defer resolveMessageBufPool.Put(buffer)

	parts := entry.Parts
	if len(parts) == 0 {
		parts = renderTimeParts(entry.Template)
	}

	state := &renderContext{
		scope:  scope,
		locale: locale,
		count:  nil,
		buffer: buffer,
		depth:  depth,
	}

	result := renderTemplate(parts, state, func(part *TemplatePart) {
		s.writeLinkedMessage(ctx, part, state)
	})
	return result, true
}

// writeLinkedMessage writes the rendered text of a linked message part, or the part's key
// with an @ prefix when the linked message cannot be found.
//
// Takes part (*TemplatePart) which holds the linked message key.
// Takes state (*renderContext) which provides the buffer, scope, locale and depth.
func (s *Store) writeLinkedMessage(ctx context.Context, part *TemplatePart, state *renderContext) {
	resolved, found := s.ResolveMessage(ctx, part.LinkedKey, state.locale, state.scope, state.depth+1)
	if !found {
		writeLinkedKey(part, state)
		return
	}
	state.buffer.WriteString(resolved)
}

// addLocales publishes one snapshot per batch.
//
// Takes entriesByLocale (map[string]EntrySource) which maps each locale to the source of
// its translation entries.
//
// Concurrency: The store serialises updates with writeMu.
func (s *Store) addLocales(entriesByLocale map[string]EntrySource) {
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
func (s *storeSnapshot) getFromLocale(ctx context.Context, locale, key string) *Entry {
	data, ok := s.locales[locale]
	if !ok {
		return nil
	}
	entry, found := data.entries.Lookup(ctx, key)
	if !found {
		return nil
	}
	return entry
}

// mapEntrySource serves prepared entries from a locale's translation map.
type mapEntrySource map[string]*Entry

// Lookup finds the entry for a key.
//
// Takes key (string) which is the translation key.
//
// Returns *Entry which is the entry, or nil when the key is absent.
// Returns bool which reports whether a non-nil entry was found.
func (m mapEntrySource) Lookup(_ context.Context, key string) (*Entry, bool) {
	entry := m[key]
	return entry, entry != nil
}

// Len returns the number of keys in the map.
//
// Returns int which is the key count.
func (m mapEntrySource) Len() int {
	return len(m)
}

// All yields every key and entry of the map, in no particular order.
//
// Returns iter.Seq2[string, *Entry] which yields each key with its entry.
func (m mapEntrySource) All(_ context.Context) iter.Seq2[string, *Entry] {
	return maps.All(m)
}

var (
	_ EntrySource = mapEntrySource(nil)
)

// PrepareEntry parses expressions in a translation and its plural forms in place.
//
// Call it before sharing the entry. A nil entry has no effect.
//
// Takes entry (*Entry) which holds the translation to prepare.
func PrepareEntry(ctx context.Context, entry *Entry) {
	if entry == nil {
		return
	}
	preparseExpressions(ctx, entry.Parts)
	for _, parts := range entry.PluralFormsParts {
		preparseExpressions(ctx, parts)
	}
}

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
