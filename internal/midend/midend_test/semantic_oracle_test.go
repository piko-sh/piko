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

package midend_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	goast "go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_stream"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	evalMaxSteps          = 100_000
	evalMaxLoopIterations = 1024
	evalMaxControlDepth   = 128
	oracleDefaultLocale   = "en"
	oraclePageID          = "oracle_page"
	oracleHiddenStyleRule = "display:none !important;"
	oracleFloat32Bits     = 32
	oracleFloat64Bits     = 64
	oracleBase10          = 10
)

var (
	errOracleNilProgram      = errors.New("stream program is nil")
	errOracleStepLimit       = errors.New("stream evaluator step limit exceeded")
	errOracleDepthLimit      = errors.New("stream evaluator depth limit exceeded")
	errOracleOutOfBounds     = errors.New("stream op index out of bounds")
	errOracleUnknownOp       = errors.New("unknown stream op kind")
	errOracleUnknownFormat   = errors.New("unknown stream expression format")
	errOracleUnknownLetKind  = errors.New("unknown stream let kind")
	errOracleSVGNotFound     = errors.New("svg asset not found")
	errOracleUnsupportedExpr = errors.New("unsupported expression kind")
)

type streamEvalEnv struct {
	Vars              map[string]any
	SVGCatalogue      *midend_dto.SVGCatalogueSnapshot
	LocaleResolver    func(rawHref, langOverride string, hasLang bool) string
	TreeHoleRenderer  func(ctx context.Context, node *ast_domain.TemplateNode) (string, []string, error)
	SVGHoleRenderer   func(ctx context.Context, node *ast_domain.TemplateNode) (string, []string, error)
	EmitContext       *ast_domain.DirectEmitContext
	ContentNodes      []*ast_domain.TemplateNode
	CurrentLocale     string
	CSRFAttrs         string
	StripHTMLComments bool
}

type streamEvalResult struct {
	HTML                 string
	RegisteredSVGSymbols []string
}

type streamEvaluator struct {
	program      *midend_dto.StreamProgram
	env          streamEvalEnv
	scopes       []map[string]any
	buf          []byte
	svgSymbols   []string
	svgSymbolSet map[string]struct{}
	steps        int
	depth        int
}

func (evaluator *streamEvaluator) pushScope() {
	evaluator.scopes = append(evaluator.scopes, make(map[string]any))
}

func (evaluator *streamEvaluator) popScope() {
	if len(evaluator.scopes) > 1 {
		evaluator.scopes = evaluator.scopes[:len(evaluator.scopes)-1]
	}
}

func (evaluator *streamEvaluator) setLocal(name string, value any) {
	if name == "" || name == "_" {
		return
	}
	evaluator.scopes[len(evaluator.scopes)-1][name] = value
}

func (evaluator *streamEvaluator) lookupVar(name string) (any, bool) {
	for _, scope := range slices.Backward(evaluator.scopes) {
		if value, found := scope[name]; found {
			return value, true
		}
	}
	return nil, false
}

func (evaluator *streamEvaluator) recordSVGSymbol(assetID string) {
	if assetID == "" {
		return
	}
	if _, exists := evaluator.svgSymbolSet[assetID]; exists {
		return
	}
	evaluator.svgSymbolSet[assetID] = struct{}{}
	evaluator.svgSymbols = append(evaluator.svgSymbols, assetID)
}

func (evaluator *streamEvaluator) flushToEmitContext() {
	if evaluator.env.EmitContext != nil {
		evaluator.env.EmitContext.Buf = evaluator.buf
	}
}

func (evaluator *streamEvaluator) reloadFromEmitContext() {
	if evaluator.env.EmitContext != nil {
		evaluator.buf = evaluator.env.EmitContext.Buf
	}
}

func (evaluator *streamEvaluator) runRange(ctx context.Context, start int, end int) error {
	if evaluator.depth >= evalMaxControlDepth {
		return errOracleDepthLimit
	}
	evaluator.depth++
	defer func() { evaluator.depth-- }()

	evaluator.pushScope()
	defer evaluator.popScope()

	index := start
	for index < end {
		if err := ctx.Err(); err != nil {
			return err
		}
		evaluator.steps++
		if evaluator.steps > evalMaxSteps {
			return errOracleStepLimit
		}

		nextIndex, err := evaluator.execOp(ctx, index, end)
		if err != nil {
			return err
		}
		index = nextIndex
	}
	return nil
}

func (evaluator *streamEvaluator) execOp(ctx context.Context, index int, limit int) (int, error) {
	op := evaluator.program.Ops[index]
	switch op.Kind {
	case midend_dto.OpLiteral:
		evaluator.buf = append(evaluator.buf, evaluator.program.LiteralText(op)...)
		return index + 1, nil
	case midend_dto.OpWriteExpr:
		return index + 1, evaluator.execWriteExpr(op)
	case midend_dto.OpBoolAttr:
		return index + 1, evaluator.execBoolAttr(op)
	case midend_dto.OpClassDynamic:
		return index + 1, evaluator.execClassDynamic(op)
	case midend_dto.OpStyleDynamic:
		return index + 1, evaluator.execStyleDynamic(op)
	case midend_dto.OpEventAttrDynamic:
		return index + 1, evaluator.execEventAttrDynamic(op)
	case midend_dto.OpComment:
		evaluator.execComment(op)
		return index + 1, nil
	case midend_dto.OpLet:
		return index + 1, evaluator.execLet(op)
	case midend_dto.OpIfBegin:
		return evaluator.execIfChain(ctx, index, limit)
	case midend_dto.OpForBegin:
		return evaluator.execForLoop(ctx, index, limit)
	case midend_dto.OpElseIf, midend_dto.OpElse, midend_dto.OpIfEnd, midend_dto.OpForEnd:
		return index, fmt.Errorf("unexpected %s at op %d: %w", op.Kind, index, errOracleOutOfBounds)
	case midend_dto.OpPartialCall:
		if int(op.MetaIndex) >= len(evaluator.program.PartialCalls) {
			return index, fmt.Errorf("partial call index %d: %w", op.MetaIndex, errOracleOutOfBounds)
		}
		return index + 1, nil
	case midend_dto.OpRegisterSVGSymbols:
		return index + 1, evaluator.execRegisterSVGSymbols(op)
	case midend_dto.OpDynamicSVGCall:
		return index + 1, evaluator.execDynamicSVGCall(ctx, op)
	case midend_dto.OpLocaleHref:
		return index + 1, evaluator.execLocaleHref(op)
	case midend_dto.OpCSRFAttrs:
		evaluator.execCSRFAttrs()
		return index + 1, nil
	case midend_dto.OpContentSlot:
		return index + 1, evaluator.execContentSlot(ctx)
	case midend_dto.OpTreeHole:
		return index + 1, evaluator.execTreeHole(ctx, op.Node)
	default:
		return index, fmt.Errorf("op %d kind %d: %w", index, op.Kind, errOracleUnknownOp)
	}
}

func (evaluator *streamEvaluator) execWriteExpr(op midend_dto.StreamOp) error {
	value, err := evaluator.evalExpr(op.Expr)
	if err != nil {
		return err
	}
	nextBuf, err := formatStreamValue(evaluator.buf, value, op.Format, op.ExprAnnotation)
	if err != nil {
		return err
	}
	evaluator.buf = nextBuf
	return nil
}

func (evaluator *streamEvaluator) execBoolAttr(op midend_dto.StreamOp) error {
	value, err := evaluator.evalExpr(op.Expr)
	if err != nil {
		return err
	}
	if !isOracleTruthy(value) {
		return nil
	}
	markup := evaluator.program.LiteralText(op)
	if markup == "" && op.Name != "" {
		markup = " " + op.Name + `=""`
	}
	evaluator.buf = append(evaluator.buf, markup...)
	return nil
}

func (evaluator *streamEvaluator) execClassDynamic(op midend_dto.StreamOp) error {
	if int(op.MetaIndex) >= len(evaluator.program.AttrMetas) {
		return fmt.Errorf("attr meta index %d: %w", op.MetaIndex, errOracleOutOfBounds)
	}
	meta := evaluator.program.AttrMetas[op.MetaIndex]
	if meta.ClassParts != nil {
		return evaluator.execFoldedClassParts(meta.ClassParts)
	}
	value, err := evaluator.evalExpr(op.Expr)
	if err != nil {
		return err
	}
	if isStringTypeAnnotation(op.ExprAnnotation) {
		text := oracleValueToString(value)
		if meta.StaticValue == "" {
			evaluator.buf = generator_helpers.AppendClassAttrFromString(evaluator.buf, text)
		} else {
			evaluator.buf = generator_helpers.AppendMergedClassAttrStrings(evaluator.buf, meta.StaticValue, text)
		}
		return nil
	}
	var merged string
	if meta.StaticValue != "" {
		merged = generator_helpers.MergeClasses(meta.StaticValue, value)
	} else {
		merged = generator_helpers.MergeClasses(value)
	}
	if merged != "" {
		evaluator.buf = append(evaluator.buf, ` class="`...)
		evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, merged)
		evaluator.buf = append(evaluator.buf, '"')
	}
	return nil
}

func (evaluator *streamEvaluator) execFoldedClassParts(folded *midend_dto.ClassParts) error {
	if folded.Static != "" {
		evaluator.buf = append(evaluator.buf, ` class="`...)
		evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, folded.Static)
		for _, part := range folded.Parts {
			value, err := evaluator.evalExpr(part.Condition)
			if err != nil {
				return err
			}
			if isOracleTruthy(value) {
				evaluator.buf = append(evaluator.buf, ' ')
				evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, part.Class)
			}
		}
		evaluator.buf = append(evaluator.buf, '"')
		return nil
	}

	started := false
	for _, part := range folded.Parts {
		value, err := evaluator.evalExpr(part.Condition)
		if err != nil {
			return err
		}
		if !isOracleTruthy(value) {
			continue
		}
		if started {
			evaluator.buf = append(evaluator.buf, ' ')
		} else {
			evaluator.buf = append(evaluator.buf, ` class="`...)
			started = true
		}
		evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, part.Class)
	}
	if started {
		evaluator.buf = append(evaluator.buf, '"')
	}
	return nil
}

func (evaluator *streamEvaluator) execStyleDynamic(op midend_dto.StreamOp) error {
	if int(op.MetaIndex) >= len(evaluator.program.AttrMetas) {
		return fmt.Errorf("attr meta index %d: %w", op.MetaIndex, errOracleOutOfBounds)
	}
	meta := evaluator.program.AttrMetas[op.MetaIndex]
	if meta.StyleDeclarations != nil {
		return evaluator.execFoldedStyleDeclarations(meta.StyleDeclarations, meta.ShowExpr)
	}

	if meta.ShowExpr == nil && meta.StaticValue == "" && op.Expr != nil && isStringTypeAnnotation(op.ExprAnnotation) {
		value, err := evaluator.evalExpr(op.Expr)
		if err != nil {
			return err
		}
		evaluator.buf = generator_helpers.AppendStyleAttrFromString(evaluator.buf, oracleValueToString(value))
		return nil
	}

	styleValue, err := evaluator.evalMergedStyleValue(op, meta)
	if err != nil {
		return err
	}
	if meta.ShowExpr == nil {
		if styleValue != "" {
			evaluator.buf = append(evaluator.buf, ` style="`...)
			evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, styleValue)
			evaluator.buf = append(evaluator.buf, '"')
		}
		return nil
	}

	showVal, err := evaluator.evalExpr(meta.ShowExpr)
	if err != nil {
		return err
	}
	showVisible := isOracleTruthy(showVal)
	if styleValue != "" {
		evaluator.buf = append(evaluator.buf, ` style="`...)
		evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, styleValue)
		if !showVisible {
			evaluator.buf = append(evaluator.buf, oracleHiddenStyleRule...)
		}
		evaluator.buf = append(evaluator.buf, '"')
		return nil
	}
	if !showVisible {
		evaluator.buf = append(evaluator.buf, ` style="`+oracleHiddenStyleRule+`"`...)
	}
	return nil
}

func (evaluator *streamEvaluator) evalMergedStyleValue(
	op midend_dto.StreamOp,
	meta midend_dto.StreamAttrMeta,
) (string, error) {
	var sources []any
	if meta.StaticValue != "" {
		sources = append(sources, meta.StaticValue)
	}
	if op.Expr != nil {
		value, err := evaluator.evalExpr(op.Expr)
		if err != nil {
			return "", err
		}
		sources = append(sources, value)
	}
	if len(sources) == 0 {
		return "", nil
	}
	if meta.StaticValue == "" && op.Expr != nil && isStringTypeAnnotation(op.ExprAnnotation) {
		return generator_helpers.StylesFromString(oracleValueToString(sources[0])), nil
	}
	return generator_helpers.MergeStyles(sources...), nil
}

func (evaluator *streamEvaluator) execFoldedStyleDeclarations(
	folded *midend_dto.StyleDeclarations,
	showExpr ast_domain.Expression,
) error {
	started := false
	for _, decl := range folded.Declarations {
		prop := strings.TrimSpace(decl.Property)
		if prop == "" || decl.Value == nil {
			continue
		}
		value, err := evaluator.evalExpr(decl.Value)
		if err != nil {
			return err
		}
		trimmed := strings.TrimSpace(oracleValueToString(value))
		if trimmed == "" {
			continue
		}
		if !started {
			evaluator.buf = append(evaluator.buf, ` style="`...)
			started = true
		}
		evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, prop)
		evaluator.buf = append(evaluator.buf, ':')
		evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, trimmed)
		evaluator.buf = append(evaluator.buf, ';')
	}

	if showExpr != nil {
		showVal, err := evaluator.evalExpr(showExpr)
		if err != nil {
			return err
		}
		if !isOracleTruthy(showVal) {
			if !started {
				evaluator.buf = append(evaluator.buf, ` style="`...)
				started = true
			}
			evaluator.buf = append(evaluator.buf, oracleHiddenStyleRule...)
		}
	}
	if started {
		evaluator.buf = append(evaluator.buf, '"')
	}
	return nil
}

func (evaluator *streamEvaluator) execEventAttrDynamic(op midend_dto.StreamOp) error {
	if int(op.MetaIndex) >= len(evaluator.program.AttrMetas) {
		return fmt.Errorf("attr meta index %d: %w", op.MetaIndex, errOracleOutOfBounds)
	}
	meta := evaluator.program.AttrMetas[op.MetaIndex]
	if meta.EventDirective == nil {
		return nil
	}
	attrName := meta.Name
	if attrName == "" {
		attrName = op.Name
	}

	var (
		functionName string
		args         []pagecontract_dto.ActionArgument
	)
	switch expr := meta.EventDirective.Expression.(type) {
	case *ast_domain.Identifier:
		functionName = expr.Name
	case *ast_domain.CallExpression:
		callee, ok := expr.Callee.(*ast_domain.Identifier)
		if !ok {
			return nil
		}
		functionName = callee.Name
		for _, arg := range expr.Args {
			actionArg, err := evaluator.evalEventActionArg(arg)
			if err != nil {
				return err
			}
			args = append(args, actionArg)
		}
	default:
		return nil
	}

	encoded := generator_helpers.EncodeActionPayloadBytes(pagecontract_dto.ActionPayload{
		Function: functionName,
		Args:     args,
	})
	if encoded != nil {
		evaluator.buf = append(evaluator.buf, ' ')
		evaluator.buf = append(evaluator.buf, attrName...)
		evaluator.buf = append(evaluator.buf, '=', '"')
		evaluator.buf = append(evaluator.buf, *encoded...)
		evaluator.buf = append(evaluator.buf, '"')
		ast_domain.PutByteBuf(encoded)
	}
	return nil
}

func (evaluator *streamEvaluator) evalEventActionArg(arg ast_domain.Expression) (pagecontract_dto.ActionArgument, error) {
	if id, ok := arg.(*ast_domain.Identifier); ok {
		if id.Name == "$event" {
			return pagecontract_dto.ActionArgument{Type: "e"}, nil
		}
		if id.Name == "$form" {
			return pagecontract_dto.ActionArgument{Type: "f"}, nil
		}
	}
	argType := "v"
	switch arg.(type) {
	case *ast_domain.StringLiteral, *ast_domain.IntegerLiteral, *ast_domain.FloatLiteral, *ast_domain.BooleanLiteral:
		argType = "s"
	}
	value, err := evaluator.evalExpr(arg)
	if err != nil {
		return pagecontract_dto.ActionArgument{}, err
	}
	return pagecontract_dto.ActionArgument{Type: argType, Value: value}, nil
}

func (evaluator *streamEvaluator) execComment(op midend_dto.StreamOp) {
	stripComments := evaluator.env.StripHTMLComments
	if evaluator.env.EmitContext != nil {
		stripComments = evaluator.env.EmitContext.StripHTMLComments
	}
	if stripComments {
		return
	}
	text := evaluator.program.LiteralText(op)
	if text == "" {
		text = op.Name
	}
	if !strings.HasPrefix(text, "<!--") {
		text = "<!--" + text + "-->"
	}
	evaluator.buf = append(evaluator.buf, text...)
}

func (evaluator *streamEvaluator) execLet(op midend_dto.StreamOp) error {
	value, err := evaluator.evalExpr(op.Expr)
	if err != nil {
		return err
	}
	if op.Name == "_" {
		return nil
	}
	switch op.LetKind {
	case midend_dto.LetKindExpr:
		evaluator.setLocal(op.Name, value)
	case midend_dto.LetKindFormatInt64:
		evaluator.setLocal(op.Name, ast_domain.AppendIntFast(nil, oracleValueToInt64(value)))
	case midend_dto.LetKindFormatUint64:
		evaluator.setLocal(op.Name, ast_domain.AppendUintFast(nil, oracleValueToUint64(value)))
	case midend_dto.LetKindFormatEscaped:
		if rawBytes, ok := value.([]byte); ok {
			evaluator.setLocal(op.Name, ast_domain.AppendHTMLEscapedBytes(nil, rawBytes))
		} else {
			evaluator.setLocal(op.Name, ast_domain.AppendHTMLEscaped(nil, oracleValueToString(value)))
		}
	case midend_dto.LetKindFormatFNVInt64:
		evaluator.setLocal(op.Name, ast_domain.AppendFNVInt64(nil, oracleValueToInt64(value)))
	case midend_dto.LetKindFormatFNVString:
		evaluator.setLocal(op.Name, ast_domain.AppendFNVString(nil, oracleValueToString(value)))
	default:
		return fmt.Errorf("op let kind %d: %w", op.LetKind, errOracleUnknownLetKind)
	}
	return nil
}

func (evaluator *streamEvaluator) execIfChain(ctx context.Context, start int, limit int) (int, error) {
	beginOp := evaluator.program.Ops[start]
	endIndex := int(beginOp.MatchIndex)
	if endIndex <= start || endIndex >= limit || evaluator.program.Ops[endIndex].Kind != midend_dto.OpIfEnd {
		return start, fmt.Errorf("invalid OpIfEnd MatchIndex %d for op %d: %w", beginOp.MatchIndex, start, errOracleOutOfBounds)
	}

	type branchRange struct {
		headerIndex int
		bodyStart   int
		bodyEnd     int
	}

	var branches []branchRange
	depth := 0
	currentHeader := start
	for cursor := start + 1; cursor < endIndex; cursor++ {
		kind := evaluator.program.Ops[cursor].Kind
		switch kind {
		case midend_dto.OpIfBegin, midend_dto.OpForBegin:
			depth++
		case midend_dto.OpIfEnd, midend_dto.OpForEnd:
			depth--
		case midend_dto.OpElseIf, midend_dto.OpElse:
			if depth == 0 {
				branches = append(branches, branchRange{
					headerIndex: currentHeader,
					bodyStart:   currentHeader + 1,
					bodyEnd:     cursor,
				})
				currentHeader = cursor
			}
		default:
		}
	}
	branches = append(branches, branchRange{
		headerIndex: currentHeader,
		bodyStart:   currentHeader + 1,
		bodyEnd:     endIndex,
	})

	for _, branch := range branches {
		header := evaluator.program.Ops[branch.headerIndex]
		matched, err := evaluator.evalIfHeader(header)
		if err != nil {
			return endIndex + 1, err
		}
		if matched {
			if err := evaluator.runRange(ctx, branch.bodyStart, branch.bodyEnd); err != nil {
				return endIndex + 1, err
			}
			break
		}
	}
	return endIndex + 1, nil
}

func (evaluator *streamEvaluator) evalIfHeader(op midend_dto.StreamOp) (bool, error) {
	if op.Kind == midend_dto.OpElse {
		return true, nil
	}
	value, err := evaluator.evalExpr(op.Expr)
	if err != nil {
		return false, err
	}
	if op.Flags&midend_dto.StreamOpFlagIfNonEmpty != 0 {
		if op.Flags&midend_dto.StreamOpFlagIfIntRange != 0 {
			return oracleValueToInt64(value) > 0, nil
		}
		return oracleCollectionLen(value) > 0, nil
	}
	return isOracleTruthy(value), nil
}

func (evaluator *streamEvaluator) execForLoop(ctx context.Context, start int, limit int) (int, error) {
	beginOp := evaluator.program.Ops[start]
	endIndex := int(beginOp.MatchIndex)
	if endIndex <= start || endIndex >= limit || evaluator.program.Ops[endIndex].Kind != midend_dto.OpForEnd {
		return start, fmt.Errorf("invalid OpForEnd MatchIndex %d for op %d: %w", beginOp.MatchIndex, start, errOracleOutOfBounds)
	}
	if int(beginOp.MetaIndex) >= len(evaluator.program.ForMetas) {
		return start, fmt.Errorf("for meta index %d: %w", beginOp.MetaIndex, errOracleOutOfBounds)
	}
	meta := evaluator.program.ForMetas[beginOp.MetaIndex]
	iterable, err := evaluator.evalExpr(meta.Iterable)
	if err != nil {
		return endIndex + 1, err
	}

	if meta.IsIntRange {
		count := min(max(int(oracleValueToInt64(iterable)), 0), evalMaxLoopIterations)
		for step := range count {
			if err := evaluator.runLoopIteration(ctx, start+1, endIndex, meta.IndexVar, int64(step), meta.ItemVar, int64(step)); err != nil {
				return endIndex + 1, err
			}
		}
		return endIndex + 1, nil
	}

	if meta.IsMap {
		if err := evaluator.execMapLoop(ctx, start+1, endIndex, meta, iterable); err != nil {
			return endIndex + 1, err
		}
		return endIndex + 1, nil
	}

	if err := evaluator.execSliceLoop(ctx, start+1, endIndex, meta, iterable); err != nil {
		return endIndex + 1, err
	}
	return endIndex + 1, nil
}

func (evaluator *streamEvaluator) execMapLoop(
	ctx context.Context,
	bodyStart int,
	bodyEnd int,
	meta midend_dto.StreamForMeta,
	iterable any,
) error {
	if iterable == nil {
		return nil
	}
	switch typed := iterable.(type) {
	case map[string]string:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			if err := evaluator.runLoopIteration(ctx, bodyStart, bodyEnd, meta.IndexVar, key, meta.ItemVar, typed[key]); err != nil {
				return err
			}
		}
		return nil
	case map[string]int:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			if err := evaluator.runLoopIteration(ctx, bodyStart, bodyEnd, meta.IndexVar, key, meta.ItemVar, int64(typed[key])); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			if err := evaluator.runLoopIteration(ctx, bodyStart, bodyEnd, meta.IndexVar, key, meta.ItemVar, typed[key]); err != nil {
				return err
			}
		}
		return nil
	default:
		refVal := reflect.ValueOf(iterable)
		if refVal.Kind() != reflect.Map {
			return nil
		}
		keys := refVal.MapKeys()
		slices.SortFunc(keys, func(left, right reflect.Value) int {
			return strings.Compare(fmt.Sprint(left.Interface()), fmt.Sprint(right.Interface()))
		})
		for index, key := range keys {
			if index >= evalMaxLoopIterations {
				break
			}
			val := refVal.MapIndex(key).Interface()
			if err := evaluator.runLoopIteration(ctx, bodyStart, bodyEnd, meta.IndexVar, key.Interface(), meta.ItemVar, val); err != nil {
				return err
			}
		}
		return nil
	}
}

func (evaluator *streamEvaluator) execSliceLoop(
	ctx context.Context,
	bodyStart int,
	bodyEnd int,
	meta midend_dto.StreamForMeta,
	iterable any,
) error {
	if iterable == nil {
		return nil
	}
	refVal := reflect.ValueOf(iterable)
	switch refVal.Kind() {
	case reflect.Slice, reflect.Array:
		count := min(refVal.Len(), evalMaxLoopIterations)
		for index := range count {
			item := refVal.Index(index).Interface()
			if err := evaluator.runLoopIteration(ctx, bodyStart, bodyEnd, meta.IndexVar, int64(index), meta.ItemVar, item); err != nil {
				return err
			}
		}
	case reflect.String:
		runes := []rune(refVal.String())
		count := min(len(runes), evalMaxLoopIterations)
		for index := range count {
			if err := evaluator.runLoopIteration(ctx, bodyStart, bodyEnd, meta.IndexVar, int64(index), meta.ItemVar, runes[index]); err != nil {
				return err
			}
		}
	default:
	}
	return nil
}

func (evaluator *streamEvaluator) runLoopIteration(
	ctx context.Context,
	bodyStart int,
	bodyEnd int,
	indexVar string,
	indexVal any,
	itemVar string,
	itemVal any,
) error {
	evaluator.pushScope()
	defer evaluator.popScope()
	evaluator.setLocal(indexVar, indexVal)
	evaluator.setLocal(itemVar, itemVal)
	return evaluator.runRange(ctx, bodyStart, bodyEnd)
}

func (evaluator *streamEvaluator) execRegisterSVGSymbols(op midend_dto.StreamOp) error {
	symbols := evaluator.program.StaticSVGSymbols
	if len(symbols) == 0 {
		return nil
	}
	low := 0
	high := len(symbols)
	if op.MatchIndex > 0 {
		low = int(op.MetaIndex)
		high = int(op.MatchIndex)
		if low < 0 || high > len(symbols) || low > high {
			return fmt.Errorf("svg symbol slice [%d:%d] out of range (%d): %w", low, high, len(symbols), errOracleOutOfBounds)
		}
	}
	selected := symbols[low:high]
	for _, symbol := range selected {
		evaluator.recordSVGSymbol(symbol.AssetID)
	}
	if evaluator.env.EmitContext != nil {
		refs := make([]ast_domain.SVGSymbolRef, len(selected))
		for index, symbol := range selected {
			refs[index] = ast_domain.SVGSymbolRef{
				AssetID:      symbol.AssetID,
				EscapedID:    symbol.EscapedID,
				SymbolMarkup: symbol.SymbolMarkup,
				DefsMarkup:   symbol.DefsMarkup,
			}
		}
		evaluator.flushToEmitContext()
		evaluator.env.EmitContext.RegisterSVGSymbols(refs)
		evaluator.reloadFromEmitContext()
	}
	return nil
}

func (evaluator *streamEvaluator) execDynamicSVGCall(ctx context.Context, op midend_dto.StreamOp) error {
	if int(op.MetaIndex) >= len(evaluator.program.DynamicSVGRefs) {
		return fmt.Errorf("dynamic svg ref index %d: %w", op.MetaIndex, errOracleOutOfBounds)
	}
	ref := evaluator.program.DynamicSVGRefs[op.MetaIndex]
	srcVal, err := evaluator.evalExpr(ref.SrcExpr)
	if err != nil {
		return err
	}
	src := oracleValueToString(srcVal)

	entry, hit := lookupOracleDynamicSVG(evaluator.env.SVGCatalogue, ref.DirectoryPrefix, src)
	if hit {
		return evaluator.execDynamicSVGHit(entry, ref)
	}
	return evaluator.execDynamicSVGMiss(ctx, src, ref)
}

func (evaluator *streamEvaluator) execDynamicSVGHit(
	entry midend_dto.SVGAssetEntry,
	ref midend_dto.StreamDynamicSVGRef,
) error {
	evaluator.recordSVGSymbol(entry.AssetID)
	escapedID := entry.EscapedID
	if escapedID == "" {
		escapedID = string(ast_domain.AppendHTMLEscaped(nil, entry.AssetID))
	}
	if evaluator.env.EmitContext != nil {
		evaluator.flushToEmitContext()
		evaluator.env.EmitContext.RegisterSVGSymbol(ast_domain.SVGSymbolRef{
			AssetID:      entry.AssetID,
			EscapedID:    escapedID,
			SymbolMarkup: entry.SymbolMarkup,
			DefsMarkup:   entry.DefsMarkup,
		})
		evaluator.reloadFromEmitContext()
	}

	rootAttrs := svgasset.ParseRootAttributes(entry.OpenTagAttrs)
	openTag := "<svg" + svgasset.FormatMergedSVGAttributes(rootAttrs, nil)
	if ref.ExtraClassAttr != "" {
		evaluator.buf = append(evaluator.buf, "<svg"...)
		evaluator.buf = append(evaluator.buf, ref.ExtraClassAttr...)
		evaluator.buf = append(evaluator.buf, openTag[len("<svg"):]...)
	} else {
		evaluator.buf = append(evaluator.buf, openTag...)
	}
	evaluator.buf = append(evaluator.buf, ref.ExtraStaticAttrs...)

	for index := range ref.DynamicAttrs {
		if err := evaluator.execDynamicSVGHitAttr(&ref.DynamicAttrs[index]); err != nil {
			return err
		}
	}

	evaluator.buf = append(evaluator.buf, `><use href="#`...)
	evaluator.buf = append(evaluator.buf, escapedID...)
	evaluator.buf = append(evaluator.buf, `"></use></svg>`...)
	return nil
}

func (evaluator *streamEvaluator) execDynamicSVGHitAttr(attr *midend_dto.StreamDynamicSVGAttr) error {
	if attr.IsBool {
		val, err := evaluator.evalExpr(attr.BoolExpr)
		if err != nil {
			return err
		}
		if isOracleTruthy(val) {
			evaluator.buf = append(evaluator.buf, ' ')
			evaluator.buf = append(evaluator.buf, attr.Name...)
			evaluator.buf = append(evaluator.buf, '=', '"', '"')
		}
		return nil
	}
	evaluator.buf = append(evaluator.buf, ' ')
	evaluator.buf = append(evaluator.buf, attr.Name...)
	evaluator.buf = append(evaluator.buf, '=', '"')
	for _, valOp := range attr.ValueOps {
		if valOp.Kind == midend_dto.OpLiteral {
			start := uint64(valOp.TextOffset)
			end := start + uint64(valOp.TextLength)
			if valOp.TextLength > 0 && end <= uint64(len(attr.ValueText)) {
				evaluator.buf = append(evaluator.buf, attr.ValueText[start:end]...)
			}
			continue
		}
		if err := evaluator.execWriteExpr(valOp); err != nil {
			return err
		}
	}
	evaluator.buf = append(evaluator.buf, '"')
	return nil
}

func (evaluator *streamEvaluator) execDynamicSVGMiss(
	ctx context.Context,
	src string,
	ref midend_dto.StreamDynamicSVGRef,
) error {
	attrs := make([]ast_domain.HTMLAttribute, 0, len(ref.StaticAttrs)+len(ref.DynamicAttrs)+1)
	attrs = append(attrs, ast_domain.HTMLAttribute{Name: "src", Value: src})
	for _, attr := range ref.StaticAttrs {
		if attr.Name == "src" || attr.Name == ast_domain.TagPikoSVG {
			continue
		}
		attrs = append(attrs, ast_domain.HTMLAttribute{Name: attr.Name, Value: attr.Value})
	}
	for index := range ref.DynamicAttrs {
		dynAttr := &ref.DynamicAttrs[index]
		if dynAttr.IsBool {
			val, err := evaluator.evalExpr(dynAttr.BoolExpr)
			if err != nil {
				return err
			}
			if isOracleTruthy(val) {
				attrs = append(attrs, ast_domain.HTMLAttribute{Name: dynAttr.Name, Value: ""})
			}
			continue
		}
		var valueBuf []byte
		for _, valOp := range dynAttr.ValueOps {
			if valOp.Kind == midend_dto.OpLiteral {
				start := uint64(valOp.TextOffset)
				end := start + uint64(valOp.TextLength)
				if valOp.TextLength > 0 && end <= uint64(len(dynAttr.ValueText)) {
					valueBuf = append(valueBuf, dynAttr.ValueText[start:end]...)
				}
				continue
			}
			val, err := evaluator.evalExpr(valOp.Expr)
			if err != nil {
				return err
			}
			valueBuf, err = formatStreamValue(valueBuf, val, valOp.Format, valOp.ExprAnnotation)
			if err != nil {
				return err
			}
		}
		attrs = append(attrs, ast_domain.HTMLAttribute{Name: dynAttr.Name, Value: string(valueBuf)})
	}
	missNode := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    ast_domain.TagPikoSVG,
		Attributes: attrs,
	}
	if evaluator.env.EmitContext != nil {
		evaluator.flushToEmitContext()
		evaluator.env.EmitContext.SVGHole(missNode)
		evaluator.reloadFromEmitContext()
		return nil
	}
	if evaluator.env.SVGHoleRenderer != nil {
		rendered, symbols, err := evaluator.env.SVGHoleRenderer(ctx, missNode)
		if err != nil {
			return err
		}
		evaluator.buf = append(evaluator.buf, rendered...)
		for _, symbol := range symbols {
			evaluator.recordSVGSymbol(symbol)
		}
		return nil
	}
	return evaluator.execTreeHole(ctx, missNode)
}

func (evaluator *streamEvaluator) execLocaleHref(op midend_dto.StreamOp) error {
	var rawHref string
	if op.Expr == nil {
		rawHref = evaluator.program.LiteralText(op)
	} else {
		val, err := evaluator.evalExpr(op.Expr)
		if err != nil {
			return err
		}
		rawHref = oracleValueToString(val)
	}

	hasLang := op.Name != ""
	var resolved string
	switch {
	case evaluator.env.EmitContext != nil:
		evaluator.flushToEmitContext()
		resolved = evaluator.env.EmitContext.ResolveLocaleHref(rawHref, op.Name, hasLang)
		evaluator.reloadFromEmitContext()
	case evaluator.env.LocaleResolver != nil:
		resolved = evaluator.env.LocaleResolver(rawHref, op.Name, hasLang)
	default:
		resolved = defaultOracleLocaleResolver(evaluator.env.CurrentLocale)(rawHref, op.Name, hasLang)
	}

	evaluator.buf = append(evaluator.buf, ` href="`...)
	evaluator.buf = ast_domain.AppendHTMLEscaped(evaluator.buf, resolved)
	evaluator.buf = append(evaluator.buf, '"')
	return nil
}

func (evaluator *streamEvaluator) execCSRFAttrs() {
	if evaluator.env.EmitContext != nil {
		evaluator.flushToEmitContext()
		evaluator.env.EmitContext.WriteCSRFAttrs()
		evaluator.reloadFromEmitContext()
		return
	}
	evaluator.buf = append(evaluator.buf, evaluator.env.CSRFAttrs...)
}

func (evaluator *streamEvaluator) execContentSlot(ctx context.Context) error {
	if len(evaluator.env.ContentNodes) == 0 {
		return nil
	}
	if evaluator.env.EmitContext != nil {
		evaluator.flushToEmitContext()
		evaluator.env.EmitContext.Nodes(evaluator.env.ContentNodes, nil)
		evaluator.reloadFromEmitContext()
		return nil
	}
	for _, node := range evaluator.env.ContentNodes {
		if err := evaluator.execTreeHole(ctx, node); err != nil {
			return err
		}
	}
	return nil
}

func (evaluator *streamEvaluator) execTreeHole(ctx context.Context, node *ast_domain.TemplateNode) error {
	if node == nil {
		return nil
	}
	if evaluator.env.EmitContext != nil {
		evaluator.flushToEmitContext()
		cloned, cloneErr := (&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}).Clone()
		if cloneErr != nil {
			return cloneErr
		}
		evaluator.env.EmitContext.Nodes(cloned.RootNodes, nil)
		evaluator.reloadFromEmitContext()
		return nil
	}
	if evaluator.env.TreeHoleRenderer != nil {
		rendered, symbols, err := evaluator.env.TreeHoleRenderer(ctx, node)
		if err != nil {
			return err
		}
		evaluator.buf = append(evaluator.buf, rendered...)
		for _, symbol := range symbols {
			evaluator.recordSVGSymbol(symbol)
		}
		return nil
	}
	holeTemplate, err := (&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}).Clone()
	if err != nil {
		return err
	}
	rendered, err := renderStaticTreeBody(
		ctx,
		holeTemplate,
		evaluator.env.StripHTMLComments,
		evaluator.env.CurrentLocale,
		false,
		evaluator.env.SVGCatalogue,
	)
	if err != nil {
		return err
	}
	evaluator.buf = append(evaluator.buf, rendered...)
	return nil
}

func (evaluator *streamEvaluator) evalExpr(expr ast_domain.Expression) (any, error) {
	if expr == nil {
		return nil, nil
	}
	if evaluator.depth >= evalMaxControlDepth {
		return nil, errOracleDepthLimit
	}
	evaluator.depth++
	defer func() { evaluator.depth-- }()

	switch typed := expr.(type) {
	case *ast_domain.Identifier:
		if value, found := evaluator.lookupVar(typed.Name); found {
			return value, nil
		}
		return defaultValueForAnnotation(typed.GoAnnotations), nil
	case *ast_domain.StringLiteral:
		return typed.Value, nil
	case *ast_domain.IntegerLiteral:
		return typed.Value, nil
	case *ast_domain.FloatLiteral:
		return typed.Value, nil
	case *ast_domain.BooleanLiteral:
		return typed.Value, nil
	case *ast_domain.TemplateLiteral:
		return evaluator.evalTemplateLiteral(typed)
	case *ast_domain.ObjectLiteral:
		return evaluator.evalObjectLiteral(typed)
	case *ast_domain.ArrayLiteral:
		result := make([]any, len(typed.Elements))
		for index, element := range typed.Elements {
			val, err := evaluator.evalExpr(element)
			if err != nil {
				return nil, err
			}
			result[index] = val
		}
		return result, nil
	case *ast_domain.MemberExpression:
		return evaluator.evalMemberExpr(typed)
	case *ast_domain.IndexExpression:
		return evaluator.evalIndexExpr(typed)
	case *ast_domain.UnaryExpression:
		return evaluator.evalUnaryExpr(typed)
	case *ast_domain.BinaryExpression:
		return evaluator.evalBinaryExpr(typed)
	case *ast_domain.TernaryExpression:
		cond, err := evaluator.evalExpr(typed.Condition)
		if err != nil {
			return nil, err
		}
		if isOracleTruthy(cond) {
			return evaluator.evalExpr(typed.Consequent)
		}
		return evaluator.evalExpr(typed.Alternate)
	case *ast_domain.CallExpression:
		return evaluator.evalCallExpr(typed)
	default:
		return nil, fmt.Errorf("%T: %w", expr, errOracleUnsupportedExpr)
	}
}

func (evaluator *streamEvaluator) evalTemplateLiteral(lit *ast_domain.TemplateLiteral) (string, error) {
	var builder strings.Builder
	for _, part := range lit.Parts {
		if part.IsLiteral {
			builder.WriteString(part.Literal)
			continue
		}
		val, err := evaluator.evalExpr(part.Expression)
		if err != nil {
			return "", err
		}
		builder.WriteString(oracleValueToString(val))
	}
	return builder.String(), nil
}

func (evaluator *streamEvaluator) evalObjectLiteral(lit *ast_domain.ObjectLiteral) (any, error) {
	keys := slices.Sorted(maps.Keys(lit.Pairs))
	if isBoolMapAnnotation(lit.GoAnnotations) {
		result := make(map[string]bool, len(keys))
		for _, key := range keys {
			val, err := evaluator.evalExpr(lit.Pairs[key])
			if err != nil {
				return nil, err
			}
			result[key] = isOracleTruthy(val)
		}
		return result, nil
	}
	if isStringMapAnnotation(lit.GoAnnotations) {
		result := make(map[string]string, len(keys))
		for _, key := range keys {
			val, err := evaluator.evalExpr(lit.Pairs[key])
			if err != nil {
				return nil, err
			}
			result[key] = oracleValueToString(val)
		}
		return result, nil
	}
	result := make(map[string]any, len(keys))
	for _, key := range keys {
		val, err := evaluator.evalExpr(lit.Pairs[key])
		if err != nil {
			return nil, err
		}
		result[key] = val
	}
	return result, nil
}

func (evaluator *streamEvaluator) evalMemberExpr(expr *ast_domain.MemberExpression) (any, error) {
	objectVal, err := evaluator.evalExpr(expr.Base)
	if err != nil {
		return nil, err
	}
	propName := ""
	if id, ok := expr.Property.(*ast_domain.Identifier); ok {
		propName = id.Name
	} else {
		propVal, propErr := evaluator.evalExpr(expr.Property)
		if propErr != nil {
			return nil, propErr
		}
		propName = oracleValueToString(propVal)
	}
	switch container := objectVal.(type) {
	case map[string]any:
		return container[propName], nil
	case map[string]string:
		return container[propName], nil
	case map[string]int:
		return int64(container[propName]), nil
	case map[string]bool:
		return container[propName], nil
	default:
		return defaultValueForAnnotation(expr.GoAnnotations), nil
	}
}

func (evaluator *streamEvaluator) evalIndexExpr(expr *ast_domain.IndexExpression) (any, error) {
	objectVal, err := evaluator.evalExpr(expr.Base)
	if err != nil {
		return nil, err
	}
	indexVal, err := evaluator.evalExpr(expr.Index)
	if err != nil {
		return nil, err
	}
	switch container := objectVal.(type) {
	case map[string]string:
		return container[oracleValueToString(indexVal)], nil
	case map[string]any:
		return container[oracleValueToString(indexVal)], nil
	case []string:
		idx := int(oracleValueToInt64(indexVal))
		if idx >= 0 && idx < len(container) {
			return container[idx], nil
		}
		return "", nil
	case []any:
		idx := int(oracleValueToInt64(indexVal))
		if idx >= 0 && idx < len(container) {
			return container[idx], nil
		}
		return nil, nil
	default:
		return nil, nil
	}
}

func (evaluator *streamEvaluator) evalUnaryExpr(expr *ast_domain.UnaryExpression) (any, error) {
	operand, err := evaluator.evalExpr(expr.Right)
	if err != nil {
		return nil, err
	}
	switch expr.Operator {
	case "!":
		return !isOracleTruthy(operand), nil
	case "-":
		return -oracleValueToInt64(operand), nil
	case "+":
		return oracleValueToInt64(operand), nil
	default:
		return operand, nil
	}
}

func (evaluator *streamEvaluator) evalBinaryExpr(expr *ast_domain.BinaryExpression) (any, error) {
	left, err := evaluator.evalExpr(expr.Left)
	if err != nil {
		return nil, err
	}
	if expr.Operator == "&&" {
		if !isOracleTruthy(left) {
			return false, nil
		}
		right, rightErr := evaluator.evalExpr(expr.Right)
		if rightErr != nil {
			return nil, rightErr
		}
		return isOracleTruthy(right), nil
	}
	if expr.Operator == "||" {
		if isOracleTruthy(left) {
			return true, nil
		}
		right, rightErr := evaluator.evalExpr(expr.Right)
		if rightErr != nil {
			return nil, rightErr
		}
		return isOracleTruthy(right), nil
	}
	right, err := evaluator.evalExpr(expr.Right)
	if err != nil {
		return nil, err
	}
	switch expr.Operator {
	case "==", "~=":
		return oracleValueToString(left) == oracleValueToString(right), nil
	case "!=":
		return oracleValueToString(left) != oracleValueToString(right), nil
	case "<":
		return oracleValueToInt64(left) < oracleValueToInt64(right), nil
	case "<=":
		return oracleValueToInt64(left) <= oracleValueToInt64(right), nil
	case ">":
		return oracleValueToInt64(left) > oracleValueToInt64(right), nil
	case ">=":
		return oracleValueToInt64(left) >= oracleValueToInt64(right), nil
	case "+":
		if _, isStr := left.(string); isStr {
			return oracleValueToString(left) + oracleValueToString(right), nil
		}
		return oracleValueToInt64(left) + oracleValueToInt64(right), nil
	case "-":
		return oracleValueToInt64(left) - oracleValueToInt64(right), nil
	case "*":
		return oracleValueToInt64(left) * oracleValueToInt64(right), nil
	default:
		return nil, nil
	}
}

func (evaluator *streamEvaluator) evalCallExpr(expr *ast_domain.CallExpression) (any, error) {
	if callee, ok := expr.Callee.(*ast_domain.Identifier); ok && callee.Name == "len" && len(expr.Args) == 1 {
		argVal, err := evaluator.evalExpr(expr.Args[0])
		if err != nil {
			return nil, err
		}
		return int64(oracleCollectionLen(argVal)), nil
	}
	return defaultValueForAnnotation(expr.GoAnnotations), nil
}

func evalStreamProgram(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	env streamEvalEnv,
) (streamEvalResult, error) {
	if program == nil {
		return streamEvalResult{}, errOracleNilProgram
	}
	rootScope := make(map[string]any, len(env.Vars))
	maps.Copy(rootScope, env.Vars)

	var initialBuf []byte
	if env.EmitContext != nil {
		initialBuf = env.EmitContext.Buf
	}
	evaluator := &streamEvaluator{
		program:      program,
		env:          env,
		scopes:       []map[string]any{rootScope},
		buf:          initialBuf,
		svgSymbolSet: make(map[string]struct{}),
	}
	if err := evaluator.runRange(ctx, 0, len(program.Ops)); err != nil {
		return streamEvalResult{}, err
	}
	evaluator.flushToEmitContext()
	return streamEvalResult{
		HTML:                 string(evaluator.buf),
		RegisteredSVGSymbols: evaluator.svgSymbols,
	}, nil
}

func defaultOracleLocaleResolver(currentLocale string) func(rawHref, langOverride string, hasLang bool) string {
	if currentLocale == "" {
		currentLocale = oracleDefaultLocale
	}
	return func(rawHref, langOverride string, hasLang bool) string {
		if rawHref == "" ||
			strings.HasPrefix(rawHref, "http://") ||
			strings.HasPrefix(rawHref, "https://") ||
			strings.HasPrefix(rawHref, "#") ||
			strings.HasPrefix(rawHref, "mailto:") ||
			strings.HasPrefix(rawHref, "tel:") {
			return rawHref
		}
		effectiveLocale := currentLocale
		if hasLang {
			if langOverride == "" {
				return rawHref
			}
			effectiveLocale = langOverride
		}
		if strings.HasPrefix(rawHref, "/"+effectiveLocale+"/") {
			return rawHref
		}
		if rawHref == "/" {
			return "/" + effectiveLocale
		}
		if rawHref[0] == '/' {
			return "/" + effectiveLocale + rawHref
		}
		return "/" + effectiveLocale + "/" + rawHref
	}
}

func lookupOracleDynamicSVG(
	catalogue *midend_dto.SVGCatalogueSnapshot,
	dirPrefix string,
	src string,
) (midend_dto.SVGAssetEntry, bool) {
	if catalogue == nil {
		return midend_dto.SVGAssetEntry{}, false
	}
	if dirPrefix != "" && !strings.HasPrefix(src, dirPrefix) {
		return midend_dto.SVGAssetEntry{}, false
	}
	entry, ok := catalogue.Assets[src]
	if !ok || !entry.Valid {
		return midend_dto.SVGAssetEntry{}, false
	}
	return entry, true
}

func formatStreamValue(
	dst []byte,
	value any,
	format midend_dto.StreamExprFormat,
	annotation *ast_domain.GoGeneratorAnnotation,
) ([]byte, error) {
	switch format {
	case midend_dto.ExprFormatEscapedString:
		if rawBytes, ok := value.([]byte); ok {
			return ast_domain.AppendHTMLEscapedBytes(dst, rawBytes), nil
		}
		return ast_domain.AppendHTMLEscaped(dst, oracleValueToString(value)), nil
	case midend_dto.ExprFormatRawString:
		if rawBytes, ok := value.([]byte); ok {
			return append(dst, rawBytes...), nil
		}
		return append(dst, oracleValueToString(value)...), nil
	case midend_dto.ExprFormatRawBytes:
		if rawBytes, ok := value.([]byte); ok {
			return append(dst, rawBytes...), nil
		}
		return append(dst, oracleValueToString(value)...), nil
	case midend_dto.ExprFormatInt64:
		return ast_domain.AppendIntFast(dst, oracleValueToInt64(value)), nil
	case midend_dto.ExprFormatUint64:
		return ast_domain.AppendUintFast(dst, oracleValueToUint64(value)), nil
	case midend_dto.ExprFormatFloat64:
		bitSize := oracleFloat64Bits
		if isFloat32TypeAnnotation(annotation) {
			bitSize = oracleFloat32Bits
		}
		return strconv.AppendFloat(dst, oracleValueToFloat64(value), 'f', -1, bitSize), nil
	case midend_dto.ExprFormatBool:
		return strconv.AppendBool(dst, isOracleTruthy(value)), nil
	case midend_dto.ExprFormatAny:
		return ast_domain.AppendValueEscaped(dst, value), nil
	case midend_dto.ExprFormatFNVString:
		return ast_domain.AppendFNVString(dst, oracleValueToString(value)), nil
	case midend_dto.ExprFormatFNVInt64:
		return ast_domain.AppendFNVInt64(dst, oracleValueToInt64(value)), nil
	case midend_dto.ExprFormatFNVUint64:
		return ast_domain.AppendFNVUint64(dst, oracleValueToUint64(value)), nil
	case midend_dto.ExprFormatFNVFloat64:
		return ast_domain.AppendFNVFloat64(dst, oracleValueToFloat64(value)), nil
	case midend_dto.ExprFormatFNVAny:
		return ast_domain.AppendFNVAny(dst, value), nil
	default:
		return dst, fmt.Errorf("expression format %d: %w", format, errOracleUnknownFormat)
	}
}

func isOracleTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case []byte:
		return len(typed) > 0
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case uint64:
		return typed != 0
	case float64:
		return typed != 0
	default:
		refVal := reflect.ValueOf(value)
		switch refVal.Kind() {
		case reflect.Slice, reflect.Map, reflect.Array, reflect.String:
			return refVal.Len() > 0
		default:
			return !refVal.IsZero()
		}
	}
}

func oracleCollectionLen(value any) int {
	if value == nil {
		return 0
	}
	refVal := reflect.ValueOf(value)
	switch refVal.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array, reflect.String:
		return refVal.Len()
	default:
		return 0
	}
}

func oracleValueToString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, oracleBase10)
	case uint64:
		return strconv.FormatUint(typed, oracleBase10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, oracleFloat64Bits)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return fmt.Sprint(value)
	}
}

func oracleValueToInt64(value any) int64 {
	switch typed := value.(type) {
	case nil:
		return 0
	case int64:
		return typed
	case int:
		return int64(typed)
	case uint64:
		return int64(typed)
	case float64:
		return int64(typed)
	case bool:
		if typed {
			return 1
		}
		return 0
	case string:
		if parsed, err := strconv.ParseInt(typed, oracleBase10, oracleFloat64Bits); err == nil {
			return parsed
		}
		return int64(len(typed))
	default:
		return 0
	}
}

func oracleValueToUint64(value any) uint64 {
	switch typed := value.(type) {
	case nil:
		return 0
	case uint64:
		return typed
	case int64:
		if typed < 0 {
			return 0
		}
		return uint64(typed)
	case int:
		if typed < 0 {
			return 0
		}
		return uint64(typed)
	case float64:
		if typed < 0 {
			return 0
		}
		return uint64(typed)
	case bool:
		if typed {
			return 1
		}
		return 0
	case string:
		if parsed, err := strconv.ParseUint(typed, oracleBase10, oracleFloat64Bits); err == nil {
			return parsed
		}
		return uint64(len(typed))
	default:
		return 0
	}
}

func oracleValueToFloat64(value any) float64 {
	switch typed := value.(type) {
	case nil:
		return 0
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int64:
		return float64(typed)
	case int:
		return float64(typed)
	case uint64:
		return float64(typed)
	case bool:
		if typed {
			return 1
		}
		return 0
	case string:
		if parsed, err := strconv.ParseFloat(typed, oracleFloat64Bits); err == nil {
			return parsed
		}
		return float64(len(typed))
	default:
		return 0
	}
}

func defaultValueForAnnotation(annotation *ast_domain.GoGeneratorAnnotation) any {
	if annotation == nil || annotation.ResolvedType == nil {
		return ""
	}
	switch annotation.ResolvedType.CanonicalTypeString {
	case "bool":
		return false
	case "int", "int64", "int32":
		return int64(0)
	case "uint", "uint64", "uint32":
		return uint64(0)
	case "float64", "float32":
		return float64(0)
	case "[]string":
		return []string(nil)
	case "map[string]string":
		return map[string]string(nil)
	default:
		return ""
	}
}

func isStringTypeAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	if annotation.ResolvedType.CanonicalTypeString == "string" {
		return true
	}
	ident, ok := annotation.ResolvedType.TypeExpression.(*goast.Ident)
	return ok && ident.Name == "string"
}

func isFloat32TypeAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	return annotation.ResolvedType.CanonicalTypeString == "float32"
}

func isBoolMapAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	mapType, ok := annotation.ResolvedType.TypeExpression.(*goast.MapType)
	if !ok {
		return false
	}
	valIdent, ok := mapType.Value.(*goast.Ident)
	return ok && valIdent.Name == "bool"
}

func isStringMapAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil || annotation.ResolvedType == nil {
		return false
	}
	mapType, ok := annotation.ResolvedType.TypeExpression.(*goast.MapType)
	if !ok {
		return false
	}
	valIdent, ok := mapType.Value.(*goast.Ident)
	return ok && valIdent.Name == "string"
}

func newOracleSVGRegistry(catalogue *midend_dto.SVGCatalogueSnapshot) *render_domain.MockRegistryPort {
	return &render_domain.MockRegistryPort{
		GetAssetRawSVGFunc: func(_ context.Context, assetID string) (*render_domain.ParsedSvgData, error) {
			if catalogue == nil {
				return nil, errOracleSVGNotFound
			}
			entry, exists := catalogue.Assets[assetID]
			if !exists || !entry.Valid {
				return nil, errOracleSVGNotFound
			}
			rootAttrs := svgasset.ParseRootAttributes(entry.OpenTagAttrs)
			attrs := make([]ast_domain.HTMLAttribute, len(rootAttrs))
			for index, attr := range rootAttrs {
				attrs[index] = ast_domain.HTMLAttribute{Name: attr.Name, Value: attr.Value}
			}
			return &render_domain.ParsedSvgData{
				CachedSymbol:      entry.SymbolMarkup,
				CachedDefs:        entry.DefsMarkup,
				EscapedArtefactID: entry.EscapedID,
				Attributes:        attrs,
			}, nil
		},
	}
}

func newOracleRenderOrchestrator(
	stripHTMLComments bool,
	catalogue *midend_dto.SVGCatalogueSnapshot,
) *render_domain.RenderOrchestrator {
	return render_domain.NewRenderOrchestrator(
		nil,
		nil,
		newOracleSVGRegistry(catalogue),
		nil,
		render_domain.WithStripHTMLComments(stripHTMLComments),
	)
}

func newOracleHTTPRequest(ctx context.Context, locale string) *http.Request {
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/oracle", nil)
	if locale != "" {
		pikoCtx := &daemon_dto.PikoRequestCtx{Locale: locale}
		request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), pikoCtx))
	}
	return request
}

func newOracleSiteConfig(i18nEnabled bool, defaultLocale string) *config.WebsiteConfig {
	if !i18nEnabled {
		return nil
	}
	if defaultLocale == "" {
		defaultLocale = oracleDefaultLocale
	}
	return &config.WebsiteConfig{
		I18n: config.I18nConfig{
			Strategy:      "prefix",
			DefaultLocale: defaultLocale,
		},
	}
}

func renderFragmentWithOrchestrator(
	ctx context.Context,
	orchestrator *render_domain.RenderOrchestrator,
	template *ast_domain.TemplateAST,
	locale string,
	i18nEnabled bool,
) (string, error) {
	recorder := httptest.NewRecorder()
	request := newOracleHTTPRequest(ctx, locale)
	siteConfig := newOracleSiteConfig(i18nEnabled, oracleDefaultLocale)
	var buffer bytes.Buffer
	err := orchestrator.RenderAST(ctx, &buffer, recorder, request, render_domain.RenderASTOptions{
		Template:   template,
		Metadata:   &templater_dto.InternalMetadata{Title: "Oracle"},
		SiteConfig: siteConfig,
		PageID:     oraclePageID,
		IsFragment: true,
	})
	if err != nil {
		return "", err
	}
	return buffer.String(), nil
}

func renderStaticTreeBody(
	ctx context.Context,
	template *ast_domain.TemplateAST,
	stripHTMLComments bool,
	locale string,
	i18nEnabled bool,
	catalogue *midend_dto.SVGCatalogueSnapshot,
) (string, error) {
	orchestrator := newOracleRenderOrchestrator(stripHTMLComments, catalogue)
	fullFragment, err := renderFragmentWithOrchestrator(ctx, orchestrator, template, locale, i18nEnabled)
	if err != nil {
		return "", err
	}
	openMarker := `<div id="app" data-pageid="` + oraclePageID + `">`
	_, afterOpen, hasOpen := strings.Cut(fullFragment, openMarker)
	if !hasOpen {
		return fullFragment, nil
	}
	body, _, _ := strings.Cut(afterOpen, `    </div>`)
	return body, nil
}

func renderStreamWithOrchestrator(
	ctx context.Context,
	orchestrator *render_domain.RenderOrchestrator,
	program *midend_dto.StreamProgram,
	env streamEvalEnv,
	locale string,
	i18nEnabled bool,
) (string, error) {
	var evalErr error
	directTemplate := &ast_domain.TemplateAST{
		DirectBody: func(emitCtx *ast_domain.DirectEmitContext) {
			runEnv := env
			runEnv.EmitContext = emitCtx
			_, evalErr = evalStreamProgram(ctx, program, runEnv)
		},
	}
	rendered, err := renderFragmentWithOrchestrator(ctx, orchestrator, directTemplate, locale, i18nEnabled)
	if evalErr != nil {
		return "", evalErr
	}
	return rendered, err
}

func defaultFuzzEvalEnv(optionFlags byte, stripComments bool, catalogue *midend_dto.SVGCatalogueSnapshot) streamEvalEnv {
	items := []string{"alpha", "beta & <gamma>"}
	if optionFlags&0x08 != 0 {
		items = nil
	}
	iconName := "star"
	if optionFlags&0x80 != 0 {
		iconName = "missing"
	}
	return streamEvalEnv{
		Vars: map[string]any{
			"v":         "<v&1>",
			"titleText": `a "b" & c`,
			"isHidden":  optionFlags&0x10 != 0,
			"isOn":      optionFlags&0x20 != 0,
			"dynClass":  "dyn-a  dyn-b",
			"visible":   optionFlags&0x40 != 0,
			"bodyText":  "body & <text>",
			"colour":    "rebeccapurple",
			"condA":     optionFlags&0x10 != 0,
			"condB":     optionFlags&0x20 != 0,
			"items":     items,
			"entries":   map[string]string{"b": "two", "a": "one"},
			"keepItem":  optionFlags&0x40 != 0,
			"linkURL":   "/docs?x=1&y=2",
			"iconName":  iconName,
			"SafeLabel": "Safe_Label-42",
		},
		SVGCatalogue:      catalogue,
		CurrentLocale:     oracleDefaultLocale,
		StripHTMLComments: stripComments,
	}
}

func isStaticTreeRenderable(template *ast_domain.TemplateAST) bool {
	if template == nil {
		return true
	}
	for _, root := range template.RootNodes {
		if !isNodeStaticTreeRenderable(root, 0) {
			return false
		}
	}
	return true
}

func isNodeStaticTreeRenderable(node *ast_domain.TemplateNode, depth int) bool {
	if node == nil {
		return true
	}
	if depth > evalMaxControlDepth {
		return false
	}
	if len(node.RichText()) > 0 || len(node.DynamicAttributes()) > 0 {
		return false
	}
	if node.TagName == "piko:content" {
		return false
	}
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		return false
	}
	if node.Key != nil {
		if _, isLit := node.Key.(*ast_domain.StringLiteral); !isLit {
			return false
		}
	}
	for _, directiveType := range []ast_domain.DirectiveType{
		ast_domain.DirectiveIf,
		ast_domain.DirectiveElseIf,
		ast_domain.DirectiveElse,
		ast_domain.DirectiveFor,
		ast_domain.DirectiveClass,
		ast_domain.DirectiveStyle,
		ast_domain.DirectiveShow,
		ast_domain.DirectiveText,
		ast_domain.DirectiveHTML,
		ast_domain.DirectiveModel,
		ast_domain.DirectiveBind,
		ast_domain.DirectiveOn,
		ast_domain.DirectiveEvent,
		ast_domain.DirectiveScaffold,
	} {
		if node.GetDirective(directiveType) != nil {
			return false
		}
	}
	for _, child := range node.Children {
		if !isNodeStaticTreeRenderable(child, depth+1) {
			return false
		}
	}
	return true
}

func formatAndParseEmittedBody(
	t *testing.T,
	packageName string,
	output *driven_code_emitter_go_stream.StreamEmitOutput,
) string {
	t.Helper()

	importSpecs := make([]goast.Spec, 0, len(output.RequiredImports)+1)
	mergedImports := make(map[string]string, len(output.RequiredImports)+1)
	maps.Copy(mergedImports, output.RequiredImports)
	mergedImports[annotator_dto.CodegenFacadePackagePath] = annotator_dto.CodegenFacadeQualifier

	for _, importPath := range slices.Sorted(maps.Keys(mergedImports)) {
		qualifier := mergedImports[importPath]
		var nameIdent *goast.Ident
		_, tail, hasSlash := strings.CutLast(importPath, "/")
		assumed := importPath
		if hasSlash {
			assumed = tail
		}
		if qualifier != "" && qualifier != assumed {
			nameIdent = goast.NewIdent(qualifier)
		}
		importSpecs = append(importSpecs, &goast.ImportSpec{
			Name: nameIdent,
			Path: &goast.BasicLit{Kind: token.STRING, Value: strconv.Quote(importPath)},
		})
	}

	buildBody := append(slices.Clone(output.BuildASTStmts), &goast.ReturnStmt{
		Results: []goast.Expr{goast.NewIdent("rootAST")},
	})
	buildFunc := &goast.FuncDecl{
		Name: goast.NewIdent("BuildAST"),
		Type: &goast.FuncType{
			Params: &goast.FieldList{
				List: []*goast.Field{
					{
						Names: []*goast.Ident{goast.NewIdent("r")},
						Type: &goast.StarExpr{
							X: &goast.SelectorExpr{
								X:   goast.NewIdent(annotator_dto.CodegenFacadeQualifier),
								Sel: goast.NewIdent("RequestData"),
							},
						},
					},
				},
			},
			Results: &goast.FieldList{
				List: []*goast.Field{
					{
						Type: &goast.StarExpr{
							X: &goast.SelectorExpr{
								X:   goast.NewIdent(annotator_dto.CodegenRuntimeQualifier),
								Sel: goast.NewIdent("TemplateAST"),
							},
						},
					},
				},
			},
		},
		Body: &goast.BlockStmt{List: buildBody},
	}

	decls := make([]goast.Decl, 0, len(output.Decls)+2)
	decls = append(decls, &goast.GenDecl{Tok: token.IMPORT, Specs: importSpecs})
	decls = append(decls, buildFunc)
	decls = append(decls, output.Decls...)

	fileAST := &goast.File{
		Name:  goast.NewIdent(packageName),
		Decls: decls,
	}

	fileSet := token.NewFileSet()
	var buffer bytes.Buffer
	require.NoError(t, format.Node(&buffer, fileSet, fileAST), "formatting emitted AST")
	formatted, err := format.Source(buffer.Bytes())
	require.NoError(t, err, "re-formatting emitted source")

	parsedFile, err := parser.ParseFile(token.NewFileSet(), packageName+"_gen.go", formatted, 0)
	require.NoError(t, err, "parsing emitted Go source:\n%s", string(formatted))
	assert.Equal(t, packageName, parsedFile.Name.Name)

	return string(formatted)
}

func TestSemanticOracle_OptimisedVsUnoptimisedParity(t *testing.T) {
	t.Parallel()

	allOptPasses := []midend_dto.PassID{
		midend_dto.PassOptimiseSVGRegistration,
		midend_dto.PassDeduplicateStreamExpressions,
		midend_dto.PassHoistLoopInvariants,
		midend_dto.PassEliminateDeadStreamCode,
		midend_dto.PassElideStreamEscapes,
		midend_dto.PassSpecialisePartials,
		midend_dto.PassFoldClassObjects,
		midend_dto.PassFoldStyleObjects,
	}
	catalogue := sampleSVGCatalogue()
	component := &annotator_dto.VirtualComponent{
		HashedName: "page_oracle_opt",
		IsPage:     true,
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"SafeLabel"},
			IsDefaultRender:  false,
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
			IsSideEffectFree: true,
		},
	}

	buildLoopCSELICMTemplate := func() *ast_domain.TemplateAST {
		safeMember := &ast_domain.MemberExpression{
			Base:     typedIdent("data", "PageData"),
			Property: &ast_domain.Identifier{Name: "SafeLabel"},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{
				ResolvedType: &ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"},
			},
		}
		textA := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
		textA.SetRichText([]ast_domain.TextPart{
			{IsLiteral: false, Expression: typedIdent("outerLabel", "string")},
			{IsLiteral: true, Literal: ":"},
			{IsLiteral: false, Expression: typedIdent("item", "string")},
			{IsLiteral: true, Literal: "|"},
			{IsLiteral: false, Expression: typedIdent("item", "string")},
			{IsLiteral: true, Literal: "|"},
			{IsLiteral: false, Expression: typedIdent("outerLabel", "string")},
			{IsLiteral: true, Literal: "|"},
			{IsLiteral: false, Expression: safeMember},
		})
		svgInLoop := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
			{Name: "class", Value: "w-4"},
		}, nil)
		loopNode := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{textA, svgInLoop})
		loopNode.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "index"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
				Collection:    typedIdent("items", "[]string"),
			},
		})
		return &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				ast_domain.NewElementNode("ul", nil, []*ast_domain.TemplateNode{loopNode}),
			},
		}
	}

	buildFoldedClassStyleTemplate := func() *ast_domain.TemplateAST {
		boolMapAnn := &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("bool")},
			},
		}
		stringMapAnn := &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("string")},
			},
		}
		node := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
			{Name: "class", Value: "card"},
			{Name: "style", Value: "margin: 0"},
		}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Body")})
		node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
			Type: ast_domain.DirectiveClass,
			Expression: &ast_domain.ObjectLiteral{
				GoAnnotations: boolMapAnn,
				Pairs:         map[string]ast_domain.Expression{"open": typedIdent("isOpen", "bool")},
			},
		})
		node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
			Type: ast_domain.DirectiveStyle,
			Expression: &ast_domain.ObjectLiteral{
				GoAnnotations: stringMapAnn,
				Pairs:         map[string]ast_domain.Expression{"color": typedIdent("colour", "string")},
			},
		})
		node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
			Type:       ast_domain.DirectiveShow,
			Expression: typedIdent("visible", "bool"),
		})
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	}

	buildRepeatedSVGAndIfTemplate := func() *ast_domain.TemplateAST {
		svgTop := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
		}, nil)
		svgCond := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
			{Name: "class", Value: "badge"},
		}, nil)
		ifDiv := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{svgCond})
		ifDiv.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: typedIdent("condA", "bool"),
		})
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{svgTop, ifDiv}}
	}

	testCases := []struct {
		template      func() *ast_domain.TemplateAST
		env           streamEvalEnv
		name          string
		stripComments bool
		i18nEnabled   bool
	}{
		{
			name:     "loop CSE LICM escape elision and hoisted SVG with non-empty items",
			template: buildLoopCSELICMTemplate,
			env: streamEvalEnv{
				Vars: map[string]any{
					"outerLabel": "Header & <Tag>",
					"items":      []string{"one", "two & <three>"},
					"data":       map[string]any{"SafeLabel": "Safe_ASCII_123"},
				},
				SVGCatalogue:  catalogue,
				CurrentLocale: "en",
			},
		},
		{
			name:     "loop hoisted SVG registration skipped cleanly when items is empty",
			template: buildLoopCSELICMTemplate,
			env: streamEvalEnv{
				Vars: map[string]any{
					"outerLabel": "Unused",
					"items":      []string{},
					"data":       map[string]any{"SafeLabel": "Safe"},
				},
				SVGCatalogue:  catalogue,
				CurrentLocale: "en",
			},
		},
		{
			name:     "folded vs unfolded p-class p-style and hidden p-show",
			template: buildFoldedClassStyleTemplate,
			env: streamEvalEnv{
				Vars: map[string]any{
					"isOpen":  true,
					"colour":  "crimson",
					"visible": false,
				},
				CurrentLocale: "en",
			},
		},
		{
			name:     "folded vs unfolded p-class p-style and visible p-show",
			template: buildFoldedClassStyleTemplate,
			env: streamEvalEnv{
				Vars: map[string]any{
					"isOpen":  false,
					"colour":  "navy",
					"visible": true,
				},
				CurrentLocale: "en",
			},
		},
		{
			name:     "deduplicated static SVG registrations across branch",
			template: buildRepeatedSVGAndIfTemplate,
			env: streamEvalEnv{
				Vars:          map[string]any{"condA": true},
				SVGCatalogue:  catalogue,
				CurrentLocale: "en",
			},
		},
		{
			name:          "rich stage template with i18n and comments kept",
			template:      buildRichStageTemplate,
			stripComments: false,
			i18nEnabled:   true,
			env: streamEvalEnv{
				Vars: map[string]any{
					"showPrimary":   true,
					"showSecondary": false,
					"isActive":      true,
					"colour":        "teal",
					"isVisible":     false,
					"items":         []string{"x", "y & z"},
				},
				SVGCatalogue:      catalogue,
				CurrentLocale:     "en",
				StripHTMLComments: false,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			template := testCase.template()
			deps := midend_domain.CompilerDependencies{
				StaticRenderer: midend_domain.DisabledStaticRenderer(),
				SVGCatalogue:   newSVGCatalogueMock(catalogue),
			}

			optPolicy := midend_dto.DefaultPolicy()
			optPolicy.Targets = optPolicy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
			optPolicy.StripHTMLComments = testCase.stripComments
			optPolicy.VerifyAfterPasses = true

			unoptPolicy := optPolicy
			unoptPolicy.DisabledPasses = midend_dto.NewDisabledPasses(allOptPasses...)

			optResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
				Template:            template,
				MainComponent:       component,
				SVGCatalogue:        catalogue,
				Policy:              optPolicy,
				Kind:                midend_dto.ComponentPage,
				ClientRuntimeActive: true,
				I18nEnabled:         testCase.i18nEnabled,
			})
			require.NoError(t, err)
			require.NotNil(t, optResult.Stream)

			unoptResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
				Template:            template,
				MainComponent:       component,
				SVGCatalogue:        catalogue,
				Policy:              unoptPolicy,
				Kind:                midend_dto.ComponentPage,
				ClientRuntimeActive: true,
				I18nEnabled:         testCase.i18nEnabled,
			})
			require.NoError(t, err)
			require.NotNil(t, unoptResult.Stream)

			optEval, err := evalStreamProgram(t.Context(), optResult.Stream, testCase.env)
			require.NoError(t, err)
			unoptEval, err := evalStreamProgram(t.Context(), unoptResult.Stream, testCase.env)
			require.NoError(t, err)

			assert.Equal(t, unoptEval.HTML, optEval.HTML, "optimised HTML must match unoptimised HTML byte-for-byte")
			assert.ElementsMatch(t, unoptEval.RegisteredSVGSymbols, optEval.RegisteredSVGSymbols, "registered SVG symbol sets must match")
		})
	}
}

func TestSemanticOracle_TargetHTMLVsTargetTreeParity(t *testing.T) {
	t.Parallel()

	catalogue := sampleSVGCatalogue()

	testCases := []struct {
		buildTemplate       func() *ast_domain.TemplateAST
		scopedCSS           annotator_dto.ScopedCSSSummary
		componentName       string
		name                string
		stripComments       bool
		i18nEnabled         bool
		clientRuntimeActive bool
		enableScopeElision  bool
	}{
		{
			name:          "NodeRawHTML mixed with escaped text and elements",
			componentName: "page_oracle_raw_html",
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode("article", []ast_domain.HTMLAttribute{{Name: "class", Value: "post"}}, []*ast_domain.TemplateNode{
							{NodeType: ast_domain.NodeRawHTML, TextContent: `<em data-x="1">raw & unescaped</em>`},
							ast_domain.NewTextNode("1 < 2 & 3 > 0"),
						}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "NodeComment with angle brackets and ampersand kept",
			componentName: "page_oracle_comment_keep",
			stripComments: false,
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{NodeType: ast_domain.NodeComment, TextContent: " a < b & c > d "},
						ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("after")}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "NodeComment with angle brackets and ampersand stripped",
			componentName: "page_oracle_comment_strip",
			stripComments: true,
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{NodeType: ast_domain.NodeComment, TextContent: " a < b & c > d "},
						ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("after")}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "piko:a query params and lang override with i18n disabled",
			componentName: "page_oracle_piko_a_no_i18n",
			i18nEnabled:   false,
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
							{Name: "href", Value: "/about?a=1&b=2"},
							{Name: "class", Value: "nav"},
						}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("About")}),
						ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
							{Name: "href", Value: "/about"},
							{Name: "lang", Value: "fr"},
						}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("A propos")}),
						ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
							{Name: "href", Value: "https://piko.sh/?q=1&p=2"},
						}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("External")}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "piko:a query params and lang override with i18n enabled",
			componentName: "page_oracle_piko_a_i18n",
			i18nEnabled:   true,
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
							{Name: "href", Value: "/about?a=1&b=2"},
							{Name: "class", Value: "nav"},
						}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("About")}),
						ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
							{Name: "href", Value: "/about"},
							{Name: "lang", Value: "fr"},
						}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("A propos")}),
						ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
							{Name: "href", Value: "https://piko.sh/?q=1&p=2"},
						}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("External")}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "piko:img plain static and responsive tree hole",
			componentName: "page_oracle_piko_img",
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "images/pic.png"},
							{Name: "alt", Value: "Pic & Logo"},
						}, nil),
						ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "images/hero.png"},
							{Name: "widths", Value: "400,800"},
							{Name: "alt", Value: "Hero"},
						}, nil),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "piko:img reserved pipeline attributes are treated alike on both paths",
			componentName: "page_oracle_piko_img_reserved",
			buildTemplate: func() *ast_domain.TemplateAST {
				pikoImage := func(attributes ...ast_domain.HTMLAttribute) *ast_domain.TemplateNode {
					base := []ast_domain.HTMLAttribute{
						{Name: "src", Value: "images/pic.png"},
						{Name: "alt", Value: "Pic"},
						{Name: "class", Value: "photo"},
						{Name: "data-sizes", Value: "kept"},
						{Name: "loading", Value: "lazy"},
					}
					return ast_domain.NewElementNode(ast_domain.TagPikoImg, append(base, attributes...), nil)
				}
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						pikoImage(),
						pikoImage(ast_domain.HTMLAttribute{Name: "profile", Value: "thumb"}),
						pikoImage(ast_domain.HTMLAttribute{Name: "densities", Value: "1x,2x"}),
						pikoImage(ast_domain.HTMLAttribute{Name: "sizes", Value: "100vw"}),
						pikoImage(ast_domain.HTMLAttribute{Name: "formats", Value: "webp"}),
						pikoImage(ast_domain.HTMLAttribute{Name: "widths", Value: "400,800"}),
						pikoImage(ast_domain.HTMLAttribute{Name: "variant", Value: "hero"}),
						pikoImage(ast_domain.HTMLAttribute{Name: "cms-media", Value: "media-1"}),
						pikoImage(
							ast_domain.HTMLAttribute{Name: "densities", Value: "1x,2x"},
							ast_domain.HTMLAttribute{Name: "sizes", Value: "50vw"},
							ast_domain.HTMLAttribute{Name: "formats", Value: "avif,webp"},
						),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "piko:svg escapes root and user attributes once on both paths",
			componentName: "page_oracle_piko_svg_escaping",
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "@/lib/icons/quote.svg"},
							{Name: "title", Value: `Tom & "Jerry"`},
							{Name: "class", Value: "big <b>"},
						}, nil),
						ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "@/lib/icons/a&b.svg"},
							{Name: "data-x", Value: `'single' & <angle>`},
						}, nil),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "piko:svg catalogue hit miss and broken fallback",
			componentName: "page_oracle_piko_svg",
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "@/lib/icons/star.svg"},
							{Name: "class", Value: "w-5"},
						}, nil),
						ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "@/lib/icons/missing.svg"},
						}, nil),
						ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
							{Name: "src", Value: "@/lib/icons/broken.svg"},
						}, nil),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "fragment with static partial and p-key wrapping an OpTreeHole child",
			componentName: "page_oracle_fragment_hole",
			buildTemplate: func() *ast_domain.TemplateAST {
				holeChild := ast_domain.NewElementNode("path", []ast_domain.HTMLAttribute{
					{Name: "d", Value: "M0 0 L10 10"},
				}, []*ast_domain.TemplateNode{
					ast_domain.NewElementNode("title", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("tip")}),
				})
				fragment := &ast_domain.TemplateNode{
					NodeType: ast_domain.NodeFragment,
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						PartialInfo: &ast_domain.PartialInvocationInfo{
							InvocationKey:      "frag_1",
							PartialPackageName: "partials_frag_1234",
						},
					},
					Attributes: []ast_domain.HTMLAttribute{
						{Name: "partial", Value: "frag_scope"},
						{Name: "p-key", Value: "frag-key-1"},
					},
					Children: []*ast_domain.TemplateNode{holeChild},
				}
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode("svg", []ast_domain.HTMLAttribute{{Name: "viewBox", Value: "0 0 16 16"}}, []*ast_domain.TemplateNode{fragment}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:          "void elements and empty SVG shapes",
			componentName: "page_oracle_void",
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{
							ast_domain.NewElementNode("br", nil, nil),
							ast_domain.NewElementNode("hr", nil, nil),
							ast_domain.NewElementNode("input", []ast_domain.HTMLAttribute{
								{Name: "type", Value: "text"},
								{Name: "placeholder", Value: `a "b" & c`},
							}, nil),
							ast_domain.NewElementNode("svg", []ast_domain.HTMLAttribute{{Name: "viewBox", Value: "0 0 10 10"}}, []*ast_domain.TemplateNode{
								ast_domain.NewElementNode("path", []ast_domain.HTMLAttribute{{Name: "d", Value: "M0 0"}}, nil),
								ast_domain.NewElementNode("circle", []ast_domain.HTMLAttribute{{Name: "r", Value: "3"}}, nil),
							}),
						}),
					},
				}
			},
			clientRuntimeActive: true,
		},
		{
			name:                "Tailwind arbitrary variant class under selector-based scope elision",
			componentName:       "scope_tw_oracle",
			clientRuntimeActive: false,
			enableScopeElision:  true,
			scopedCSS: annotator_dto.ScopedCSSSummary{
				StyledScopeIDs: []string{"scope_tw_oracle"},
				SelectorFilters: []annotator_dto.ScopeSelectorFilter{
					{
						ScopeID: "scope_tw_oracle",
						Classes: []string{"[&>svg]:w-4"},
					},
				},
			},
			buildTemplate: func() *ast_domain.TemplateAST {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						ast_domain.NewElementNode("main", nil, []*ast_domain.TemplateNode{
							ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
								{Name: "class", Value: "[&>svg]:w-4 flex"},
							}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("icon wrap")}),
							ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
								{Name: "class", Value: "plain"},
							}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("elided")}),
						}),
					},
				}
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			template := testCase.buildTemplate()
			component := &annotator_dto.VirtualComponent{
				HashedName: testCase.componentName,
				IsPage:     true,
			}
			deps := midend_domain.CompilerDependencies{
				StaticRenderer: midend_domain.DisabledStaticRenderer(),
				SVGCatalogue:   newSVGCatalogueMock(catalogue),
			}

			for _, lane := range oracleTargetParityLanes() {
				t.Run(lane.name, func(t *testing.T) {
					treePolicy := lane.basePolicy()
					treePolicy.StripHTMLComments = testCase.stripComments
					treePolicy.VerifyAfterPasses = true
					if testCase.enableScopeElision {
						treePolicy.ElideScopeAttributes = midend_dto.KindsOf(midend_dto.ComponentPage)
					}

					htmlPolicy := treePolicy
					htmlPolicy.Targets = htmlPolicy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))

					request := midend_dto.CompileRequest{
						Template:            template,
						MainComponent:       component,
						SVGCatalogue:        catalogue,
						ScopedCSS:           testCase.scopedCSS,
						Kind:                midend_dto.ComponentPage,
						ClientRuntimeActive: testCase.clientRuntimeActive,
						I18nEnabled:         testCase.i18nEnabled,
					}

					treeRequest := request
					treeRequest.Policy = treePolicy
					treeResult, err := midend_domain.Compile(t.Context(), deps, treeRequest)
					require.NoError(t, err)
					require.NotNil(t, treeResult.Tree)

					htmlRequest := request
					htmlRequest.Policy = htmlPolicy
					htmlResult, err := midend_domain.Compile(t.Context(), deps, htmlRequest)
					require.NoError(t, err)
					require.NotNil(t, htmlResult.Stream)

					orchestrator := newOracleRenderOrchestrator(testCase.stripComments, catalogue)

					treeRendered, err := renderFragmentWithOrchestrator(
						t.Context(),
						orchestrator,
						mustTemplateClone(t, treeResult.Tree.Template),
						oracleDefaultLocale,
						testCase.i18nEnabled,
					)
					require.NoError(t, err)

					streamRendered, err := renderStreamWithOrchestrator(
						t.Context(),
						orchestrator,
						htmlResult.Stream,
						streamEvalEnv{
							SVGCatalogue:      catalogue,
							CurrentLocale:     oracleDefaultLocale,
							StripHTMLComments: testCase.stripComments,
						},
						oracleDefaultLocale,
						testCase.i18nEnabled,
					)
					require.NoError(t, err)

					assert.Equal(t, treeRendered, streamRendered, "TargetHTML rendered output must match TargetTree byte-for-byte")

					if testCase.enableScopeElision {
						assert.Contains(t, streamRendered, `partial="scope_tw_oracle"`, "Tailwind [&>svg]:w-4 element must keep its scope")
						assert.Contains(t, streamRendered, `<span class="plain">elided</span>`, "unmatched sibling must elide its scope")
					}
				})
			}
		})
	}
}

func TestSemanticOracle_EmitterRoundTrip(t *testing.T) {
	t.Parallel()

	catalogue := sampleSVGCatalogue()

	buildStaticLinkQuery := func() *ast_domain.TemplateAST {
		return &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
					{Name: "href", Value: "/about?a=1&b=2"},
				}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("About")}),
			},
		}
	}

	buildStaticLinkLangFr := func() *ast_domain.TemplateAST {
		return &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
					{Name: "href", Value: "/about"},
					{Name: "lang", Value: "fr"},
				}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("A propos")}),
			},
		}
	}

	buildDynamicLinkLangFr := func() *ast_domain.TemplateAST {
		hrefIdent := typedIdent("href", "string")
		hrefIdent.GoAnnotations.ResolvedType.TypeExpression = goast.NewIdent("string")
		link := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
			{Name: "lang", Value: "fr"},
		}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Dynamic")})
		link.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "href", Expression: hrefIdent, GoAnnotations: hrefIdent.GoAnnotations},
		})
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{link}}
	}

	buildRawAndComment := func() *ast_domain.TemplateAST {
		return &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{NodeType: ast_domain.NodeRawHTML, TextContent: `<strong>raw & ok</strong>`},
				{NodeType: ast_domain.NodeComment, TextContent: " comment < & > "},
			},
		}
	}

	buildLoopsAndIf := func() *ast_domain.TemplateAST {
		textNode := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
		textNode.SetRichText([]ast_domain.TextPart{{IsLiteral: false, Expression: typedIdent("item", "string")}})

		showItemIdent := typedIdent("showItem", "bool")
		showItemIdent.GoAnnotations.ResolvedType.TypeExpression = goast.NewIdent("bool")
		ifEl := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{textNode})
		ifEl.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: showItemIdent,
		})
		elseEl := ast_domain.NewElementNode("em", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("none")})
		elseEl.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{Type: ast_domain.DirectiveElse})

		loopEl := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{ifEl, elseEl})
		loopEl.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "index"},
				ItemVariable:  &ast_domain.Identifier{Name: "item"},
				Collection:    typedIdent("items", "[]string"),
			},
		})
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{loopEl}}
	}

	buildNestedLoopsWithBarriers := func() *ast_domain.TemplateAST {
		innerLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
			{Name: "href", Value: "/item"},
			{Name: "lang", Value: "fr"},
		}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Link")})
		innerSVG := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
		}, nil)
		innerLoop := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{innerLink, innerSVG})
		innerLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "inner"},
				Collection:   &ast_domain.IntegerLiteral{Value: 2},
			},
		})
		outerLoop := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{innerLoop})
		outerLoop.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				IndexVariable: &ast_domain.Identifier{Name: "rowIndex"},
				ItemVariable:  &ast_domain.Identifier{Name: "row"},
				Collection:    typedIdent("rows", "[]string"),
			},
		})
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{outerLoop}}
	}

	buildPikoSVG := func() *ast_domain.TemplateAST {
		staticSVG := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/icons/star.svg"},
			{Name: "class", Value: "w-4"},
		}, nil)
		dynamicSVG := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "class", Value: "w-5"},
		}, nil)
		dynamicSVG.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name: "src",
				Expression: &ast_domain.TemplateLiteral{
					Parts: []ast_domain.TemplateLiteralPart{
						{IsLiteral: true, Literal: "@/lib/icons/"},
						{IsLiteral: false, Expression: typedIdent("iconName", "string")},
						{IsLiteral: true, Literal: ".svg"},
					},
				},
			},
		})
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{staticSVG, dynamicSVG}}
	}

	testCases := []struct {
		buildTemplate func() *ast_domain.TemplateAST
		verifySource  func(t *testing.T, source string)
		packageName   string
		name          string
		i18nEnabled   bool
	}{
		{
			name:          "static piko:a with query string under i18n",
			packageName:   "page_emit_link_query",
			i18nEnabled:   true,
			buildTemplate: buildStaticLinkQuery,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `ResolveLocaleHref("/about?a=1&b=2", "", false)`)
				assert.Contains(t, source, `" href=\""`)
				assert.NotContains(t, source, `ResolveLocaleHref(nil`)
			},
		},
		{
			name:          "static piko:a with lang fr override under i18n",
			packageName:   "page_emit_link_lang_fr",
			i18nEnabled:   true,
			buildTemplate: buildStaticLinkLangFr,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `ResolveLocaleHref("/about", "fr", true)`)
				assert.Contains(t, source, `" href=\""`)
				assert.NotContains(t, source, `" fr=\""`)
				assert.NotContains(t, source, `ResolveLocaleHref(nil`)
			},
		},
		{
			name:          "dynamic piko:a :href with lang fr override under i18n",
			packageName:   "page_emit_dyn_link_lang_fr",
			i18nEnabled:   true,
			buildTemplate: buildDynamicLinkLangFr,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `ResolveLocaleHref(href, "fr", true)`)
				assert.Contains(t, source, `" href=\""`)
				assert.NotContains(t, source, `" fr=\""`)
				assert.NotContains(t, source, `ResolveLocaleHref(nil`)
			},
		},
		{
			name:          "NodeRawHTML and NodeComment",
			packageName:   "page_emit_raw_comment",
			i18nEnabled:   false,
			buildTemplate: buildRawAndComment,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `<strong>raw & ok</strong>`)
				assert.Contains(t, source, `!_pikoEC.StripHTMLComments`)
			},
		},
		{
			name:          "p-for loop with p-if else chain",
			packageName:   "page_emit_for_if",
			i18nEnabled:   false,
			buildTemplate: buildLoopsAndIf,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `for _, item := range items`)
				assert.Contains(t, source, `if showItem`)
			},
		},
		{
			name:          "nested loops with locale href and SVG registration barriers",
			packageName:   "page_emit_nested_barriers",
			i18nEnabled:   true,
			buildTemplate: buildNestedLoopsWithBarriers,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `ResolveLocaleHref("/item", "fr", true)`)
				assert.Contains(t, source, `" href=\""`)
				assert.NotContains(t, source, `" fr=\""`)
				assert.NotContains(t, source, `ResolveLocaleHref(nil`)
				assert.Contains(t, source, `RegisterSVGSymbols`)
			},
		},
		{
			name:          "static and dynamic piko:svg",
			packageName:   "page_emit_svg",
			i18nEnabled:   false,
			buildTemplate: buildPikoSVG,
			verifySource: func(t *testing.T, source string) {
				t.Helper()
				assert.Contains(t, source, `RegisterSVGSymbols`)
				assert.Contains(t, source, `LookupSVG_lib_icons_deadbeef`)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			result := compileTargetHTML(t, testCase.buildTemplate(), testCase.packageName, catalogue, nil, testCase.i18nEnabled)

			output, err := driven_code_emitter_go_stream.EmitStreamBody(
				t.Context(),
				result.Stream,
				&driven_code_emitter_go_stream.StreamEmitOptions{
					ExprEmitter:   oracleExpressionEmitter,
					IslandEmitter: oracleIslandEmitter,
					Request: generator_dto.GenerateRequest{
						PackageName: testCase.packageName,
						SourcePath:  "pages/" + testCase.packageName + ".pk",
					},
				},
			)
			require.NoError(t, err)
			require.NotNil(t, output)
			require.Empty(t, output.Diagnostics)

			source := formatAndParseEmittedBody(t, testCase.packageName, output)
			testCase.verifySource(t, source)
		})
	}
}

type oracleTargetParityLane struct {
	basePolicy func() midend_dto.Policy
	name       string
}

func oracleTargetParityLanes() []oracleTargetParityLane {
	return []oracleTargetParityLane{
		{name: "default policy", basePolicy: midend_dto.DefaultPolicy},
		{name: "production settings", basePolicy: func() midend_dto.Policy {
			policy := generator_domain.MidendPolicyFromEmissionSettings(generator_dto.DefaultProductionEmissionSettings())
			policy.Targets = midend_dto.TargetSelection{}
			return policy
		}},
	}
}

func oracleExpressionEmitter(expr ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	switch typed := expr.(type) {
	case *ast_domain.Identifier:
		return goast.NewIdent(typed.Name), nil, nil
	case *ast_domain.StringLiteral:
		return &goast.BasicLit{Kind: token.STRING, Value: strconv.Quote(typed.Value)}, nil, nil
	case *ast_domain.IntegerLiteral:
		return &goast.BasicLit{Kind: token.INT, Value: strconv.FormatInt(typed.Value, 10)}, nil, nil
	case *ast_domain.BooleanLiteral:
		return goast.NewIdent(strconv.FormatBool(typed.Value)), nil, nil
	case *ast_domain.TemplateLiteral:
		return oracleTemplateLiteral(typed)
	case *ast_domain.MemberExpression:
		property, isIdentifier := typed.Property.(*ast_domain.Identifier)
		if !isIdentifier {
			return oracleUnsupportedExpression(expr)
		}
		base, prerequisites, diagnostics := oracleExpressionEmitter(typed.Base)
		return &goast.SelectorExpr{X: base, Sel: goast.NewIdent(property.Name)}, prerequisites, diagnostics
	default:
		return oracleUnsupportedExpression(expr)
	}
}

func oracleTemplateLiteral(literal *ast_domain.TemplateLiteral) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	var joined goast.Expr = &goast.BasicLit{Kind: token.STRING, Value: `""`}
	var diagnostics []*ast_domain.Diagnostic
	for _, part := range literal.Parts {
		var partExpr goast.Expr = &goast.BasicLit{Kind: token.STRING, Value: strconv.Quote(part.Literal)}
		if part.Expression != nil {
			var partDiagnostics []*ast_domain.Diagnostic
			partExpr, _, partDiagnostics = oracleExpressionEmitter(part.Expression)
			diagnostics = append(diagnostics, partDiagnostics...)
		}
		joined = &goast.BinaryExpr{X: joined, Op: token.ADD, Y: partExpr}
	}
	return joined, nil, diagnostics
}

func oracleUnsupportedExpression(expr ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	return goast.NewIdent("nil"), nil, []*ast_domain.Diagnostic{
		ast_domain.NewDiagnostic(ast_domain.Error, fmt.Sprintf("oracle emitter cannot translate %T", expr), "", ast_domain.Location{}, ""),
	}
}

func oracleIslandEmitter(context.Context, *ast_domain.TemplateNode, *goast.Ident) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
	return goast.NewIdent("nil"), nil, nil
}
