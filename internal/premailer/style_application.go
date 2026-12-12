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
	"encoding/binary"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/css_ast"
	"piko.sh/piko/internal/esbuild/css_printer"
	"piko.sh/piko/internal/esbuild/logger"
	"piko.sh/safeconv"
)

// identifiedProperties pairs a shared, read-only property map with a monotonic identifier
// assigned by its producer.
type identifiedProperties struct {
	// properties holds the shared, read-only CSS properties.
	properties map[string]property

	// id identifies the map within its producer, with zero reserved for an absent map.
	id uint32
}

// ruleWindow is the part of ruleMatchIndex.ruleIndices that lists the rules matching one
// node.
type ruleWindow struct {
	// start is the position of the node's first rule index.
	start int

	// length is how many rule indices have been written so far.
	length int

	// count is how many rules match the node.
	count int
}

// ruleMatchIndex records which rules match which nodes. All rule indices are stored in
// one slice, and each node owns a window of it, so building the index needs only a few
// allocations however many nodes there are.
type ruleMatchIndex struct {
	// windows maps each matched node to its window in ruleIndices.
	windows map[*ast_domain.TemplateNode]ruleWindow

	// ruleMatches holds, for each rule, the nodes it matched.
	ruleMatches [][]*ast_domain.TemplateNode

	// ruleIndices holds the indices of the matching rules for every node, in rule order.
	ruleIndices []uint32

	// totalMatches is the total number of (rule, node) matches.
	totalMatches int
}

// htmlTagDiagnosticInfo holds information for creating diagnostics about problematic HTML
// tags.
type htmlTagDiagnosticInfo struct {
	// message is the text shown to the user when this diagnostic is reported.
	message string

	// severity specifies the diagnostic severity level for this HTML tag.
	severity ast_domain.Severity
}

var (
	// problematicHTMLTags maps tag names to their diagnostic information.
	problematicHTMLTags = map[string]htmlTagDiagnosticInfo{
		"script": {
			severity: ast_domain.Warning,
			message:  "The <script> element is a security risk and is universally stripped by email clients. All JavaScript will be removed.",
		},
		"form": {
			severity: ast_domain.Warning,
			message:  "The <form> element is not supported. HTML forms do not work in email clients. Link to a form on a web page instead.",
		},
		"input": {
			severity: ast_domain.Warning,
			message:  "The <input> element is not supported. HTML forms do not work in email clients. Link to a form on a web page instead.",
		},
		"textarea": {
			severity: ast_domain.Warning,
			message:  "The <textarea> element is not supported. HTML forms do not work in email clients. Link to a form on a web page instead.",
		},
		"select": {
			severity: ast_domain.Warning,
			message:  "The <select> element is not supported. HTML forms do not work in email clients. Link to a form on a web page instead.",
		},
		"option": {
			severity: ast_domain.Warning,
			message:  "The <option> element is not supported. HTML forms do not work in email clients. Link to a form on a web page instead.",
		},
		"button": {
			severity: ast_domain.Warning,
			message:  "The <button> element is not supported. HTML forms do not work in email clients. Link to a form on a web page instead.",
		},
		"iframe": {
			severity: ast_domain.Warning,
			message:  "The <iframe> element is a security risk and is universally stripped by email clients.",
		},
		"object": {
			severity: ast_domain.Warning,
			message:  "The <object> element is a security risk and is universally stripped by email clients.",
		},
		"embed": {
			severity: ast_domain.Warning,
			message:  "The <embed> element is a security risk and is universally stripped by email clients.",
		},
		"applet": {
			severity: ast_domain.Warning,
			message:  "The <applet> element is a security risk and is universally stripped by email clients.",
		},
		"base": {
			severity: ast_domain.Warning,
			message: "The <base> tag is dangerous in HTML emails. It can break all relative links and image paths, " +
				"especially when the email is forwarded or viewed in different clients.",
		},
		"svg": {
			severity: ast_domain.Warning,
			message: "The <svg> element is not supported in major email clients like Gmail and Outlook (Windows). " +
				"It will be stripped. Use a fallback <img> with a PNG or JPG for universal compatibility.",
		},
		"video": {
			severity: ast_domain.Warning,
			message: "The <video> element has very limited support and will not work in most email clients. " +
				"Consider linking to the media file or using an animated GIF as a preview.",
		},
		"audio": {
			severity: ast_domain.Warning,
			message: "The <audio> element has very limited support and will not work in most email clients. " +
				"Consider linking to the media file or using an animated GIF as a preview.",
		},
		"source": {
			severity: ast_domain.Warning,
			message: "The <source> element has very limited support and will not work in most email clients. " +
				"Consider linking to the media file or using an animated GIF as a preview.",
		},
		"canvas": {
			severity: ast_domain.Warning,
			message:  "The interactive <canvas> element is not supported in email clients.",
		},
		"details": {
			severity: ast_domain.Warning,
			message:  "The interactive <details> element is not supported in email clients.",
		},
		"summary": {
			severity: ast_domain.Warning,
			message:  "The interactive <summary> element is not supported in email clients.",
		},
		"center": {
			severity: ast_domain.Info,
			message: "The <center> tag is obsolete. For better compatibility, use the 'align=\"center\"' attribute " +
				"on a containing <table> or <td>, or apply 'text-align: center' via CSS.",
		},
	}
)

// fillWindows gives each node a window in ruleIndices and fills it with the indices of
// the rules that matched the node, in rule order.
func (index *ruleMatchIndex) fillWindows() {
	index.ruleIndices = make([]uint32, index.totalMatches)
	cursor := 0
	for ruleIndex, matchingNodes := range index.ruleMatches {
		for _, node := range matchingNodes {
			window := index.windows[node]
			if window.length == 0 {
				window.start = cursor
				cursor += window.count
			}
			if window.length >= window.count {
				continue
			}
			index.ruleIndices[window.start+window.length] = safeconv.IntToUint32(ruleIndex)
			window.length++
			index.windows[node] = window
		}
	}
}

// resolveSharedProperties builds one property map for each distinct list of matching
// rules, assigns it a monotonic identifier, and gives it to every node with that list.
//
// The key for a list is the little-endian bytes of its rule indices. Looking up a map
// with string(bytes) does not allocate; only the first insert of a key does.
//
// Takes rules ([]styleRule) which contains the sorted CSS rules.
// Takes result (map[*ast_domain.TemplateNode]identifiedProperties) which receives the
// identified map for each node.
func (index *ruleMatchIndex) resolveSharedProperties(
	rules []styleRule,
	result map[*ast_domain.TemplateNode]identifiedProperties,
) {
	uniqueProperties := make(map[string]identifiedProperties)
	var nextID uint32
	var signature []byte
	for _, matchingNodes := range index.ruleMatches {
		for _, node := range matchingNodes {
			if _, done := result[node]; done {
				continue
			}
			window := index.windows[node]
			ruleIndices := index.ruleIndices[window.start : window.start+window.length]
			if len(ruleIndices) == 0 {
				continue
			}

			signature = appendRuleSignature(signature[:0], ruleIndices)
			entry, seen := uniqueProperties[string(signature)]
			if !seen {
				nextID++
				entry = identifiedProperties{
					properties: mergeRuleList(rules, ruleIndices),
					id:         nextID,
				}
				uniqueProperties[string(signature)] = entry
			}
			result[node] = entry
		}
	}
}

// applyInlineableRules finds nodes using the AST query engine and merges styles into
// them. Uses cached original inline styles to avoid walking the tree again.
//
// Takes rules ([]styleRule) which contains the CSS rules to apply inline.
func (p *Premailer) applyInlineableRules(rules []styleRule) {
	originalInlineStyles := p.originalInlineStyles
	if originalInlineStyles == nil {
		originalInlineStyles = make(map[*ast_domain.TemplateNode]map[string]bool)
	}

	matched, diagnostics := matchRulesToNodes(p.tree, rules)
	p.tree.Diagnostics = append(p.tree.Diagnostics, diagnostics...)

	for node, entry := range matched {
		originalProps := originalInlineStyles[node]
		applyMatchedPropertiesToNode(node, entry.properties, originalProps, p.options)
	}
}

// insertStyleTag inserts a style tag with the given CSS into the head element.
//
// Takes cssString (string) which contains the CSS rules to insert.
func (p *Premailer) insertStyleTag(cssString string) {
	head := p.findOrCreateHead()

	styleNode := ast_domain.NewElementNode(literalStyle, nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode(literalNewline + cssString + literalNewline),
	})
	head.Children = append(head.Children, styleNode)
}

// findOrCreateHead finds the head element or creates one if it does not exist.
//
// Returns *ast_domain.TemplateNode which is the existing or newly created head element.
func (p *Premailer) findOrCreateHead() *ast_domain.TemplateNode {
	head := p.tree.Find(func(node *ast_domain.TemplateNode) bool {
		return node.NodeType == ast_domain.NodeElement && node.TagName == "head"
	})

	if head != nil {
		return head
	}

	head = ast_domain.NewElementNode("head", nil, nil)

	html := p.tree.Find(func(node *ast_domain.TemplateNode) bool {
		return node.NodeType == ast_domain.NodeElement && node.TagName == "html"
	})

	if html != nil {
		html.Children = append([]*ast_domain.TemplateNode{head}, html.Children...)
	} else {
		p.tree.RootNodes = append([]*ast_domain.TemplateNode{head}, p.tree.RootNodes...)
	}

	return head
}

// collectParseDiagnostics drains the CSS parser log for replay on cache hits.
//
// Returns []*ast_domain.Diagnostic which holds the error and warning diagnostics.
func (p *Premailer) collectParseDiagnostics() []*ast_domain.Diagnostic {
	messages := p.log.Done()
	if len(messages) == 0 {
		return nil
	}

	sourcePath := "inline <style>"
	if p.tree.SourcePath != nil {
		sourcePath = *p.tree.SourcePath
	}

	var diagnostics []*ast_domain.Diagnostic
	for _, message := range messages {
		var severity ast_domain.Severity
		switch message.Kind {
		case logger.Error:
			severity = ast_domain.Error
		case logger.Warning:
			severity = ast_domain.Warning
		default:
			continue
		}

		var lineText string
		var location ast_domain.Location

		if message.Data.Location != nil {
			lineText = message.Data.Location.LineText
			location = ast_domain.Location{
				Line:   safeconv.IntToInt32(message.Data.Location.Line),
				Column: safeconv.IntToInt32(message.Data.Location.Column + 1),
			}
		}

		diagnostics = append(diagnostics, ast_domain.NewDiagnostic(
			severity,
			message.Data.Text,
			lineText,
			location,
			sourcePath,
		))
	}
	return diagnostics
}

// matchRulesToNodes applies matching rules to each node in rule order.
//
// Nodes with the same ordered matches share a read-only property map.
//
// Takes tree (*ast_domain.TemplateAST) which provides the DOM to query.
// Takes rules ([]styleRule) which contains the sorted CSS rules.
//
// Returns map[*ast_domain.TemplateNode]identifiedProperties which maps each matched node
// to its cascade-resolved properties and monotonic identifier.
// Returns []*ast_domain.Diagnostic which contains any selector parse errors.
func matchRulesToNodes(
	tree *ast_domain.TemplateAST,
	rules []styleRule,
) (map[*ast_domain.TemplateNode]identifiedProperties, []*ast_domain.Diagnostic) {
	index, diagnostics := buildRuleMatchIndex(tree, rules)

	result := make(map[*ast_domain.TemplateNode]identifiedProperties, len(index.windows))
	if index.totalMatches == 0 {
		return result, diagnostics
	}

	index.fillWindows()
	index.resolveSharedProperties(rules, result)
	return result, diagnostics
}

// buildRuleMatchIndex queries every rule once and counts how many rules match each node.
//
// Takes tree (*ast_domain.TemplateAST) which provides the DOM to query.
// Takes rules ([]styleRule) which contains the sorted CSS rules.
//
// Returns *ruleMatchIndex which holds the matches and the count per node.
// Returns []*ast_domain.Diagnostic which contains any selector parse errors.
func buildRuleMatchIndex(
	tree *ast_domain.TemplateAST,
	rules []styleRule,
) (*ruleMatchIndex, []*ast_domain.Diagnostic) {
	var diagnostics []*ast_domain.Diagnostic
	index := &ruleMatchIndex{
		windows:      make(map[*ast_domain.TemplateNode]ruleWindow),
		ruleMatches:  make([][]*ast_domain.TemplateNode, len(rules)),
		ruleIndices:  nil,
		totalMatches: 0,
	}
	for ruleIndex, rule := range rules {
		matchingNodes, queryDiagnostics := ast_domain.QueryAll(tree, rule.selector, "premailer.go")
		if len(queryDiagnostics) > 0 {
			diagnostics = append(diagnostics, queryDiagnostics...)
			continue
		}
		index.ruleMatches[ruleIndex] = matchingNodes
		index.totalMatches += len(matchingNodes)
		for _, node := range matchingNodes {
			window := index.windows[node]
			window.count++
			index.windows[node] = window
		}
	}
	return index, diagnostics
}

// appendRuleSignature appends the little-endian bytes of each rule index to signature.
//
// Takes signature ([]byte) which receives the bytes.
// Takes ruleIndices ([]uint32) which lists the matching rules in order.
//
// Returns []byte which is signature with the bytes added.
func appendRuleSignature(signature []byte, ruleIndices []uint32) []byte {
	for _, ruleIndex := range ruleIndices {
		signature = binary.LittleEndian.AppendUint32(signature, ruleIndex)
	}
	return signature
}

// mergeRuleList builds the property map for a node matched by the given rules, applying
// them in order.
//
// Takes rules ([]styleRule) which contains the sorted CSS rules.
// Takes ruleIndices ([]uint32) which lists the matching rules in order; it must not be
// empty.
//
// Returns map[string]property which holds the merged properties.
func mergeRuleList(rules []styleRule, ruleIndices []uint32) map[string]property {
	nodeProperties := make(map[string]property, len(rules[ruleIndices[0]].properties))
	for _, ruleIndex := range ruleIndices {
		mergeRulePropsInto(nodeProperties, rules[ruleIndex].properties)
	}
	return nodeProperties
}

// mergeRulePropsInto merges a rule's properties into a node property map.
// shouldApplyProperty decides, using !important, whether each property replaces one that
// is already there.
//
// Takes nodeProperties (map[string]property) which is the accumulator being built.
// Takes ruleProperties (map[string]property) which contains the rule's properties.
func mergeRulePropsInto(
	nodeProperties map[string]property,
	ruleProperties map[string]property,
) {
	for propertyName, propertyValue := range ruleProperties {
		var existingProperty *property
		if existing, exists := nodeProperties[propertyName]; exists {
			existingProperty = &existing
		}
		if shouldApplyProperty(propertyName, propertyValue, existingProperty, nil) {
			nodeProperties[propertyName] = propertyValue
		}
	}
}

// matchPseudoRulesToNodes matches pseudo-element CSS rules to template nodes and returns
// the resolved property maps keyed by node and pseudo-element name.
//
// Takes tree (*ast_domain.TemplateAST) which provides the DOM to query.
// Takes rules ([]pseudoElementRule) which contains the sorted pseudo-element rules.
//
// Returns map[*ast_domain.TemplateNode]map[string]map[string]property which maps each
// node to its pseudo-element property values keyed by name then property.
// Returns []*ast_domain.Diagnostic which contains any selector parse errors.
func matchPseudoRulesToNodes(
	tree *ast_domain.TemplateAST,
	rules []pseudoElementRule,
) (map[*ast_domain.TemplateNode]map[string]map[string]property, []*ast_domain.Diagnostic) {
	result := make(map[*ast_domain.TemplateNode]map[string]map[string]property)
	var diagnostics []*ast_domain.Diagnostic

	for _, rule := range rules {
		matchingNodes, diags := ast_domain.QueryAll(tree, rule.selector, "premailer.go")
		if len(diags) > 0 {
			diagnostics = append(diagnostics, diags...)
			continue
		}

		for _, node := range matchingNodes {
			mergePseudoRuleIntoNodeProps(result, node, rule.pseudoElement, rule.properties)
		}
	}

	return result, diagnostics
}

// mergePseudoRuleIntoNodeProps merges a pseudo-element rule's properties into the
// per-node pseudo-element property map, creating entries as needed.
//
// Takes result (map[*ast_domain.TemplateNode]map[string]map[string]property) which is the
// per-node pseudo-element accumulator.
// Takes node (*ast_domain.TemplateNode) which is the matched node.
// Takes pseudoElement (string) which is the pseudo-element name.
// Takes ruleProperties (map[string]property) which contains the rule's properties.
func mergePseudoRuleIntoNodeProps(
	result map[*ast_domain.TemplateNode]map[string]map[string]property,
	node *ast_domain.TemplateNode,
	pseudoElement string,
	ruleProperties map[string]property,
) {
	pseudoMap := result[node]
	if pseudoMap == nil {
		pseudoMap = make(map[string]map[string]property)
		result[node] = pseudoMap
	}
	props := pseudoMap[pseudoElement]
	if props == nil {
		props = make(map[string]property)
		pseudoMap[pseudoElement] = props
	}
	for propertyName, propertyValue := range ruleProperties {
		var existingProperty *property
		if existing, exists := props[propertyName]; exists {
			existingProperty = &existing
		}
		if shouldApplyProperty(propertyName, propertyValue, existingProperty, nil) {
			props[propertyName] = propertyValue
		}
	}
}

// applyMatchedPropertiesToNode writes matched CSS properties to a node's style attribute,
// respecting original inline style priorities.
//
// Takes node (*ast_domain.TemplateNode) which is the element to modify.
// Takes nodeProperties (map[string]property) which contains the cascade-resolved
// properties.
// Takes originalProps (map[string]bool) which tracks properties from the original inline
// style.
// Takes options (*Options) which controls attribute mapping behaviour.
func applyMatchedPropertiesToNode(
	node *ast_domain.TemplateNode,
	nodeProperties map[string]property,
	originalProps map[string]bool,
	options *Options,
) {
	currentStyle, _ := node.GetAttribute(literalStyle)
	styleMap := parseStyleAttribute(currentStyle)

	for propertyName, propertyValue := range nodeProperties {
		var existingProperty *property
		if existing, exists := styleMap[propertyName]; exists {
			existingProperty = &existing
		}

		if shouldApplyProperty(propertyName, propertyValue, existingProperty, originalProps) {
			styleMap[propertyName] = propertyValue
		}
	}

	node.SetAttribute(literalStyle, reconstructStyleAttribute(styleMap))

	if !options.SkipHTMLAttributeMapping {
		ApplyAttributesFromStyle(node, styleMap)
	}
}

// shouldApplyProperty checks if a new CSS property should replace an existing one based
// on CSS priority rules and !important flags.
//
// CSS priority order (highest to lowest):
//  1. Inline styles with !important.
//  2. CSS rules with !important (by specificity).
//  3. Original inline styles (before CSS processing).
//  4. CSS rules (by specificity).
//
// Takes propertyName (string) which is the name of the CSS property.
// Takes newProp (property) which is the new value to consider.
// Takes existingProperty (*property) which is the current value, or nil if the property
// does not exist.
// Takes originalProps (map[string]bool) which tracks properties that were in the original
// inline style.
//
// Returns bool which is true if the new property should replace the existing one.
func shouldApplyProperty(
	propertyName string,
	newProp property,
	existingProperty *property,
	originalProps map[string]bool,
) bool {
	if existingProperty != nil && existingProperty.important && !newProp.important {
		return false
	}

	if originalProps != nil && originalProps[propertyName] && !newProp.important {
		return false
	}

	return true
}

// makeLeftoverRulesImportant sets the Important flag on all CSS declarations within the
// given rules. This means email clients like Gmail respect styles in <style> tags, as
// many only apply styles marked !important.
//
// Takes rules ([]css_ast.Rule) which contains the CSS rules to process.
func makeLeftoverRulesImportant(rules []css_ast.Rule) {
	for i := range rules {
		rule := &rules[i]

		switch r := rule.Data.(type) {
		case *css_ast.RSelector:
			for j := range r.Rules {
				if declaration, ok := r.Rules[j].Data.(*css_ast.RDeclaration); ok {
					declaration.Important = true
				}
			}

		case *css_ast.RAtMedia:
			makeLeftoverRulesImportant(r.Rules)

		case *css_ast.RAtLayer:
			makeLeftoverRulesImportant(r.Rules)
		}
	}
}

// rulesToCSSString converts CSS rules to a string representation.
//
// The printer resolves each url() token through the AST's import records, so the leftover
// AST carries the parsed sheet's records as well as its symbols.
//
// Takes rules ([]css_ast.Rule) which contains the CSS rules to convert.
// Takes cssAST (css_ast.AST) which provides the symbol table and import records for the
// CSS.
//
// Returns string which is the CSS output with colour values converted to hex format for
// email client support.
func rulesToCSSString(rules []css_ast.Rule, cssAST css_ast.AST) string {
	leftoverAST := css_ast.AST{Rules: rules, Symbols: cssAST.Symbols, ImportRecords: cssAST.ImportRecords}
	symbolMap := ast.SymbolMap{SymbolsForSource: [][]ast.Symbol{cssAST.Symbols}}

	options := css_printer.Options{}
	result := css_printer.Print(leftoverAST, symbolMap, options)
	cssString := strings.TrimSpace(string(result.CSS))

	return convertColorValues(cssString)
}

// createHTMLTagDiagnostic creates a diagnostic for an HTML tag that may cause problems in
// email clients, or returns nil if the tag is safe.
//
// Takes node (*ast_domain.TemplateNode) which provides the HTML tag to check.
// Takes sourcePath (string) which identifies the source file for reporting.
//
// Returns *ast_domain.Diagnostic which describes the issue, or nil if the tag is safe.
func createHTMLTagDiagnostic(node *ast_domain.TemplateNode, sourcePath string) *ast_domain.Diagnostic {
	if info, found := problematicHTMLTags[node.TagName]; found {
		return ast_domain.NewDiagnostic(
			info.severity,
			info.message,
			"<"+node.TagName+">",
			node.Location,
			sourcePath,
		)
	}

	return nil
}
