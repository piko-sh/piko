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
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	cacheTestHTML = `<html><head><style>
.box { color: var(--c); padding: 4px; }
@media (max-width: 600px) { .box { color: blue; } }
</style></head><body><div class="box">hi</div></body></html>`
)

const (
	sharedEntryRenders = 4
	sharedEntryHTML    = `<html><head><style>
.box { color: var(--c); padding: 4px 8px; margin: 0 auto !important; font: bold 12px serif; }
.box::before { content: "x"; color: red; }
p.box { background: #fff url(a.png) no-repeat; border: 1px solid #000 !important; }
@media (max-width: 600px) { .box { color: blue; } }
</style></head><body><div class="box" style="color: green; margin: 1px">hi</div><p class="box" style="border: none">p</p></body></html>`
)

var (
	sharedEntryOptionSets = map[string][]Option{
		"plain":                         nil,
		"leftover important":            {WithMakeLeftoverImportant(true)},
		"expanded shorthands":           {WithExpandShorthands(true)},
		"kept important":                {WithKeepBangImportant(true)},
		"pseudo-elements":               {WithResolvePseudoElements(true)},
		"themed with removed classes":   {WithTheme(map[string]string{"c": "#123456"}), WithRemoveClasses(true)},
		"pseudo-elements and important": {WithResolvePseudoElements(true), WithMakeLeftoverImportant(true), WithKeepBangImportant(true)},
	}
)

func transformForCacheTest(t *testing.T, html string, opts ...Option) string {
	t.Helper()
	tree, err := ast_domain.Parse(t.Context(), html, "test.html", nil)
	require.NoError(t, err, "parse input HTML")
	output, err := New(tree, opts...).Transform()
	require.NoError(t, err, "premailer Transform")
	return renderTreeToHTML(output)
}

func newTestRuleSetCache() *RuleSetCache {
	return NewRuleSetCache(DefaultRuleSetCacheLimits())
}

func themeC(value string) Option {
	return WithTheme(map[string]string{"c": value})
}

func TestRuleSetCache_WarmPathIdentical(t *testing.T) {
	cache := WithRuleSetCache(newTestRuleSetCache())

	cold := transformForCacheTest(t, cacheTestHTML, cache, themeC("#112233"))
	warm := transformForCacheTest(t, cacheTestHTML, cache, themeC("#112233"))

	assert.Equal(t, cold, warm, "cache-hit render must equal the cold render")
	assert.Contains(t, cold, "#112233", "var(--c) must resolve from the theme")
}

func TestRuleSetCache_LeftoverImportantSplit(t *testing.T) {
	cache := WithRuleSetCache(newTestRuleSetCache())

	plain := transformForCacheTest(t, cacheTestHTML, cache, themeC("#112233"))
	important := transformForCacheTest(t, cacheTestHTML, cache, themeC("#112233"), WithMakeLeftoverImportant(true))

	assert.NotContains(t, plain, "!important", "plain leftover CSS carries no !important")
	assert.Contains(t, important, "!important", "MakeLeftoverImportant forces !important on leftover CSS")

	plain2 := transformForCacheTest(t, cacheTestHTML, cache, themeC("#112233"))
	assert.Equal(t, plain, plain2, "plain leftover must be unchanged after an !important request (no mutation leak)")
}

func TestRuleSetCache_ThemeInKey(t *testing.T) {
	cache := WithRuleSetCache(newTestRuleSetCache())

	first := transformForCacheTest(t, cacheTestHTML, cache, themeC("#aaaaaa"))
	second := transformForCacheTest(t, cacheTestHTML, cache, themeC("#bbbbbb"))

	assert.Contains(t, first, "#aaaaaa")
	assert.Contains(t, second, "#bbbbbb")
	assert.NotEqual(t, first, second, "different themes must produce different output")
}

func TestRuleSetCache_GetAndPut(t *testing.T) {
	cache := newTestRuleSetCache()
	key := ruleSetCacheKey{css: ".a{color:red}", options: "o", sourcePath: "s"}

	assert.Nil(t, cache.get(key), "empty cache misses")

	first := &cachedRuleSet{leftoverCSSPlain: "first"}
	assert.Same(t, first, cache.put(key, first))
	assert.Same(t, first, cache.get(key))
	assert.Equal(t, 1, cache.Len())

	second := &cachedRuleSet{leftoverCSSPlain: "second"}
	assert.Same(t, first, cache.put(key, second), "the first entry stored for a key wins")
	assert.Equal(t, 1, cache.Len())
}

func TestRuleSetCache_ReplacementAccountsBytes(t *testing.T) {
	cache := newTestRuleSetCache()
	key := ruleSetCacheKey{css: ".a{color:red}"}

	cache.put(key, &cachedRuleSet{leftoverCSSPlain: "first"})
	cache.Clear()
	replacement := &cachedRuleSet{leftoverCSSPlain: "mine-longer"}
	assert.Same(t, replacement, cache.put(key, replacement))
	assert.Same(t, replacement, cache.get(key))
	assert.Equal(t, key.size(replacement), cache.residentBytes(), "byte accounting must reflect the stored entry")
}

func TestRuleSetCache_SourcePathPresenceIsPartOfKey(t *testing.T) {
	cache := newTestRuleSetCache()
	withoutPath := ruleSetCacheKey{css: ".a{}", sourcePath: determineSourcePath(nil)}
	withPath := withoutPath
	withPath.hasSourcePath = true

	stored := &cachedRuleSet{leftoverCSSPlain: "no path"}
	cache.put(withoutPath, stored)

	assert.Same(t, stored, cache.get(withoutPath))
	assert.Nil(t, cache.get(withPath), "a tree whose path equals the default name must not share the entry")
}

func TestRuleSetCache_ConcurrentPutGetClear(t *testing.T) {
	cache := NewRuleSetCache(RuleSetCacheLimits{MaxEntries: 16, MaxBytes: 1 << 16, MaxEntryBytes: 0})

	var waitGroup sync.WaitGroup
	for worker := range 8 {
		waitGroup.Go(func() {
			for step := range 50 {
				key := ruleSetCacheKey{css: fmt.Sprintf(".w%d-%d{color:red}", worker, step)}
				entry := &cachedRuleSet{
					leftoverCSSPlain: ".x{}",
					inlineableRules: []styleRule{{
						selector:   ".a",
						properties: map[string]property{"color": {value: "red"}},
					}},
				}
				cache.put(key, entry)
				_ = cache.get(key)
				_ = cache.Len()
				if step%7 == 0 {
					cache.Clear()
				}
			}
		})
	}
	waitGroup.Wait()

	cache.Clear()
	assert.Zero(t, cache.Len())
	assert.Zero(t, cache.residentBytes())
}

func TestRuleSetCache_SkipsOversizedEntries(t *testing.T) {
	cache := NewRuleSetCache(RuleSetCacheLimits{MaxEntries: 10, MaxBytes: 1 << 20, MaxEntryBytes: 8})
	key := ruleSetCacheKey{css: strings.Repeat("a", 9)}
	cached := &cachedRuleSet{}

	assert.Same(t, cached, cache.put(key, cached), "the entry is still returned")
	assert.Nil(t, cache.get(key), "an oversized entry is not stored")
	assert.Zero(t, cache.Len())
}

func TestRuleSetCache_EvictsLeastRecentlyUsedWhenEntryLimitPassed(t *testing.T) {
	cache := NewRuleSetCache(RuleSetCacheLimits{MaxEntries: 2, MaxBytes: 1 << 20, MaxEntryBytes: 0})

	cache.put(ruleSetCacheKey{css: ".b{}"}, &cachedRuleSet{})
	cache.put(ruleSetCacheKey{css: ".c{}"}, &cachedRuleSet{})
	assert.Equal(t, 2, cache.Len(), "the limit itself is allowed")
	assert.NotNil(t, cache.get(ruleSetCacheKey{css: ".b{}"}), "touching .b makes .c the least recently used")

	cache.put(ruleSetCacheKey{css: ".a{}"}, &cachedRuleSet{})

	assert.Equal(t, 2, cache.Len())
	assert.NotNil(t, cache.get(ruleSetCacheKey{css: ".a{}"}))
	assert.NotNil(t, cache.get(ruleSetCacheKey{css: ".b{}"}))
	assert.Nil(t, cache.get(ruleSetCacheKey{css: ".c{}"}))
}

func TestRuleSetCache_EvictsLeastRecentlyUsedWhenByteLimitPassed(t *testing.T) {
	cache := NewRuleSetCache(RuleSetCacheLimits{MaxEntries: 100, MaxBytes: 10, MaxEntryBytes: 0})

	cache.put(ruleSetCacheKey{css: "123456"}, &cachedRuleSet{})
	assert.Equal(t, 1, cache.Len())

	cache.put(ruleSetCacheKey{css: "abcdef"}, &cachedRuleSet{})

	assert.Equal(t, 1, cache.Len())
	assert.Equal(t, int64(6), cache.residentBytes())
	assert.Nil(t, cache.get(ruleSetCacheKey{css: "123456"}))
	assert.NotNil(t, cache.get(ruleSetCacheKey{css: "abcdef"}))
}

func TestRuleSetCacheKey_Size(t *testing.T) {
	key := ruleSetCacheKey{css: "abc", options: "de", sourcePath: "f"}

	assert.Equal(t, int64(6), key.size(nil))
	assert.Equal(t, int64(9), key.size(&cachedRuleSet{leftoverCSSPlain: "g", leftoverCSSImportant: "hi"}))

	rich := &cachedRuleSet{
		leftoverCSSPlain: "g",
		inlineableRules: []styleRule{{
			selector:   ".card",
			properties: map[string]property{"color": {value: "red"}},
		}},
		pseudoElementRules: []pseudoElementRule{{
			selector:      ".card",
			pseudoElement: "before",
			properties:    map[string]property{"content": {value: "x"}},
		}},
		validationDiagnostics: []*ast_domain.Diagnostic{{
			Message:    "unsupported property",
			SourcePath: "mail.pk",
		}},
	}
	assert.Greater(t, key.size(rich), int64(300), "rules and diagnostics should contribute realistic byte weight")
}

func TestOptionsCacheKey(t *testing.T) {
	testCases := []struct {
		first     *Options
		second    *Options
		name      string
		wantEqual bool
	}{
		{
			name:      "nil options",
			first:     nil,
			second:    nil,
			wantEqual: true,
		},
		{
			name:      "theme order does not matter",
			first:     &Options{Theme: map[string]string{"a": "1", "b": "2"}},
			second:    &Options{Theme: map[string]string{"b": "2", "a": "1"}},
			wantEqual: true,
		},
		{
			name:      "per request options are ignored",
			first:     &Options{MakeLeftoverImportant: true, RemoveClasses: true},
			second:    &Options{},
			wantEqual: true,
		},
		{
			name:      "separators in theme values cannot fake another theme",
			first:     &Options{Theme: map[string]string{"a": "b;c=d"}},
			second:    &Options{Theme: map[string]string{"a": "b", "c": "d"}},
			wantEqual: false,
		},
		{
			name:      "expand shorthands changes the key",
			first:     &Options{ExpandShorthands: true},
			second:    &Options{},
			wantEqual: false,
		},
		{
			name:      "skip email validation changes the key",
			first:     &Options{SkipEmailValidation: true},
			second:    &Options{},
			wantEqual: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			first := optionsCacheKey(testCase.first)
			second := optionsCacheKey(testCase.second)
			if testCase.wantEqual {
				assert.Equal(t, first, second)
				return
			}
			assert.NotEqual(t, first, second)
		})
	}

	t.Run("all 16 no-theme flag combinations are unique and match format", func(t *testing.T) {
		seen := make(map[string]struct{}, 16)
		for mask := range 16 {
			options := &Options{
				ExpandShorthands:      mask&optionsFlagExpandShorthands != 0,
				KeepBangImportant:     mask&optionsFlagKeepBangImportant != 0,
				ResolvePseudoElements: mask&optionsFlagResolvePseudoElements != 0,
				SkipEmailValidation:   mask&optionsFlagSkipEmailValidation != 0,
			}
			key := optionsCacheKey(options)
			expected := fmt.Sprintf(
				"es=%t;kb=%t;rp=%t;sv=%t;theme=",
				options.ExpandShorthands,
				options.KeepBangImportant,
				options.ResolvePseudoElements,
				options.SkipEmailValidation,
			)
			assert.Equal(t, expected, key)
			seen[key] = struct{}{}
		}
		assert.Len(t, seen, 16)
	})

	t.Run("no-theme cache key allocates zero bytes", func(t *testing.T) {
		options := &Options{ExpandShorthands: true, ResolvePseudoElements: true}
		allocs := testing.AllocsPerRun(100, func() {
			_ = optionsCacheKey(options)
		})
		assert.Zero(t, allocs)
	})
}

func TestRuleSetCache_ReplaysDiagnosticsOnHit(t *testing.T) {
	cache := newTestRuleSetCache()
	const flexHTML = `<html><head><style>.a { display: flex; }</style></head>` +
		`<body><div class="a">x</div></body></html>`

	transformDiagnostics := func() []*ast_domain.Diagnostic {
		t.Helper()
		tree, err := ast_domain.Parse(t.Context(), flexHTML, "flex.html", nil)
		require.NoError(t, err)
		output, err := New(tree, WithRuleSetCache(cache)).Transform()
		require.NoError(t, err)
		return output.Diagnostics
	}

	cold := transformDiagnostics()
	require.NotEmpty(t, cold, "flexbox reports an email compatibility diagnostic")
	warm := transformDiagnostics()

	require.Len(t, warm, len(cold), "a cache hit reports the same diagnostics as the first build")
	for index := range cold {
		assert.Equal(t, cold[index].Message, warm[index].Message)
		assert.NotSame(t, cold[index], warm[index], "each render gets its own diagnostic copies")
	}
}

func TestRuleSetCache_ConcurrentTransforms(t *testing.T) {
	want := transformForCacheTest(t, cacheTestHTML, WithRuleSetCache(disabledRuleSetCache()), themeC("#123456"))
	cache := newTestRuleSetCache()

	const workers = 8
	outputs := make([]string, workers)
	errs := make([]error, workers)
	var waitGroup sync.WaitGroup
	for worker := range workers {
		waitGroup.Go(func() {
			tree, err := ast_domain.Parse(t.Context(), cacheTestHTML, "test.html", nil)
			if err != nil {
				errs[worker] = err
				return
			}
			output, err := New(tree, WithRuleSetCache(cache), themeC("#123456")).Transform()
			if err != nil {
				errs[worker] = err
				return
			}
			outputs[worker] = renderTreeToHTML(output)
		})
	}
	waitGroup.Wait()

	for worker := range workers {
		require.NoError(t, errs[worker])
		assert.Equal(t, want, outputs[worker])
	}
}

func disabledRuleSetCache() *RuleSetCache {
	return NewRuleSetCache(RuleSetCacheLimits{MaxEntries: 0, MaxBytes: 0, MaxEntryBytes: 0})
}

func TestRuleSetCache_DisabledNeverStores(t *testing.T) {
	cache := disabledRuleSetCache()
	key := ruleSetCacheKey{css: ".a{}"}
	cached := &cachedRuleSet{}

	assert.Same(t, cached, cache.put(key, cached))
	assert.Nil(t, cache.get(key))
	assert.Zero(t, cache.Len())
}

func TestRuleSetCache_SkipsEntriesLargerThanByteLimit(t *testing.T) {
	cache := NewRuleSetCache(RuleSetCacheLimits{MaxEntries: 10, MaxBytes: 4, MaxEntryBytes: 0})
	kept := ruleSetCacheKey{css: ".a{}"}
	cache.put(kept, &cachedRuleSet{})

	cache.put(ruleSetCacheKey{css: ".bb{}"}, &cachedRuleSet{})

	assert.Equal(t, 1, cache.Len(), "an entry that can never fit does not evict other entries")
	assert.NotNil(t, cache.get(kept))
}

func TestWithRuleSetCache_RoundTripsThroughOptions(t *testing.T) {
	cache := newTestRuleSetCache()
	options := applyOptions(WithRuleSetCache(cache))
	require.Same(t, cache, options.RuleSetCache)

	roundTripped := applyOptions(options.ToFunctionalOptions()...)
	assert.Same(t, cache, roundTripped.RuleSetCache)
}

func TestRuleSetCache_GoldenParity(t *testing.T) {
	inputDir := filepath.Join("testdata", "input")
	entries, err := os.ReadDir(inputDir)
	require.NoError(t, err)

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".html") {
			continue
		}
		testName := strings.TrimSuffix(entry.Name(), ".html")
		t.Run(testName, func(t *testing.T) {
			input, err := os.ReadFile(filepath.Join(inputDir, entry.Name()))
			require.NoError(t, err)

			render := func(cache *RuleSetCache) (string, []string) {
				tree, err := ast_domain.Parse(t.Context(), string(input), entry.Name(), nil)
				require.NoError(t, err)
				opts := append(goldenOptions(testName), WithRuleSetCache(cache))
				output, err := New(tree, opts...).Transform()
				require.NoError(t, err)
				return renderTreeToHTML(output), diagnosticStrings(output.Diagnostics)
			}

			uncached, uncachedDiagnostics := render(disabledRuleSetCache())
			cache := newTestRuleSetCache()
			cold, coldDiagnostics := render(cache)
			warm, warmDiagnostics := render(cache)

			assert.Equal(t, uncached, cold, "a cold cache must not change the output")
			assert.Equal(t, uncached, warm, "a cache hit must not change the output")
			assert.Equal(t, uncachedDiagnostics, coldDiagnostics)
			assert.Equal(t, uncachedDiagnostics, warmDiagnostics)
		})
	}
}

func TestRuleSetCache_ResolvePropertiesParity(t *testing.T) {
	const html = `<div class="a" style="margin: 0">x</div><div class="a" style="margin: 0">y</div>` +
		`<p class="b">z</p>`
	const css = `.a { color: var(--c); padding: 1px 2px; } .b::before { content: "-"; color: red; }` +
		` @media (max-width: 10px) { .a { color: blue; } }`

	resolve := func(cache *RuleSetCache) []map[string]string {
		tree, err := ast_domain.Parse(t.Context(), html, "resolve.html", nil)
		require.NoError(t, err)
		resolved, err := New(tree,
			WithRuleSetCache(cache),
			WithExternalCSS(css),
			WithResolvePseudoElements(true),
			WithSkipEmailValidation(true),
			themeC("#010203"),
		).ResolveProperties()
		require.NoError(t, err)

		var ordered []map[string]string
		tree.Walk(func(node *ast_domain.TemplateNode) bool {
			if node.NodeType != ast_domain.NodeElement {
				return true
			}
			ordered = append(ordered, resolved.Elements[node])
			for _, name := range []string{"before", "after"} {
				ordered = append(ordered, resolved.PseudoElements[node][name])
			}
			return true
		})
		return ordered
	}

	uncached := resolve(disabledRuleSetCache())
	cache := newTestRuleSetCache()
	assert.Equal(t, uncached, resolve(cache))
	assert.Equal(t, uncached, resolve(cache))
	assert.Equal(t, 1, cache.Len())
}

func diagnosticStrings(diagnostics []*ast_domain.Diagnostic) []string {
	result := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		result = append(result, fmt.Sprintf("%+v", *diagnostic))
	}
	return result
}

func TestRuleSetCache_SharedEntryIsUnchangedByRendering(t *testing.T) {
	t.Parallel()

	for name, options := range sharedEntryOptionSets {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertSharedRuleSetSurvivesRendering(t, sharedEntryHTML, options)
		})
	}
}

func FuzzRuleSetCache_SharedEntryIsUnchangedByRendering(f *testing.F) {
	f.Add(".a { color: red; padding: 1px 2px; }", `<div class="a" style="color: blue">x</div>`, uint8(0))
	f.Add(".a { margin: 0 auto !important; } .a::after { content: 'y'; }", `<p class="a" style="margin: 2px">y</p>`, uint8(0x1f))
	f.Add("@media (max-width: 1px) { .a { color: blue } } .a { font: bold 1px serif }", `<span class="a">z</span>`, uint8(0x05))
	f.Add(".a { color: var(--c, #000); border: 1px solid; }", `<div class="a" style="border: none; color: var(--c)">w</div>`, uint8(0x0a))
	f.Add("div > .a + .b { background: url(x.png) no-repeat #fff !important }", `<div><i class="a"></i><b class="b" style="background: red">v</b></div>`, uint8(0x12))
	f.Add(".a{;;color:red;;}", `<div class="a" style=";;color:blue;;">&amp;</div>`, uint8(0xff))

	f.Fuzz(func(t *testing.T, css string, body string, flags uint8) {
		html := "<html><head><style>" + css + "</style></head><body>" + body + "</body></html>"
		assertSharedRuleSetSurvivesRendering(t, html, optionsFromFlags(flags))
	})
}

func optionsFromFlags(flags uint8) []Option {
	return []Option{
		WithMakeLeftoverImportant(flags&0x01 != 0),
		WithExpandShorthands(flags&0x02 != 0),
		WithKeepBangImportant(flags&0x04 != 0),
		WithResolvePseudoElements(flags&0x08 != 0),
		WithRemoveClasses(flags&0x10 != 0),
		WithSkipEmailValidation(flags&0x20 != 0),
		WithTheme(map[string]string{"c": "#abcdef"}),
	}
}

func assertSharedRuleSetSurvivesRendering(t *testing.T, html string, options []Option) {
	t.Helper()
	cache := WithRuleSetCache(newTestRuleSetCache())
	uncached := WithRuleSetCache(disabledRuleSetCache())
	tree, err := ast_domain.Parse(t.Context(), html, "test.html", nil)
	if err != nil {
		t.Skipf("input does not parse: %v", err)
	}

	entry := cachedRuleSetFor(t, html, append(slices.Clone(options), cache))
	if entry == nil {
		return
	}
	snapshot := cloneCachedRuleSet(entry)
	want := renderOnce(t, html, append(slices.Clone(options), uncached))
	for range sharedEntryRenders {
		assert.Equal(t, want, renderOnce(t, html, append(slices.Clone(options), cache)),
			"a render through the shared cache must match an uncached render")
		_, err := New(tree, append(slices.Clone(options), cache)...).ResolveProperties()
		require.NoError(t, err)
	}

	after := cachedRuleSetFor(t, html, append(slices.Clone(options), cache))
	require.Same(t, entry, after, "every render must have reused the one cached rule set")
	assert.Equal(t, snapshot, cloneCachedRuleSet(after), "rendering must not change the shared cached rule set")
}

func cachedRuleSetFor(t *testing.T, html string, options []Option) *cachedRuleSet {
	t.Helper()
	tree, err := ast_domain.Parse(t.Context(), html, "test.html", nil)
	require.NoError(t, err)
	premailer := New(tree, options...)
	collected := premailer.collectAndValidate()
	if collected.cssString == "" {
		return nil
	}
	return premailer.resolveRuleSet(collected.cssString, determineSourcePath(tree.SourcePath))
}

func renderOnce(t *testing.T, html string, options []Option) string {
	t.Helper()
	return transformForCacheTest(t, html, options...)
}

func cloneCachedRuleSet(entry *cachedRuleSet) cachedRuleSet {
	clone := *entry
	clone.inlineableRules = make([]styleRule, len(entry.inlineableRules))
	for index, rule := range entry.inlineableRules {
		rule.properties = maps.Clone(rule.properties)
		clone.inlineableRules[index] = rule
	}
	clone.pseudoElementRules = make([]pseudoElementRule, len(entry.pseudoElementRules))
	for index, rule := range entry.pseudoElementRules {
		rule.properties = maps.Clone(rule.properties)
		clone.pseudoElementRules[index] = rule
	}
	clone.parseDiagnostics = cloneDiagnostics(entry.parseDiagnostics)
	clone.processDiagnostics = cloneDiagnostics(entry.processDiagnostics)
	clone.validationDiagnostics = cloneDiagnostics(entry.validationDiagnostics)
	return clone
}

func cloneDiagnostics(diagnostics []*ast_domain.Diagnostic) []*ast_domain.Diagnostic {
	clones := make([]*ast_domain.Diagnostic, len(diagnostics))
	for index, diagnostic := range diagnostics {
		clone := *diagnostic
		clone.Data = maps.Clone(diagnostic.Data)
		clone.RelatedInfo = slices.Clone(diagnostic.RelatedInfo)
		clones[index] = &clone
	}
	return clones
}
