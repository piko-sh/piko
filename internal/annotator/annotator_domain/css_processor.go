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
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/cssinliner"
	es_ast "piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/esbuild/css_ast"
	"piko.sh/piko/internal/esbuild/css_lexer"
	"piko.sh/piko/internal/esbuild/css_printer"
	es_logger "piko.sh/piko/internal/esbuild/logger"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// CSSProcessor handles CSS scoping and processing using esbuild. It wraps a shared
// cssinliner.Processor for @import inlining and adds annotator-specific selector scoping
// on top.
type CSSProcessor struct {
	// processor provides CSS @import inlining and printing.
	processor *cssinliner.Processor

	// settingsKey identifies the loader and the output settings, which change the styles
	// annotation produces.
	settingsKey string
}

// NewCSSProcessor creates a new CSS processor with the given settings.
//
// Takes loader (config.Loader) which loads configuration values.
// Takes options (*config.Options) which sets the processing options.
// Takes resolver (resolver_domain.ResolverPort) which resolves import paths.
//
// Returns *CSSProcessor which is ready to use.
func NewCSSProcessor(
	loader config.Loader,
	options *config.Options,
	resolver resolver_domain.ResolverPort,
) *CSSProcessor {
	return &CSSProcessor{
		processor: cssinliner.NewProcessor(cssinliner.ProcessorConfig{
			Resolver:             resolver,
			Loader:               loader,
			Options:              options,
			DiagnosticCode:       annotator_dto.CodeCSSProcessingError,
			ImportDiagnosticCode: annotator_dto.CodeCSSImportError,
			Limits:               cssinliner.Limits{},
		}),
		settingsKey: cssSettingsKey(loader, options),
	}
}

// cssSettingsKey identifies a loader and the output settings of CSS options.
//
// The remaining options are code constants of each annotator profile, so the piko build
// identity covers them.
//
// Takes loader (config.Loader) which parses styles.
// Takes options (*config.Options) which may be nil.
//
// Returns string which identifies the settings.
func cssSettingsKey(loader config.Loader, options *config.Options) string {
	if options == nil {
		return fmt.Sprintf("loader=%d;options=none", loader)
	}
	return fmt.Sprintf("loader=%d;whitespace=%t;syntax=%t;identifiers=%t;unsupported=%d",
		loader, options.MinifyWhitespace, options.MinifySyntax, options.MinifyIdentifiers, options.UnsupportedCSSFeatures)
}

// SettingsKey identifies the processor's loader and output settings.
//
// Returns string which is empty for a nil processor.
func (cp *CSSProcessor) SettingsKey() string {
	if cp == nil {
		return ""
	}
	return cp.settingsKey
}

// SetResolver updates the resolver used for @import resolution. This is used by the LSP
// to provide per-module resolvers.
//
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution.
func (cp *CSSProcessor) SetResolver(resolver resolver_domain.ResolverPort) {
	cp.processor.SetResolver(resolver)
}

// WithResolver returns a shallow copy of the CSSProcessor that uses the given resolver.
// This is safe for concurrent use because the copy does not share mutable state with the
// original.
//
// Takes resolver (resolver_domain.ResolverPort) which provides path resolution.
//
// Returns *CSSProcessor which is a new processor with the given resolver.
func (cp *CSSProcessor) WithResolver(resolver resolver_domain.ResolverPort) *CSSProcessor {
	return &CSSProcessor{
		processor:   cp.processor.WithResolver(resolver),
		settingsKey: cp.settingsKey,
	}
}

// Process takes a raw CSS string, resolves all @import rules, processes it (e.g.,
// minifies), and returns the final bundled result. This is used for global, unscoped
// style blocks.
//
// Takes cssBlock (string) which contains the raw CSS to process.
// Takes sourcePath (string) which identifies the source file for diagnostics.
// Takes startLocation (ast_domain.Location) which marks the CSS block origin.
// Takes fsReader (FSReaderPort) which reads imported files from the filesystem.
//
// Returns string which is the processed and bundled CSS output.
// Returns []*ast_domain.Diagnostic which contains any warnings or errors found.
// Returns error when processing fails.
func (cp *CSSProcessor) Process(
	ctx context.Context,
	cssBlock string,
	sourcePath string,
	startLocation ast_domain.Location,
	fsReader FSReaderPort,
) (string, []*ast_domain.Diagnostic, error) {
	CSSProcessCount.Add(ctx, 1)
	startTime := time.Now()
	defer func() {
		CSSProcessDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	result, diags, err := cp.processor.Process(ctx, cssBlock, sourcePath, startLocation, fsReader)
	if err != nil {
		CSSProcessErrorCount.Add(ctx, 1)
	}
	return result, diags, err
}

// processAndScopeParams holds the parameters for CSS scoping operations.
type processAndScopeParams struct {
	// fsReader provides file system access for reading CSS imports.
	fsReader FSReaderPort

	// template is the parsed template AST used for CSS processing.
	template *ast_domain.TemplateAST

	// cssBlock is the CSS content to process; nil means no custom styles.
	cssBlock *string

	// scopeID is the unique identifier added to CSS selectors for scoping.
	scopeID string

	// sourcePath is the file path of the CSS source being processed.
	sourcePath string

	// startLocation is the position where parsing starts in the source file.
	startLocation ast_domain.Location
}

// cssScopeBlockSummary reports the scoping outcome and conservative selector filter for
// one processed CSS block.
type cssScopeBlockSummary struct {
	// selectorFilter conservatively describes which elements in scopeID can match a
	// surviving scoped rule.
	selectorFilter annotator_dto.ScopeSelectorFilter

	// styledScopeApplied is true when at least one surviving scoped rule targets scopeID.
	styledScopeApplied bool
}

// ProcessAndScope processes and bundles a CSS block, then applies scoped CSS rules. This
// is used for component-specific, non-global style blocks.
//
// Takes params (*processAndScopeParams) which contains the CSS block, scope ID, template,
// and other processing options.
//
// Returns []*ast_domain.Diagnostic which contains any warnings or issues found during CSS
// processing.
// Returns error when the input validation fails.
func (cp *CSSProcessor) ProcessAndScope(ctx context.Context, params *processAndScopeParams) ([]*ast_domain.Diagnostic, error) {
	_, diagnostics, err := cp.processAndScopeWithSummary(ctx, params)
	return diagnostics, err
}

// processAndScopeWithSummary processes and scopes a CSS block and reports whether at
// least one surviving rule received a scoped selector for params.scopeID.
//
// Takes params (*processAndScopeParams) which contains the CSS block, scope ID, template,
// and other processing options.
//
// Returns bool which is true when at least one scoped rule targeting params.scopeID
// survived CSS processing.
// Returns []*ast_domain.Diagnostic which contains any warnings or issues found.
// Returns error when input validation fails.
func (cp *CSSProcessor) processAndScopeWithSummary(ctx context.Context, params *processAndScopeParams) (bool, []*ast_domain.Diagnostic, error) {
	summary, diagnostics, err := cp.processAndScopeWithFilter(ctx, params)
	return summary.styledScopeApplied, diagnostics, err
}

// processAndScopeWithFilter scopes the CSS block in place and records which selectors
// survive. A fatal import failure clears the block and returns diagnostics.
//
// Takes params (*processAndScopeParams) which contains the CSS block, scope ID, template,
// and other processing options.
//
// Returns cssScopeBlockSummary which records surviving scoped rules and their filter.
// Returns []*ast_domain.Diagnostic which contains any warnings or issues found.
// Returns error when input validation fails.
func (cp *CSSProcessor) processAndScopeWithFilter(ctx context.Context, params *processAndScopeParams) (cssScopeBlockSummary, []*ast_domain.Diagnostic, error) {
	var l *logger_domain.Logger
	ctx, l = logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CSSProcessor.ProcessAndScope", logger_domain.String("scopeID", params.scopeID))
	defer span.End()

	CSSScopeCount.Add(ctx, 1)
	startTime := time.Now()
	defer func() {
		CSSScopeDuration.Record(ctx, float64(time.Since(startTime).Milliseconds()))
	}()

	if err := cp.validateCSSProcessingInputs(ctx, params.template, params.cssBlock, params.scopeID); err != nil {
		return cssScopeBlockSummary{}, nil, fmt.Errorf("validating CSS processing inputs: %w", err)
	}

	trimmed := strings.TrimSpace(*params.cssBlock)
	if trimmed == "" {
		l.Trace(ctx, "Empty CSS block, nothing to scope")
		*params.cssBlock = ""
		return cssScopeBlockSummary{}, nil, nil
	}

	preprocessed, markers := preprocessScopingPseudoClasses(trimmed)

	tree, inlinerDiags, _ := cp.processor.InlineToAST(ctx, preprocessed, params.sourcePath, params.startLocation, params.fsReader)

	if tree == nil {
		CSSScopeErrorCount.Add(ctx, 1)
		l.Error(ctx, "Failed to scope CSS with fatal error during import resolution")
		*params.cssBlock = ""
		return cssScopeBlockSummary{}, inlinerDiags, nil
	}

	printedCSS, summary := cp.transformAndPrintCSS(tree, params.scopeID, params.template, markers)
	*params.cssBlock = string(printedCSS)

	l.Trace(ctx, "CSS scoped and bundled successfully",
		logger_domain.Int("inputSize", len(trimmed)),
		logger_domain.Int("outputSize", len(*params.cssBlock)),
	)
	return summary, inlinerDiags, nil
}

// validateCSSProcessingInputs checks that all required inputs are present.
//
// Takes template (*ast_domain.TemplateAST) which is the template to process.
// Takes cssBlock (*string) which points to the CSS content to scope.
// Takes scopeID (string) which is the scope identifier to apply.
//
// Returns error when template is nil, cssBlock is nil, or scopeID is empty.
func (*CSSProcessor) validateCSSProcessingInputs(ctx context.Context, template *ast_domain.TemplateAST, cssBlock *string, scopeID string) error {
	if template == nil || cssBlock == nil || scopeID == "" {
		err := errors.New("ProcessAndScope: templateAST, cssBlock and scopeID must be non-empty")
		CSSScopeErrorCount.Add(ctx, 1)
		_, l := logger_domain.From(ctx, log)
		l.Error(ctx, "Invalid parameters", logger_domain.Error(err))
		return fmt.Errorf("validating CSS processing inputs: %w", err)
	}
	return nil
}

// transformAndPrintCSS applies scoping changes and prints the final CSS.
//
// Takes tree (*css_ast.AST) which is the parsed CSS syntax tree to modify.
// Takes scopeID (string) which is the unique identifier for scoping selectors.
// Takes template (*ast_domain.TemplateAST) which provides template context for scoping.
// Takes markers (*scopingMarkers) which tracks elements that need scope attributes.
//
// Returns []byte which is the printed CSS output.
// Returns cssScopeBlockSummary which records surviving scoped rules and their filter.
func (cp *CSSProcessor) transformAndPrintCSS(tree *css_ast.AST, scopeID string, template *ast_domain.TemplateAST, markers *scopingMarkers) ([]byte, cssScopeBlockSummary) {
	transformer := newCSSScopeTransformer(scopeID, template, tree.Symbols)
	transformer.markers = markers
	transformer.transform(tree.Rules)
	tree.Rules = cssinliner.CleanCSSTree(tree.Rules)
	styledScopeApplied := transformer.styledScopeApplied && rulesContainScopeID(tree.Rules, scopeID, 0)

	var selectorFilter annotator_dto.ScopeSelectorFilter
	if styledScopeApplied {
		selectorFilter = transformer.selectorFilter.build()
	}

	options := cp.processor.GetOptions()
	symMap := es_ast.NewSymbolMap(1)
	symMap.SymbolsForSource[0] = tree.Symbols
	printOpts := css_printer.Options{
		MinifyWhitespace: options.MinifyWhitespace,
		ASCIIOnly:        options.ASCIIOnly,
	}

	return css_printer.Print(*tree, symMap, printOpts).CSS, cssScopeBlockSummary{
		selectorFilter:     selectorFilter,
		styledScopeApplied: styledScopeApplied,
	}
}

// scopingMarkers holds information about :global() and :deep() pseudo-classes that were
// detected during pre-processing.
type scopingMarkers struct {
	// hasGlobal indicates whether any :global() markers were found.
	hasGlobal bool

	// hasDeep indicates whether a :deep pseudo-class was found.
	hasDeep bool
}

var (
	// globalPseudoRegex matches the :global() pseudo-class in CSS selectors.
	globalPseudoRegex = regexp.MustCompile(`:global\s*\(([^)]+)\)`)

	// deepPseudoRegex matches the :deep() pseudo-class in CSS selectors.
	deepPseudoRegex = regexp.MustCompile(`:deep\s*\(([^)]+)\)`)
)

// scopeDescendant adds a scope attribute selector to the start of a complex selector.
//
// Takes selector (css_ast.ComplexSelector) which is the selector to change.
// Takes scopeID (string) which is the scope attribute value to add.
// Takes location (es_logger.Loc) which is the source location for the new selector.
//
// Returns css_ast.ComplexSelector which is a new selector with the scope attribute at the
// start.
func scopeDescendant(selector css_ast.ComplexSelector, scopeID string, location es_logger.Loc) css_ast.ComplexSelector {
	scopeComp := makeScopeAttributeCompound(scopeID, location)
	newComps := append([]css_ast.CompoundSelector{scopeComp}, selector.Selectors...)
	return css_ast.ComplexSelector{Selectors: newComps}
}

// scopeDirect restricts each compound selector to the partial's scope.
//
// Selectors for html, body and :root stay unscoped because they can match outside the
// partial.
//
// Takes selector (css_ast.ComplexSelector) which is the selector to scope.
// Takes scopeID (string) which is the unique identifier for the scope.
//
// Returns css_ast.ComplexSelector which holds the scoped copy, or the empty input as is.
func scopeDirect(selector css_ast.ComplexSelector, scopeID string) css_ast.ComplexSelector {
	out, _ := scopeDirectWithStatus(selector, scopeID)
	return out
}

// scopeDirectWithStatus adds a scope attribute to each suitable compound selector and
// reports whether at least one compound received the scope attribute.
//
// Takes selector (css_ast.ComplexSelector) which is the selector to scope.
// Takes scopeID (string) which is the unique identifier for the scope.
//
// Returns css_ast.ComplexSelector which is the updated selector.
// Returns bool which is true when at least one compound selector was scoped.
func scopeDirectWithStatus(selector css_ast.ComplexSelector, scopeID string) (css_ast.ComplexSelector, bool) {
	return scopeDirectWithFilter(selector, scopeID, nil, nil)
}

// scopeDirectWithFilter adds a scope attribute to each suitable compound selector,
// recording every scoped compound into filter when non-nil.
//
// Takes selector (css_ast.ComplexSelector) which is the selector to scope.
// Takes scopeID (string) which is the unique identifier for the scope.
// Takes filter (*scopeSelectorFilterBuilder) which receives scoped compounds, or nil.
// Takes symbols ([]es_ast.Symbol) which resolves class and ID symbol names.
//
// Returns css_ast.ComplexSelector which is the updated selector.
// Returns bool which is true when at least one compound selector was scoped.
func scopeDirectWithFilter(
	selector css_ast.ComplexSelector,
	scopeID string,
	filter *scopeSelectorFilterBuilder,
	symbols []es_ast.Symbol,
) (css_ast.ComplexSelector, bool) {
	if len(selector.Selectors) == 0 {
		return selector, false
	}
	out := selector.Clone()
	applied := false

	for i := range out.Selectors {
		comp := &out.Selectors[i]

		if shouldSkipCompoundScoping(comp) {
			continue
		}

		filter.recordCompound(comp, symbols)
		addScopeToCompound(comp, scopeID)
		applied = true
	}

	return out, applied
}

// shouldSkipCompoundScoping checks if a compound selector should not be scoped.
//
// Elements like html, body, or those with :root pseudo-class exist outside partial
// boundaries and should not have the scope attribute added.
//
// Takes comp (*css_ast.CompoundSelector) which is the selector to check.
//
// Returns bool which is true if the selector should not be scoped.
func shouldSkipCompoundScoping(comp *css_ast.CompoundSelector) bool {
	for _, sub := range comp.SubclassSelectors {
		if pseudo, ok := sub.Data.(*css_ast.SSPseudoClass); ok {
			if strings.EqualFold(pseudo.Name, "root") {
				return true
			}
		}
	}

	if comp.TypeSelector != nil {
		tag := strings.ToLower(comp.TypeSelector.Name.Text)
		if tag == "html" || tag == "body" {
			return true
		}
	}

	return false
}

// addScopeToCompound adds a scope attribute to a compound selector.
//
// The scope attribute is placed before any pseudo-class selectors to keep the correct
// specificity order.
//
// Takes comp (*css_ast.CompoundSelector) which is the selector to modify.
// Takes scopeID (string) which is the scope identifier to add.
func addScopeToCompound(comp *css_ast.CompoundSelector, scopeID string) {
	insertPosition := findPseudoClassInsertPosition(comp.SubclassSelectors)

	scopeAttr := makeScopeAttributeSelector(scopeID, comp.Range().Loc)
	newSubclass := make([]css_ast.SubclassSelector, 0, len(comp.SubclassSelectors)+1)
	newSubclass = append(newSubclass, comp.SubclassSelectors[:insertPosition]...)
	newSubclass = append(newSubclass, scopeAttr)
	newSubclass = append(newSubclass, comp.SubclassSelectors[insertPosition:]...)
	comp.SubclassSelectors = newSubclass
}

// findPseudoClassInsertPosition finds the index where a scope attribute should be
// inserted in a list of subclass selectors.
//
// The scope attribute must be placed before any pseudo-class selectors to keep the
// correct CSS specificity order.
//
// Takes selectors ([]css_ast.SubclassSelector) which is the list to search.
//
// Returns int which is the index where the scope attribute should be inserted.
func findPseudoClassInsertPosition(selectors []css_ast.SubclassSelector) int {
	for i, sub := range selectors {
		switch sub.Data.(type) {
		case *css_ast.SSPseudoClass, *css_ast.SSPseudoClassWithSelectorList:
			return i
		}
	}
	return len(selectors)
}

// makeScopeAttributeCompound creates a compound selector that holds a single scope
// attribute selector.
//
// Takes scopeID (string) which sets the scope for the attribute.
// Takes location (es_logger.Loc) which sets the source location.
//
// Returns css_ast.CompoundSelector which wraps the scope attribute selector.
func makeScopeAttributeCompound(scopeID string, location es_logger.Loc) css_ast.CompoundSelector {
	return css_ast.CompoundSelector{
		SubclassSelectors: []css_ast.SubclassSelector{makeScopeAttributeSelector(scopeID, location)},
	}
}

// makeScopeAttributeSelector creates a CSS attribute selector for partial scope matching.
//
// Takes scopeID (string) which is the scope value to match.
// Takes location (es_logger.Loc) which specifies the source location for the selector.
//
// Returns css_ast.SubclassSelector which matches elements where the partial attribute
// contains the scope ID.
func makeScopeAttributeSelector(scopeID string, location es_logger.Loc) css_ast.SubclassSelector {
	r := es_logger.Range{Loc: location, Len: 0}
	return css_ast.SubclassSelector{
		Range: r,
		Data: &css_ast.SSAttribute{
			NamespacedName: css_ast.NamespacedName{
				Name: css_ast.NameToken{Text: "partial", Kind: css_lexer.TIdent, Range: r},
			},
			MatcherOp:    "~=",
			MatcherValue: scopeID,
		},
	}
}

// preprocessScopingPseudoClasses pre-processes CSS to replace :global() and :deep() with
// marker classes that will survive esbuild's parsing.
//
// Takes css (string) which is the raw CSS input to pre-process.
//
// Returns string which is the pre-processed CSS output.
// Returns *scopingMarkers which tracks which pseudo-classes were found.
func preprocessScopingPseudoClasses(css string) (string, *scopingMarkers) {
	markers := &scopingMarkers{}
	result := css

	if globalPseudoRegex.MatchString(result) {
		markers.hasGlobal = true
		result = globalPseudoRegex.ReplaceAllString(result, `$1.__piko_global__`)
	}

	if deepPseudoRegex.MatchString(result) {
		markers.hasDeep = true
		result = deepPseudoRegex.ReplaceAllString(result, `.__piko_deep__ $1`)
	}

	return result, markers
}
