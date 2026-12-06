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

package annotator_domain

import (
	"context"
	"encoding/hex"
	"fmt"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pathutil"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sfcparser"
)

const (
	// defaultComponentFactsMemoLimit bounds how many contents' facts are remembered.
	defaultComponentFactsMemoLimit = 4096

	// unparsablePhase1Prefix identifies a failed parse whose digest uses the whole file.
	unparsablePhase1Prefix = "unparsable:"
)

// ComponentFactsSource serves the parse-derived facts of .pk contents over the component
// cache, so the coordinator's keys, the graph builder and fast-path admission share one
// parse per content.
//
// Facts are keyed like the cache, by module root, module name, path and content. Entries
// of different module roots never merge. The facts memo holds only digests and imports,
// never components, so it does not keep evicted components alive.
type ComponentFactsSource struct {
	// cache is the component cache shared with the graph builder, or nil to parse without
	// sharing.
	cache ComponentCachePort

	// facts memoises facts by cache key.
	facts *boundedmemo.Memo[string, annotator_dto.ComponentFacts]

	// parses runs and counts every parse behind the cache and remembers failed ones.
	parses *componentParses

	// pathsConfig classifies components by directory, as the graph builder does.
	pathsConfig AnnotatorPathsConfig

	// factsComputed counts facts computed rather than served from the memo.
	factsComputed atomic.Uint64
}

// NewComponentFactsSource creates a facts source over a component cache with the default
// memo limits.
//
// Takes cache (ComponentCachePort) which shares parsed components with the graph builder.
// A nil cache bypasses sharing of successful parses.
// Takes pathsConfig (AnnotatorPathsConfig) which classifies components by directory.
//
// Returns *ComponentFactsSource which is ready for use.
func NewComponentFactsSource(cache ComponentCachePort, pathsConfig AnnotatorPathsConfig) *ComponentFactsSource {
	return newComponentFactsSource(cache, pathsConfig, annotatorMemoLimits{})
}

// newComponentFactsSource creates a facts source over a component cache.
//
// Takes cache (ComponentCachePort) which shares parsed components with the graph builder.
// A nil cache bypasses sharing of successful parses.
// Takes pathsConfig (AnnotatorPathsConfig) which classifies components by directory.
// Takes limits (annotatorMemoLimits) which bounds the facts and failed parses kept.
// Values below one use the defaults.
//
// Returns *ComponentFactsSource which is ready for use.
func newComponentFactsSource(cache ComponentCachePort, pathsConfig AnnotatorPathsConfig, limits annotatorMemoLimits) *ComponentFactsSource {
	limits = limits.withDefaults()
	return &ComponentFactsSource{
		cache:         cache,
		facts:         boundedmemo.New(boundedmemo.WithMaxEntries[string, annotator_dto.ComponentFacts](limits.componentFacts)),
		parses:        newComponentParses(limits.componentParseFailures),
		pathsConfig:   pathsConfig,
		factsComputed: atomic.Uint64{},
	}
}

// ComponentFacts returns the facts of one .pk content, computing them only when the
// content is new to the memo.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module the content
// is built in, or nil when unknown (the content is then parsed without sharing).
// Takes path (string) which is the .pk file path.
// Takes content ([]byte) which is the file content.
//
// Returns annotator_dto.ComponentFacts which are the content's facts.
// Returns error when the SFC blocks or the script's imports cannot be parsed.
func (f *ComponentFactsSource) ComponentFacts(
	ctx context.Context,
	resolver resolver_domain.ResolverPort,
	path string,
	content []byte,
) (annotator_dto.ComponentFacts, error) {
	key := f.keyOf(resolver, path, content)
	if facts, ok := f.facts.Get(key); ok {
		return facts, nil
	}
	facts, err := f.computeFacts(ctx, resolver, path, content)
	if err != nil {
		return annotator_dto.ComponentFacts{}, err
	}
	f.factsComputed.Add(1)
	if err := f.facts.Put(key, facts); err != nil {
		return annotator_dto.ComponentFacts{}, fmt.Errorf("memoising the facts of %s: %w", path, err)
	}
	return facts, nil
}

// Component returns a shared, read-only parsed component with its template.
//
// If the cached component released its template, Component parses the content again.
// Callers may request components concurrently and must copy a component before modifying
// it.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module, or nil.
// Takes path (string) which is the .pk file path.
// Takes content ([]byte) which is the file content.
//
// Returns *annotator_dto.ParsedComponent which is the component, or a partial component
// alongside an error when it does not parse cleanly.
// Returns error when the content does not parse cleanly.
func (f *ComponentFactsSource) Component(
	ctx context.Context,
	resolver resolver_domain.ResolverPort,
	path string,
	content []byte,
) (*annotator_dto.ParsedComponent, error) {
	if f.cache == nil || resolver == nil {
		return f.parses.parse(ctx, f.keyOf(nil, path, content), content, path, func(*annotator_dto.ParsedComponent, error) {})
	}
	component, err := NewGraphBuilder(resolver, nil, f.cache, f.pathsConfig, true).
		withComponentParses(f.parses).
		componentWithTemplate(ctx, path, content)
	if err == nil {
		return component, nil
	}
	if failure, ok := f.parses.failures.Get(f.keyOf(resolver, path, content)); ok {
		return failure.component, failure.err
	}
	return component, err
}

// ParseStats reports the source's parse and component-fact counts during concurrent
// builds.
//
// Returns annotator_dto.ParseStats which holds the counts so far.
func (f *ComponentFactsSource) ParseStats() annotator_dto.ParseStats {
	return annotator_dto.ParseStats{
		ParsePKCalls:  f.parses.calls.Load(),
		FactsComputed: f.factsComputed.Load(),
	}
}

// ComponentFacts retrieves the parse-derived facts shared by concurrent requests and the
// graph builder.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module the content
// is built in.
// Takes path (string) which is the .pk file path.
// Takes content ([]byte) which is the file content.
//
// Returns annotator_dto.ComponentFacts which are the content's facts.
// Returns error when the SFC blocks or the script's imports cannot be parsed.
func (s *AnnotatorService) ComponentFacts(
	ctx context.Context,
	resolver resolver_domain.ResolverPort,
	path string,
	content []byte,
) (annotator_dto.ComponentFacts, error) {
	return s.componentFacts.ComponentFacts(ctx, resolver, path, content)
}

// ParseStats reads the service's parse counters during concurrent builds.
//
// Returns annotator_dto.ParseStats which holds the counts so far.
func (s *AnnotatorService) ParseStats() annotator_dto.ParseStats {
	return s.componentFacts.ParseStats()
}

// parseLedger returns the source's parse ledger for a graph builder.
//
// Returns *componentParses which is the ledger, or nil for a nil source.
func (f *ComponentFactsSource) parseLedger() *componentParses {
	if f == nil {
		return nil
	}
	return f.parses
}

// keyOf returns the cache key of a content in a module.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module, or nil.
// Takes path (string) which is the .pk file path.
// Takes content ([]byte) which is the file content.
//
// Returns string which is the key the graph builder uses for the same content.
func (f *ComponentFactsSource) keyOf(resolver resolver_domain.ResolverPort, path string, content []byte) string {
	if f.cache == nil || resolver == nil {
		return generateCacheKey("", "", path, content)
	}
	return generateCacheKey(resolver.GetBaseDir(), resolver.GetModuleName(), path, content)
}

// computeFacts derives the facts of one content.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module, or nil.
// Takes path (string) which is the .pk file path.
// Takes content ([]byte) which is the file content.
//
// Returns annotator_dto.ComponentFacts which are the facts.
// Returns error when the SFC blocks or the script's imports cannot be parsed.
func (f *ComponentFactsSource) computeFacts(
	ctx context.Context,
	resolver resolver_domain.ResolverPort,
	path string,
	content []byte,
) (annotator_dto.ComponentFacts, error) {
	ctx, l := logger_domain.From(ctx, log)
	sfcResult, err := sfcparser.ParseScriptsAndStyles(content)
	if err != nil {
		return annotator_dto.ComponentFacts{}, fmt.Errorf("failed to parse SFC for '%s': %w", path, err)
	}

	var facts annotator_dto.ComponentFacts
	if goScript, ok := sfcResult.GoScript(); ok {
		scriptHasher := xxhash.New()
		_, _ = scriptHasher.WriteString(path)
		_, _ = scriptHasher.WriteString(goScript.Content)
		facts.ScriptHash = hex.EncodeToString(scriptHasher.Sum(nil))

		if strings.TrimSpace(goScript.Content) != "" {
			imports, importErr := pkImportsOfScript(goScript.Content)
			if importErr != nil {
				return annotator_dto.ComponentFacts{}, fmt.Errorf("failed to parse imports for '%s': %w", path, importErr)
			}
			facts.PKImports = imports
		}
	}

	component, parseErr := f.Component(ctx, resolver, path, content)
	if parseErr == nil && component != nil {
		facts.Phase1Digest = Phase1ProjectionOf(withDefaultBoilerplate(component)).Digest()
		facts.InterfaceDigest = scriptInterfaceDigest(component)
		facts.ContentModulePath = component.ContentModulePath
		return facts, nil
	}
	l.Trace(ctx, "Component has parse errors; keying it by its content",
		logger_domain.String(logKeyPath, path), logger_domain.Error(parseErr))
	contentHasher := xxhash.New()
	_, _ = contentHasher.Write(content)
	facts.Phase1Digest = unparsablePhase1Prefix + hex.EncodeToString(contentHasher.Sum(nil))
	return facts, nil
}

// pkImportsOfScript returns the .pk import paths of a Go script in source order.
//
// Takes script (string) which is the Go script source.
//
// Returns []string which lists the .pk imports.
// Returns error when the imports cannot be parsed.
func pkImportsOfScript(script string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "", script, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var imports []string
	for _, spec := range file.Imports {
		pathValue, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			return nil, fmt.Errorf("unquoting import path %s: %w", spec.Path.Value, unquoteErr)
		}
		if pathutil.HasSuffixFold(pathValue, ".pk") {
			imports = append(imports, pathValue)
		}
	}
	return imports, nil
}
