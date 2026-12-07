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

package driven_code_emitter_go_stream

import (
	"context"
	"fmt"
	goast "go/ast"
	"go/token"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// remarkCodeTreeHole marks an unlowered node delegated to ec.Nodes.
	remarkCodeTreeHole = "stream-tree-hole"

	// svgUseTagPrefix joins the open SVG tag with its sprite symbol reference.
	svgUseTagPrefix = `><use href="#`

	// svgUseTagSuffix closes the <use> and <svg> elements.
	svgUseTagSuffix = `"></use></svg>`

	// treeHoleBarrierStmts counts flush, Nodes call and reload statements.
	treeHoleBarrierStmts = 3

	// dynamicSVGHitMaxStmts is the maximum number of statements on a lookup hit.
	dynamicSVGHitMaxStmts = 6

	// missDynamicAttrStmtsPerAttr estimates statements emitted per dynamic attribute on the
	// arena-free SVGHole miss fallback path.
	missDynamicAttrStmtsPerAttr = 3

	// htmlAttributeTypeName is the pikoruntime.HTMLAttribute struct type name.
	htmlAttributeTypeName = "HTMLAttribute"
)

// emitTreeHole flushes ec.Buf = b, invokes ec.Nodes(...) via the injected island
// callback, and restores b = ec.Buf.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which renders the tree hole.
// Returns error which is always nil. The island emitter reports failures as diagnostics.
func (state *streamEmitState) emitTreeHole(
	ctx context.Context,
	op midend_dto.StreamOp,
) ([]goast.Stmt, error) {
	state.recordTreeHoleRemark(op)

	nodesExpr, prepStmts, diags := state.options.IslandEmitter(ctx, op.Node, state.arenaIdent)
	state.diagnostics = append(state.diagnostics, diags...)

	nodesCall := state.callEmitCtx("Nodes", nodesExpr, ident(identNil))
	if outlinedStmts, outlined := state.tryOutlineTreeHole(prepStmts, nodesCall); outlined {
		return outlinedStmts, nil
	}
	statements := make([]goast.Stmt, 0, len(prepStmts)+treeHoleBarrierStmts)
	statements = append(statements, prepStmts...)
	statements = append(statements, state.withFlushBarrier(nodesCall)...)
	return statements, nil
}

// emitDynamicSVGCall emits a compact lookup call against the shared generated
// LookupSVG_<prefix> or LookupSVG_project helper, registering the matched sprite symbol
// via zero-alloc ec.RegisterSVGSymbol on hit and falling back to arena-free ec.SVGHole on
// a lookup miss.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which renders either the matched symbol or the fallback node.
// Returns error when the SVG call cannot be emitted.
func (state *streamEmitState) emitDynamicSVGCall(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	if int(op.MetaIndex) >= len(state.program.DynamicSVGRefs) {
		return nil, fmt.Errorf("DynamicSVGRefs index %d: %w", op.MetaIndex, ErrOutOfBoundsMetaIndex)
	}
	ref := state.program.DynamicSVGRefs[op.MetaIndex]

	helperName := ref.HelperName
	if helperName == "" {
		helperName = generator_helpers.SVGCatalogueHelperName(ref.DirectoryPrefix)
	}
	if !isExportedGoIdentifier(helperName) {
		return nil, fmt.Errorf("dynamic svg helper %q: %w", helperName, ErrInvalidSVGHelperName)
	}

	srcExpr, prereqs := state.emitExpr(ref.SrcExpr)
	srcIdent, srcBindStmts := state.ensureSimpleIdent(srcExpr)
	prereqs = append(prereqs, srcBindStmts...)

	openVar := ident(state.nextTempName())
	symbolVar := ident(state.nextTempName())
	okVar := ident(state.nextTempName())

	var helperFun goast.Expr = ident(helperName)
	if state.options.SVGHelperPackage != "" {
		helperFun = &goast.SelectorExpr{
			X:   ident(state.options.SVGHelperPackage),
			Sel: ident(helperName),
		}
	}

	lookupInit := &goast.AssignStmt{
		Lhs: []goast.Expr{openVar, symbolVar, okVar},
		Tok: token.DEFINE,
		Rhs: []goast.Expr{
			&goast.CallExpr{Fun: helperFun, Args: []goast.Expr{srcIdent}},
		},
	}

	hitBody, err := state.buildDynamicSVGHitBody(openVar, symbolVar, ref)
	if err != nil {
		return nil, err
	}
	missBody, outlined, err := state.tryOutlineDynamicSVGMiss(srcIdent, ref)
	if err != nil {
		return nil, err
	}
	if !outlined {
		missBody, err = state.buildDynamicSVGMissBody(srcIdent, ref)
		if err != nil {
			return nil, err
		}
	}

	ifStmt := &goast.IfStmt{
		Init: lookupInit,
		Cond: okVar,
		Body: &goast.BlockStmt{List: hitBody},
		Else: &goast.BlockStmt{List: missBody},
	}
	return append(prereqs, ifStmt), nil
}

// buildDynamicSVGHitBody builds zero-alloc single-symbol registration and fast-path byte
// appends on an SVG helper hit, preserving canonical class-first attribute order and
// inline dynamic attributes (such as loop p-key).
//
// Takes openVar (*goast.Ident) which names the opening SVG markup.
// Takes symbolVar (*goast.Ident) which names the matched sprite symbol.
// Takes ref (midend_dto.StreamDynamicSVGRef) which describes the dynamic SVG reference.
//
// Returns []goast.Stmt which registers the symbol and renders the SVG.
// Returns error when an attribute cannot be emitted.
func (state *streamEmitState) buildDynamicSVGHitBody(
	openVar *goast.Ident,
	symbolVar *goast.Ident,
	ref midend_dto.StreamDynamicSVGRef,
) ([]goast.Stmt, error) {
	registerCall := state.callEmitCtx("RegisterSVGSymbol", symbolVar)
	body := make([]goast.Stmt, 0, dynamicSVGHitMaxStmts+treeHoleBarrierStmts+len(ref.DynamicAttrs)*2)
	body = append(body, state.withFlushBarrier(registerCall)...)

	if ref.ExtraClassAttr != "" {
		body = append(body,
			state.appendStringLiteral(svgOpenTagPrefix+ref.ExtraClassAttr),
			state.appendSpread(&goast.SliceExpr{X: openVar, Low: intLit(len(svgOpenTagPrefix))}),
		)
	} else {
		body = append(body, state.appendSpread(openVar))
	}

	var pending strings.Builder
	pending.WriteString(ref.ExtraStaticAttrs)

	for index := range ref.DynamicAttrs {
		var err error
		body, err = state.emitDynamicSVGHitAttr(body, &pending, &ref.DynamicAttrs[index])
		if err != nil {
			return nil, err
		}
	}

	pending.WriteString(svgUseTagPrefix)
	body = state.flushPendingLiteral(body, &pending)
	body = append(body,
		state.appendSpread(&goast.SelectorExpr{X: symbolVar, Sel: ident("EscapedID")}),
		state.appendStringLiteral(svgUseTagSuffix),
	)
	return body, nil
}

// emitDynamicSVGHitAttr appends one dynamic attribute onto body on the SVG lookup hit
// path, coalescing adjacent static literals through pending.
//
// Takes body ([]goast.Stmt) which holds the body to process.
// Takes pending (*strings.Builder) which collects adjacent literal bytes.
// Takes attr (*midend_dto.StreamDynamicSVGAttr) which describes the dynamic SVG
// attribute.
//
// Returns []goast.Stmt which includes writes for the attribute.
// Returns error when an attribute operation cannot be emitted.
func (state *streamEmitState) emitDynamicSVGHitAttr(
	body []goast.Stmt,
	pending *strings.Builder,
	attr *midend_dto.StreamDynamicSVGAttr,
) ([]goast.Stmt, error) {
	if attr.IsBool {
		body = state.flushPendingLiteral(body, pending)
		condExpr, prereqs := state.emitExpr(attr.BoolExpr)
		condExpr = wrapTruthiness(condExpr, attr.BoolAnnotation)
		body = append(body, prereqs...)
		return append(body, &goast.IfStmt{
			Cond: condExpr,
			Body: &goast.BlockStmt{
				List: []goast.Stmt{state.appendStringLiteral(" " + attr.Name + `=""`)},
			},
		}), nil
	}

	pending.WriteByte(' ')
	pending.WriteString(attr.Name)
	pending.WriteString(`="`)
	for opIndex := range attr.ValueOps {
		valOp := attr.ValueOps[opIndex]
		if valOp.Kind == midend_dto.OpLiteral {
			pending.WriteString(sliceDynamicSVGAttrText(attr.ValueText, valOp.TextOffset, valOp.TextLength))
			continue
		}
		body = state.flushPendingLiteral(body, pending)
		opStmts, err := state.emitWriteExpr(valOp)
		if err != nil {
			return nil, err
		}
		body = append(body, opStmts...)
	}
	pending.WriteByte('"')
	return body, nil
}

// flushPendingLiteral appends one string literal statement when pending holds buffered
// bytes and resets pending.
//
// Takes body ([]goast.Stmt) which holds the body to process.
// Takes pending (*strings.Builder) which collects adjacent literal bytes.
//
// Returns []goast.Stmt which includes a write for any buffered bytes.
func (state *streamEmitState) flushPendingLiteral(body []goast.Stmt, pending *strings.Builder) []goast.Stmt {
	if pending.Len() == 0 {
		return body
	}
	body = append(body, state.appendStringLiteral(pending.String()))
	pending.Reset()
	return body
}

// buildDynamicSVGMissBody builds an arena-free ec.SVGHole fallback executed when a
// dynamic SVG lookup misses the build-time table.
//
// Takes srcIdent (*goast.Ident) which names the evaluated SVG source.
// Takes ref (midend_dto.StreamDynamicSVGRef) which describes the dynamic SVG reference.
//
// Returns []goast.Stmt which renders the fallback node.
// Returns error when a fallback attribute cannot be emitted.
func (state *streamEmitState) buildDynamicSVGMissBody(
	srcIdent *goast.Ident,
	ref midend_dto.StreamDynamicSVGRef,
) ([]goast.Stmt, error) {
	var srcValueExpr goast.Expr = srcIdent
	if state.options.Request.ModuleName != "" {
		srcValueExpr = callRuntime("ResolveModulePath", srcIdent, strLit(state.options.Request.ModuleName))
	}

	staticAttrElts := buildDynamicSVGMissStaticAttrs(srcValueExpr, ref)
	if len(ref.DynamicAttrs) == 0 {
		holeNode := buildDynamicSVGMissNode(&goast.CompositeLit{
			Type: &goast.ArrayType{Elt: runtimeSelector(htmlAttributeTypeName)},
			Elts: staticAttrElts,
		})
		return state.withFlushBarrier(state.callEmitCtx("SVGHole", holeNode)), nil
	}

	attrsVar := ident(state.nextTempName())
	statements := make([]goast.Stmt, 0, len(ref.DynamicAttrs)*missDynamicAttrStmtsPerAttr+treeHoleBarrierStmts+1)
	statements = append(statements, defineVar(attrsVar.Name, &goast.CompositeLit{
		Type: &goast.ArrayType{Elt: runtimeSelector(htmlAttributeTypeName)},
		Elts: staticAttrElts,
	}))

	for index := range ref.DynamicAttrs {
		attrStmts, err := state.emitDynamicSVGMissAttr(attrsVar, &ref.DynamicAttrs[index])
		if err != nil {
			return nil, err
		}
		statements = append(statements, attrStmts...)
	}

	holeNode := buildDynamicSVGMissNode(attrsVar)
	statements = append(statements, state.withFlushBarrier(state.callEmitCtx("SVGHole", holeNode))...)
	return statements, nil
}

// emitDynamicSVGMissAttr formats one dynamic attribute onto attrsVar for the cold
// arena-free ec.SVGHole fallback path.
//
// Takes attrsVar (*goast.Ident) which names the attribute slice.
// Takes attr (*midend_dto.StreamDynamicSVGAttr) which describes the dynamic SVG
// attribute.
//
// Returns []goast.Stmt which appends the fallback attribute.
// Returns error when an attribute operation cannot be emitted.
func (state *streamEmitState) emitDynamicSVGMissAttr(
	attrsVar *goast.Ident,
	attr *midend_dto.StreamDynamicSVGAttr,
) ([]goast.Stmt, error) {
	if attr.IsBool {
		condExpr, prereqs := state.emitExpr(attr.BoolExpr)
		condExpr = wrapTruthiness(condExpr, attr.BoolAnnotation)
		return append(prereqs, &goast.IfStmt{
			Cond: condExpr,
			Body: &goast.BlockStmt{
				List: []goast.Stmt{appendHTMLAttributeStmt(attrsVar, attr.Name, strLit(""))},
			},
		}), nil
	}

	valBufVar := ident(state.nextTempName())
	statements := make([]goast.Stmt, 0, len(attr.ValueOps)+2)
	statements = append(statements, declareByteSliceVar(valBufVar))
	for opIndex := range attr.ValueOps {
		valOp := attr.ValueOps[opIndex]
		if valOp.Kind == midend_dto.OpLiteral {
			text := sliceDynamicSVGAttrText(attr.ValueText, valOp.TextOffset, valOp.TextLength)
			if text != "" {
				statements = append(statements, appendTargetSpread(valBufVar, strLit(text)))
			}
			continue
		}
		opStmts, err := state.emitWriteExprTo(valBufVar, valOp)
		if err != nil {
			return nil, err
		}
		statements = append(statements, opStmts...)
	}
	return append(statements, appendHTMLAttributeStmt(attrsVar, attr.Name, castToType("string", valBufVar))), nil
}

// recordTreeHoleRemark logs an opt-in fallback remark for an OpTreeHole.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
func (state *streamEmitState) recordTreeHoleRemark(op midend_dto.StreamOp) {
	if !state.options.Remarks.Enabled() {
		return
	}
	detail := "delegated node to runtime tree hole"
	line := 0
	column := 0
	if op.Node != nil {
		if op.Node.TagName != "" {
			detail = fmt.Sprintf("delegated <%s> to runtime tree hole", op.Node.TagName)
		}
		line = int(op.Node.Location.Line)
		column = int(op.Node.Location.Column)
	}
	state.options.Remarks.Add(midend_dto.Remark{
		Pass:       midend_dto.PassLowerStreamIR,
		Code:       remarkCodeTreeHole,
		SourcePath: state.options.Request.SourcePath,
		Detail:     detail,
		Line:       line,
		Column:     column,
		Kind:       midend_dto.RemarkFallback,
	})
}

// buildDynamicSVGMissStaticAttrs constructs the initial HTMLAttribute elements (src plus
// static attributes) for the arena-free SVGHole fallback.
//
// Takes srcValueExpr (goast.Expr) which evaluates to the SVG source.
// Takes ref (midend_dto.StreamDynamicSVGRef) which describes the dynamic SVG reference.
//
// Returns []goast.Expr which contains the source and static attribute literals.
func buildDynamicSVGMissStaticAttrs(srcValueExpr goast.Expr, ref midend_dto.StreamDynamicSVGRef) []goast.Expr {
	attrs := make([]goast.Expr, 0, len(ref.StaticAttrs)+1)
	attrs = append(attrs, htmlAttributeLit("src", srcValueExpr))
	if len(ref.StaticAttrs) > 0 {
		for _, attr := range ref.StaticAttrs {
			if attr.Name == "src" || attr.Name == ast_domain.TagPikoSVG {
				continue
			}
			attrs = append(attrs, htmlAttributeLit(attr.Name, strLit(attr.Value)))
		}
		return attrs
	}
	if ref.FallbackNode != nil {
		for _, attr := range ref.FallbackNode.Attributes {
			if attr.Name == "src" || attr.Name == ast_domain.TagPikoSVG {
				continue
			}
			attrs = append(attrs, htmlAttributeLit(attr.Name, strLit(attr.Value)))
		}
	}
	return attrs
}

// buildDynamicSVGMissNode emits a piko:svg node for a catalogue miss.
//
// Takes attrsExpr (goast.Expr) which constructs the node's attributes.
//
// Returns goast.Expr which constructs the fallback SVG node.
func buildDynamicSVGMissNode(attrsExpr goast.Expr) goast.Expr {
	return &goast.UnaryExpr{
		Op: token.AND,
		X: &goast.CompositeLit{
			Type: runtimeSelector("TemplateNode"),
			Elts: []goast.Expr{
				&goast.KeyValueExpr{Key: ident("NodeType"), Value: runtimeSelector("NodeElement")},
				&goast.KeyValueExpr{Key: ident("TagName"), Value: strLit(ast_domain.TagPikoSVG)},
				&goast.KeyValueExpr{Key: ident("Attributes"), Value: attrsExpr},
			},
		},
	}
}

// htmlAttributeLit constructs a pikoruntime.HTMLAttribute literal.
//
// Takes name (string) which names the HTML attribute.
// Takes valueExpr (goast.Expr) which supplies the HTML attribute value.
//
// Returns goast.Expr which constructs the HTML attribute.
func htmlAttributeLit(name string, valueExpr goast.Expr) goast.Expr {
	return &goast.CompositeLit{
		Type: runtimeSelector(htmlAttributeTypeName),
		Elts: []goast.Expr{
			&goast.KeyValueExpr{Key: ident("Name"), Value: strLit(name)},
			&goast.KeyValueExpr{Key: ident("Value"), Value: valueExpr},
		},
	}
}

// appendHTMLAttributeStmt appends a pikoruntime.HTMLAttribute onto attrsVar.
//
// Takes attrsVar (*goast.Ident) which names the attribute slice.
// Takes name (string) which names the HTML attribute.
// Takes valueExpr (goast.Expr) which supplies the HTML attribute value.
//
// Returns goast.Stmt which appends the HTML attribute.
func appendHTMLAttributeStmt(attrsVar *goast.Ident, name string, valueExpr goast.Expr) goast.Stmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{attrsVar},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{
			&goast.CallExpr{
				Fun:  ident("append"),
				Args: []goast.Expr{attrsVar, htmlAttributeLit(name, valueExpr)},
			},
		},
	}
}

// declareByteSliceVar builds a `var name []byte` declaration statement.
//
// Takes name (*goast.Ident) which supplies the Go name.
//
// Returns goast.Stmt which declares the byte slice.
func declareByteSliceVar(name *goast.Ident) goast.Stmt {
	return &goast.DeclStmt{
		Decl: &goast.GenDecl{
			Tok: token.VAR,
			Specs: []goast.Spec{
				&goast.ValueSpec{
					Names: []*goast.Ident{name},
					Type:  &goast.ArrayType{Elt: ident("byte")},
				},
			},
		},
	}
}

// assignTargetBuf emits targetBuf = rhs.
//
// Takes targetBuf (*goast.Ident) which names the destination byte buffer.
// Takes rhs (goast.Expr) which supplies the assigned value.
//
// Returns goast.Stmt which assigns the destination buffer.
func assignTargetBuf(targetBuf *goast.Ident, rhs goast.Expr) goast.Stmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{targetBuf},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{rhs},
	}
}

// appendTargetSpread emits targetBuf = append(targetBuf, expr...).
//
// Takes targetBuf (*goast.Ident) which names the destination byte buffer.
// Takes expr (goast.Expr) which supplies the expression to process.
//
// Returns goast.Stmt which appends the expression's bytes to the buffer.
func appendTargetSpread(targetBuf *goast.Ident, expr goast.Expr) goast.Stmt {
	return assignTargetBuf(targetBuf, &goast.CallExpr{
		Fun:      ident("append"),
		Args:     []goast.Expr{targetBuf, expr},
		Ellipsis: token.Pos(1),
	})
}

// sliceDynamicSVGAttrText extracts SVG attribute bytes from the literal text.
//
// Takes text (string) which contains the literal bytes.
// Takes offset (uint32) which sets the starting byte index.
// Takes length (uint32) which counts the bytes to extract.
//
// Returns string which holds the requested bytes or is empty for an invalid range.
func sliceDynamicSVGAttrText(text string, offset, length uint32) string {
	start := uint64(offset)
	end := start + uint64(length)
	if length == 0 || end > uint64(len(text)) {
		return ""
	}
	return text[start:end]
}
