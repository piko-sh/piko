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
	goparser "go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

func extractTestPureSummary(t *testing.T, source string) (annotator_dto.RenderPurityFacts, *annotator_dto.PureRenderSummary) {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := goparser.ParseFile(fileSet, "script.go", source, 0)
	require.NoError(t, err)
	purity := analyseRenderPurity(file, false)
	summary := extractPureRenderSummary(file, purity)
	return purity, summary
}

func TestExtractPureRenderSummary_LayoutNavClassPattern(t *testing.T) {
	t.Parallel()

	source := `package main
import "piko.sh/piko"

type Props struct {
	Current   string
	PageTitle string
}

type Response struct {
	HomeClass    string
	JournalClass string
	CheeseClass  string
	PageTitle    string
}

func navClass(current, name string) string {
	if current == name {
		return "nav-link current"
	}
	return "nav-link"
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{
		HomeClass:    navClass(props.Current, "Home"),
		JournalClass: navClass(props.Current, "The Journal"),
		CheeseClass:  navClass(props.Current, "Cheeses"),
		PageTitle:    props.PageTitle,
	}, piko.Metadata{}, nil
}`

	purity, summary := extractTestPureSummary(t, source)
	require.True(t, purity.IsSideEffectFree)
	require.NotNil(t, summary)
	require.Len(t, summary.Fields, 4)

	expectedHome := &annotator_dto.PureValueExpr{
		Kind: annotator_dto.PureExprIf,
		Cond: &annotator_dto.PureValueExpr{
			Kind:  annotator_dto.PureExprBinary,
			Op:    "==",
			Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Current"},
			Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "Home"},
		},
		Then: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "nav-link current"},
		Else: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "nav-link"},
	}

	homeExpr, ok := summary.Field("HomeClass")
	require.True(t, ok)
	assert.Equal(t, expectedHome, homeExpr)

	journalExpr, ok := summary.Field("JournalClass")
	require.True(t, ok)
	assert.Equal(t, "The Journal", journalExpr.Cond.Right.StringVal)

	cheeseExpr, ok := summary.Field("CheeseClass")
	require.True(t, ok)
	assert.Equal(t, "Cheeses", cheeseExpr.Cond.Right.StringVal)

	titleExpr, ok := summary.Field("PageTitle")
	require.True(t, ok)
	assert.Equal(t, &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "PageTitle"}, titleExpr)
}

func TestExtractPureRenderSummary_BadgeToneSwitchAndCardStateClass(t *testing.T) {
	t.Parallel()

	source := `package main
import "piko.sh/piko"

const defaultBadge = "badge"

type Props struct {
	Tone   string
	Active bool
}

type Response struct {
	ToneClass string
	CardClass string
	AltCard   string
}

func badgeToneClass(tone string) string {
	switch tone {
	case "ok", "good":
		return "badge ok"
	case "warn":
		return "badge warn"
	default:
		return defaultBadge
	}
}

func cardStateClass(active bool) string {
	if active {
		return "card active"
	}
	return "card"
}

func cardStateAssign(active bool) string {
	cls := "card"
	if active {
		cls = "card active"
	}
	return cls
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	toneClass := badgeToneClass(props.Tone)
	return Response{
		ToneClass: toneClass,
		CardClass: cardStateClass(props.Active),
		AltCard:   cardStateAssign(props.Active),
	}, piko.Metadata{}, nil
}`

	purity, summary := extractTestPureSummary(t, source)
	require.True(t, purity.IsSideEffectFree)
	require.NotNil(t, summary)
	require.Len(t, summary.Fields, 3)

	toneExpr, ok := summary.Field("ToneClass")
	require.True(t, ok)
	assert.Equal(t, annotator_dto.PureExprIf, toneExpr.Kind)
	assert.Equal(t, "||", toneExpr.Cond.Op)
	assert.Equal(t, "badge ok", toneExpr.Then.StringVal)
	assert.Equal(t, annotator_dto.PureExprIf, toneExpr.Else.Kind)
	assert.Equal(t, "badge warn", toneExpr.Else.Then.StringVal)
	assert.Equal(t, "badge", toneExpr.Else.Else.StringVal)

	cardExpr, ok := summary.Field("CardClass")
	require.True(t, ok)
	altCardExpr, ok := summary.Field("AltCard")
	require.True(t, ok)
	assert.Equal(t, cardExpr, altCardExpr)
}

func TestExtractPureRenderSummary_PassThroughStructAndPartialFolding(t *testing.T) {
	t.Parallel()

	source := `package main
import "piko.sh/piko"

type Article struct{ Title string }
type Props struct {
	Article Article
	Items   []string
	Active  bool
}
type Response struct {
	Article    Article
	Count      int
	IsInactive bool
	Offset     int
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{
		Article:    props.Article,
		Count:      len(props.Items),
		IsInactive: !props.Active,
		Offset:     -1,
	}, piko.Metadata{}, nil
}`

	purity, summary := extractTestPureSummary(t, source)
	require.True(t, purity.IsSideEffectFree)
	require.NotNil(t, summary)

	articleExpr, ok := summary.Field("Article")
	require.True(t, ok)
	assert.Equal(t, &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Article"}, articleExpr)

	_, hasCount := summary.Field("Count")
	assert.False(t, hasCount, "unsupported len() call omits Count while preserving pure fields")

	inactiveExpr, ok := summary.Field("IsInactive")
	require.True(t, ok)
	assert.Equal(t, annotator_dto.PureExprUnary, inactiveExpr.Kind)
	assert.Equal(t, "!", inactiveExpr.Op)

	offsetExpr, ok := summary.Field("Offset")
	require.True(t, ok)
	assert.Equal(t, annotator_dto.PureExprUnary, offsetExpr.Kind)
	assert.Equal(t, "-", offsetExpr.Op)
	assert.Equal(t, int64(1), offsetExpr.Left.IntVal)
}

func TestExtractPureRenderSummary_RejectsImpureAndUnsupportedCases(t *testing.T) {
	t.Parallel()

	t.Run("default render returns nil summary", func(t *testing.T) {
		t.Parallel()
		facts := analyseRenderPurity(nil, true)
		assert.Nil(t, extractPureRenderSummary(nil, facts))
	})

	testCases := []struct {
		name   string
		source string
	}{
		{
			name: "touches request parameter r",
			source: `package main
import "piko.sh/piko"
type Response struct{ Path string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Path: r.Path}, piko.Metadata{}, nil
}`,
		},
		{
			name: "reads mutable package variable",
			source: `package main
import "piko.sh/piko"
var shared = "hi"
type Response struct{ Text string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Text: shared}, piko.Metadata{}, nil
}`,
		},
		{
			name: "index expression is omitted",
			source: `package main
import "piko.sh/piko"
type Props struct{ Items []string }
type Response struct{ First string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{First: props.Items[0]}, piko.Metadata{}, nil
}`,
		},
		{
			name: "loop in helper is rejected",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func looped() string {
	for range 3 {
	}
	return "ok"
}
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: looped()}, piko.Metadata{}, nil
}`,
		},
		{
			name: "helper exceeding max statements cap is rejected",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func bigHelper(x int) string {
	a1 := x
	a2 := a1
	a3 := a2
	a4 := a3
	a5 := a4
	a6 := a5
	a7 := a6
	a8 := a7
	a9 := a8
	a10 := a9
	a11 := a10
	a12 := a11
	a13 := a12
	a14 := a13
	a15 := a14
	a16 := a15
	_ = a16
	return "ok"
}
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: bigHelper(1)}, piko.Metadata{}, nil
}`,
		},
		{
			name: "helper exceeding node budget via repeated substitution is rejected",
			source: `package main
import "piko.sh/piko"
type Props struct{ S string }
type Response struct{ Out string }
func dup(s string) string { return s + s + s + s }
func dup2(s string) string { return dup(s) + dup(s) }
func dup3(s string) string { return dup2(s) + dup2(s) }
func dup4(s string) string { return dup3(s) + dup3(s) }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{Out: dup4(props.S)}, piko.Metadata{}, nil
}`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, summary := extractTestPureSummary(t, testCase.source)
			assert.Nil(t, summary)
		})
	}
}

func TestExtractPureRenderSummary_ParallelAssignmentAndValueSpec(t *testing.T) {
	t.Parallel()

	t.Run("parallel assignment swaps values", func(t *testing.T) {
		t.Parallel()

		source := `package main
import "piko.sh/piko"

type Response struct {
	First  string
	Second string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	a := "alpha"
	b := "beta"
	a, b = b, a
	return Response{
		First:  a,
		Second: b,
	}, piko.Metadata{}, nil
}`

		purity, summary := extractTestPureSummary(t, source)
		require.True(t, purity.IsSideEffectFree)
		require.NotNil(t, summary)

		firstExpr, ok := summary.Field("First")
		require.True(t, ok)
		assert.Equal(t, "beta", firstExpr.StringVal)

		secondExpr, ok := summary.Field("Second")
		require.True(t, ok)
		assert.Equal(t, "alpha", secondExpr.StringVal)
	})

	t.Run("parallel var spec evaluates RHS before binding LHS", func(t *testing.T) {
		t.Parallel()

		source := `package main
import "piko.sh/piko"

const a = "outer-a"
const b = "outer-b"

type Response struct {
	First  string
	Second string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	var a, b = b, a
	return Response{
		First:  a,
		Second: b,
	}, piko.Metadata{}, nil
}`

		purity, summary := extractTestPureSummary(t, source)
		require.True(t, purity.IsSideEffectFree)
		require.NotNil(t, summary)

		firstExpr, ok := summary.Field("First")
		require.True(t, ok)
		assert.Equal(t, "outer-b", firstExpr.StringVal)

		secondExpr, ok := summary.Field("Second")
		require.True(t, ok)
		assert.Equal(t, "outer-a", secondExpr.StringVal)
	})

	t.Run("multi-spec var block in helper advances environment between specs", func(t *testing.T) {
		t.Parallel()

		source := `package main
import "piko.sh/piko"

type Props struct {
	Base string
}

type Response struct {
	Label string
}

func formatLabel(base string) string {
	var (
		prefix = base + "-"
		result = prefix + "done"
	)
	return result
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{Label: formatLabel(props.Base)}, piko.Metadata{}, nil
}`

		purity, summary := extractTestPureSummary(t, source)
		require.True(t, purity.IsSideEffectFree)
		require.NotNil(t, summary)

		labelExpr, ok := summary.Field("Label")
		require.True(t, ok)
		expected := &annotator_dto.PureValueExpr{
			Kind: annotator_dto.PureExprBinary,
			Op:   "+",
			Left: &annotator_dto.PureValueExpr{
				Kind:  annotator_dto.PureExprBinary,
				Op:    "+",
				Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Base"},
				Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "-"},
			},
			Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "done"},
		}
		assert.Equal(t, expected, labelExpr)
	})

	t.Run("helper if branch local rebinding and parallel swap stay isolated from else branch", func(t *testing.T) {
		t.Parallel()

		source := `package main
import "piko.sh/piko"

type Props struct {
	Swap bool
}

type Response struct {
	Label string
}

func chooseLabel(swap bool) string {
	a := "first"
	b := "second"
	if swap {
		a, b = b, a
		return a
	}
	return a + "-" + b
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{Label: chooseLabel(props.Swap)}, piko.Metadata{}, nil
}`

		purity, summary := extractTestPureSummary(t, source)
		require.True(t, purity.IsSideEffectFree)
		require.NotNil(t, summary)

		labelExpr, ok := summary.Field("Label")
		require.True(t, ok)
		require.Equal(t, annotator_dto.PureExprIf, labelExpr.Kind)
		assert.Equal(t, "second", labelExpr.Then.StringVal)
		expectedElse := &annotator_dto.PureValueExpr{
			Kind: annotator_dto.PureExprBinary,
			Op:   "+",
			Left: &annotator_dto.PureValueExpr{
				Kind:  annotator_dto.PureExprBinary,
				Op:    "+",
				Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "first"},
				Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "-"},
			},
			Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "second"},
		}
		assert.Equal(t, expectedElse, labelExpr.Else)
	})
}

func TestExtractPureRenderSummary_LocalNamesShadowPackageConsts(t *testing.T) {
	t.Parallel()

	source := `package main
import "piko.sh/piko"

const props = "wrong-props-const"
const state = "wrong-state-const"

type Props struct {
	Title string
}

type Response struct {
	FromPropField  string
	FromBareProps  any
	FromNamedState any
}

func Render(r *piko.RequestData, props Props) (state Response, meta piko.Metadata, err error) {
	return Response{
		FromPropField:  props.Title,
		FromBareProps:  props,
		FromNamedState: state,
	}, piko.Metadata{}, nil
}`

	purity, summary := extractTestPureSummary(t, source)
	require.True(t, purity.IsSideEffectFree)
	require.NotNil(t, summary)

	titleExpr, ok := summary.Field("FromPropField")
	require.True(t, ok)
	assert.Equal(t, &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Title"}, titleExpr)

	_, hasBareProps := summary.Field("FromBareProps")
	assert.False(t, hasBareProps, "bare props parameter must not resolve to package const of same name")

	_, hasNamedState := summary.Field("FromNamedState")
	assert.False(t, hasNamedState, "named return parameter must not resolve to package const of same name")
}
