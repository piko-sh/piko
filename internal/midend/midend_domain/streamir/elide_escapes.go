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

package streamir

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// escapeElisionStageName identifies this pass in cancellation errors.
	escapeElisionStageName = "stream escape elision"

	// maxEscapeCheckDepth caps recursive inspection of nested expressions during
	// escape-safety classification.
	maxEscapeCheckDepth = 64

	// pageStateVarName is the generated Go variable name for the root component's Render
	// state struct.
	pageStateVarName = "pageData"

	// partialDataSuffix separates a partial package hash from its invocation key in
	// generated Go state variable names.
	partialDataSuffix = "Data_"

	// remarkCodeEscapeElided marks an OpWriteExpr whose runtime HTML escaping was elided or
	// folded into a static OpLiteral.
	remarkCodeEscapeElided = "escape-elided"

	// decimalIntBase is the base used when formatting folded integer literals.
	decimalIntBase = 10

	// floatFormatBitSize is the bit width used when formatting folded float literals.
	floatFormatBitSize = 64
)

// optEscapeElision rewrites OpWriteExpr instructions with ExprFormatEscapedString when
// their expressions are syntactically proven to require no runtime HTML escaping. Static
// literals fold into OpLiteral instructions so coalesceProgram merges them into
// surrounding HTML, while proven-safe dynamic string expressions switch to
// ExprFormatRawString.
//
// Takes program (*midend_dto.StreamProgram) which receives the rewritten instructions in
// place.
// Takes rawText (*strings.Builder) which receives folded static literal bytes.
// Takes mainComponent (*annotator_dto.VirtualComponent) which supplies SafeStringFields
// for pageData.
// Takes invocations ([]*annotator_dto.PartialInvocation) which index partial state
// variable names.
// Takes components (map[string]*annotator_dto.VirtualComponent) which resolves partial
// components by hashed name.
// Takes remarks (*midend_dto.RemarkSink) which collects opt-in compiler remarks.
//
// Returns error when appending folded static text exceeds uint32 addressing or
// compilation is cancelled.
func optEscapeElision(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	rawText *strings.Builder,
	mainComponent *annotator_dto.VirtualComponent,
	invocations []*annotator_dto.PartialInvocation,
	components map[string]*annotator_dto.VirtualComponent,
	remarks *midend_dto.RemarkSink,
) error {
	if program == nil || len(program.Ops) == 0 {
		return nil
	}

	varComponents := buildEscapeVarComponents(program, mainComponent, invocations, components)
	var loopShadowStack []map[string]struct{}

	for index := range program.Ops {
		if err := checkStreamContextAt(ctx, index, escapeElisionStageName); err != nil {
			return err
		}
		op := &program.Ops[index]
		if advanceEscapeLoopShadow(program, op, &loopShadowStack) {
			continue
		}
		if err := tryElideOpEscape(op, rawText, varComponents, loopShadowStack, remarks); err != nil {
			return err
		}
	}

	return nil
}

// tryElideOpEscape folds a static literal OpWriteExpr into OpLiteral or switches a
// proven-safe dynamic string expression to ExprFormatRawString.
//
// Takes op (*midend_dto.StreamOp) which is the instruction to inspect.
// Takes rawText (*strings.Builder) which receives folded static literal bytes.
// Takes varComponents (map[string]*annotator_dto.VirtualComponent) which resolves
// component SafeStringFields metadata.
// Takes loopShadowStack ([]map[string]struct{}) which holds enclosing loop bindings.
// Takes remarks (*midend_dto.RemarkSink) which collects opt-in compiler remarks.
//
// Returns error when appending folded static text exceeds uint32 addressing.
func tryElideOpEscape(
	op *midend_dto.StreamOp,
	rawText *strings.Builder,
	varComponents map[string]*annotator_dto.VirtualComponent,
	loopShadowStack []map[string]struct{},
	remarks *midend_dto.RemarkSink,
) error {
	if op.Kind != midend_dto.OpWriteExpr || op.Format != midend_dto.ExprFormatEscapedString || op.Expr == nil {
		return nil
	}
	if foldedText, isLiteral := foldEscapedLiteral(op.Expr); isLiteral {
		node := op.Node
		if err := rewriteWriteExprToLiteral(op, rawText, foldedText); err != nil {
			return err
		}
		recordEscapeElisionRemark(remarks, node, "folded static literal into OpLiteral")
		return nil
	}
	if classifyEscapeSafety(op.Expr, varComponents, loopShadowStack, 0) {
		op.Format = midend_dto.ExprFormatRawString
		recordEscapeElisionRemark(remarks, op.Node, "elided runtime HTML escaping for proven-safe string expression")
	}
	return nil
}

// advanceEscapeLoopShadow updates loopShadowStack on OpForBegin and OpForEnd, reporting
// whether op was a loop boundary instruction.
//
// Takes program (*midend_dto.StreamProgram) which holds the instructions and their
// metadata.
// Takes op (*midend_dto.StreamOp) which is the instruction to examine.
// Takes loopShadowStack (*[]map[string]struct{}) which tracks names bound by enclosing
// loops.
//
// Returns bool which reports whether the instruction marks a loop boundary.
func advanceEscapeLoopShadow(
	program *midend_dto.StreamProgram,
	op *midend_dto.StreamOp,
	loopShadowStack *[]map[string]struct{},
) bool {
	switch op.Kind {
	case midend_dto.OpForBegin:
		shadowed := make(map[string]struct{})
		if int(op.MetaIndex) < len(program.ForMetas) {
			addLoopHeaderLocals(*op, program.ForMetas[op.MetaIndex], shadowed)
		}
		*loopShadowStack = append(*loopShadowStack, shadowed)
		return true
	case midend_dto.OpForEnd:
		if len(*loopShadowStack) > 0 {
			*loopShadowStack = (*loopShadowStack)[:len(*loopShadowStack)-1]
		}
		return true
	default:
		return false
	}
}

// buildEscapeVarComponents maps generated Go state variable names (pageData and each
// partial's <pkg>Data_<key>) to their VirtualComponent metadata.
//
// Takes program (*midend_dto.StreamProgram) which holds PartialCalls metadata.
// Takes mainComponent (*annotator_dto.VirtualComponent) which supplies the root pageData
// binding.
// Takes invocations ([]*annotator_dto.PartialInvocation) which supplies fallback partial
// mappings.
// Takes components (map[string]*annotator_dto.VirtualComponent) which maps hashed names
// to components.
//
// Returns map[string]*annotator_dto.VirtualComponent which is keyed by Go variable name.
func buildEscapeVarComponents(
	program *midend_dto.StreamProgram,
	mainComponent *annotator_dto.VirtualComponent,
	invocations []*annotator_dto.PartialInvocation,
	components map[string]*annotator_dto.VirtualComponent,
) map[string]*annotator_dto.VirtualComponent {
	capacity := len(program.PartialCalls) + len(invocations) + 1
	mapping := make(map[string]*annotator_dto.VirtualComponent, capacity)

	if mainComponent != nil {
		mapping[pageStateVarName] = mainComponent
	}

	for index := range program.PartialCalls {
		meta := &program.PartialCalls[index]
		if meta.Component == nil {
			continue
		}
		if varName := partialCallDataVarName(meta); varName != "" {
			mapping[varName] = meta.Component
		}
	}

	addInvocationEscapeComponents(mapping, invocations, components)
	return mapping
}

// addInvocationEscapeComponents populates fallback partial state variable entries from
// invocations and components when not already recorded from program.PartialCalls.
//
// Takes mapping (map[string]*annotator_dto.VirtualComponent) which receives component
// entries for partial state variables.
// Takes invocations ([]*annotator_dto.PartialInvocation) which lists partial calls in the
// template.
// Takes components (map[string]*annotator_dto.VirtualComponent) which maps component
// names to their definitions.
func addInvocationEscapeComponents(
	mapping map[string]*annotator_dto.VirtualComponent,
	invocations []*annotator_dto.PartialInvocation,
	components map[string]*annotator_dto.VirtualComponent,
) {
	if len(components) == 0 {
		return
	}
	for _, invocation := range invocations {
		if invocation == nil || invocation.PartialHashedName == "" || invocation.InvocationKey == "" {
			continue
		}
		component := components[invocation.PartialHashedName]
		if component == nil {
			continue
		}
		varName := invocation.PartialHashedName + partialDataSuffix + invocation.InvocationKey
		if _, exists := mapping[varName]; !exists {
			mapping[varName] = component
		}
	}
}

// partialCallDataVarName returns the generated Go state variable name for one
// StreamPartialCallMeta entry, or empty when incomplete.
//
// Takes meta (*midend_dto.StreamPartialCallMeta) which holds partial call metadata.
//
// Returns string which has the form "<hashedName>Data_<invocationKey>", or empty.
func partialCallDataVarName(meta *midend_dto.StreamPartialCallMeta) string {
	if meta == nil {
		return ""
	}
	pkgName := ""
	if meta.Invocation != nil && meta.Invocation.PartialHashedName != "" {
		pkgName = meta.Invocation.PartialHashedName
	} else if meta.Component != nil {
		pkgName = meta.Component.HashedName
	}
	key := meta.InvocationKey
	if key == "" && meta.Invocation != nil {
		key = meta.Invocation.InvocationKey
	}
	if pkgName == "" || key == "" {
		return ""
	}
	return pkgName + partialDataSuffix + key
}

// foldEscapedLiteral folds a compile-time literal expression into its exact HTML-escaped
// text representation.
//
// Takes expression (ast_domain.Expression) which is the OpWriteExpr expression.
//
// Returns string which holds the escaped text.
// Returns bool which reports whether the expression is a supported literal.
func foldEscapedLiteral(expression ast_domain.Expression) (string, bool) {
	switch typed := expression.(type) {
	case *ast_domain.StringLiteral:
		if typed.Value == "" {
			return "", true
		}
		return string(ast_domain.AppendHTMLEscaped(nil, typed.Value)), true
	case *ast_domain.IntegerLiteral:
		return strconv.FormatInt(typed.Value, decimalIntBase), true
	case *ast_domain.FloatLiteral:
		return strconv.FormatFloat(typed.Value, 'f', -1, floatFormatBitSize), true
	case *ast_domain.BooleanLiteral:
		return strconv.FormatBool(typed.Value), true
	default:
		return "", false
	}
}

// rewriteWriteExprToLiteral replaces an OpWriteExpr in place with an OpLiteral carrying
// text appended into rawText.
//
// Takes op (*midend_dto.StreamOp) which is rewritten to OpLiteral.
// Takes rawText (*strings.Builder) which backs pre-coalesce static text spans.
// Takes text (string) which holds already-escaped HTML bytes.
//
// Returns error when rawText exceeds uint32 addressing.
func rewriteWriteExprToLiteral(op *midend_dto.StreamOp, rawText *strings.Builder, text string) error {
	var offset uint32
	var length uint32
	if text != "" {
		if rawText == nil {
			return fmt.Errorf("missing raw text builder for folded literal: %w", ErrStaticTextLimitExceeded)
		}
		var err error
		offset, length, err = appendCoalescedSpan(rawText, text)
		if err != nil {
			return err
		}
	}

	*op = midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           nil,
		Name:           "",
		TextOffset:     offset,
		TextLength:     length,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpLiteral,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	}
	return nil
}

// isHTMLSafeString reports whether text contains zero HTML metacharacters (&, <, >, ",
// ').
//
// Takes text (string) which is the raw string literal value to inspect.
//
// Returns bool which is true when text needs no HTML escaping.
func isHTMLSafeString(text string) bool {
	return !ast_domain.NeedsStaticHTMLEscape(text)
}

// classifyEscapeSafety reports whether expression is syntactically proven to produce only
// characters free of HTML metacharacters (& < > " ').
//
// Takes expression (ast_domain.Expression) which is the expression to classify.
// Takes varComponents (map[string]*annotator_dto.VirtualComponent) which maps Go state
// variable names to their component metadata.
// Takes loopShadowStack ([]map[string]struct{}) which tracks names shadowed by enclosing
// loops.
// Takes depth (int) which bounds recursive traversal.
//
// Returns bool which is true only when HTML escaping can be safely elided.
func classifyEscapeSafety(
	expression ast_domain.Expression,
	varComponents map[string]*annotator_dto.VirtualComponent,
	loopShadowStack []map[string]struct{},
	depth int,
) bool {
	if expression == nil || depth > maxEscapeCheckDepth {
		return false
	}

	switch typed := expression.(type) {
	case *ast_domain.StringLiteral:
		return isHTMLSafeString(typed.Value)
	case *ast_domain.IntegerLiteral, *ast_domain.FloatLiteral, *ast_domain.BooleanLiteral:
		return true
	case *ast_domain.TernaryExpression:
		return classifyEscapeSafety(typed.Consequent, varComponents, loopShadowStack, depth+1) &&
			classifyEscapeSafety(typed.Alternate, varComponents, loopShadowStack, depth+1)
	case *ast_domain.BinaryExpression:
		if typed.Operator != "+" {
			return false
		}
		return classifyEscapeSafety(typed.Left, varComponents, loopShadowStack, depth+1) &&
			classifyEscapeSafety(typed.Right, varComponents, loopShadowStack, depth+1)
	case *ast_domain.MemberExpression:
		return isSafeComponentFieldAccess(typed, varComponents, loopShadowStack)
	default:
		return false
	}
}

// isSafeComponentFieldAccess checks whether member is a direct single-level field read on
// a known component state variable whose RenderPurity lists the field in SafeStringFields
// and is not shadowed by an enclosing loop binding.
//
// Takes member (*ast_domain.MemberExpression) which is the member access to check.
// Takes varComponents (map[string]*annotator_dto.VirtualComponent) which maps Go state
// variable names to component metadata.
// Takes loopShadowStack ([]map[string]struct{}) which holds active enclosing loop
// bindings.
//
// Returns bool which is true only when the field is syntactically proven HTML-safe.
func isSafeComponentFieldAccess(
	member *ast_domain.MemberExpression,
	varComponents map[string]*annotator_dto.VirtualComponent,
	loopShadowStack []map[string]struct{},
) bool {
	if member == nil || member.Optional || member.Computed || len(varComponents) == 0 {
		return false
	}
	if member.GoAnnotations != nil && (member.GoAnnotations.IsMapAccess || member.GoAnnotations.NeedsRuntimeSafetyCheck) {
		return false
	}
	baseIdent, ok := member.Base.(*ast_domain.Identifier)
	if !ok {
		return false
	}
	propIdent, ok := member.Property.(*ast_domain.Identifier)
	if !ok {
		return false
	}

	if isNameShadowed(baseIdent.Name, loopShadowStack) {
		return false
	}
	varName := resolvedIdentifierVarName(baseIdent)
	if varName == "" || isNameShadowed(varName, loopShadowStack) {
		return false
	}
	component := varComponents[varName]
	if component == nil {
		return false
	}

	fieldName := resolvedMemberFieldName(member, propIdent)
	return component.RenderPurity.IsSafeStringField(fieldName)
}

// resolvedIdentifierVarName returns the explicit Go variable name annotated for
// identifier, or empty when BaseCodeGenVarName is unset.
//
// Takes identifier (*ast_domain.Identifier) which is the identifier node.
//
// Returns string which holds BaseCodeGenVarName when set, or empty.
func resolvedIdentifierVarName(identifier *ast_domain.Identifier) string {
	if identifier == nil {
		return ""
	}
	if identifier.GoAnnotations != nil && identifier.GoAnnotations.BaseCodeGenVarName != nil && *identifier.GoAnnotations.BaseCodeGenVarName != "" {
		return *identifier.GoAnnotations.BaseCodeGenVarName
	}
	return ""
}

// resolvedMemberFieldName returns the Go struct field name emitted for member.
//
// Takes member (*ast_domain.MemberExpression) which may carry a resolved symbol.
// Takes property (*ast_domain.Identifier) which supplies the fallback field name.
//
// Returns string which holds the Go field name.
func resolvedMemberFieldName(member *ast_domain.MemberExpression, property *ast_domain.Identifier) string {
	if member != nil && member.GoAnnotations != nil && member.GoAnnotations.Symbol != nil && member.GoAnnotations.Symbol.Name != "" {
		return member.GoAnnotations.Symbol.Name
	}
	if property == nil {
		return ""
	}
	return property.Name
}

// recordEscapeElisionRemark records one opt-in PassElideStreamEscapes remark.
//
// Takes remarks (*midend_dto.RemarkSink) which collects compiler remarks.
// Takes node (*ast_domain.TemplateNode) which provides source coordinates, or nil.
// Takes detail (string) which describes the optimisation applied.
func recordEscapeElisionRemark(remarks *midend_dto.RemarkSink, node *ast_domain.TemplateNode, detail string) {
	if !remarks.Enabled() {
		return
	}
	sourcePath := ""
	line := 0
	column := 0
	if node != nil {
		line = int(node.Location.Line)
		column = int(node.Location.Column)
		if node.GoAnnotations != nil && node.GoAnnotations.OriginalSourcePath != nil {
			sourcePath = *node.GoAnnotations.OriginalSourcePath
		}
	}
	remarks.Add(midend_dto.Remark{
		Pass:       midend_dto.PassElideStreamEscapes,
		Code:       remarkCodeEscapeElided,
		SourcePath: sourcePath,
		Detail:     detail,
		Line:       line,
		Column:     column,
		Kind:       midend_dto.RemarkApplied,
	})
}
