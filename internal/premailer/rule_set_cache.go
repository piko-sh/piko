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

package premailer

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/boundedmemo"
)

const (
	// DefaultRuleSetCacheMaxEntries is the default limit on how many rule sets a
	// RuleSetCache holds.
	DefaultRuleSetCacheMaxEntries = 10000

	// DefaultRuleSetCacheMaxBytes is the default limit on the total estimated size of cached
	// rule sets held by a RuleSetCache.
	DefaultRuleSetCacheMaxBytes = 256 << 20

	// DefaultRuleSetCacheMaxEntryBytes is the default size of the largest CSS text that is
	// cached. Larger sheets are still processed, but the result is not kept.
	DefaultRuleSetCacheMaxEntryBytes = 16 << 20

	// ruleSetStyleRuleOverheadBytes approximates the per-rule struct and map header cost.
	ruleSetStyleRuleOverheadBytes = 64

	// ruleSetPseudoRuleOverheadBytes approximates the per-pseudo-rule struct and map cost.
	ruleSetPseudoRuleOverheadBytes = 80

	// ruleSetPropertyOverheadBytes approximates the per-entry cost in a property map.
	ruleSetPropertyOverheadBytes = 48

	// ruleSetDiagnosticOverheadBytes approximates the per-diagnostic struct overhead.
	ruleSetDiagnosticOverheadBytes = 96

	// themeEntryLengthOverhead reserves room for the two length prefixes and colons of one
	// theme key-value pair when growing the options cache key builder.
	themeEntryLengthOverhead = 8

	// intFormatBufferSize fits a decimal int64 length prefix on the stack.
	intFormatBufferSize = 20

	// decimalRadix is the base used when encoding byte lengths in options cache keys.
	decimalRadix = 10

	// optionsFlagExpandShorthands masks the ExpandShorthands bit in the options cache key.
	optionsFlagExpandShorthands = 1 << 3

	// optionsFlagKeepBangImportant masks the KeepBangImportant bit in the options cache key.
	optionsFlagKeepBangImportant = 1 << 2

	// optionsFlagResolvePseudoElements masks the ResolvePseudoElements bit in the options
	// cache key.
	optionsFlagResolvePseudoElements = 1 << 1

	// optionsFlagSkipEmailValidation masks the SkipEmailValidation bit in the options cache
	// key.
	optionsFlagSkipEmailValidation = 1 << 0
)

var (
	// noThemeOptionsCacheKeys stores the cache key for each flag combination with an empty
	// theme.
	noThemeOptionsCacheKeys = [16]string{
		0b0000: "es=false;kb=false;rp=false;sv=false;theme=",
		0b0001: "es=false;kb=false;rp=false;sv=true;theme=",
		0b0010: "es=false;kb=false;rp=true;sv=false;theme=",
		0b0011: "es=false;kb=false;rp=true;sv=true;theme=",
		0b0100: "es=false;kb=true;rp=false;sv=false;theme=",
		0b0101: "es=false;kb=true;rp=false;sv=true;theme=",
		0b0110: "es=false;kb=true;rp=true;sv=false;theme=",
		0b0111: "es=false;kb=true;rp=true;sv=true;theme=",
		0b1000: "es=true;kb=false;rp=false;sv=false;theme=",
		0b1001: "es=true;kb=false;rp=false;sv=true;theme=",
		0b1010: "es=true;kb=false;rp=true;sv=false;theme=",
		0b1011: "es=true;kb=false;rp=true;sv=true;theme=",
		0b1100: "es=true;kb=true;rp=false;sv=false;theme=",
		0b1101: "es=true;kb=true;rp=false;sv=true;theme=",
		0b1110: "es=true;kb=true;rp=true;sv=false;theme=",
		0b1111: "es=true;kb=true;rp=true;sv=true;theme=",
	}
)

// RuleSetCacheLimits bounds the memory a RuleSetCache may hold.
type RuleSetCacheLimits struct {
	// MaxEntries is the largest number of rule sets held. Zero or less disables the cache.
	MaxEntries int

	// MaxBytes is the largest total estimated size, in bytes, of cached rule sets held. Zero
	// or less disables the cache.
	MaxBytes int64

	// MaxEntryBytes is the largest CSS text, in bytes, that is cached. Zero or less means no
	// per-entry limit beyond MaxBytes.
	MaxEntryBytes int
}

// RuleSetCache reuses processed CSS across email renders.
//
// The cache supports concurrent reads and updates. It evicts the least recently used
// entries to stay within the entry count and estimated byte limits.
type RuleSetCache struct {
	// memo holds the cached rule sets, or nil when the limits disable the cache. Clear swaps
	// in a fresh memo.
	memo atomic.Pointer[ruleSetMemo]

	// limits bounds the cache.
	limits RuleSetCacheLimits
}

// cachedRuleSet is the fixed, fully resolved output of ProcessCSS for one input. It is
// shared, read-only, by all requests and goroutines.
//
// It holds no css_ast.Rule or css_ast.AST. The leftover rules are printed to text, both
// as written and with !important forced, when the entry is built. This means the
// per-request !important change can never alter a shared entry, and the parsed AST and
// its symbol table can be freed. The inlineable and pseudo-element rules are safe to
// share because callers only read rule.properties.
type cachedRuleSet struct {
	// leftoverCSSPlain is the printed leftover CSS (media queries and so on) with
	// declarations as written.
	leftoverCSSPlain string

	// leftoverCSSImportant is the same leftover CSS with every declaration marked
	// !important. It is used when Options.MakeLeftoverImportant is set.
	leftoverCSSImportant string

	// inlineableRules are the rules, sorted by cascade order, that become inline styles.
	inlineableRules []styleRule

	// pseudoElementRules are the ::before and ::after rules. They are only filled when
	// Options.ResolvePseudoElements is set.
	pseudoElementRules []pseudoElementRule

	// parseDiagnostics are the CSS parse diagnostics from the first build. They are replayed
	// on cache hits, where the parser does not run again.
	parseDiagnostics []*ast_domain.Diagnostic

	// processDiagnostics are the diagnostics that ProcessCSS reported for this input.
	processDiagnostics []*ast_domain.Diagnostic

	// validationDiagnostics are the email compatibility diagnostics. They are only filled
	// when Options.SkipEmailValidation is not set.
	validationDiagnostics []*ast_domain.Diagnostic
}

// ruleSetMemo is the bounded memo backing a RuleSetCache.
type ruleSetMemo = boundedmemo.Memo[ruleSetCacheKey, *cachedRuleSet]

// ruleSetCacheKey is the full key. The whole key is compared on every lookup, so two
// inputs can never share an entry.
type ruleSetCacheKey struct {
	// css is the exact combined CSS text given to ProcessCSS.
	css string

	// options is the encoded form of the options that change the output (see
	// optionsCacheKey).
	options string

	// sourcePath is part of the key so that cached diagnostics name the right source.
	sourcePath string

	// hasSourcePath records whether the tree had a source path. Without a path, the
	// processing and the parse diagnostics use different default names, so a tree with no
	// path must not share an entry with a tree whose path equals one of them.
	hasSourcePath bool
}

var (
	// sharedRuleSetCache returns the cache used when Options.RuleSetCache is nil. The key
	// holds the CSS, the options that change the output (including the theme) and the source
	// path, so one shared cache is correct.
	sharedRuleSetCache = sync.OnceValue(func() *RuleSetCache {
		return NewRuleSetCache(DefaultRuleSetCacheLimits())
	})
)

// NewRuleSetCache creates an empty cache with the given limits.
//
// Takes limits (RuleSetCacheLimits) which bounds the cache. A MaxEntries or MaxBytes of
// zero or less returns a cache that never stores anything.
//
// Returns *RuleSetCache which is ready to use.
func NewRuleSetCache(limits RuleSetCacheLimits) *RuleSetCache {
	cache := &RuleSetCache{memo: atomic.Pointer[ruleSetMemo]{}, limits: limits}
	cache.memo.Store(cache.newMemo())
	return cache
}

// Len returns the number of cached rule sets.
//
// Returns int which is the entry count.
func (c *RuleSetCache) Len() int {
	memo := c.memo.Load()
	if memo == nil {
		return 0
	}
	return memo.Stats().Entries
}

// Clear atomically replaces the cache with an empty one.
func (c *RuleSetCache) Clear() {
	c.memo.Store(c.newMemo())
}

// residentBytes returns the estimated bytes held by the cached rule sets.
//
// Returns int64 which is the measured resident size.
func (c *RuleSetCache) residentBytes() int64 {
	memo := c.memo.Load()
	if memo == nil {
		return 0
	}
	return memo.Stats().Bytes
}

// get returns the cached entry whose full key matches, or nil on a miss.
//
// Takes key (ruleSetCacheKey) which is the key to look up.
//
// Returns *cachedRuleSet which is the matching entry, or nil on a miss.
func (c *RuleSetCache) get(key ruleSetCacheKey) *cachedRuleSet {
	memo := c.memo.Load()
	if memo == nil {
		return nil
	}
	cached, found := memo.Get(key)
	if !found {
		return nil
	}
	return cached
}

// put reuses or stores a processed rule set.
//
// If two callers miss the same key, either can replace the entry the other stores.
//
// Takes key (ruleSetCacheKey) which is the key the entry was built from.
// Takes cached (*cachedRuleSet) which is the entry to store.
//
// Returns *cachedRuleSet which is the cached entry, or the supplied rule set when it
// cannot be cached.
func (c *RuleSetCache) put(key ruleSetCacheKey, cached *cachedRuleSet) *cachedRuleSet {
	memo := c.memo.Load()
	if memo == nil || !c.admits(key) {
		return cached
	}
	if existing, found := memo.Get(key); found {
		return existing
	}
	_ = memo.Put(key, cached)
	return cached
}

// admits reports whether the CSS text of key is small enough to be cached.
//
// Takes key (ruleSetCacheKey) which is the entry's key.
//
// Returns bool which is true when the entry may be stored.
func (c *RuleSetCache) admits(key ruleSetCacheKey) bool {
	return c.limits.MaxEntryBytes <= 0 || len(key.css) <= c.limits.MaxEntryBytes
}

// newMemo builds an empty memo bounded by the cache limits.
//
// Returns *ruleSetMemo which is nil when the limits disable the cache.
func (c *RuleSetCache) newMemo() *ruleSetMemo {
	if c.limits.MaxEntries <= 0 || c.limits.MaxBytes <= 0 {
		return nil
	}
	return boundedmemo.New(
		boundedmemo.WithMaxEntries[ruleSetCacheKey, *cachedRuleSet](c.limits.MaxEntries),
		boundedmemo.WithMaxBytes(c.limits.MaxBytes, ruleSetCacheKey.size),
	)
}

// size returns the estimated number of bytes the key and the given entry hold, including
// inlineable rules, pseudo-element rules, and diagnostics.
//
// Takes cached (*cachedRuleSet) which is the entry to measure.
//
// Returns int64 which is the approximate size in bytes.
func (k ruleSetCacheKey) size(cached *cachedRuleSet) int64 {
	total := int64(len(k.css) + len(k.options) + len(k.sourcePath))
	if cached == nil {
		return total
	}
	total += int64(len(cached.leftoverCSSPlain) + len(cached.leftoverCSSImportant))
	for _, rule := range cached.inlineableRules {
		total += ruleSetStyleRuleOverheadBytes + int64(len(rule.selector))
		total += propertiesByteSize(rule.properties)
	}
	for _, rule := range cached.pseudoElementRules {
		total += ruleSetPseudoRuleOverheadBytes + int64(len(rule.selector)+len(rule.pseudoElement))
		total += propertiesByteSize(rule.properties)
	}
	total += diagnosticsByteSize(cached.parseDiagnostics)
	total += diagnosticsByteSize(cached.processDiagnostics)
	total += diagnosticsByteSize(cached.validationDiagnostics)
	return total
}

// DefaultRuleSetCacheLimits returns the limits used by the shared cache.
//
// Returns RuleSetCacheLimits which holds the default limits.
func DefaultRuleSetCacheLimits() RuleSetCacheLimits {
	return RuleSetCacheLimits{
		MaxEntries:    DefaultRuleSetCacheMaxEntries,
		MaxBytes:      DefaultRuleSetCacheMaxBytes,
		MaxEntryBytes: DefaultRuleSetCacheMaxEntryBytes,
	}
}

// propertiesByteSize estimates the memory footprint of a rule's CSS property map.
//
// Takes properties (map[string]property) which holds the rule declarations.
//
// Returns int64 which is the estimated byte size.
func propertiesByteSize(properties map[string]property) int64 {
	var total int64
	for name, prop := range properties {
		total += ruleSetPropertyOverheadBytes + int64(len(name)+len(prop.value))
	}
	return total
}

// diagnosticsByteSize estimates the memory footprint of a diagnostic slice.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which holds the cached diagnostics.
//
// Returns int64 which is the estimated byte size.
func diagnosticsByteSize(diagnostics []*ast_domain.Diagnostic) int64 {
	var total int64
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		total += ruleSetDiagnosticOverheadBytes +
			int64(len(diagnostic.Message)+len(diagnostic.Expression)+len(diagnostic.SourcePath)+len(diagnostic.Code))
	}
	return total
}

// optionsCacheKey encodes only the Options fields that change the ProcessCSS output: the
// flags that change rule content, and the theme (which drives var() resolution).
//
// Options that only matter per request (RemoveClasses, RemoveIDs, LinkQueryParams,
// MakeLeftoverImportant, SkipHTMLAttributeMapping, SkipStyleExtraction, ExternalCSS,
// RuleSetCache) are left out. ExternalCSS is already part of the CSS text in the key.
// MakeLeftoverImportant is handled by choosing leftoverCSSPlain or leftoverCSSImportant
// when the rules are applied.
//
// Theme names and values are written with a length in front of each one, so a value that
// holds the separator characters cannot produce the same key as a different theme.
//
// Takes options (*Options) which holds the options to encode.
//
// Returns string which is the encoded key, or "" when options is nil.
func optionsCacheKey(options *Options) string {
	if options == nil {
		return ""
	}
	flagsIndex := 0
	if options.ExpandShorthands {
		flagsIndex |= optionsFlagExpandShorthands
	}
	if options.KeepBangImportant {
		flagsIndex |= optionsFlagKeepBangImportant
	}
	if options.ResolvePseudoElements {
		flagsIndex |= optionsFlagResolvePseudoElements
	}
	if options.SkipEmailValidation {
		flagsIndex |= optionsFlagSkipEmailValidation
	}

	prefix := noThemeOptionsCacheKeys[flagsIndex]
	if len(options.Theme) == 0 {
		return prefix
	}

	totalBytes := len(prefix)
	for name, value := range options.Theme {
		totalBytes += len(name) + len(value) + themeEntryLengthOverhead
	}

	var builder strings.Builder
	builder.Grow(totalBytes)
	builder.WriteString(prefix)
	for _, name := range slices.Sorted(maps.Keys(options.Theme)) {
		writeLengthPrefixed(&builder, name)
		writeLengthPrefixed(&builder, options.Theme[name])
	}
	return builder.String()
}

// writeLengthPrefixed writes value with its byte length in front, as "<len>:<value>".
//
// Takes builder (*strings.Builder) which receives the output.
// Takes value (string) which is the text to write.
func writeLengthPrefixed(builder *strings.Builder, value string) {
	var lengthBuffer [intFormatBufferSize]byte
	_, _ = builder.Write(strconv.AppendInt(lengthBuffer[:0], int64(len(value)), decimalRadix))
	builder.WriteByte(':')
	builder.WriteString(value)
}
