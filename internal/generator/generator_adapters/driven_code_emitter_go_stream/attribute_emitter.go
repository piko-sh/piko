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
	"fmt"
	goast "go/ast"
	"go/token"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// attrNameClass is the HTML class attribute name.
	attrNameClass = "class"

	// attrNameStyle is the HTML style attribute name.
	attrNameStyle = "style"

	// hiddenStyleRule is appended to style when p-show evaluates to false.
	hiddenStyleRule = "display:none !important;"

	// maxFixedActionArity is the highest fixed-arity EncodeActionPayloadBytesN runtime
	// helper.
	maxFixedActionArity = 4

	// actionArity3 selects EncodeActionPayloadBytes3.
	actionArity3 = 3

	// eventArgTypeEvent marks the $event placeholder argument.
	eventArgTypeEvent = "e"

	// eventArgTypeForm marks the $form placeholder argument.
	eventArgTypeForm = "f"

	// eventArgTypeStatic marks a compile-time constant action argument.
	eventArgTypeStatic = "s"

	// eventArgTypeValue marks a dynamic runtime action argument.
	eventArgTypeValue = "v"

	// htmlAttrSpace precedes an HTML attribute name or separates class tokens.
	htmlAttrSpace = " "

	// htmlAttrEqQuote opens an HTML attribute value after the attribute name.
	htmlAttrEqQuote = `="`

	// htmlAttrCloseQuote terminates an HTML attribute value.
	htmlAttrCloseQuote = `"`

	// stringClassExtraStmts counts static open, conditional append and closing quote.
	stringClassExtraStmts = 3

	// dynamicFoldedStyleBodyCap is the initial statement capacity inside one dynamic folded
	// style declaration guard.
	dynamicFoldedStyleBodyCap = 4

	// identTrue names Go's predeclared true boolean identifier.
	identTrue = "true"
)

// emitBoolAttr emits a conditional boolean HTML attribute straight into b.
//
// Without literal text the attribute is written as ` name=""`, the bytes the tree
// target's renderer writes for the empty-valued attribute its boolean binding adds, so
// both targets render a true binding identically.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the attribute when its condition is true.
func (state *streamEmitState) emitBoolAttr(op midend_dto.StreamOp) []goast.Stmt {
	condExpr, prereqs := state.emitExpr(op.Expr)
	condExpr = wrapTruthiness(condExpr, op.ExprAnnotation)

	markup := state.program.LiteralText(op)
	if markup == "" && op.Name != "" {
		markup = htmlAttrSpace + op.Name + htmlAttrEqQuote + htmlAttrCloseQuote
	}
	if markup == "" {
		return prereqs
	}

	ifStmt := &goast.IfStmt{
		Cond: condExpr,
		Body: &goast.BlockStmt{
			List: []goast.Stmt{state.appendStringLiteral(markup)},
		},
	}
	return append(prereqs, ifStmt)
}

// emitClassDynamic writes a folded or dynamic class attribute directly into b.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the class attribute.
// Returns error when the attribute metadata index is invalid.
func (state *streamEmitState) emitClassDynamic(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	meta, err := state.lookupAttrMeta(op)
	if err != nil {
		return nil, err
	}
	if meta.ClassParts != nil {
		return state.emitFoldedClassParts(meta.ClassParts), nil
	}
	return state.emitRuntimeClass(op, meta), nil
}

// emitFoldedClassParts builds writes for compile-time folded class names.
//
// Takes folded (*midend_dto.ClassParts) which holds the compile-time parts of the
// attribute.
//
// Returns []goast.Stmt which writes the folded class names.
func (state *streamEmitState) emitFoldedClassParts(folded *midend_dto.ClassParts) []goast.Stmt {
	if folded.Static != "" {
		return state.emitFoldedClassWithStatic(folded)
	}
	return state.emitFoldedClassDynamicOnly(folded)
}

// emitFoldedClassWithStatic writes an unconditional static class prefix plus conditional
// class parts directly into b.
//
// Takes folded (*midend_dto.ClassParts) which holds the compile-time parts of the
// attribute.
//
// Returns []goast.Stmt which writes the literal and conditional class names.
func (state *streamEmitState) emitFoldedClassWithStatic(folded *midend_dto.ClassParts) []goast.Stmt {
	escapedStatic := string(ast_domain.AppendHTMLEscaped(nil, folded.Static))
	statements := make([]goast.Stmt, 0, len(folded.Parts)+2)
	statements = append(statements, state.appendStringLiteral(htmlAttrSpace+attrNameClass+htmlAttrEqQuote+escapedStatic))

	for _, part := range folded.Parts {
		condExpr, prereqs := state.emitExpr(part.Condition)
		condExpr = wrapTruthiness(condExpr, part.Condition.GetGoAnnotation())
		escapedClass := string(ast_domain.AppendHTMLEscaped(nil, part.Class))
		statements = append(statements, prereqs...)
		statements = append(statements, &goast.IfStmt{
			Cond: condExpr,
			Body: &goast.BlockStmt{
				List: []goast.Stmt{state.appendStringLiteral(htmlAttrSpace + escapedClass)},
			},
		})
	}

	return append(statements, state.appendStringLiteral(htmlAttrCloseQuote))
}

// emitFoldedClassDynamicOnly emits conditional class parts while omitting the class
// attribute altogether if every condition evaluates to false.
//
// Takes folded (*midend_dto.ClassParts) which holds the compile-time parts of the
// attribute.
//
// Returns []goast.Stmt which writes the attribute when any class condition holds.
func (state *streamEmitState) emitFoldedClassDynamicOnly(folded *midend_dto.ClassParts) []goast.Stmt {
	if len(folded.Parts) == 0 {
		return nil
	}
	startedVar := ident(state.nextTempName())
	statements := make([]goast.Stmt, 0, len(folded.Parts)+2)
	statements = append(statements, defineVar(startedVar.Name, ident("false")))

	for _, part := range folded.Parts {
		condExpr, prereqs := state.emitExpr(part.Condition)
		condExpr = wrapTruthiness(condExpr, part.Condition.GetGoAnnotation())
		escapedClass := string(ast_domain.AppendHTMLEscaped(nil, part.Class))
		statements = append(statements, prereqs...)
		statements = append(statements, &goast.IfStmt{
			Cond: condExpr,
			Body: &goast.BlockStmt{
				List: []goast.Stmt{
					&goast.IfStmt{
						Cond: startedVar,
						Body: &goast.BlockStmt{
							List: []goast.Stmt{state.appendStringLiteral(htmlAttrSpace + escapedClass)},
						},
						Else: &goast.BlockStmt{
							List: []goast.Stmt{
								state.appendStringLiteral(htmlAttrSpace + attrNameClass + htmlAttrEqQuote + escapedClass),
								&goast.AssignStmt{
									Lhs: []goast.Expr{startedVar},
									Tok: token.ASSIGN,
									Rhs: []goast.Expr{ident(identTrue)},
								},
							},
						},
					},
				},
			},
		})
	}

	return append(statements, &goast.IfStmt{
		Cond: startedVar,
		Body: &goast.BlockStmt{
			List: []goast.Stmt{state.appendStringLiteral(htmlAttrCloseQuote)},
		},
	})
}

// emitRuntimeClass emits a non-folded dynamic class expression straight into b.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
// Takes meta (midend_dto.StreamAttrMeta) which holds the attribute metadata.
//
// Returns []goast.Stmt which writes the computed class names.
func (state *streamEmitState) emitRuntimeClass(
	op midend_dto.StreamOp,
	meta midend_dto.StreamAttrMeta,
) []goast.Stmt {
	classExpr, prereqs := state.emitExpr(op.Expr)

	if isStringAnnotation(op.ExprAnnotation) {
		return state.emitStringClassIntoBuf(meta.StaticValue, classExpr, prereqs)
	}

	var mergedExpr goast.Expr
	if meta.StaticValue != "" {
		mergedExpr = callRuntime("MergeClasses", strLit(meta.StaticValue), classExpr)
	} else {
		mergedExpr = callRuntime("MergeClasses", classExpr)
	}
	return append(prereqs, state.emitNonEmptyEscapedAttr(attrNameClass, mergedExpr))
}

// emitStringClassIntoBuf writes a statically-typed string class expression into the local
// byte buffer with whitespace splitting and deduplication matching TargetTree's
// ClassesFromStringBytesArena and MergeClassesBytesArena.
//
// Takes staticClass (string) which supplies the literal class names.
// Takes classExpr (goast.Expr) which evaluates to the dynamic class names.
// Takes prereqs ([]goast.Stmt) which must run before the value expression.
//
// Returns []goast.Stmt which writes the merged class names.
func (state *streamEmitState) emitStringClassIntoBuf(
	staticClass string,
	classExpr goast.Expr,
	prereqs []goast.Stmt,
) []goast.Stmt {
	if staticClass == "" {
		return append(prereqs, state.assignBuf(callRuntime("AppendClassAttrFromString", state.bufIdent, classExpr)))
	}
	return append(prereqs, state.assignBuf(callRuntime("AppendMergedClassAttrStrings", state.bufIdent, strLit(staticClass), classExpr)))
}

// emitStyleDynamic writes a folded, merged or p-show style attribute into b.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the style attribute.
// Returns error when the attribute metadata index is invalid.
func (state *streamEmitState) emitStyleDynamic(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	meta, err := state.lookupAttrMeta(op)
	if err != nil {
		return nil, err
	}

	if meta.StyleDeclarations != nil {
		return state.emitFoldedStyleDeclarations(meta.StyleDeclarations, meta.ShowExpr), nil
	}

	if meta.ShowExpr == nil &&
		meta.StaticValue == "" &&
		op.Expr != nil &&
		isStringAnnotation(op.ExprAnnotation) {
		expr, prereqs := state.emitExpr(op.Expr)
		return append(prereqs, state.assignBuf(callRuntime("AppendStyleAttrFromString", state.bufIdent, expr))), nil
	}

	styleExpr, prereqs := state.buildStyleValueExpr(op, meta)
	if meta.ShowExpr == nil {
		if styleExpr == nil {
			return prereqs, nil
		}
		return append(prereqs, state.emitNonEmptyEscapedAttr(attrNameStyle, styleExpr)), nil
	}

	return state.emitStyleWithShow(styleExpr, prereqs, meta.ShowExpr), nil
}

// buildStyleValueExpr produces a Go string expression computing the sanitised CSS style
// string, or nil when only p-show writes the style.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
// Takes meta (midend_dto.StreamAttrMeta) which holds the attribute metadata.
//
// Returns goast.Expr which computes the sanitised style or is nil for a standalone
// p-show.
// Returns []goast.Stmt which must run before evaluating the style.
func (state *streamEmitState) buildStyleValueExpr(
	op midend_dto.StreamOp,
	meta midend_dto.StreamAttrMeta,
) (goast.Expr, []goast.Stmt) {
	var sources []goast.Expr
	var prereqs []goast.Stmt
	if meta.StaticValue != "" {
		sources = append(sources, strLit(meta.StaticValue))
	}
	if op.Expr != nil {
		expr, exprPrereqs := state.emitExpr(op.Expr)
		prereqs = append(prereqs, exprPrereqs...)
		sources = append(sources, expr)
	}
	if len(sources) == 0 {
		return nil, prereqs
	}
	if meta.StaticValue == "" && op.Expr != nil && isStringAnnotation(op.ExprAnnotation) {
		return callRuntime("StylesFromString", sources[0]), prereqs
	}
	return callRuntime("MergeStyles", sources...), prereqs
}

// emitFoldedStyleDeclarations lowers build-time sorted StyleDeclarations directly into b
// without allocating a map or intermediate string per render.
//
// Takes folded (*midend_dto.StyleDeclarations) which holds the compile-time parts of the
// attribute.
// Takes showExpr (ast_domain.Expression) which controls whether the element is visible.
//
// Returns []goast.Stmt which writes the folded CSS declarations.
func (state *streamEmitState) emitFoldedStyleDeclarations(
	folded *midend_dto.StyleDeclarations,
	showExpr ast_domain.Expression,
) []goast.Stmt {
	if len(folded.Declarations) == 0 {
		if showExpr == nil {
			return nil
		}
		return state.emitStyleWithShow(nil, nil, showExpr)
	}

	statements := make([]goast.Stmt, 0, len(folded.Declarations)*2+stringClassExtraStmts)
	var (
		startedVar        *goast.Ident
		staticallyStarted bool
	)
	for _, decl := range folded.Declarations {
		statements, startedVar, staticallyStarted = state.appendFoldedStyleDecl(
			statements, decl, startedVar, staticallyStarted,
		)
	}

	if showExpr != nil {
		return state.appendFoldedStyleShowTail(statements, showExpr, startedVar, staticallyStarted)
	}
	return state.appendFoldedStyleCloseQuote(statements, startedVar, staticallyStarted)
}

// appendFoldedStyleDecl emits one static or dynamic folded style declaration into b.
//
// Takes statements ([]goast.Stmt) which holds the statements emitted so far.
// Takes decl (midend_dto.StyleDeclaration) which describes the CSS declaration.
// Takes startedVar (*goast.Ident) which tracks at runtime whether the style attribute is
// open.
// Takes staticallyStarted (bool) which reports whether the style attribute is
// unconditionally open.
//
// Returns []goast.Stmt which includes the declaration write.
// Returns *goast.Ident which tracks whether the attribute is open.
// Returns bool which reports whether the attribute is unconditionally open.
func (state *streamEmitState) appendFoldedStyleDecl(
	statements []goast.Stmt,
	decl midend_dto.StyleDeclaration,
	startedVar *goast.Ident,
	staticallyStarted bool,
) ([]goast.Stmt, *goast.Ident, bool) {
	prop := strings.TrimSpace(decl.Property)
	if prop == "" || decl.Value == nil {
		return statements, startedVar, staticallyStarted
	}
	escapedProp := string(ast_domain.AppendHTMLEscaped(nil, prop))
	if literal, isLit := decl.Value.(*ast_domain.StringLiteral); isLit {
		trimmed := strings.TrimSpace(literal.Value)
		if trimmed == "" {
			return statements, startedVar, staticallyStarted
		}
		escapedDecl := escapedProp + ":" + string(ast_domain.AppendHTMLEscaped(nil, trimmed)) + ";"
		statements, staticallyStarted = state.appendStaticFoldedStyleDecl(statements, escapedDecl, startedVar, staticallyStarted)
		return statements, startedVar, staticallyStarted
	}

	state.requireImport(stringsImportPath, stringsImportPath)
	valueExpr, valuePrereqs := state.emitExpr(decl.Value)
	statements = append(statements, valuePrereqs...)
	if !staticallyStarted && startedVar == nil {
		startedVar = ident(state.nextTempName())
		statements = append(statements, defineVar(startedVar.Name, ident("false")))
	}
	statements = append(statements, state.buildDynamicFoldedStyleStmt(escapedProp, valueExpr, startedVar, staticallyStarted))
	return statements, startedVar, staticallyStarted
}

// appendStaticFoldedStyleDecl appends one compile-time constant style declaration to b.
//
// Takes statements ([]goast.Stmt) which holds the statements emitted so far.
// Takes escapedDecl (string) which contains the escaped CSS declaration.
// Takes startedVar (*goast.Ident) which tracks at runtime whether the style attribute is
// open.
// Takes staticallyStarted (bool) which reports whether the style attribute is
// unconditionally open.
//
// Returns []goast.Stmt which includes the literal declaration.
// Returns bool which reports whether the attribute is unconditionally open.
func (state *streamEmitState) appendStaticFoldedStyleDecl(
	statements []goast.Stmt,
	escapedDecl string,
	startedVar *goast.Ident,
	staticallyStarted bool,
) ([]goast.Stmt, bool) {
	if staticallyStarted {
		return append(statements, state.appendStringLiteral(escapedDecl)), true
	}
	if startedVar == nil {
		return append(statements, state.appendStringLiteral(htmlAttrSpace+attrNameStyle+htmlAttrEqQuote+escapedDecl)), true
	}
	return append(statements, &goast.IfStmt{
		Cond: startedVar,
		Body: &goast.BlockStmt{List: []goast.Stmt{state.appendStringLiteral(escapedDecl)}},
		Else: &goast.BlockStmt{List: []goast.Stmt{
			state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote + escapedDecl),
			&goast.AssignStmt{Lhs: []goast.Expr{startedVar}, Tok: token.ASSIGN, Rhs: []goast.Expr{ident(identTrue)}},
		}},
	}), true
}

// buildDynamicFoldedStyleStmt emits a trimmed, HTML-escaped declaration write straight
// into b.
//
// Takes escapedProp (string) which contains the escaped CSS property name.
// Takes valueExpr (goast.Expr) which supplies the attribute or argument value.
// Takes startedVar (*goast.Ident) which tracks at runtime whether the style attribute is
// open.
// Takes staticallyStarted (bool) which reports whether the style attribute is
// unconditionally open.
//
// Returns goast.Stmt which writes the declaration when its trimmed value is nonempty.
func (state *streamEmitState) buildDynamicFoldedStyleStmt(
	escapedProp string,
	valueExpr goast.Expr,
	startedVar *goast.Ident,
	staticallyStarted bool,
) goast.Stmt {
	trimmedVar := ident(state.nextTempName())
	body := make([]goast.Stmt, 0, dynamicFoldedStyleBodyCap)
	if !staticallyStarted && startedVar != nil {
		body = append(body, &goast.IfStmt{
			Cond: &goast.UnaryExpr{Op: token.NOT, X: startedVar},
			Body: &goast.BlockStmt{List: []goast.Stmt{
				state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote),
				&goast.AssignStmt{Lhs: []goast.Expr{startedVar}, Tok: token.ASSIGN, Rhs: []goast.Expr{ident(identTrue)}},
			}},
		})
	}
	body = append(body,
		state.appendStringLiteral(escapedProp+":"),
		state.assignBuf(callRuntime("AppendHTMLEscaped", state.bufIdent, trimmedVar)),
		state.appendStringLiteral(";"),
	)
	return &goast.IfStmt{
		Init: defineVar(trimmedVar.Name, &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: ident(stringsImportPath), Sel: ident("TrimSpace")},
			Args: []goast.Expr{valueExpr},
		}),
		Cond: &goast.BinaryExpr{X: trimmedVar, Op: token.NEQ, Y: strLit("")},
		Body: &goast.BlockStmt{List: body},
	}
}

// appendFoldedStyleShowTail appends the conditional p-show hidden rule and closing quote.
//
// Takes statements ([]goast.Stmt) which holds the statements emitted so far.
// Takes showExpr (ast_domain.Expression) which controls whether the element is visible.
// Takes startedVar (*goast.Ident) which tracks at runtime whether the style attribute is
// open.
// Takes staticallyStarted (bool) which reports whether the style attribute is
// unconditionally open.
//
// Returns []goast.Stmt which includes the conditional visibility rule and closing quote.
func (state *streamEmitState) appendFoldedStyleShowTail(
	statements []goast.Stmt,
	showExpr ast_domain.Expression,
	startedVar *goast.Ident,
	staticallyStarted bool,
) []goast.Stmt {
	showCond, showPrereqs := state.emitExpr(showExpr)
	showCond = wrapTruthiness(showCond, showExpr.GetGoAnnotation())
	statements = append(statements, showPrereqs...)
	if staticallyStarted {
		statements = append(statements, &goast.IfStmt{
			Cond: &goast.UnaryExpr{Op: token.NOT, X: showCond},
			Body: &goast.BlockStmt{List: []goast.Stmt{state.appendStringLiteral(hiddenStyleRule)}},
		})
		return append(statements, state.appendStringLiteral(htmlAttrCloseQuote))
	}
	if startedVar != nil {
		statements = append(statements, &goast.IfStmt{
			Cond: &goast.UnaryExpr{Op: token.NOT, X: showCond},
			Body: &goast.BlockStmt{List: []goast.Stmt{
				&goast.IfStmt{
					Cond: startedVar,
					Body: &goast.BlockStmt{List: []goast.Stmt{state.appendStringLiteral(hiddenStyleRule)}},
					Else: &goast.BlockStmt{List: []goast.Stmt{
						state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote + hiddenStyleRule),
						&goast.AssignStmt{Lhs: []goast.Expr{startedVar}, Tok: token.ASSIGN, Rhs: []goast.Expr{ident(identTrue)}},
					}},
				},
			}},
		})
		return state.appendFoldedStyleCloseQuote(statements, startedVar, false)
	}
	return append(statements, &goast.IfStmt{
		Cond: &goast.UnaryExpr{Op: token.NOT, X: showCond},
		Body: &goast.BlockStmt{List: []goast.Stmt{
			state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote + hiddenStyleRule + htmlAttrCloseQuote),
		}},
	})
}

// appendFoldedStyleCloseQuote terminates the style attribute quote when opened.
//
// Takes statements ([]goast.Stmt) which holds the statements emitted so far.
// Takes startedVar (*goast.Ident) which tracks at runtime whether the style attribute is
// open.
// Takes staticallyStarted (bool) which reports whether the style attribute is
// unconditionally open.
//
// Returns []goast.Stmt which closes the attribute when open.
func (state *streamEmitState) appendFoldedStyleCloseQuote(
	statements []goast.Stmt,
	startedVar *goast.Ident,
	staticallyStarted bool,
) []goast.Stmt {
	if staticallyStarted {
		return append(statements, state.appendStringLiteral(htmlAttrCloseQuote))
	}
	if startedVar != nil {
		return append(statements, &goast.IfStmt{
			Cond: startedVar,
			Body: &goast.BlockStmt{List: []goast.Stmt{state.appendStringLiteral(htmlAttrCloseQuote)}},
		})
	}
	return statements
}

// emitStyleWithShow combines an optional style value with p-show's hidden rule and writes
// the resulting attribute straight into b.
//
// Takes styleExpr (goast.Expr) which supplies the style value when present.
// Takes prereqs ([]goast.Stmt) which must run before the value expression.
// Takes showExpr (ast_domain.Expression) which controls whether the element is visible.
//
// Returns []goast.Stmt which writes the style and conditional visibility rule.
func (state *streamEmitState) emitStyleWithShow(
	styleExpr goast.Expr,
	prereqs []goast.Stmt,
	showExpr ast_domain.Expression,
) []goast.Stmt {
	showCond, showPrereqs := state.emitExpr(showExpr)
	showCond = wrapTruthiness(showCond, showExpr.GetGoAnnotation())
	statements := make([]goast.Stmt, 0, len(prereqs)+len(showPrereqs)+stringClassExtraStmts)
	statements = append(statements, prereqs...)
	statements = append(statements, showPrereqs...)

	if styleExpr == nil {
		return append(statements, &goast.IfStmt{
			Cond: &goast.UnaryExpr{Op: token.NOT, X: showCond},
			Body: &goast.BlockStmt{
				List: []goast.Stmt{
					state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote + hiddenStyleRule + htmlAttrCloseQuote),
				},
			},
		})
	}

	showIdent, showBind := state.ensureSimpleIdent(showCond)
	statements = append(statements, showBind...)

	styleVar := ident(state.nextTempName())
	statements = append(statements,
		defineVar(styleVar.Name, styleExpr),
		&goast.IfStmt{
			Cond: &goast.BinaryExpr{X: styleVar, Op: token.NEQ, Y: strLit("")},
			Body: &goast.BlockStmt{
				List: []goast.Stmt{
					state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote),
					state.assignBuf(callRuntime("AppendHTMLEscaped", state.bufIdent, styleVar)),
					&goast.IfStmt{
						Cond: &goast.UnaryExpr{Op: token.NOT, X: showIdent},
						Body: &goast.BlockStmt{
							List: []goast.Stmt{
								state.appendStringLiteral(hiddenStyleRule),
							},
						},
					},
					state.appendStringLiteral(htmlAttrCloseQuote),
				},
			},
			Else: &goast.IfStmt{
				Cond: &goast.UnaryExpr{Op: token.NOT, X: showIdent},
				Body: &goast.BlockStmt{
					List: []goast.Stmt{
						state.appendStringLiteral(htmlAttrSpace + attrNameStyle + htmlAttrEqQuote + hiddenStyleRule + htmlAttrCloseQuote),
					},
				},
			},
		},
	)
	return statements
}

// emitEventAttrDynamic encodes a dynamic p-on or p-event action payload into a pooled
// byte buffer, appends it straight into b, and returns the buffer.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns []goast.Stmt which writes the encoded event attribute.
// Returns error when the attribute metadata index is invalid.
func (state *streamEmitState) emitEventAttrDynamic(op midend_dto.StreamOp) ([]goast.Stmt, error) {
	meta, err := state.lookupAttrMeta(op)
	if err != nil {
		return nil, err
	}
	attrName := meta.Name
	if attrName == "" {
		attrName = op.Name
	}
	if meta.EventDirective == nil {
		return nil, nil
	}

	functionName, argExprs, prereqs, ok := state.buildEventActionArgs(meta.EventDirective)
	if !ok {
		state.diagnostics = append(state.diagnostics, unsupportedEventHandlerDiagnostic(meta.EventDirective))
		return prereqs, nil
	}

	encodeCall := buildActionEncodeCall(functionName, argExprs)
	bufPtrVar := ident(state.nextTempName())

	ifStmt := &goast.IfStmt{
		Init: defineVar(bufPtrVar.Name, encodeCall),
		Cond: &goast.BinaryExpr{X: bufPtrVar, Op: token.NEQ, Y: ident(identNil)},
		Body: &goast.BlockStmt{
			List: []goast.Stmt{
				state.appendStringLiteral(htmlAttrSpace + attrName + htmlAttrEqQuote),
				state.appendSpread(&goast.StarExpr{X: bufPtrVar}),
				state.appendStringLiteral(htmlAttrCloseQuote),
				&goast.ExprStmt{X: callRuntime("PutByteBuf", bufPtrVar)},
			},
		},
	}
	return append(prereqs, ifStmt), nil
}

// buildEventActionArgs extracts the action callee and ActionArgument literals from an
// event directive without touching TemplateAST structure.
//
// Takes directive (*ast_domain.Directive) which identifies the event handler.
//
// Returns string which names the handler.
// Returns []goast.Expr which supplies the arguments in call order.
// Returns []goast.Stmt which prepares the arguments.
// Returns bool which reports whether the handler expression is supported.
func (state *streamEmitState) buildEventActionArgs(
	directive *ast_domain.Directive,
) (string, []goast.Expr, []goast.Stmt, bool) {
	switch expr := directive.Expression.(type) {
	case *ast_domain.Identifier:
		return expr.Name, []goast.Expr{actionArgLiteral(eventArgTypeEvent, nil)}, nil, true
	case *ast_domain.CallExpression:
		callee, ok := expr.Callee.(*ast_domain.Identifier)
		if !ok {
			return "", nil, nil, false
		}
		args := make([]goast.Expr, 0, len(expr.Args))
		var prereqs []goast.Stmt
		for _, arg := range expr.Args {
			argLit, argPrereqs := state.buildEventActionArg(arg)
			args = append(args, argLit)
			prereqs = append(prereqs, argPrereqs...)
		}
		return callee.Name, args, prereqs, true
	default:
		return "", nil, nil, false
	}
}

// buildEventActionArg builds one pikoruntime.ActionArgument composite literal.
//
// Takes argument (ast_domain.Expression) which supplies one action argument.
//
// Returns goast.Expr which constructs the action argument.
// Returns []goast.Stmt which prepares the argument value.
func (state *streamEmitState) buildEventActionArg(
	argument ast_domain.Expression,
) (goast.Expr, []goast.Stmt) {
	if id, ok := argument.(*ast_domain.Identifier); ok {
		if id.Name == "$event" {
			return actionArgLiteral(eventArgTypeEvent, nil), nil
		}
		if id.Name == "$form" {
			return actionArgLiteral(eventArgTypeForm, nil), nil
		}
	}

	argType := eventArgTypeValue
	switch argument.(type) {
	case *ast_domain.StringLiteral, *ast_domain.IntegerLiteral, *ast_domain.FloatLiteral, *ast_domain.BooleanLiteral:
		argType = eventArgTypeStatic
	}
	valExpr, prereqs := state.emitExpr(argument)
	return actionArgLiteral(argType, valExpr), prereqs
}

// emitNonEmptyEscapedAttr builds a conditional write for an escaped HTML attribute.
//
// Takes attrName (string) which names the HTML attribute.
// Takes valueExpr (goast.Expr) which supplies the attribute or argument value.
//
// Returns goast.Stmt which writes the escaped attribute when its value is nonempty.
func (state *streamEmitState) emitNonEmptyEscapedAttr(attrName string, valueExpr goast.Expr) goast.Stmt {
	valueVar := ident(state.nextTempName())
	return &goast.IfStmt{
		Init: defineVar(valueVar.Name, valueExpr),
		Cond: &goast.BinaryExpr{X: valueVar, Op: token.NEQ, Y: strLit("")},
		Body: &goast.BlockStmt{
			List: []goast.Stmt{
				state.appendStringLiteral(htmlAttrSpace + attrName + htmlAttrEqQuote),
				state.assignBuf(callRuntime("AppendHTMLEscaped", state.bufIdent, valueVar)),
				state.appendStringLiteral(htmlAttrCloseQuote),
			},
		},
	}
}

// lookupAttrMeta returns program.AttrMetas[op.MetaIndex] with bounds checking.
//
// Takes op (midend_dto.StreamOp) which identifies the stream operation to translate.
//
// Returns midend_dto.StreamAttrMeta which describes the operation's attribute.
// Returns error when the metadata index is out of bounds.
func (state *streamEmitState) lookupAttrMeta(op midend_dto.StreamOp) (midend_dto.StreamAttrMeta, error) {
	if int(op.MetaIndex) >= len(state.program.AttrMetas) {
		return midend_dto.StreamAttrMeta{}, fmt.Errorf("AttrMetas index %d: %w", op.MetaIndex, ErrOutOfBoundsMetaIndex)
	}
	return state.program.AttrMetas[op.MetaIndex], nil
}

// buildActionEncodeCall picks the fixed-arity EncodeActionPayloadBytes0..4 helper to
// avoid slice allocations for common event handler arities.
//
// Takes functionName (string) which names the action handler.
// Takes argExprs ([]goast.Expr) which supplies the encoded action arguments in order.
//
// Returns *goast.CallExpr which invokes the encoder for the argument count.
func buildActionEncodeCall(functionName string, argExprs []goast.Expr) *goast.CallExpr {
	if len(argExprs) <= maxFixedActionArity {
		helperName := selectActionEncodeHelper(len(argExprs))
		callArgs := make([]goast.Expr, 0, len(argExprs)+1)
		callArgs = append(callArgs, strLit(functionName))
		callArgs = append(callArgs, argExprs...)
		return callRuntime(helperName, callArgs...)
	}

	payloadLit := &goast.CompositeLit{
		Type: runtimeSelector("ActionPayload"),
		Elts: []goast.Expr{
			&goast.KeyValueExpr{Key: ident("Function"), Value: strLit(functionName)},
			&goast.KeyValueExpr{
				Key: ident("Args"),
				Value: &goast.CompositeLit{
					Type: &goast.ArrayType{Elt: runtimeSelector("ActionArgument")},
					Elts: argExprs,
				},
			},
		},
	}
	return callRuntime("EncodeActionPayloadBytes", payloadLit)
}

// selectActionEncodeHelper returns the fixed-arity encoder helper name.
//
// Takes argCount (int) which counts the action arguments.
//
// Returns string which names the encoder for the argument count.
func selectActionEncodeHelper(argCount int) string {
	switch argCount {
	case 0:
		return "EncodeActionPayloadBytes0"
	case 1:
		return "EncodeActionPayloadBytes1"
	case 2:
		return "EncodeActionPayloadBytes2"
	case actionArity3:
		return "EncodeActionPayloadBytes3"
	default:
		return "EncodeActionPayloadBytes4"
	}
}

// actionArgLiteral constructs a pikoruntime.ActionArgument composite literal.
//
// Takes argType (string) which identifies the action argument kind.
// Takes valueExpr (goast.Expr) which supplies the attribute or argument value.
//
// Returns *goast.CompositeLit which constructs the runtime action argument.
func actionArgLiteral(argType string, valueExpr goast.Expr) *goast.CompositeLit {
	elts := []goast.Expr{
		&goast.KeyValueExpr{Key: ident("Type"), Value: strLit(argType)},
	}
	if valueExpr != nil {
		elts = append(elts, &goast.KeyValueExpr{Key: ident("Value"), Value: valueExpr})
	}
	return &goast.CompositeLit{
		Type: runtimeSelector("ActionArgument"),
		Elts: elts,
	}
}

// unsupportedEventHandlerDiagnostic reports an event directive whose handler is neither a
// call nor an identifier, or whose callee is not a simple identifier, with the same
// messages the tree target reports, so both targets fail the same template the same way
// instead of the HTML target silently dropping the handler.
//
// Takes directive (*ast_domain.Directive) which is the unsupported event directive.
//
// Returns *ast_domain.Diagnostic which is the error to report.
func unsupportedEventHandlerDiagnostic(directive *ast_domain.Directive) *ast_domain.Diagnostic {
	sourcePath := ""
	if directive.GoAnnotations != nil && directive.GoAnnotations.OriginalSourcePath != nil {
		sourcePath = *directive.GoAnnotations.OriginalSourcePath
	}
	if call, isCall := directive.Expression.(*ast_domain.CallExpression); isCall {
		return ast_domain.NewDiagnostic(
			ast_domain.Error,
			fmt.Sprintf("Callee for .%s modifier must be a simple identifier", directive.Modifier),
			call.Callee.String(),
			directive.Location,
			sourcePath,
		)
	}
	return ast_domain.NewDiagnostic(
		ast_domain.Error,
		fmt.Sprintf("Expression for .%s modifier must be a function call or identifier", directive.Modifier),
		directive.RawExpression,
		directive.Location,
		sourcePath,
	)
}
