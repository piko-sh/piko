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
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/workbudget"
)

func TestParseDirectiveExpressions(t *testing.T) {
	t.Run("parses valid expressions and populates Expression field", func(t *testing.T) {
		tree := &TemplateAST{
			RootNodes: []*TemplateNode{
				(&TemplateNode{
					NodeType: NodeElement,
					TagName:  "div",
				}).SetDirectives([]Directive{
					{Type: DirectiveIf, RawExpression: "user.isActive"},
				}).SetDynamicAttributes([]DynamicAttribute{
					{Name: "title", RawExpression: "user.name"},
				}),
			},
		}

		require.NoError(t, applyTemplateTransformations(t.Context(), tree))

		node := tree.RootNodes[0]

		require.NotNil(t, node.GetDirective(DirectiveIf), "DirIf should be populated after transformations")
		require.NotNil(t, node.GetDirective(DirectiveIf).Expression, "Expression inside DirIf should be populated")
		assert.IsType(t, &MemberExpression{}, node.GetDirective(DirectiveIf).Expression)
		assert.Equal(t, "user.isActive", node.GetDirective(DirectiveIf).Expression.String())

		require.Len(t, node.DynamicAttributes(), 1)
		dynAttr := node.DynamicAttributes()[0]
		require.NotNil(t, dynAttr.RawExpression)
		assert.IsType(t, &MemberExpression{}, dynAttr.Expression)
		assert.Equal(t, "user.name", dynAttr.Expression.String())

		assert.Empty(t, tree.Diagnostics, "Should have no diagnostics for valid expressions")
	})

	t.Run("adds diagnostics for invalid expressions and leaves Expression nil", func(t *testing.T) {
		testCases := []struct {
			checkNode     func(t *testing.T, node *TemplateNode, tree *TemplateAST)
			name          string
			errorContains string
			directive     Directive
			expectedCol   int
		}{
			{
				name: "invalid p-if expression with dangling operator",
				directive: Directive{
					Type:          DirectiveIf,
					RawExpression: "user.isActive &&",
					Location:      Location{Line: 1, Column: 10},
				},
				errorContains: "Expected expression on the right side of the operator",
				expectedCol:   24,
				checkNode: func(t *testing.T, node *TemplateNode, tree *TemplateAST) {
					assert.Nil(t, node.GetDirective(DirectiveIf), "DirIf should be nil due to parsing failure")
				},
			},
			{
				name: "unmatched parenthesis in p-for",
				directive: Directive{
					Type:          DirectiveFor,
					RawExpression: "item in items.filter((i => i > 0)",
					Location:      Location{Line: 5, Column: 15},
				},
				errorContains: "Expected ')'",
				expectedCol:   36,
				checkNode: func(t *testing.T, node *TemplateNode, tree *TemplateAST) {
					assert.Nil(t, node.GetDirective(DirectiveFor), "DirFor should be nil due to parsing failure")
				},
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				tree := &TemplateAST{
					RootNodes: []*TemplateNode{
						(&TemplateNode{
							NodeType: NodeElement,
							TagName:  "div",
							Location: Location{Line: tc.directive.Location.Line, Column: 1},
						}).SetDirectives([]Directive{tc.directive}),
					},
				}

				require.NoError(t, applyTemplateTransformations(t.Context(), tree))

				require.Len(t, tree.RootNodes, 1)
				node := tree.RootNodes[0]
				tc.checkNode(t, node, tree)

				assertHasError(t, tree.Diagnostics, tc.errorContains)
				require.Len(t, tree.Diagnostics, 1)
				diagnostic := tree.Diagnostics[0]
				assert.Equal(t, Error, diagnostic.Severity)
				assert.Equal(t, tc.directive.Location.Line, diagnostic.Location.Line, "Diagnostic line number should match directive's line")
				assert.Equal(t, tc.expectedCol, int(diagnostic.Location.Column), "Diagnostic column should be adjusted relative to the attribute value's location")
			})
		}
	})
}

func TestLinkIfElseChains(t *testing.T) {

	t.Run("links a correct p-if -> p-else-if -> p-else chain", func(t *testing.T) {
		source := `
			<div p-if="cond1">A</div>
			<div p-else-if="cond2">B</div>
			<div p-else>C</div>
		`
		tree := parseForValidation(t, source)
		TidyAST(t.Context(), tree)

		require.Empty(t, tree.Diagnostics)
		require.Len(t, tree.RootNodes, 3)

		ifNode := tree.RootNodes[0]
		elseIfNode := tree.RootNodes[1]
		elseNode := tree.RootNodes[2]

		require.NotNil(t, ifNode.GetDirective(DirectiveIf))
		assert.Nil(t, ifNode.GetDirective(DirectiveIf).ChainKey, "The starting p-if should not have a ChainKey")
		require.NotNil(t, ifNode.Key, "The p-if node must have a key")

		require.Nil(t, elseIfNode.GetDirective(DirectiveIf))
		require.NotNil(t, elseIfNode.GetDirective(DirectiveElseIf))
		require.NotNil(t, elseIfNode.GetDirective(DirectiveElseIf).ChainKey, "p-else-if should have a ChainKey")
		assert.Equal(t, ifNode.Key, elseIfNode.GetDirective(DirectiveElseIf).ChainKey, "ChainKey of p-else-if should match the key of p-if")

		require.Nil(t, elseNode.GetDirective(DirectiveIf))
		require.NotNil(t, elseNode.GetDirective(DirectiveElse))
		require.NotNil(t, elseNode.GetDirective(DirectiveElse).ChainKey, "p-else should have a ChainKey")
		assert.Equal(t, ifNode.Key, elseNode.GetDirective(DirectiveElse).ChainKey, "ChainKey of p-else should match the key of p-if")
	})

	t.Run("a node in the middle breaks the chain", func(t *testing.T) {
		source := `
			<div p-if="cond1">A</div>
			<p>Separator</p>
			<div p-else>C</div>
		`
		tree := parseForValidation(t, source)
		TidyAST(t.Context(), tree)

		require.Len(t, tree.RootNodes, 3)
		elseNode := tree.RootNodes[2]

		require.NotNil(t, elseNode.GetDirective(DirectiveElse))
		assert.Nil(t, elseNode.GetDirective(DirectiveElse).ChainKey, "ChainKey should be nil because the chain was broken")

		ValidateAST(tree)
		assertHasValidationError(t, tree, Error, "'p-else' directive must immediately follow")
	})

	t.Run("a comment does NOT break the chain", func(t *testing.T) {
		source := `
			<div p-if="cond1">A</div>
            <!-- A comment is fine -->
			<div p-else>C</div>
		`
		tree := parseForValidation(t, source)
		TidyAST(t.Context(), tree)

		require.Len(t, tree.RootNodes, 3)
		ifNode := tree.RootNodes[0]
		elseNode := tree.RootNodes[2]

		require.NotNil(t, ifNode.Key)
		require.NotNil(t, elseNode.GetDirective(DirectiveElse))
		require.NotNil(t, elseNode.GetDirective(DirectiveElse).ChainKey)
		assert.Equal(t, ifNode.Key, elseNode.GetDirective(DirectiveElse).ChainKey)
	})
}

func TestFullTransformationPipeline(t *testing.T) {
	source := `
		<div>
			<p p-if="user.isActive"></p>
			<p p-else-if="user.isAdmin"></p>
			<p p-else></p>
		</div>
		<span> </span>
	`
	tree := mustParse(t, source)

	require.Len(t, tree.RootNodes, 2, "Should have two root element nodes after whitespace pruning")

	divNode := tree.RootNodes[0]
	require.Equal(t, "div", divNode.TagName)
	require.Len(t, divNode.Children, 3)

	spanNode := tree.RootNodes[1]
	require.Equal(t, "span", spanNode.TagName)
	assert.Len(t, spanNode.Children, 1)

	pIfNode := divNode.Children[0]
	pElseIfNode := divNode.Children[1]
	pElseNode := divNode.Children[2]

	require.NotNil(t, pIfNode.GetDirective(DirectiveIf), "p-if should have DirIf populated")
	assertExprString(t, "user.isActive", pIfNode.GetDirective(DirectiveIf).Expression)
	assert.Equal(t, DirectiveIf, pIfNode.GetDirective(DirectiveIf).Type)

	require.NotNil(t, pElseIfNode.GetDirective(DirectiveElseIf), "p-else-if should have DirElseIf populated")
	assertExprString(t, "user.isAdmin", pElseIfNode.GetDirective(DirectiveElseIf).Expression)
	assert.Equal(t, DirectiveElseIf, pElseIfNode.GetDirective(DirectiveElseIf).Type)
	require.NotNil(t, pElseIfNode.GetDirective(DirectiveElseIf).ChainKey)
	assert.Equal(t, pIfNode.Key, pElseIfNode.GetDirective(DirectiveElseIf).ChainKey)

	require.NotNil(t, pElseNode.GetDirective(DirectiveElse), "p-else should have DirElse populated")
	assert.Nil(t, pElseNode.GetDirective(DirectiveElse).Expression, "p-else directive should have a nil expression")
	require.NotNil(t, pElseNode.GetDirective(DirectiveElse).ChainKey)
	assert.Equal(t, pIfNode.Key, pElseNode.GetDirective(DirectiveElse).ChainKey)
}

func TestSetSequentialProcessing(t *testing.T) {
	t.Run("sets true and reads back true", func(t *testing.T) {
		setSequentialProcessing(true)
		t.Cleanup(func() {
			setSequentialProcessing(false)
		})
		assert.True(t, forceSequentialProcessing.Load(),
			"forceSequentialProcessing should be true after setting it to true")
	})

	t.Run("sets false and reads back false", func(t *testing.T) {
		setSequentialProcessing(true)
		setSequentialProcessing(false)
		t.Cleanup(func() {
			setSequentialProcessing(false)
		})
		assert.False(t, forceSequentialProcessing.Load(),
			"forceSequentialProcessing should be false after setting it to false")
	})
}

func TestValidateSlotDirective(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		rawExpr        string
		wantTrimmed    string
		wantErrMessage string
		wantDiagLen    int
	}{
		{
			name:           "empty value produces error",
			rawExpr:        "",
			wantDiagLen:    1,
			wantErrMessage: "p-slot value cannot be empty",
		},
		{
			name:           "whitespace-only value produces error",
			rawExpr:        "   ",
			wantDiagLen:    1,
			wantErrMessage: "p-slot value cannot be empty",
		},
		{
			name:        "default value is trimmed and valid",
			rawExpr:     "default",
			wantDiagLen: 0,
			wantTrimmed: "default",
		},
		{
			name:        "named slot with whitespace is trimmed",
			rawExpr:     " header ",
			wantDiagLen: 0,
			wantTrimmed: "header",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := &Directive{
				Type:          DirectiveSlot,
				RawExpression: tc.rawExpr,
				Location:      Location{Line: 1, Column: 1},
			}
			diagnostics := validateSlotDirective(d, "test.pk")
			assert.Len(t, diagnostics, tc.wantDiagLen)

			if tc.wantDiagLen > 0 {
				assert.Contains(t, diagnostics[0].Message, tc.wantErrMessage)
				assert.Equal(t, Error, diagnostics[0].Severity)
			} else {
				assert.Equal(t, tc.wantTrimmed, d.RawExpression,
					"RawExpression should be trimmed")
			}
		})
	}
}

func TestAssignKeys(t *testing.T) {
	t.Parallel()

	source := `
		<div>
			<p></p>
			<span></span>
		</div>
		<section></section>
	`
	tree := mustParse(t, source)

	require.Len(t, tree.RootNodes, 2, "Should have two root nodes")

	divNode := tree.RootNodes[0]
	sectionNode := tree.RootNodes[1]

	require.NotNil(t, divNode.Key, "div should have a key")
	require.NotNil(t, sectionNode.Key, "section should have a key")

	divKeyString := divNode.Key.String()
	sectionKeyString := sectionNode.Key.String()

	assert.Contains(t, divKeyString, "r", "div key should contain the root prefix 'r'")
	assert.Contains(t, sectionKeyString, "r", "section key should contain the root prefix 'r'")
	assert.NotEqual(t, divKeyString, sectionKeyString, "Root nodes should have different keys")

	require.Len(t, divNode.Children, 2, "div should have two children")
	pNode := divNode.Children[0]
	spanNode := divNode.Children[1]

	require.NotNil(t, pNode.Key, "p should have a key")
	require.NotNil(t, spanNode.Key, "span should have a key")

	pKeyString := pNode.Key.String()
	spanKeyString := spanNode.Key.String()

	assert.NotEqual(t, pKeyString, spanKeyString, "Sibling children should have different keys")
	assert.Contains(t, pKeyString, ":", "Child key should contain ':' separator")
	assert.Contains(t, spanKeyString, ":", "Child key should contain ':' separator")
}

func largeExpressionTemplate() string {
	var builder strings.Builder
	for index := range 4000 {
		if index%97 == 0 {
			fmt.Fprintf(&builder, "<p p-if=\"state.Items[%d] &&\">broken</p>\n", index)
			continue
		}
		fmt.Fprintf(&builder, "<p p-if=\"state.Items[%d] > %d\">{{ state.Name }}</p>\n", index, index)
	}
	return builder.String()
}

func parsedExpressionsAndDiagnostics(t *testing.T, tree *TemplateAST) ([]string, []string) {
	t.Helper()
	var expressions []string
	tree.Walk(func(node *TemplateNode) bool {
		if node.GetDirective(DirectiveIf) != nil && node.GetDirective(DirectiveIf).Expression != nil {
			expressions = append(expressions, node.GetDirective(DirectiveIf).Expression.String())
		}
		return true
	})
	messages := make([]string, 0, len(tree.Diagnostics))
	for _, diagnostic := range tree.Diagnostics {
		messages = append(messages, diagnostic.Message)
	}
	return expressions, messages
}

func TestParseAllExpressions_UnderABudgetMatchesTheUnbudgetedParse(t *testing.T) {
	t.Parallel()

	source := largeExpressionTemplate()
	require.Greater(t, len(source), parallelWalkThresholdBytes)
	budget := workbudget.New(4, 1)
	var budgeted *TemplateAST
	var budgetedErr error
	group, groupCtx := budget.NewGroup(t.Context())
	group.Go(groupCtx, func(taskCtx context.Context) error {
		budgeted, budgetedErr = ParseAndTransform(taskCtx, source, "large.pk")
		return nil
	})
	require.NoError(t, group.Wait())
	plain, plainErr := ParseAndTransform(t.Context(), source, "large.pk")

	require.Equal(t, plainErr == nil, budgetedErr == nil)
	budgetedExpressions, budgetedMessages := parsedExpressionsAndDiagnostics(t, budgeted)
	plainExpressions, plainMessages := parsedExpressionsAndDiagnostics(t, plain)
	assert.Equal(t, plainExpressions, budgetedExpressions)
	assert.NotEmpty(t, budgetedMessages)
	slices.Sort(plainMessages)
	sortedBudgeted := slices.Sorted(slices.Values(budgetedMessages))
	assert.Equal(t, plainMessages, sortedBudgeted)
	assert.LessOrEqual(t, budget.Stats().PeakInUse, 4)
}

func TestParseExpressionsUnderBudget_CancellationIsReturnedWithoutADiagnostic(t *testing.T) {
	t.Parallel()

	budget := workbudget.New(2, 0)
	abandoned := errors.New("build abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(abandoned)
	tree := &TemplateAST{RootNodes: []*TemplateNode{(&TemplateNode{
		NodeType: NodeElement,
		TagName:  "p",
	}).SetDirectives([]Directive{{Type: DirectiveIf, RawExpression: "state.Visible"}})}}

	err := parseExpressionsUnderBudget(ctx, budget, tree, "skipped.pk")

	require.ErrorIs(t, err, abandoned)
	assert.Empty(t, tree.Diagnostics)
}

func TestParseAndTransform_CancelledLargeTemplateReturnsTheCause(t *testing.T) {
	t.Parallel()

	source := largeExpressionTemplate()
	require.Greater(t, len(source), parallelWalkThresholdBytes)
	superseded := errors.New("edit superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(superseded)

	tree, err := ParseAndTransform(ctx, source, "large.pk")

	require.ErrorIs(t, err, superseded)
	assert.Nil(t, tree)
}

func TestReportExpressionParseFailure(t *testing.T) {
	t.Parallel()

	cancelledCause := errors.New("superseded")
	testCases := []struct {
		cause           error
		err             error
		wantErr         error
		name            string
		wantDiagnostics int
	}{
		{name: "a finished parse reports nothing", cause: nil, err: nil, wantErr: nil, wantDiagnostics: 0},
		{name: "a failure on a live context becomes a diagnostic", cause: nil, err: errors.New("recovered panic: boom"), wantErr: nil, wantDiagnostics: 1},
		{name: "a failure on a cancelled context returns the cause", cause: cancelledCause, err: context.Canceled, wantErr: cancelledCause, wantDiagnostics: 0},
		{name: "a walk that stopped quietly on a cancelled context returns the cause", cause: cancelledCause, err: nil, wantErr: cancelledCause, wantDiagnostics: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			if testCase.cause != nil {
				cancel(testCase.cause)
			}
			tree := &TemplateAST{}

			err := reportExpressionParseFailure(ctx, tree, testCase.err, "page.pk")

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, tree.Diagnostics, testCase.wantDiagnostics)
			for _, diagnostic := range tree.Diagnostics {
				assert.Equal(t, Error, diagnostic.Severity)
				assert.Equal(t, "page.pk", diagnostic.SourcePath)
				assert.Contains(t, diagnostic.Message, "boom")
			}
		})
	}
}

func TestClearLoopItemMarks(t *testing.T) {
	t.Parallel()

	tree, err := ParseAndTransform(t.Context(), `<ul p-for="item in state.Items"><li>{{ item }}</li></ul>`, "marks.pk")
	require.NoError(t, err)
	markedParts := func() int {
		count := 0
		tree.Walk(func(node *TemplateNode) bool {
			if literal, ok := node.Key.(*TemplateLiteral); ok {
				for _, part := range literal.Parts {
					if part.LoopItemDepth > 0 {
						count++
					}
				}
			}
			return true
		})
		return count
	}
	require.Equal(t, 3, markedParts(), "the loop, its item element and the text inside carry the marked item part")

	ClearLoopItemMarks(tree)
	ClearLoopItemMarks(nil)

	assert.Zero(t, markedParts())
}

func TestAssignIfElseChainIDs_PreservesPreExistingChainIDsWithoutKeys(t *testing.T) {
	t.Parallel()

	ifNode := (&TemplateNode{NodeType: NodeElement, TagName: "div"}).
		SetDirective(DirectiveIf, &Directive{Type: DirectiveIf, ChainID: 10})
	elseIfNode := (&TemplateNode{NodeType: NodeElement, TagName: "div"}).
		SetDirective(DirectiveElseIf, &Directive{Type: DirectiveElseIf, ChainID: 10})
	elseNode := (&TemplateNode{NodeType: NodeElement, TagName: "div"}).
		SetDirective(DirectiveElse, &Directive{Type: DirectiveElse, ChainID: 10})

	unlinkedIf := (&TemplateNode{NodeType: NodeElement, TagName: "span"}).
		SetDirective(DirectiveIf, &Directive{Type: DirectiveIf, ChainID: 20})
	orphanElse := (&TemplateNode{NodeType: NodeElement, TagName: "span"}).
		SetDirective(DirectiveElse, &Directive{Type: DirectiveElse, ChainID: 99})

	roots := []*TemplateNode{ifNode, elseIfNode, elseNode, unlinkedIf, orphanElse}
	AssignIfElseChainIDs(roots)

	assert.Equal(t, uint32(1), ifNode.GetDirective(DirectiveIf).ChainID)
	assert.Equal(t, uint32(1), elseIfNode.GetDirective(DirectiveElseIf).ChainID)
	assert.Equal(t, uint32(1), elseNode.GetDirective(DirectiveElse).ChainID)

	assert.Equal(t, uint32(2), unlinkedIf.GetDirective(DirectiveIf).ChainID)
	assert.Equal(t, uint32(99), orphanElse.GetDirective(DirectiveElse).ChainID, "mismatched ChainID must not be linked into the preceding chain")
}
