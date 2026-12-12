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
	"html"
	"net/url"
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/esbuild/css_parser"
	"piko.sh/piko/internal/esbuild/logger"
)

// Premailer applies CSS styles inline to a TemplateAST. It bridges the TemplateAST and
// the CSS processing logic.
type Premailer struct {
	// tree holds the parsed template AST for walking and modifying nodes.
	tree *ast_domain.TemplateAST

	// options holds the settings for HTML processing.
	options *Options

	// log stores CSS parsing errors and warnings to report later.
	log logger.Log

	// originalInlineStyles caches the original inline styles before CSS application.
	originalInlineStyles map[*ast_domain.TemplateNode]map[string]bool

	// inlineParseCache holds parsed (and shorthand-expanded) inline style attributes, keyed
	// by the exact attribute text, paired with monotonic identifiers.
	//
	// Repeated elements such as table rows often have the same style attribute, and the
	// parsed maps are only read later, so they can share one map. It belongs to this
	// instance so style text is never kept between documents.
	inlineParseCache map[string]identifiedProperties

	// nextInlinePropertiesID assigns monotonic identifiers to inlineParseCache entries.
	nextInlinePropertiesID uint32
}

// Transform processes an email template by inlining CSS and preparing it for email
// clients. It extracts stylesheets, removes comments and scripts, applies CSS rules to
// the AST, validates HTML tags, and appends link query parameters.
//
// Returns *ast_domain.TemplateAST which contains the transformed template.
// Returns error when processing fails.
func (p *Premailer) Transform() (*ast_domain.TemplateAST, error) {
	collectionData := p.collectAndValidate()

	if len(collectionData.nodesToRemove) > 0 {
		p.removeNodes(collectionData.nodesToRemove)
		p.tree.InvalidateQueryContext()
	}

	if collectionData.cssString != "" {
		p.processCSS(collectionData.cssString)
	}

	p.tree.Diagnostics = append(p.tree.Diagnostics, collectionData.diagnostics...)

	p.performCleanup(collectionData.anchorTargets)

	p.tree.InvalidateQueryContext()

	return p.tree, nil
}

// ResolvedProperties contains CSS properties matched to nodes without modifying the
// template AST. Used by the layouter for CSS resolution.
type ResolvedProperties struct {
	// Elements maps each template node to its cascade-resolved CSS properties.
	Elements map[*ast_domain.TemplateNode]map[string]string

	// PseudoElements maps each template node to its pseudo-element properties, keyed by
	// pseudo-element name ("before" or "after").
	PseudoElements map[*ast_domain.TemplateNode]map[string]map[string]string

	// Diagnostics contains any warnings or errors found during processing.
	Diagnostics []*ast_domain.Diagnostic
}

// ResolveProperties resolves the CSS cascade for each node and returns property maps
// without modifying the template AST. This is the non-mutating counterpart to
// Transform(), designed for layout engines that need CSS resolution without
// email-specific transformations.
//
// The method parses CSS from the ExternalCSS option, resolves variables, matches
// selectors, and merges with inline style attributes. It does not remove <style> tags,
// write styles back to the AST, or apply HTML attribute mappings.
//
// Returns *ResolvedProperties which contains per-node property maps.
// Returns error when CSS parsing fails.
func (p *Premailer) ResolveProperties() (*ResolvedProperties, error) {
	inlineStyles := p.collectInlineStyles()

	result := &ResolvedProperties{
		Elements:       make(map[*ast_domain.TemplateNode]map[string]string),
		PseudoElements: make(map[*ast_domain.TemplateNode]map[string]map[string]string),
		Diagnostics:    nil,
	}

	cssString := p.options.ExternalCSS
	if cssString == "" && len(inlineStyles) == 0 {
		return result, nil
	}

	ruleSet := p.parseRuleSet(cssString, result)

	matched, matchDiags := matchRulesToNodes(p.tree, ruleSet.InlineableRules)
	result.Diagnostics = append(result.Diagnostics, matchDiags...)

	mergeMatchedWithInline(p.tree, matched, inlineStyles, result)
	p.resolvePseudoElementProperties(ruleSet, result)

	return result, nil
}

// collectInlineStyles walks the tree and collects existing inline style attributes from
// element nodes, parsing !important flags. When ExpandShorthands is enabled, shorthand
// properties are expanded to longhands.
//
// Returns map[*ast_domain.TemplateNode]identifiedProperties which maps nodes to their
// parsed inline style properties and monotonic identifiers.
func (p *Premailer) collectInlineStyles() map[*ast_domain.TemplateNode]identifiedProperties {
	inlineStyles := make(map[*ast_domain.TemplateNode]identifiedProperties)
	p.tree.Walk(func(node *ast_domain.TemplateNode) bool {
		if node.NodeType != ast_domain.NodeElement {
			return true
		}
		styleAttr, ok := node.GetAttribute("style")
		if ok && styleAttr != "" {
			if cached, seen := p.inlineParseCache[styleAttr]; seen {
				inlineStyles[node] = cached
				return true
			}
			parsed := parseInlineStyleWithImportance(styleAttr)
			if p.options.ExpandShorthands {
				parsed = expandInlineShorthandsWithImportance(parsed)
			}
			if p.inlineParseCache == nil {
				p.inlineParseCache = make(map[string]identifiedProperties)
			}
			p.nextInlinePropertiesID++
			entry := identifiedProperties{
				properties: parsed,
				id:         p.nextInlinePropertiesID,
			}
			p.inlineParseCache[styleAttr] = entry
			inlineStyles[node] = entry
		}
		return true
	})
	return inlineStyles
}

// parseInlineStyleWithImportance parses an inline style attribute, extracting !important
// flags from each declaration.
//
// Takes styleAttr (string) which is the style attribute value to parse.
//
// Returns map[string]property which maps property names to their values and importance
// flags.
func parseInlineStyleWithImportance(styleAttr string) map[string]property {
	styles := make(map[string]property)
	if styleAttr == "" {
		return styles
	}

	if strings.Contains(styleAttr, "&") {
		styleAttr = html.UnescapeString(styleAttr)
	}
	for remaining := styleAttr; remaining != ""; {
		declaration, rest, _ := ast_domain.CutStyleDeclaration(remaining)
		remaining = rest
		rawName, rawValue, ok := strings.Cut(declaration, ":")
		if !ok {
			continue
		}
		propName := strings.TrimSpace(rawName)
		propValue := strings.TrimSpace(rawValue)
		if propName == "" || propValue == "" {
			continue
		}
		important := false
		if idx := strings.Index(propValue, "!important"); idx != -1 {
			important = true
			propValue = strings.TrimSpace(propValue[:idx])
		}
		if propValue != "" {
			styles[propName] = property{value: propValue, important: important}
		}
	}
	return styles
}

// expandInlineShorthandsWithImportance expands shorthand CSS properties in an inline
// style map to their longhand equivalents, preserving importance flags.
//
// Takes styles (map[string]property) which contains the parsed inline styles.
//
// Returns map[string]property with shorthands replaced by their longhands.
func expandInlineShorthandsWithImportance(styles map[string]property) map[string]property {
	expanded := make(map[string]property, len(styles))
	for prop, p := range styles {
		longhands := expandShorthand(prop, p.value)
		if longhands == nil && isCSSWideKeyword(p.value) {
			longhands = expandCSSWideKeyword(prop, p.value)
		}
		if longhands != nil {
			for lh, lv := range longhands {
				expanded[lh] = property{value: lv, important: p.important}
			}
		} else {
			expanded[prop] = p
		}
	}
	return expanded
}

// parseRuleSet parses CSS and produces a RuleSet, appending diagnostics to the result.
//
// Takes cssString (string) which is the CSS to parse; empty returns an empty RuleSet.
// Takes result (*ResolvedProperties) which receives diagnostics.
//
// Returns *RuleSet which contains the processed rules.
func (p *Premailer) parseRuleSet(cssString string, result *ResolvedProperties) *RuleSet {
	if cssString == "" {
		return &RuleSet{}
	}

	sourcePath := determineSourcePath(p.tree.SourcePath)
	cached := p.resolveRuleSet(cssString, sourcePath)

	p.tree.Diagnostics = appendDiagnosticCopies(p.tree.Diagnostics, cached.parseDiagnostics)
	result.Diagnostics = appendDiagnosticCopies(result.Diagnostics, cached.processDiagnostics)
	if !p.options.SkipEmailValidation {
		result.Diagnostics = appendDiagnosticCopies(result.Diagnostics, cached.validationDiagnostics)
	}

	return &RuleSet{
		InlineableRules:    cached.inlineableRules,
		PseudoElementRules: cached.pseudoElementRules,
		LeftoverRules:      nil,
	}
}

// mergeMatchedWithInline merges matched rules and inline styles in cascade order.
//
// Nodes with the same pair of input identifiers share a read-only map in result.Elements.
//
// Takes tree (*ast_domain.TemplateAST) which is the template to walk.
// Takes matched (map[*ast_domain.TemplateNode]identifiedProperties) which contains
// rule-matched properties and identifiers per node.
// Takes inlineStyles (map[*ast_domain.TemplateNode]identifiedProperties) which contains
// parsed inline style properties and identifiers.
// Takes result (*ResolvedProperties) which receives the merged properties.
func mergeMatchedWithInline(
	tree *ast_domain.TemplateAST,
	matched map[*ast_domain.TemplateNode]identifiedProperties,
	inlineStyles map[*ast_domain.TemplateNode]identifiedProperties,
	result *ResolvedProperties,
) {
	type mergeInputs struct {
		rulesID  uint32
		inlineID uint32
	}
	mergeCache := make(map[mergeInputs]map[string]string)

	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		if node.NodeType != ast_domain.NodeElement {
			return true
		}

		ruleEntry := matched[node]
		inlineEntry := inlineStyles[node]

		if ruleEntry.id == 0 && inlineEntry.id == 0 {
			return true
		}

		key := mergeInputs{
			rulesID:  ruleEntry.id,
			inlineID: inlineEntry.id,
		}
		merged, seen := mergeCache[key]
		if !seen {
			merged = mergeRuleAndInlineProperties(ruleEntry.properties, inlineEntry.properties)
			mergeCache[key] = merged
		}
		result.Elements[node] = merged
		return true
	})
}

// mergeRuleAndInlineProperties merges CSS rule properties with inline style properties,
// applying the full CSS cascade priority.
//
// The priority order is:
//   - Inline !important beats stylesheet !important
//   - Stylesheet !important beats inline normal
//   - Inline normal beats stylesheet normal
//
// Takes ruleProps (map[string]property) which contains the rule-matched properties with
// importance flags.
// Takes nodeInline (map[string]property) which contains the inline style properties with
// importance flags.
//
// Returns map[string]string which contains the merged property values.
func mergeRuleAndInlineProperties(
	ruleProps map[string]property,
	nodeInline map[string]property,
) map[string]string {
	merged := make(map[string]string, len(ruleProps)+len(nodeInline))

	for propName, propVal := range ruleProps {
		merged[propName] = propVal.value
	}

	for propName, propVal := range nodeInline {
		if ruleP, exists := ruleProps[propName]; exists && ruleP.important {
			continue
		}
		merged[propName] = propVal.value
	}

	for propName, propVal := range ruleProps {
		if propVal.important {
			merged[propName] = propVal.value
		}
	}

	for propName, propVal := range nodeInline {
		if propVal.important {
			merged[propName] = propVal.value
		}
	}

	return merged
}

// resolvePseudoElementProperties matches pseudo-element rules and converts the results
// into string property maps, storing them in result.PseudoElements.
//
// Takes ruleSet (*RuleSet) which contains the pseudo-element rules.
// Takes result (*ResolvedProperties) which receives the resolved properties.
func (p *Premailer) resolvePseudoElementProperties(ruleSet *RuleSet, result *ResolvedProperties) {
	if !p.options.ResolvePseudoElements || len(ruleSet.PseudoElementRules) == 0 {
		return
	}

	pseudoMatched, pseudoDiags := matchPseudoRulesToNodes(p.tree, ruleSet.PseudoElementRules)
	result.Diagnostics = append(result.Diagnostics, pseudoDiags...)

	for node, pseudoMap := range pseudoMatched {
		result.PseudoElements[node] = convertPseudoProperties(pseudoMap)
	}
}

// convertPseudoProperties converts a pseudo-element property map with importance flags
// into a plain string property map.
//
// Takes pseudoMap (map[string]map[string]property) which maps pseudo-element names to
// their property maps.
//
// Returns map[string]map[string]string which contains the converted properties.
func convertPseudoProperties(
	pseudoMap map[string]map[string]property,
) map[string]map[string]string {
	converted := make(map[string]map[string]string, len(pseudoMap))
	for pseudoName, props := range pseudoMap {
		strProps := make(map[string]string, len(props))
		for propName, propVal := range props {
			strProps[propName] = propVal.value
		}
		converted[pseudoName] = strProps
	}
	return converted
}

// processCSS parses, checks, and applies CSS to the template AST.
//
// Takes cssString (string) which contains the raw CSS to process.
func (p *Premailer) processCSS(cssString string) {
	sourcePath := determineSourcePath(p.tree.SourcePath)

	cached := p.resolveRuleSet(cssString, sourcePath)

	p.tree.Diagnostics = appendDiagnosticCopies(p.tree.Diagnostics, cached.parseDiagnostics)
	p.tree.Diagnostics = appendDiagnosticCopies(p.tree.Diagnostics, cached.processDiagnostics)
	if !p.options.SkipEmailValidation {
		p.tree.Diagnostics = appendDiagnosticCopies(p.tree.Diagnostics, cached.validationDiagnostics)
	}

	p.applyInlineableRules(cached.inlineableRules)
	p.reinsertLeftoverCSSString(cached)

	p.removeAttributesIfConfigured()
}

// reinsertLeftoverCSSString puts the cached leftover CSS (media queries and so on) into a
// <style> tag.
//
// It uses the !important version when Options.MakeLeftoverImportant is set. Both versions
// are printed when the cache entry is built, so no CSS AST is needed here.
//
// Takes cached (*cachedRuleSet) which holds the printed leftover CSS.
func (p *Premailer) reinsertLeftoverCSSString(cached *cachedRuleSet) {
	leftover := cached.leftoverCSSPlain
	if p.options.MakeLeftoverImportant {
		leftover = cached.leftoverCSSImportant
	}
	if leftover == "" {
		return
	}
	p.insertStyleTag(leftover)
}

// resolveRuleSet returns the cached, fully resolved rule set for the CSS, the options
// that change the output, and the source path. On a miss it builds the entry and caches
// it.
//
// Building an entry does all the work that does not depend on the document: parsing,
// ProcessCSS (var() and theme resolution, shorthand expansion, specificity sorting),
// email validation, and printing the leftover CSS both as written and with !important
// forced. Later renders of the same stylesheet skip all of this and only match the rules
// against the document.
//
// Takes cssString (string) which is the combined CSS to resolve.
// Takes sourcePath (string) which names the source in diagnostics.
//
// Returns *cachedRuleSet which is the shared, read-only rule set.
func (p *Premailer) resolveRuleSet(cssString, sourcePath string) *cachedRuleSet {
	key := ruleSetCacheKey{
		css:           cssString,
		options:       optionsCacheKey(p.options),
		sourcePath:    sourcePath,
		hasSourcePath: p.tree.SourcePath != nil,
	}
	cache := p.options.RuleSetCache
	if cache == nil {
		cache = sharedRuleSetCache()
	}
	if hit := cache.get(key); hit != nil {
		return hit
	}
	return cache.put(key, p.buildCachedRuleSet(cssString, sourcePath))
}

// buildCachedRuleSet parses and processes the CSS and returns a rule set that holds no
// reference to the parsed AST.
//
// Takes cssString (string) which is the combined CSS to process.
// Takes sourcePath (string) which names the source in diagnostics.
//
// Returns *cachedRuleSet which is ready to be shared.
func (p *Premailer) buildCachedRuleSet(cssString, sourcePath string) *cachedRuleSet {
	source := logger.Source{Contents: cssString}
	cssAST := css_parser.Parse(p.log, source, css_parser.Options{})
	parseDiagnostics := p.collectParseDiagnostics()

	var processDiagnostics []*ast_domain.Diagnostic
	ruleSet := ProcessCSS(cssAST, p.options, &processDiagnostics, sourcePath)

	var validationDiagnostics []*ast_domain.Diagnostic
	if !p.options.SkipEmailValidation {
		validationDiagnostics = validateEmailCompatibility(ruleSet, sourcePath)
	}

	plain := rulesToCSSString(ruleSet.LeftoverRules, cssAST)
	makeLeftoverRulesImportant(ruleSet.LeftoverRules)
	important := rulesToCSSString(ruleSet.LeftoverRules, cssAST)

	return &cachedRuleSet{
		inlineableRules:       ruleSet.InlineableRules,
		pseudoElementRules:    ruleSet.PseudoElementRules,
		leftoverCSSPlain:      plain,
		leftoverCSSImportant:  important,
		parseDiagnostics:      parseDiagnostics,
		processDiagnostics:    processDiagnostics,
		validationDiagnostics: validationDiagnostics,
	}
}

// collectionData holds data gathered during the first tree walk.
type collectionData struct {
	// cssString holds the combined CSS text to apply; empty means no CSS rules.
	cssString string

	// nodesToRemove holds nodes to remove after processing, such as style tags, comments,
	// and scripts.
	nodesToRemove []*ast_domain.TemplateNode

	// originalInlineStyles maps nodes to their original inline style properties.
	originalInlineStyles map[*ast_domain.TemplateNode]map[string]bool

	// anchorTargets tracks element IDs that are targets of internal anchor links.
	anchorTargets map[string]bool

	// diagnostics collects validation warnings found during the collection phase.
	diagnostics []*ast_domain.Diagnostic
}

// collectAndValidate performs a unified tree walk that collects CSS, nodes to remove,
// inline styles, anchor targets, and validates HTML structure. This consolidates what
// were previously 6+ separate tree walks into a single pass.
//
// Returns *collectionData which contains all collected information.
func (p *Premailer) collectAndValidate() *collectionData {
	data := p.initialiseCollectionData()
	cssBuilder := p.initialiseCSSBuilder()
	sourcePath := determineSourcePath(p.tree.SourcePath)

	p.tree.Walk(p.createCollectionWalker(data, cssBuilder, sourcePath))

	if cssBuilder.Len() > 0 {
		data.cssString = cssBuilder.String()
	}

	p.originalInlineStyles = data.originalInlineStyles
	return data
}

// initialiseCollectionData creates and initialises the collection data structure.
//
// Returns *collectionData which holds the state for CSS inlining operations.
func (*Premailer) initialiseCollectionData() *collectionData {
	return &collectionData{
		cssString:            "",
		nodesToRemove:        make([]*ast_domain.TemplateNode, 0),
		originalInlineStyles: make(map[*ast_domain.TemplateNode]map[string]bool),
		anchorTargets:        make(map[string]bool),
		diagnostics:          make([]*ast_domain.Diagnostic, 0),
	}
}

// initialiseCSSBuilder creates a CSS builder with external CSS if provided.
//
// Returns *strings.Builder which contains the external CSS followed by a newline, or an
// empty builder when no external CSS is configured.
func (p *Premailer) initialiseCSSBuilder() *strings.Builder {
	var cssBuilder strings.Builder

	if p.options.ExternalCSS != "" {
		cssBuilder.WriteString(p.options.ExternalCSS)
		cssBuilder.WriteString(literalNewline)
	}

	return &cssBuilder
}

// createCollectionWalker returns a walker function that processes each node.
//
// Takes data (*collectionData) which stores collected styles and nodes.
// Takes cssBuilder (*strings.Builder) which accumulates extracted CSS.
// Takes sourcePath (string) which identifies the template being processed.
//
// Returns func(*ast_domain.TemplateNode) bool which visits each node, collecting styles
// and validation data, and always returns true to continue.
func (p *Premailer) createCollectionWalker(data *collectionData, cssBuilder *strings.Builder, sourcePath string) func(*ast_domain.TemplateNode) bool {
	return func(node *ast_domain.TemplateNode) bool {
		if !p.options.SkipStyleExtraction {
			p.processStyleNode(node, cssBuilder, data)
			p.collectNodesToRemove(node, data)
		}
		p.captureInlineStyles(node, data)
		if !p.options.SkipEmailValidation {
			p.validateHTMLTag(node, data, sourcePath)
		}
		p.captureAnchorTargets(node, data)
		return true
	}
}

// processStyleNode collects CSS from style nodes and marks them for removal.
//
// Takes node (*ast_domain.TemplateNode) which is the style element to process.
// Takes cssBuilder (*strings.Builder) which accumulates the extracted CSS.
// Takes data (*collectionData) which tracks nodes to remove.
func (*Premailer) processStyleNode(node *ast_domain.TemplateNode, cssBuilder *strings.Builder, data *collectionData) {
	if node.NodeType != ast_domain.NodeElement || node.TagName != "style" {
		return
	}

	if shouldIgnoreStyleNode(node) || shouldSkipStyleNodeMedia(node) {
		return
	}

	content := node.InnerHTML
	if content == "" && len(node.Children) > 0 {
		for _, child := range node.Children {
			if child.NodeType == ast_domain.NodeText {
				content += child.TextContent
			}
		}
	}

	if content != "" {
		cssBuilder.WriteString(content)
		cssBuilder.WriteString(literalNewline)
	}

	data.nodesToRemove = append(data.nodesToRemove, node)
}

// collectNodesToRemove marks comments and scripts for removal.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check for removal.
// Takes data (*collectionData) which accumulates nodes marked for removal.
func (*Premailer) collectNodesToRemove(node *ast_domain.TemplateNode, data *collectionData) {
	if node.NodeType == ast_domain.NodeComment {
		data.nodesToRemove = append(data.nodesToRemove, node)
		return
	}

	if node.NodeType == ast_domain.NodeElement && node.TagName == "script" {
		data.nodesToRemove = append(data.nodesToRemove, node)
	}
}

// captureInlineStyles stores original inline style properties for each element.
//
// Takes node (*ast_domain.TemplateNode) which is the element to inspect.
// Takes data (*collectionData) which holds the collection of original styles.
func (*Premailer) captureInlineStyles(node *ast_domain.TemplateNode, data *collectionData) {
	if node.NodeType != ast_domain.NodeElement {
		return
	}

	styleAttr, ok := node.GetAttribute("style")
	if !ok || styleAttr == "" {
		return
	}

	parsed := parseInlineStyle(styleAttr)
	originalProps := make(map[string]bool, len(parsed))
	for prop := range parsed {
		originalProps[prop] = true
	}
	data.originalInlineStyles[node] = originalProps
}

// validateHTMLTag validates element tags and collects diagnostics.
//
// Takes node (*ast_domain.TemplateNode) which is the node to validate.
// Takes data (*collectionData) which collects the resulting diagnostics.
// Takes sourcePath (string) which identifies the source file for error messages.
func (*Premailer) validateHTMLTag(node *ast_domain.TemplateNode, data *collectionData, sourcePath string) {
	if node.NodeType != ast_domain.NodeElement {
		return
	}

	if diagnostic := createHTMLTagDiagnostic(node, sourcePath); diagnostic != nil {
		data.diagnostics = append(data.diagnostics, diagnostic)
	}
}

// captureAnchorTargets collects IDs referenced by anchor href attributes.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
// Takes data (*collectionData) which stores the collected anchor targets.
func (p *Premailer) captureAnchorTargets(node *ast_domain.TemplateNode, data *collectionData) {
	if !p.options.RemoveIDs {
		return
	}

	if node.NodeType != ast_domain.NodeElement || node.TagName != "a" {
		return
	}

	href, ok := node.GetAttribute("href")
	if !ok {
		return
	}

	targetID, hasPrefix := strings.CutPrefix(href, "#")
	if hasPrefix && targetID != "" {
		data.anchorTargets[targetID] = true
	}
}

// performCleanup runs the final cleanup tasks in a single pass. This combines what were
// previously three or more separate tree walks.
//
// Takes anchorTargets (map[string]bool) which contains IDs that anchors point to.
func (p *Premailer) performCleanup(anchorTargets map[string]bool) {
	if !p.shouldPerformCleanup() {
		return
	}

	p.tree.Walk(p.createCleanupWalker(anchorTargets))
}

// shouldPerformCleanup checks if any cleanup operations are configured.
//
// Returns bool which is true when class removal, ID removal, or link query parameters are
// configured.
func (p *Premailer) shouldPerformCleanup() bool {
	return p.options.RemoveClasses || p.options.RemoveIDs || len(p.options.LinkQueryParams) > 0
}

// createCleanupWalker returns a walker function that performs cleanup on each element.
//
// Takes anchorTargets (map[string]bool) which identifies anchor IDs to preserve.
//
// Returns func(*ast_domain.TemplateNode) bool which walks nodes and applies cleanup
// operations.
func (p *Premailer) createCleanupWalker(anchorTargets map[string]bool) func(*ast_domain.TemplateNode) bool {
	return func(node *ast_domain.TemplateNode) bool {
		if node.NodeType != ast_domain.NodeElement {
			return true
		}

		p.removeClassIfConfigured(node)
		p.removeIDIfConfigured(node, anchorTargets)
		p.appendLinkParamsIfConfigured(node)

		return true
	}
}

// removeClassIfConfigured removes the class attribute if configured.
//
// Takes node (*ast_domain.TemplateNode) which is the node to modify.
func (p *Premailer) removeClassIfConfigured(node *ast_domain.TemplateNode) {
	if p.options.RemoveClasses {
		node.RemoveAttribute("class")
	}
}

// removeIDIfConfigured removes the ID attribute from a node if configured, unless the ID
// is an anchor target.
//
// Takes node (*ast_domain.TemplateNode) which is the node to process.
// Takes anchorTargets (map[string]bool) which contains IDs that are anchor targets and
// should be preserved.
func (p *Premailer) removeIDIfConfigured(node *ast_domain.TemplateNode, anchorTargets map[string]bool) {
	if !p.options.RemoveIDs {
		return
	}

	id, ok := node.GetAttribute("id")
	if !ok {
		return
	}

	if !anchorTargets[id] {
		node.RemoveAttribute("id")
	}
}

// appendLinkParamsIfConfigured appends query parameters to anchor links if configured.
//
// Takes node (*ast_domain.TemplateNode) which is the HTML element to process.
func (p *Premailer) appendLinkParamsIfConfigured(node *ast_domain.TemplateNode) {
	if len(p.options.LinkQueryParams) == 0 || node.TagName != "a" {
		return
	}

	href, ok := node.GetAttribute("href")
	if !ok || shouldSkipLink(href) {
		return
	}

	parsedURL, err := url.Parse(href)
	if err != nil {
		return
	}

	query := parsedURL.Query()
	for key, value := range p.options.LinkQueryParams {
		query.Set(key, value)
	}
	parsedURL.RawQuery = query.Encode()
	node.SetAttribute("href", parsedURL.String())
}

// New creates a Premailer for a given template AST with optional configuration.
//
// Use functional options to configure behaviour: premailer.New(tree,
// premailer.WithKeepBangImportant(true))
//
// Takes tree (*ast_domain.TemplateAST) which is the parsed template to process.
// Takes opts (...Option) which are functional options to configure behaviour.
//
// Returns *Premailer which is ready to inline CSS styles.
func New(tree *ast_domain.TemplateAST, opts ...Option) *Premailer {
	return &Premailer{
		tree:                   tree,
		log:                    logger.NewDeferLog(logger.DeferLogAll, nil),
		options:                applyOptions(opts...),
		originalInlineStyles:   nil,
		inlineParseCache:       nil,
		nextInlinePropertiesID: 0,
	}
}

// parseInlineStyle parses an inline style attribute into a map of properties.
//
// Takes styleAttr (string) which is the style attribute value to parse.
//
// Returns map[string]string which maps property names to their values.
func parseInlineStyle(styleAttr string) map[string]string {
	styles := make(map[string]string)
	if styleAttr == "" {
		return styles
	}
	for remaining := styleAttr; remaining != ""; {
		declaration, rest, _ := ast_domain.CutStyleDeclaration(remaining)
		remaining = rest
		rawProperty, rawValue, ok := strings.Cut(declaration, ":")
		if ok {
			property := strings.TrimSpace(rawProperty)
			value := strings.TrimSpace(rawValue)
			if property != "" && value != "" {
				styles[property] = value
			}
		}
	}
	return styles
}

// determineSourcePath returns the source path for diagnostic reporting.
//
// Takes sourcePath (*string) which points to a custom path, or nil to use the default.
//
// Returns string which is the source path. Defaults to "inline-styles" when sourcePath is
// nil.
func determineSourcePath(sourcePath *string) string {
	if sourcePath != nil {
		return *sourcePath
	}
	return "inline-styles"
}

// shouldIgnoreStyleNode checks if a style node has the data-premailer="ignore" attribute
// set.
//
// Takes node (*ast_domain.TemplateNode) which is the style node to check.
//
// Returns bool which is true if the node should be skipped during processing.
func shouldIgnoreStyleNode(node *ast_domain.TemplateNode) bool {
	value, exists := node.GetAttribute("data-premailer")
	return exists && value == "ignore"
}

// shouldSkipStyleNodeMedia checks if a style node should be skipped based on its media
// attribute.
//
// Only inline styles for "all", "screen", or no media attribute are processed. Style
// nodes with other media types (such as "print") are skipped.
//
// Takes node (*ast_domain.TemplateNode) which is the style node to check.
//
// Returns bool which is true if the node should be skipped.
func shouldSkipStyleNodeMedia(node *ast_domain.TemplateNode) bool {
	media, exists := node.GetAttribute("media")
	return exists && media != "all" && media != "screen"
}

// appendDiagnosticCopies appends a shallow copy of each diagnostic in source to
// destination.
//
// Cached diagnostics are shared by every render of the same stylesheet. Copying them
// means a caller that changes a diagnostic on its own tree cannot change what other
// renders see.
//
// Takes destination ([]*ast_domain.Diagnostic) which receives the copies.
// Takes source ([]*ast_domain.Diagnostic) which holds the shared diagnostics.
//
// Returns []*ast_domain.Diagnostic which is destination with the copies added.
func appendDiagnosticCopies(destination, source []*ast_domain.Diagnostic) []*ast_domain.Diagnostic {
	if len(source) == 0 {
		return destination
	}
	destination = slices.Grow(destination, len(source))
	for _, diagnostic := range source {
		if diagnostic == nil {
			continue
		}
		destination = append(destination, new(*diagnostic))
	}
	return destination
}
