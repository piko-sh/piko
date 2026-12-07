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
	"bytes"
	"context"
	"errors"
	goast "go/ast"
	"go/format"
	"go/parser"
	"go/token"
	gotypes "go/types"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func parseTestStmts(t *testing.T, bodySrc string) []goast.Stmt {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "body.go", "package p\nfunc f() {\n"+bodySrc+"\n}\n", 0)
	require.NoError(t, err)
	fn, ok := file.Decls[0].(*goast.FuncDecl)
	require.True(t, ok)
	return fn.Body.List
}

func TestCollectBodyIdentifiers_LoopVariableShadowingDoesNotRejectCapture(t *testing.T) {
	t.Parallel()

	t.Run("p-for loop variable named r or data does not trigger ErrUnnameableBodyCapture", func(t *testing.T) {
		t.Parallel()

		prelude := parseTestStmts(t, `
			var rows []string
			var items []string
			var data any
			_ = rows
			_ = items
			_ = data
		`)
		body := parseTestStmts(t, `
			for _, r := range rows {
				_ = r
			}
			for _, data := range items {
				_ = data
			}
		`)
		captureTypes := map[string]goast.Expr{
			"r":     &goast.StarExpr{X: facadeSelector("RequestData")},
			"rows":  &goast.ArrayType{Elt: ident("string")},
			"items": &goast.ArrayType{Elt: ident("string")},
			"data":  ident("any"),
		}

		plan, err := planStreamBodyState(body, prelude, captureTypes, nil, "pages/shadow.pk")
		require.NoError(t, err)

		capturedNames := make([]string, 0, len(plan.captures))
		for _, capture := range plan.captures {
			capturedNames = append(capturedNames, capture.name)
		}
		assert.Equal(t, []string{"rows", "items"}, capturedNames)
	})

	t.Run("range over r.Items captures outer r while shadowing inner r", func(t *testing.T) {
		t.Parallel()

		body := parseTestStmts(t, `
			for _, r := range r.Items {
				_ = r
			}
		`)
		used, topDeclared := collectBodyIdentifiers(body)
		assert.True(t, used["r"], "range expression r.Items must read outer r")
		assert.False(t, topDeclared["r"], "loop-scoped r must not mark top-level redeclaration")

		plan, err := planStreamBodyState(body, nil, collectCaptureTypes(nil, nil), nil, "pages/range_r.pk")
		require.NoError(t, err)
		require.Len(t, plan.captures, 1)
		assert.Equal(t, "r", plan.captures[0].name)
	})

	t.Run("top-level redeclaration after free read still fails loudly", func(t *testing.T) {
		t.Parallel()

		prelude := parseTestStmts(t, `title := "hi"`)
		body := parseTestStmts(t, `
			_ = title
			title := "redeclared"
			_ = title
		`)
		_, err := planStreamBodyState(body, prelude, map[string]goast.Expr{"title": ident("string")}, nil, "pages/redecl.pk")
		require.ErrorIs(t, err, ErrUnnameableBodyCapture)
	})
}

func TestCollectBodyIdentifiers_KeyedMapAndSliceLiteralsCaptureKeys(t *testing.T) {
	t.Parallel()

	prelude := parseTestStmts(t, `
		myPreludeVar := "k"
		idx := 0
		nestedKey := "nk"
		val := 1
	`)
	body := parseTestStmts(t, `
		_ = map[string]any{myPreludeVar: val}
		_ = []string{idx: "a"}
		_ = map[string]map[string]int{"outer": {nestedKey: 2}}
		_ = pikoruntime.HTMLAttribute{Name: "href", Value: myPreludeVar}
	`)
	captureTypes := map[string]goast.Expr{
		"myPreludeVar": ident("string"),
		"idx":          ident("int"),
		"nestedKey":    ident("string"),
		"val":          ident("int"),
		"Name":         ident("string"),
		"Value":        ident("string"),
	}

	used, _ := collectBodyIdentifiers(body)
	assert.True(t, used["myPreludeVar"], "map literal key variable must be captured")
	assert.True(t, used["idx"], "slice literal index variable must be captured")
	assert.True(t, used["nestedKey"], "nested map literal key variable must be captured")
	assert.True(t, used["val"], "map literal value variable must be captured")
	assert.False(t, used["Name"], "struct field key Name must not be treated as a variable read")
	assert.False(t, used["Value"], "struct field key Value must not be treated as a variable read")

	plan, err := planStreamBodyState(body, prelude, captureTypes, nil, "pages/keys.pk")
	require.NoError(t, err)
	capturedNames := make([]string, 0, len(plan.captures))
	for _, capture := range plan.captures {
		capturedNames = append(capturedNames, capture.name)
	}
	assert.Equal(t, []string{"myPreludeVar", "idx", "nestedKey", "val"}, capturedNames)
}

func TestCollectBodyIdentifiers_NestedScopesAndControlFlow(t *testing.T) {
	t.Parallel()

	body := parseTestStmts(t, `
		if localIf := outerCond; localIf {
			_ = localIf
		} else {
			_ = localIf
		}
		for i := 0; i < outerLimit; i++ {
			_ = i
		}
		switch s := outerSwitch; s {
		case 1:
			inner := s + outerCaseVal
			_ = inner
		}
		switch v := outerAny.(type) {
		case string:
			_ = v
		}
		select {
		case msg := <-outerCh:
			_ = msg
		case outerSendCh <- outerSendVal:
		}
		fn := func(param int) (named int) {
			named = param + outerClosureVal
			return
		}
		_ = fn(1)
		var localSlice = []int{outerSliceVal}
		_ = localSlice[0:1:1]
		outerCounter++
	`)

	used, topDeclared := collectBodyIdentifiers(body)
	for _, name := range []string{
		"outerCond", "outerLimit", "outerSwitch", "outerCaseVal", "outerAny",
		"outerCh", "outerSendCh", "outerSendVal", "outerClosureVal", "outerSliceVal", "outerCounter",
	} {
		assert.True(t, used[name], "expected free identifier %q to be recorded", name)
	}
	for _, boundName := range []string{"localIf", "i", "s", "inner", "v", "msg", "param", "named", "fn", "localSlice"} {
		assert.False(t, used[boundName], "expected locally bound %q not to be recorded as free", boundName)
	}
	assert.True(t, topDeclared["fn"])
	assert.True(t, topDeclared["localSlice"])
	assert.False(t, topDeclared["localIf"])
	assert.False(t, topDeclared["i"])
}

func TestCollectCaptureTypes_MainAndPartialInvocations(t *testing.T) {
	t.Parallel()

	sourcePath := "pages/home.pk"
	rewrittenFile, err := parser.ParseFile(token.NewFileSet(), "partial.go", `package partial_card
type CardResponse struct { Title string }
func Render(r any, props any) (CardResponse, any, error) { return CardResponse{}, nil, nil }
`, 0)
	require.NoError(t, err)

	unexportedFile, err := parser.ParseFile(token.NewFileSet(), "private.go", `package partial_priv
type privResp struct{}
func Render(r any, props any) (privResp, any, error) { return privResp{}, nil, nil }
`, 0)
	require.NoError(t, err)

	mainComp := &annotator_dto.VirtualComponent{
		HashedName: "page_home",
		Source: &annotator_dto.ParsedComponent{
			SourcePath: sourcePath,
			Script: &annotator_dto.ParsedScript{
				PropsTypeExpression:        ident("HomeProps"),
				RenderReturnTypeExpression: ident("HomeData"),
			},
		},
	}
	cardPartial := &annotator_dto.VirtualComponent{
		HashedName:         "partial_card",
		RewrittenScriptAST: rewrittenFile,
		Source: &annotator_dto.ParsedComponent{
			SourcePath: "partials/card.pk",
			Script: &annotator_dto.ParsedScript{
				PropsTypeExpression: ident("CardProps"),
			},
		},
	}
	privPartial := &annotator_dto.VirtualComponent{
		HashedName:         "partial_priv",
		RewrittenScriptAST: unexportedFile,
		Source: &annotator_dto.ParsedComponent{
			SourcePath: "partials/priv.pk",
			Script:     &annotator_dto.ParsedScript{},
		},
	}

	result := &annotator_dto.AnnotationResult{
		AnnotatedAST: &ast_domain.TemplateAST{SourcePath: &sourcePath},
		VirtualModule: &annotator_dto.VirtualModule{
			Graph: &annotator_dto.ComponentGraph{
				PathToHashedName: map[string]string{sourcePath: "page_home"},
			},
			ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
				"page_home":    mainComp,
				"partial_card": cardPartial,
				"partial_priv": privPartial,
			},
		},
		UniqueInvocations: []*annotator_dto.PartialInvocation{
			nil,
			{
				PartialHashedName: "partial_card",
				InvokerHashedName: "page_home",
				InvocationKey:     "k1",
			},
			{
				PartialHashedName: "partial_priv",
				InvokerHashedName: "page_home",
				InvocationKey:     "k2",
			},
		},
	}

	types := collectCaptureTypes(result, map[string]goast.Expr{"custom": ident("int")})
	assert.Equal(t, ident("HomeProps"), types["props"])
	assert.Equal(t, ident("HomeData"), types["pageData"])
	assert.Equal(t, ident("int"), types["custom"])

	cardPropsSel, ok := types["props_k1"].(*goast.SelectorExpr)
	require.True(t, ok)
	assert.Equal(t, "partial_card", cardPropsSel.X.(*goast.Ident).Name)
	assert.Equal(t, "CardProps", cardPropsSel.Sel.Name)

	cardDataSel, ok := types["partial_cardData_k1"].(*goast.SelectorExpr)
	require.True(t, ok)
	assert.Equal(t, "partial_card", cardDataSel.X.(*goast.Ident).Name)
	assert.Equal(t, "CardResponse", cardDataSel.Sel.Name)

	assert.Contains(t, types, "props_k2")
	assert.NotContains(t, types, "partial_privData_k2")

	facadeResp, ok := qualifyExportedPartialType(facadeSelector("Metadata"), "partial_card")
	require.True(t, ok)
	assert.NotNil(t, facadeResp)

	assert.Equal(t, ident("SameProps"), qualifyTypeForCaller(ident("SameProps"), "pkg", "pkg"))
}

func TestEmitStreamBody_BodyStateMethodsAndPartialIdentifierValidation(t *testing.T) {
	t.Parallel()

	t.Run("pikoBodyState methods avoid any and handle capture named state", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "state"}},
			},
		}
		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				Prelude:      []goast.Stmt{defineVar("state", strLit("hello"))},
				CaptureTypes: map[string]goast.Expr{"state": ident("string")},
				Request:      generator_dto.GenerateRequest{PackageName: "page_release"},
			}),
		)
		require.NoError(t, err)
		source := string(sourceBytes)
		assert.Contains(t, source, "func (_pikoState *pikoBodyState) Release()")
		assert.Contains(t, source, "if _pikoState == nil {")
		assert.Contains(t, source, "*_pikoState = pikoBodyState{}")
		assert.Contains(t, source, "pikoBodyStatePool.Put(_pikoState)")
		assert.Contains(t, source, "func (_pikoState *pikoBodyState) WriteDirectBody(_pikoEC *pikoruntime.DirectEmitContext)")
		assert.Contains(t, source, "state := _pikoState.state")
		assert.Contains(t, source, "rootAST.SetDirectBody(_ps1.WriteDirectBody, _ps1.Release)")
		assert.NotContains(t, source, "pikoReleaseBodyState")
	})

	t.Run("rejects invalid partial package or invocation key", func(t *testing.T) {
		t.Parallel()

		badPkgProgram := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpPartialCall, MetaIndex: 0}},
			PartialCalls: []midend_dto.StreamPartialCallMeta{
				{
					Invocation:    &annotator_dto.PartialInvocation{PartialHashedName: "bad-pkg!", InvocationKey: "k1"},
					InvocationKey: "k1",
					RunsInBody:    true,
				},
			},
		}
		_, err := NewStreamEmitter().EmitStreamBody(t.Context(), badPkgProgram, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrInvalidPartialIdentifier)

		badKeyProgram := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{{Kind: midend_dto.OpPartialCall, MetaIndex: 0}},
			PartialCalls: []midend_dto.StreamPartialCallMeta{
				{
					Invocation:    &annotator_dto.PartialInvocation{PartialHashedName: "partial_ok", InvocationKey: "bad key"},
					InvocationKey: "bad key",
					RunsInBody:    true,
				},
			},
		}
		_, err = NewStreamEmitter().EmitStreamBody(t.Context(), badKeyProgram, withTestEmitters(&StreamEmitOptions{}))
		require.ErrorIs(t, err, ErrInvalidPartialIdentifier)
	})

	t.Run("honours context cancellation inside emitOpSequence", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancelCause(t.Context())
		cause := errors.New("cancelled mid-emit")
		program := &midend_dto.StreamProgram{
			StaticText: "abc",
			Ops:        []midend_dto.StreamOp{{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 3}},
		}
		state := newStreamEmitState(program, withTestEmitters(&StreamEmitOptions{}), defaultEmitContextVarName)
		cancel(cause)

		_, _, err := state.emitOpSequence(ctx, 0, len(program.Ops))
		require.ErrorIs(t, err, cause)
	})
}

func TestQualifyPartialTypes_RecursiveCompositeAndPredeclared(t *testing.T) {
	t.Parallel()

	parseTypeExpr := func(t *testing.T, typeSrc string) goast.Expr {
		t.Helper()
		expr, err := parser.ParseExpr(typeSrc)
		require.NoError(t, err)
		return expr
	}

	t.Run("qualifyExportedPartialType", func(t *testing.T) {
		t.Parallel()

		testCases := []struct {
			name     string
			input    string
			want     string
			wantOkay bool
		}{
			{name: "exported named type", input: "Response", want: "partial_card.Response", wantOkay: true},
			{name: "pointer to exported type", input: "*Response", want: "*partial_card.Response", wantOkay: true},
			{name: "slice of exported type", input: "[]Item", want: "[]partial_card.Item", wantOkay: true},
			{name: "fixed array of exported type", input: "[4]Item", want: "[4]partial_card.Item", wantOkay: true},
			{name: "map string to any", input: "map[string]any", want: "map[string]any", wantOkay: true},
			{name: "map string to exported slice", input: "map[string][]Item", want: "map[string][]partial_card.Item", wantOkay: true},
			{name: "predeclared string", input: "string", want: "string", wantOkay: true},
			{name: "predeclared int", input: "int", want: "int", wantOkay: true},
			{name: "predeclared bool", input: "bool", want: "bool", wantOkay: true},
			{name: "predeclared any", input: "any", want: "any", wantOkay: true},
			{name: "external package selector", input: "time.Time", want: "time.Time", wantOkay: true},
			{name: "generic single type arg", input: "Box[Item]", want: "partial_card.Box[partial_card.Item]", wantOkay: true},
			{name: "generic multi type args", input: "Pair[string, *Item]", want: "partial_card.Pair[string, *partial_card.Item]", wantOkay: true},
			{name: "channel of exported type", input: "<-chan Item", want: "<-chan partial_card.Item", wantOkay: true},
			{name: "function type", input: "func(Item) error", want: "func(partial_card.Item) error", wantOkay: true},
			{name: "inline struct type", input: "struct{ A Item; B string }", want: "struct{A partial_card.Item; B string}", wantOkay: true},
			{name: "unexported type rejected", input: "localState", want: "", wantOkay: false},
			{name: "pointer to unexported rejected", input: "*localState", want: "", wantOkay: false},
			{name: "slice of unexported rejected", input: "[]localState", want: "", wantOkay: false},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got, ok := qualifyExportedPartialType(parseTypeExpr(t, tc.input), "partial_card")
				assert.Equal(t, tc.wantOkay, ok)
				if tc.wantOkay {
					require.NotNil(t, got)
					assert.Equal(t, tc.want, gotypes.ExprString(got))
				}
			})
		}
	})

	t.Run("qualifyTypeForCaller preserves same-package types and qualifies cross-package props", func(t *testing.T) {
		t.Parallel()

		samePkg := qualifyTypeForCaller(parseTypeExpr(t, "*Props"), "partial_card", "partial_card")
		assert.Equal(t, "*Props", gotypes.ExprString(samePkg))

		ptrProps := qualifyTypeForCaller(parseTypeExpr(t, "*Props"), "partial_card", "page_home")
		assert.Equal(t, "*partial_card.Props", gotypes.ExprString(ptrProps))

		sliceProps := qualifyTypeForCaller(parseTypeExpr(t, "[]Item"), "partial_card", "page_home")
		assert.Equal(t, "[]partial_card.Item", gotypes.ExprString(sliceProps))

		requiredImports := make(map[string]string)
		partialImports := map[string]string{"time": "time"}
		extType := qualifyTypeForCallerWithImports(
			parseTypeExpr(t, "map[string]time.Time"),
			"partial_card",
			"page_home",
			partialImports,
			requiredImports,
		)
		assert.Equal(t, "map[string]time.Time", gotypes.ExprString(extType))
		assert.Equal(t, "time", requiredImports["time"])
	})
}

func TestStreamBodyState_FlushesLocalDiagnosticsToEmitContext(t *testing.T) {
	t.Parallel()

	prelude := parseTestStmts(t, `var diagnostics []*pikoruntime.RuntimeDiagnostic`)
	body := parseTestStmts(t, `diagnostics = append(diagnostics, &pikoruntime.RuntimeDiagnostic{Code: "W001"})`)

	plan, err := planStreamBodyState(body, prelude, collectCaptureTypes(nil, nil), nil, "pages/diag.pk")
	require.NoError(t, err)
	require.Len(t, plan.locals, 1)
	assert.Equal(t, diagnosticsVarName, plan.locals[0].name)

	decls := plan.declarations(ident(defaultEmitContextVarName))
	source := renderDeclsSource(t, decls)
	assert.Contains(t, source, "defer func()")
	assert.Contains(t, source, "_pikoEC.Diagnostics = append(_pikoEC.Diagnostics, diagnostics...)")
}

func renderDeclsSource(t *testing.T, decls []goast.Decl) string {
	t.Helper()
	var buf bytes.Buffer
	file := &goast.File{Name: ident("p"), Decls: decls}
	require.NoError(t, format.Node(&buf, token.NewFileSet(), file))
	return buf.String()
}
