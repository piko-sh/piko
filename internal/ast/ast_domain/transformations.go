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

package ast_domain

import (
	"context"
	"fmt"
	gohtml "html"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/workbudget"
)

const (
	// parallelWalkThresholdBytes is the file size in bytes above which parallel processing
	// is used instead of sequential processing.
	parallelWalkThresholdBytes = 32 * 1024
)

var (
	// expressionParserPool reuses ExpressionParser instances to reduce allocation pressure
	// during template parsing. Wrapped in atomic.Pointer so ResetExpressionParserPool can
	// swap the underlying pool without racing concurrent Get/Put callers.
	expressionParserPool atomic.Pointer[sync.Pool]

	// forceSequentialProcessing overrides parallel processing when set, forcing all AST
	// transformations to run sequentially.
	forceSequentialProcessing atomic.Bool

	// rawStringDirectives defines directives whose values are raw strings, not expressions.
	// These directives skip expression parsing and keep RawExpression as-is.
	rawStringDirectives = map[DirectiveType]bool{ //nolint:exhaustive // exhaustive case-set intentionally partial; missing entries are no-ops
		DirectiveRef:      true,
		DirectiveSlot:     true,
		DirectiveTimeline: true,
	}
)

// keyAssigner assigns unique keys to template parts during AST processing.
type keyAssigner struct {
	// tree is the parsed syntax tree of the documentation template.
	tree *TemplateAST

	// sourcePath is the path to the file where the issue was found.
	sourcePath string

	// contextKeys maps each context key name to its next available index.
	contextKeys map[string]int

	// defaultParts holds the template parts used when no context overrides apply.
	defaultParts []TemplateLiteralPart
}

// assignKeysAndProcessDirectives performs a tree walk that assigns keys to all nodes in a
// single pass.
//
// Takes sourcePath (string) which is the file path for error reporting.
// Takes tree (*TemplateAST) which is the template tree to process.
func (ka *keyAssigner) assignKeysAndProcessDirectives(sourcePath string, tree *TemplateAST) {
	currentContextParts := ka.defaultParts

	for _, root := range ka.tree.RootNodes {
		if root.GetDirective(DirectiveContext) != nil && root.GetDirective(DirectiveContext).Expression != nil {
			currentContextParts = ka.getKeyParts(root.GetDirective(DirectiveContext).Expression)
		}

		key := ka.getContextKey(currentContextParts)
		index := ka.contextKeys[key]
		ka.contextKeys[key]++

		basePath := append(slices.Clone(currentContextParts), TemplateLiteralPart{
			Expression:       nil,
			Literal:          fmt.Sprintf(".%d", index),
			IsLiteral:        true,
			RelativeLocation: Location{},
			LoopItemDepth:    0,
		})
		userKeyExpr := ka.getUserKeyExpression(root)

		if userKeyExpr != nil && root.GetDirective(DirectiveFor) == nil {
			root.Key = userKeyExpr
		} else if userKeyExpr != nil {
			pathWithKey := append(slices.Clone(basePath), TemplateLiteralPart{
				Expression:       nil,
				Literal:          ".",
				IsLiteral:        true,
				RelativeLocation: Location{},
				LoopItemDepth:    0,
			})
			pathWithKey = append(pathWithKey, loopItemKeyParts(root, userKeyExpr, basePath, ka.getKeyParts(userKeyExpr))...)
			root.Key = buildExpressionFromParts(pathWithKey, root.Location)
		} else {
			root.Key = buildExpressionFromParts(basePath, root.Location)
		}

		ka.assignChildKeysAndProcessDirectives(root, sourcePath, tree)
	}
}

// assignChildKeysAndProcessDirectives assigns keys to children in a recursive walk.
//
// Takes parent (*TemplateNode) which is the node whose children need processing.
// Takes sourcePath (string) which is the file path for error reporting.
// Takes tree (*TemplateAST) which is the template tree for diagnostics.
func (ka *keyAssigner) assignChildKeysAndProcessDirectives(parent *TemplateNode, sourcePath string, tree *TemplateAST) {
	parentPathParts := ka.getPathPartsFromKey(parent.Key)

	for i, child := range parent.Children {
		var childBasePath []TemplateLiteralPart
		userKeyExpr := ka.getUserKeyExpression(child)

		if child.GetDirective(DirectiveContext) != nil && child.GetDirective(DirectiveContext).Expression != nil {
			childBasePath = ka.getKeyParts(child.GetDirective(DirectiveContext).Expression)
		} else {
			childBasePath = append(slices.Clone(parentPathParts), TemplateLiteralPart{
				Expression:       nil,
				Literal:          fmt.Sprintf(":%d", i),
				IsLiteral:        true,
				RelativeLocation: Location{},
				LoopItemDepth:    0,
			})
		}

		if userKeyExpr != nil {
			pathWithKey := append(slices.Clone(childBasePath), TemplateLiteralPart{
				Expression:       nil,
				Literal:          ".",
				IsLiteral:        true,
				RelativeLocation: Location{},
				LoopItemDepth:    0,
			})
			pathWithKey = append(pathWithKey, loopItemKeyParts(child, userKeyExpr, childBasePath, ka.getKeyParts(userKeyExpr))...)
			child.Key = buildExpressionFromParts(pathWithKey, child.Location)
		} else {
			child.Key = buildExpressionFromParts(childBasePath, child.Location)
		}

		ka.assignChildKeysAndProcessDirectives(child, sourcePath, tree)
	}
}

// getPathPartsFromKey converts a key Expression into a slice of path parts for use in
// recursion.
//
// Takes keyExpr (Expression) which is the key to convert into path parts.
//
// Returns []TemplateLiteralPart which holds the path parts for recursion.
func (*keyAssigner) getPathPartsFromKey(keyExpr Expression) []TemplateLiteralPart {
	if keyExpr == nil {
		return nil
	}
	switch v := keyExpr.(type) {
	case *StringLiteral:
		return []TemplateLiteralPart{{
			Expression:       nil,
			Literal:          v.Value,
			IsLiteral:        true,
			RelativeLocation: Location{},
			LoopItemDepth:    0,
		}}
	case *TemplateLiteral:
		return v.Parts
	default:
		return []TemplateLiteralPart{{
			Expression:       v,
			Literal:          "",
			IsLiteral:        false,
			RelativeLocation: Location{},
			LoopItemDepth:    0,
		}}
	}
}

// getUserKeyExpression extracts the key expression from a template node.
//
// Takes node (*TemplateNode) which is the node to get the key from.
//
// Returns Expression which is the key expression, or nil if none is found.
func (*keyAssigner) getUserKeyExpression(node *TemplateNode) Expression {
	if node.GetDirective(DirectiveKey) != nil && node.GetDirective(DirectiveKey).Expression != nil {
		return node.GetDirective(DirectiveKey).Expression
	}
	if node.GetDirective(DirectiveFor) != nil {
		if forInExpr, ok := node.GetDirective(DirectiveFor).Expression.(*ForInExpression); ok {
			if forInExpr.IndexVariable != nil {
				return forInExpr.IndexVariable
			}
			if forInExpr.ItemVariable != nil {
				return forInExpr.ItemVariable
			}
		}
		return &Identifier{
			GoAnnotations:    nil,
			Name:             "index",
			RelativeLocation: Location{},
			SourceLength:     0,
		}
	}
	return nil
}

// getKeyParts extracts the template literal parts from the given expression.
//
// Takes expression (Expression) which is the expression to extract parts from.
//
// Returns []TemplateLiteralPart which contains the path parts from the key.
func (ka *keyAssigner) getKeyParts(expression Expression) []TemplateLiteralPart {
	return ka.getPathPartsFromKey(expression)
}

// getContextKey returns the context key for the given template parts.
//
// Takes parts ([]TemplateLiteralPart) which contains the parsed template segments.
//
// Returns string which is the literal value if parts contains a single literal, otherwise
// returns "dctx" as a default key.
func (*keyAssigner) getContextKey(parts []TemplateLiteralPart) string {
	if len(parts) == 1 && parts[0].IsLiteral {
		return parts[0].Literal
	}
	return "dctx"
}

// ResetExpressionParserPool atomically swaps in a fresh expression parser pool for test
// isolation. Safe to call concurrently with Get/Put.
func ResetExpressionParserPool() {
	expressionParserPool.Store(newExpressionParserPool())
}

// newExpressionParserPool builds a fresh sync.Pool whose New func returns a freshly
// constructed ExpressionParser. Used by init and ResetExpressionParserPool.
//
// Returns *sync.Pool which is the freshly constructed pool.
func newExpressionParserPool() *sync.Pool {
	return &sync.Pool{
		New: func() any {
			return NewExpressionParser(context.Background(), "", "")
		},
	}
}

func init() {
	expressionParserPool.Store(newExpressionParserPool())
}

// TidyAST assigns node keys and links conditional chains, skipping nil or already tidied
// trees.
//
// Takes tree (*TemplateAST) which is the parsed template tree to transform.
func TidyAST(ctx context.Context, tree *TemplateAST) {
	_, l := logger_domain.From(ctx, log)
	if tree == nil {
		return
	}
	if tree.Tidied {
		l.Warn(ctx, "TidyAST should only be called once on a given tree.")
		return
	}

	sourcePath := ""
	if tree.SourcePath != nil {
		sourcePath = *tree.SourcePath
	}

	assigner := newKeyAssigner(tree, sourcePath)

	assigner.assignKeysAndProcessDirectives(sourcePath, tree)

	linkIfElseChainsRecursive(tree.RootNodes, tree)

	tree.Tidied = true

	HoistDiagnostics(tree)
}

// setSequentialProcessing enables or disables forced sequential processing.
//
// When enabled, expression parsing always uses the sequential path regardless of file
// size. Use it to ensure deterministic test runs.
//
// Takes enabled (bool) which controls whether sequential processing is forced.
func setSequentialProcessing(enabled bool) {
	forceSequentialProcessing.Store(enabled)
}

// applyTemplateTransformations parses expressions and distributes template directives.
//
// Takes tree (*TemplateAST) which is the parsed template to transform.
//
// Returns error when the context ends before every expression is parsed. The tree is then
// incomplete and must not be used.
func applyTemplateTransformations(ctx context.Context, tree *TemplateAST) error {
	if tree == nil {
		return nil
	}

	if err := parseAllExpressions(ctx, tree); err != nil {
		return err
	}

	tree.Walk(func(node *TemplateNode) bool {
		node.distributeDirectives()
		return true
	})
	return nil
}

// parseAllExpressions parses the expression strings in a template tree.
//
// Takes tree (*TemplateAST) which receives the parsed expressions and diagnostics.
//
// Returns error when cancellation interrupts a parallel parse. Other parallel parse
// failures, including recovered panics, are recorded as diagnostics.
//
// Concurrency: Large templates can be parsed in parallel unless sequential parsing is
// forced.
func parseAllExpressions(ctx context.Context, tree *TemplateAST) error {
	sourcePath := ""
	if tree.SourcePath != nil {
		sourcePath = *tree.SourcePath
	}

	if forceSequentialProcessing.Load() || tree.SourceSize < parallelWalkThresholdBytes {
		var allDiags []*Diagnostic
		tree.Walk(func(node *TemplateNode) bool {
			diagnostics := parseExpressionsForNode(ctx, node, sourcePath)
			if len(diagnostics) > 0 {
				allDiags = append(allDiags, diagnostics...)
			}
			return true
		})
		if len(allDiags) > 0 {
			tree.Diagnostics = append(tree.Diagnostics, allDiags...)
		}
		return nil
	}

	if budget := workbudget.HeldBudget(ctx); budget != nil {
		return parseExpressionsUnderBudget(ctx, budget, tree, sourcePath)
	}

	var mu sync.Mutex
	parseFunction := func(walkCtx context.Context, node *TemplateNode) error {
		diagnostics := parseExpressionsForNode(walkCtx, node, sourcePath)
		if len(diagnostics) > 0 {
			mu.Lock()
			tree.Diagnostics = append(tree.Diagnostics, diagnostics...)
			mu.Unlock()
		}
		return nil
	}
	return reportExpressionParseFailure(ctx, tree, tree.ParallelWalk(ctx, runtime.NumCPU(), parseFunction), sourcePath)
}

// parseExpressionsUnderBudget parses expressions with the task's work budget and records
// diagnostics in node order.
//
// Takes budget (*workbudget.Budget) which bounds the fan-out.
// Takes tree (*TemplateAST) which is the tree to parse.
// Takes sourcePath (string) which identifies the template in diagnostics.
//
// Returns error when the context ends before every chunk was parsed.
func parseExpressionsUnderBudget(ctx context.Context, budget *workbudget.Budget, tree *TemplateAST, sourcePath string) error {
	var nodes []*TemplateNode
	tree.Walk(func(node *TemplateNode) bool {
		nodes = append(nodes, node)
		return true
	})
	chunkSize := max(1, (len(nodes)+budget.Capacity()-1)/budget.Capacity())
	chunks := slices.Collect(slices.Chunk(nodes, chunkSize))
	diagnosticsByChunk := make([][]*Diagnostic, len(chunks))
	group, groupCtx := budget.NewGroup(ctx)
	for index, chunk := range chunks {
		group.Go(groupCtx, func(taskCtx context.Context) error {
			for _, node := range chunk {
				diagnosticsByChunk[index] = append(diagnosticsByChunk[index], parseExpressionsForNode(taskCtx, node, sourcePath)...)
			}
			return nil
		})
	}
	waitErr := group.Wait()
	for _, diagnostics := range diagnosticsByChunk {
		tree.Diagnostics = append(tree.Diagnostics, diagnostics...)
	}
	return reportExpressionParseFailure(ctx, tree, waitErr, sourcePath)
}

// reportExpressionParseFailure handles an incomplete expression parse.
//
// Cancellation takes precedence and adds no diagnostic. Other failures, including
// recovered panics, produce an error diagnostic at the start of the template.
//
// Takes tree (*TemplateAST) which receives any non-cancellation diagnostic.
// Takes err (error) which is what stopped the parse, or nil when it finished.
// Takes sourcePath (string) which identifies the template.
//
// Returns error which is the wrapped cancellation cause, or nil otherwise.
func reportExpressionParseFailure(ctx context.Context, tree *TemplateAST, err error, sourcePath string) error {
	if cause := context.Cause(ctx); cause != nil {
		return fmt.Errorf("parsing template expressions of %q: %w", sourcePath, cause)
	}
	if err == nil {
		return nil
	}
	tree.Diagnostics = append(tree.Diagnostics, NewDiagnostic(Error,
		fmt.Sprintf("Template expressions could not all be parsed: %v", err),
		"", Location{Line: 1, Column: 1}, sourcePath))
	return nil
}

// parseExpressionsForNode parses all expressions within a single template node.
//
// Takes node (*TemplateNode) which contains directives, dynamic attributes, and rich text
// to parse. The parser leaves an element's directives in its slots, in source order,
// until distributeDirectives sorts them.
// Takes sourcePath (string) which identifies the source file for diagnostics.
//
// Returns []*Diagnostic which contains any parsing errors found in the node.
func parseExpressionsForNode(ctx context.Context, node *TemplateNode, sourcePath string) []*Diagnostic {
	allNodeDiags := parseDirectiveExpressionsForNode(ctx, node, sourcePath)

	for i := range node.DynamicAttributes() {
		if diagnostics := parseExpressionForDynamicAttribute(ctx, &node.DynamicAttributes()[i], sourcePath); len(diagnostics) > 0 {
			allNodeDiags = append(allNodeDiags, diagnostics...)
		}
	}

	for i := range node.RichText() {
		part := &node.RichText()[i]
		if !part.IsLiteral && part.RawExpression != "" {
			if diagnostics := parseExpressionForTextPart(ctx, part, sourcePath); len(diagnostics) > 0 {
				allNodeDiags = append(allNodeDiags, diagnostics...)
			}
		}
	}

	return allNodeDiags
}

// parseAndSetExpression parses a raw expression string and sets it on a target using the
// given callback.
//
// Takes rawExpr (string) which is the expression text to parse.
// Takes location (Location) which specifies where the expression appears.
// Takes sourcePath (string) which identifies the source file.
// Takes setExpr (func(...)) which receives the parsed expression on success.
//
// Returns []*Diagnostic which contains any parse warnings or errors.
func parseAndSetExpression(ctx context.Context, rawExpr string, location Location, sourcePath string, setExpr func(Expression)) []*Diagnostic {
	if rawExpr == "" {
		return nil
	}

	parser, ok := expressionParserPool.Load().Get().(*ExpressionParser)
	if !ok {
		_, l := logger_domain.From(ctx, log)
		l.Error(ctx, "expressionParserPool returned unexpected type, allocating new instance")
		parser = &ExpressionParser{}
	}
	defer expressionParserPool.Load().Put(parser)

	expressionToParse := gohtml.UnescapeString(rawExpr)
	parser.Reset(ctx, expressionToParse, sourcePath)
	parsed, diagnostics := parser.ParseExpression(ctx)

	if len(diagnostics) > 0 {
		adjustDiagnosticLocations(diagnostics, location, rawExpr)
	}

	if HasErrors(diagnostics) || parsed == nil {
		return diagnostics
	}

	setExpr(parsed)
	return diagnostics
}

// parseDirectiveExpressionsForNode parses the expressions of a node's directives, those
// in its slots first and then its unslotted ones.
//
// Takes node (*TemplateNode) which holds the directives.
// Takes sourcePath (string) which identifies the source file for diagnostics.
//
// Returns diagnostics ([]*Diagnostic) which contains any parsing errors found in the
// directives.
func parseDirectiveExpressionsForNode(ctx context.Context, node *TemplateNode, sourcePath string) (diagnostics []*Diagnostic) {
	for _, slot := range node.directives {
		diagnostics = append(diagnostics, parseExpressionForDirective(ctx, slot.directive, sourcePath)...)
	}
	for i := range node.Directives() {
		diagnostics = append(diagnostics, parseExpressionForDirective(ctx, &node.Directives()[i], sourcePath)...)
	}
	return diagnostics
}

// parseExpressionForDirective sets a directive's expression, validating raw-string
// directives without parsing them.
//
// Takes d (*Directive) which is the directive to parse.
// Takes sourcePath (string) which is the path to the source file.
//
// Returns []*Diagnostic which contains any parsing errors found.
func parseExpressionForDirective(ctx context.Context, d *Directive, sourcePath string) []*Diagnostic {
	if d.RawExpression == "" && d.Type == DirectiveElse {
		return nil
	}
	if rawStringDirectives[d.Type] {
		return validateRawStringDirective(d, sourcePath)
	}
	return parseAndSetExpression(ctx, d.RawExpression, d.Location, sourcePath, func(expression Expression) {
		d.Expression = expression
	})
}

// validateRawStringDirective checks directives that use raw string values instead of
// expressions (e.g. p-ref).
//
// Takes d (*Directive) which is the directive to check.
// Takes sourcePath (string) which is the path to the source file for error reporting.
//
// Returns []*Diagnostic which contains any errors found during checking.
func validateRawStringDirective(d *Directive, sourcePath string) []*Diagnostic {
	switch d.Type {
	case DirectiveRef:
		return validateRefDirective(d, sourcePath)
	case DirectiveSlot:
		return validateSlotDirective(d, sourcePath)
	default:
		return nil
	}
}

// validateRefDirective validates and normalises a p-ref directive value.
//
// The value must be a valid JavaScript identifier. Whitespace is trimmed and the
// normalised value is stored back in RawExpression so consumers do not need to trim
// repeatedly.
//
// Takes d (*Directive) which is the directive to validate and normalise.
// Takes sourcePath (string) which is the path to the source file for diagnostics.
//
// Returns []*Diagnostic which contains any validation errors found.
func validateRefDirective(d *Directive, sourcePath string) []*Diagnostic {
	d.RawExpression = strings.TrimSpace(d.RawExpression)

	if d.RawExpression == "" {
		return []*Diagnostic{
			NewDiagnosticWithCode(Error, "p-ref value cannot be empty", d.RawExpression, CodeInvalidDirectiveValue, d.Location, sourcePath),
		}
	}

	if !IsValidJSIdentifier(d.RawExpression) {
		return []*Diagnostic{
			NewDiagnosticWithCode(
				Error,
				fmt.Sprintf("p-ref value %q must be a valid JavaScript identifier (letters, numbers, _, $; cannot start with number)", d.RawExpression),
				d.RawExpression, CodeInvalidDirectiveValue, d.Location, sourcePath,
			),
		}
	}

	return nil
}

// validateSlotDirective validates and normalises a p-slot directive value. Whitespace is
// trimmed and the normalised value is stored back in RawExpression.
//
// Takes d (*Directive) which is the directive to validate and normalise.
// Takes sourcePath (string) which is the path to the source file for diagnostics.
//
// Returns []*Diagnostic which contains any validation errors found.
func validateSlotDirective(d *Directive, sourcePath string) []*Diagnostic {
	d.RawExpression = strings.TrimSpace(d.RawExpression)

	if d.RawExpression == "" {
		return []*Diagnostic{
			NewDiagnosticWithCode(Error, "p-slot value cannot be empty", d.RawExpression, CodeInvalidDirectiveValue, d.Location, sourcePath),
		}
	}

	return nil
}

// parseExpressionForDynamicAttribute parses the raw expression of a dynamic attribute and
// stores the parsed result.
//
// Takes da (*DynamicAttribute) which holds the raw expression to parse.
// Takes sourcePath (string) which is the path to the source file for error messages.
//
// Returns []*Diagnostic which contains any parsing errors found.
func parseExpressionForDynamicAttribute(ctx context.Context, da *DynamicAttribute, sourcePath string) []*Diagnostic {
	return parseAndSetExpression(ctx, da.RawExpression, da.Location, sourcePath, func(expression Expression) {
		da.Expression = expression
	})
}

// parseExpressionForTextPart parses the raw expression in a text part and stores the
// result.
//
// Takes part (*TextPart) which contains the raw expression to parse.
// Takes sourcePath (string) which gives the source file path for error messages.
//
// Returns []*Diagnostic which contains any parsing errors found.
func parseExpressionForTextPart(ctx context.Context, part *TextPart, sourcePath string) []*Diagnostic {
	return parseAndSetExpression(ctx, part.RawExpression, part.Location, sourcePath, func(expression Expression) {
		part.Expression = expression
	})
}

// adjustDiagnosticLocations updates diagnostic positions from value-relative to
// document-relative coordinates.
//
// Takes diagnostics ([]*Diagnostic) which contains the diagnostics to update.
// Takes baseLocation (Location) which specifies the starting position in the document.
// Takes rawValue (string) which provides the raw text for counting lines.
func adjustDiagnosticLocations(diagnostics []*Diagnostic, baseLocation Location, rawValue string) {
	lineCount := 0
	for _, diagnostic := range diagnostics {
		errLineInValue := diagnostic.Location.Line
		errColInValue := diagnostic.Location.Column

		if errLineInValue == 1 {
			diagnostic.Location.Line = baseLocation.Line
			diagnostic.Location.Column = baseLocation.Column + errColInValue - 1
		} else if errLineInValue > 1 {
			if lineCount == 0 {
				lineCount = strings.Count(rawValue, "\n") + 1
			}
			if int(errLineInValue) <= lineCount {
				diagnostic.Location.Line = baseLocation.Line + errLineInValue - 1
				diagnostic.Location.Column = errColInValue
			}
		}
	}
}

// newKeyAssigner creates a key assigner for the given template tree.
//
// Takes tree (*TemplateAST) which is the parsed template to assign keys to.
// Takes sourcePath (string) which is the path to the source file.
//
// Returns *keyAssigner which is ready to use with default settings.
func newKeyAssigner(tree *TemplateAST, sourcePath string) *keyAssigner {
	return &keyAssigner{
		tree:        tree,
		sourcePath:  sourcePath,
		contextKeys: make(map[string]int),
		defaultParts: []TemplateLiteralPart{{
			Expression:       nil,
			Literal:          "r",
			IsLiteral:        true,
			RelativeLocation: Location{},
			LoopItemDepth:    0,
		}},
	}
}

// buildExpressionFromParts builds an Expression from template literal parts.
//
// Takes parts ([]TemplateLiteralPart) which contains the template segments to combine.
// Takes baseLocation (Location) which specifies the source position for the result.
//
// Returns Expression which is a StringLiteral when all parts are plain text, the single
// expression when only one dynamic part exists, or a TemplateLiteral when there is a mix
// of both types.
func buildExpressionFromParts(parts []TemplateLiteralPart, baseLocation Location) Expression {
	var cleanedParts []TemplateLiteralPart
	var hasDynamicPart bool
	var builder strings.Builder

	for _, part := range parts {
		if part.IsLiteral {
			builder.WriteString(part.Literal)
		} else {
			hasDynamicPart = true
			if builder.Len() > 0 {
				cleanedParts = append(cleanedParts, TemplateLiteralPart{
					Expression:       nil,
					Literal:          builder.String(),
					IsLiteral:        true,
					RelativeLocation: baseLocation,
					LoopItemDepth:    0,
				})
				builder.Reset()
			}
			cleanedParts = append(cleanedParts, part)
		}
	}
	if builder.Len() > 0 {
		cleanedParts = append(cleanedParts, TemplateLiteralPart{
			Expression:       nil,
			Literal:          builder.String(),
			IsLiteral:        true,
			RelativeLocation: baseLocation,
			LoopItemDepth:    0,
		})
	}

	if !hasDynamicPart {
		if len(cleanedParts) > 0 {
			return &StringLiteral{GoAnnotations: nil, Value: cleanedParts[0].Literal, RelativeLocation: baseLocation, SourceLength: 0}
		}
		return &StringLiteral{GoAnnotations: nil, Value: "", RelativeLocation: baseLocation, SourceLength: 0}
	}

	if len(cleanedParts) == 1 && !cleanedParts[0].IsLiteral {
		return cleanedParts[0].Expression
	}
	return &TemplateLiteral{GoAnnotations: nil, Parts: cleanedParts, RelativeLocation: baseLocation, SourceLength: 0}
}

// AssignIfElseChainIDs assigns non-zero ChainID values across all p-if, p-else-if, and
// p-else chains in rootNodes so downstream stages can link branches without reading
// hydration keys.
//
// Takes rootNodes ([]*TemplateNode) which are the root nodes of the template tree.
func AssignIfElseChainIDs(rootNodes []*TemplateNode) {
	var nextChainID uint32 = 1
	assignIfElseChainIDsRecursive(rootNodes, &nextChainID)
}

// assignIfElseChainIDsRecursive assigns IDs to linked conditional chains throughout a
// subtree.
//
// Takes siblings ([]*TemplateNode) which contains the roots to visit.
// Takes nextChainID (*uint32) which advances with each new chain.
func assignIfElseChainIDsRecursive(siblings []*TemplateNode, nextChainID *uint32) {
	var currentIfNode *TemplateNode
	var currentChainID uint32
	var previousIfChainID uint32

	for _, node := range siblings {
		currentIfNode, currentChainID, previousIfChainID = assignChainIDForNode(
			node,
			currentIfNode,
			currentChainID,
			previousIfChainID,
			nextChainID,
		)
		if len(node.Children) > 0 {
			assignIfElseChainIDsRecursive(node.Children, nextChainID)
		}
	}
}

// assignChainIDForNode assigns a chain ID and tracks the open chain for the next sibling.
//
// Takes node (*TemplateNode) which is the current sibling.
// Takes currentIfNode (*TemplateNode) which starts the open chain, or nil.
// Takes currentChainID (uint32) which identifies the open chain.
// Takes previousIfChainID (uint32) which holds the opening directive's original ID.
// Takes nextChainID (*uint32) which advances when a new chain starts.
//
// Returns *TemplateNode which starts the remaining open chain, or nil.
// Returns uint32 which identifies that chain, or zero when closed.
// Returns uint32 which holds its original ID, or zero when closed.
func assignChainIDForNode(
	node *TemplateNode,
	currentIfNode *TemplateNode,
	currentChainID uint32,
	previousIfChainID uint32,
	nextChainID *uint32,
) (nextIfNode *TemplateNode, nextChain, nextPreviousChain uint32) {
	if breaksIfElseChain(node) {
		return nil, 0, 0
	}
	if ifDir := node.GetDirective(DirectiveIf); ifDir != nil {
		priorChainID := ifDir.ChainID
		chainID := *nextChainID
		*nextChainID++
		ifDir.ChainID = chainID
		return node, chainID, priorChainID
	}
	if elseIfDir := node.GetDirective(DirectiveElseIf); elseIfDir != nil {
		if currentIfNode != nil && isLinkedChainBranch(elseIfDir, currentIfNode, previousIfChainID) {
			elseIfDir.ChainID = currentChainID
			return currentIfNode, currentChainID, previousIfChainID
		}
		return nil, 0, 0
	}
	if elseDir := node.GetDirective(DirectiveElse); elseDir != nil {
		if currentIfNode != nil && isLinkedChainBranch(elseDir, currentIfNode, previousIfChainID) {
			elseDir.ChainID = currentChainID
		}
		return nil, 0, 0
	}
	return currentIfNode, currentChainID, previousIfChainID
}

// isLinkedChainBranch matches a conditional branch to its opening node.
//
// When both original IDs are nonzero, they must match. Otherwise both keys must exist and
// match.
//
// Takes branchDir (*Directive) which represents the candidate branch.
// Takes startIfNode (*TemplateNode) which starts the chain.
// Takes previousIfChainID (uint32) which holds the opening directive's original ID.
//
// Returns bool which reports whether the branch belongs to the chain.
func isLinkedChainBranch(branchDir *Directive, startIfNode *TemplateNode, previousIfChainID uint32) bool {
	if previousIfChainID != 0 && branchDir.ChainID != 0 {
		return branchDir.ChainID == previousIfChainID
	}
	return branchDir.ChainKey != nil && startIfNode.Key != nil && branchDir.ChainKey.String() == startIfNode.Key.String()
}

// linkIfElseChains walks a list of sibling nodes and links `p-else-if` and `p-else`
// directives to their preceding `p-if` node using both `ChainKey` and `ChainID`.
//
// Takes siblings ([]*TemplateNode) which is the list of sibling nodes to link.
// Takes nextChainID (*uint32) which supplies and receives the next unused chain ID.
func linkIfElseChains(siblings []*TemplateNode, _ *TemplateAST, nextChainID *uint32) {
	var currentIfNode *TemplateNode
	var currentChainID uint32

	for _, node := range siblings {
		if breaksIfElseChain(node) {
			currentIfNode = nil
			currentChainID = 0
			continue
		}

		if ifDir := node.GetDirective(DirectiveIf); ifDir != nil {
			currentChainID = *nextChainID
			*nextChainID++
			ifDir.ChainID = currentChainID
			currentIfNode = node
			continue
		}

		if elseIfDir := node.GetDirective(DirectiveElseIf); elseIfDir != nil {
			if currentIfNode != nil {
				elseIfDir.ChainID = currentChainID
			}
			currentIfNode = linkElseIfToChain(node, currentIfNode)
			continue
		}

		if elseDir := node.GetDirective(DirectiveElse); elseDir != nil {
			if currentIfNode != nil {
				elseDir.ChainID = currentChainID
			}
			linkElseToChain(node, currentIfNode)
			currentIfNode = nil
			currentChainID = 0
			continue
		}
	}
}

// linkIfElseChainsRecursive links if-else-elseif directive chains throughout the tree by
// walking siblings and their children.
//
// Takes siblings ([]*TemplateNode) which is the list of sibling nodes to process.
// Takes tree (*TemplateAST) which is the template tree for context.
func linkIfElseChainsRecursive(siblings []*TemplateNode, tree *TemplateAST) {
	var nextChainID uint32 = 1
	linkIfElseChainsWalk(siblings, tree, &nextChainID)
}

// linkIfElseChainsWalk links conditional branches throughout a subtree.
//
// Takes siblings ([]*TemplateNode) which contains the roots to visit.
// Takes tree (*TemplateAST) which contains the nodes.
// Takes nextChainID (*uint32) which advances with each new chain.
func linkIfElseChainsWalk(siblings []*TemplateNode, tree *TemplateAST, nextChainID *uint32) {
	linkIfElseChains(siblings, tree, nextChainID)

	for _, node := range siblings {
		if len(node.Children) > 0 {
			linkIfElseChainsWalk(node.Children, tree, nextChainID)
		}
	}
}

// breaksIfElseChain checks whether a node breaks an if-else chain.
//
// A node breaks the chain if it is an element without any conditional directives, or if
// it is neither a comment nor whitespace-only text.
//
// Takes node (*TemplateNode) which is the node to check.
//
// Returns bool which is true if the node breaks the chain.
func breaksIfElseChain(node *TemplateNode) bool {
	if node.NodeType == NodeElement {
		return node.GetDirective(DirectiveIf) == nil && node.GetDirective(DirectiveElseIf) == nil && node.GetDirective(DirectiveElse) == nil
	}
	return node.NodeType != NodeComment && !node.IsWhitespaceOnlyText()
}

// linkElseIfToChain connects an else-if node to an existing if-else chain.
//
// Takes node (*TemplateNode) which is the else-if node to add to the chain.
// Takes currentIfNode (*TemplateNode) which is the if node that starts the chain.
//
// Returns *TemplateNode which is the linked node, or nil if currentIfNode is nil.
func linkElseIfToChain(node *TemplateNode, currentIfNode *TemplateNode) *TemplateNode {
	if currentIfNode == nil {
		return nil
	}

	chainKey := getChainKey(currentIfNode)
	if chainKey != nil {
		node.GetDirective(DirectiveElseIf).ChainKey = chainKey
	}

	return node
}

// linkElseToChain connects a p-else node to an existing if-else chain.
//
// Takes node (*TemplateNode) which is the p-else node to link.
// Takes currentIfNode (*TemplateNode) which is the first node in the chain.
func linkElseToChain(node *TemplateNode, currentIfNode *TemplateNode) {
	if currentIfNode == nil {
		return
	}

	chainKey := getChainKey(currentIfNode)
	if chainKey != nil {
		node.GetDirective(DirectiveElse).ChainKey = chainKey
	}
}

// getChainKey returns the chain key from an if or else-if node.
//
// Takes node (*TemplateNode) which is the node to get the chain key from.
//
// Returns Expression which is the chain key, or nil if the node has no p-if or p-else-if
// directive.
func getChainKey(node *TemplateNode) Expression {
	if node.GetDirective(DirectiveIf) != nil {
		return node.Key
	}
	if node.GetDirective(DirectiveElseIf) != nil {
		return node.GetDirective(DirectiveElseIf).ChainKey
	}
	return nil
}

// loopItemKeyParts marks item-variable key parts with the depth of their item-keyed loop.
//
// Takes node (*TemplateNode) which is the node being keyed.
// Takes userKeyExpr (Expression) which is the expression the node is keyed by.
// Takes basePath ([]TemplateLiteralPart) which is the key path the node inherits.
// Takes parts ([]TemplateLiteralPart) which are the parts of userKeyExpr.
//
// Returns []TemplateLiteralPart which is parts, marked when the node is keyed by its
// loop's item variable.
func loopItemKeyParts(node *TemplateNode, userKeyExpr Expression, basePath []TemplateLiteralPart, parts []TemplateLiteralPart) []TemplateLiteralPart {
	if node.GetDirective(DirectiveFor) == nil || node.GetDirective(DirectiveKey) != nil {
		return parts
	}
	forIn, ok := node.GetDirective(DirectiveFor).Expression.(*ForInExpression)
	if !ok || forIn.IndexVariable != nil || forIn.ItemVariable == nil || userKeyExpr != Expression(forIn.ItemVariable) {
		return parts
	}
	depth := 1
	for index := range basePath {
		depth = max(depth, basePath[index].LoopItemDepth+1)
	}
	marked := slices.Clone(parts)
	for index := range marked {
		if !marked[index].IsLiteral {
			marked[index].LoopItemDepth = depth
		}
	}
	return marked
}

// ClearLoopItemMarks removes temporary loop-depth marks after annotation.
//
// Takes tree (*TemplateAST) which is the annotated tree. Nil is a no-op.
func ClearLoopItemMarks(tree *TemplateAST) {
	if tree == nil {
		return
	}
	tree.Walk(func(node *TemplateNode) bool {
		if literal, ok := node.Key.(*TemplateLiteral); ok {
			for index := range literal.Parts {
				literal.Parts[index].LoopItemDepth = 0
			}
		}
		return true
	})
}
