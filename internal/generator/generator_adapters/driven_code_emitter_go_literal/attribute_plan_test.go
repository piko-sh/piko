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

package driven_code_emitter_go_literal

import (
	"bytes"
	goast "go/ast"
	"go/printer"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestAttributePlan_RefCapacityCoversEveryEmittedAttribute(t *testing.T) {
	em := requireEmitter(t)
	em.config.HashedName = "partials_card_1234"
	ae := requireAttributeEmitter(t, requireNodeEmitter(t, em))
	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
	}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{RawExpression: "card"})

	node = materialisedFor(t, em, node)
	plan := em.planner().PlanMaterialised(node, "")
	statements, diagnostics := ae.emitSlots(cachedIdent("node"), node, plan.Slots)

	require.Empty(t, diagnostics)
	assert.GreaterOrEqual(t, attributeCapacity(&plan), len(statements), "the attribute capacity must cover every p-ref attribute appended")
}

const (
	testMainScope    = "pages_main_1111"
	testPartialScope = "partials_card_2222"
)

func scopedTestEmitter(t *testing.T) *emitter {
	t.Helper()
	em := requireEmitter(t)
	em.AnnotationResult = annotationResultForScope(t, "pages/main.pk", testMainScope)
	em.AnnotationResult.VirtualModule.ComponentsByHash[testPartialScope] = &annotator_dto.VirtualComponent{
		HashedName:  testPartialScope,
		PartialName: "card",
	}
	em.ctx = NewEmitterContext()
	em.resetState()
	return em
}

func printStatements(t *testing.T, statements []goast.Stmt) string {
	t.Helper()
	var buffer bytes.Buffer
	for _, statement := range statements {
		require.NoError(t, printer.Fprint(&buffer, token.NewFileSet(), statement))
		buffer.WriteString("\n")
	}
	return buffer.String()
}

func booleanDynamicAttribute(name string) ast_domain.DynamicAttribute {
	return ast_domain.DynamicAttribute{
		Name:       name,
		Expression: &ast_domain.BooleanLiteral{Value: true, GoAnnotations: createMockAnnotation("bool", inspector_dto.StringablePrimitive)},
	}
}

func TestStaticEmitter_EmitsNoDuplicatePartial(t *testing.T) {
	em := scopedTestEmitter(t)
	node := &ast_domain.TemplateNode{
		NodeType:      ast_domain.NodeElement,
		TagName:       "div",
		Attributes:    []ast_domain.HTMLAttribute{{Name: "partial", Value: testPartialScope + " " + testMainScope}},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{PartialInfo: &ast_domain.PartialInvocationInfo{PartialPackageName: testPartialScope}},
	}

	_, diagnostics := em.staticEmitter.registerStaticNode(t.Context(), node, testMainScope)

	require.Empty(t, diagnostics)
	source := printStatements(t, em.staticEmitter.initFunctionStatements)
	assert.Equal(t, 1, strings.Count(source, `Name: "partial",`), "a hoisted node must carry exactly one partial attribute:\n%s", source)
}

func TestNodeEmitter_ScopeIDIsTheSameOnEveryPath(t *testing.T) {
	effectiveScope := testPartialScope + " " + testMainScope
	alias := testPartialScope
	newSlottedNode := func() *ast_domain.TemplateNode {
		return &ast_domain.TemplateNode{
			NodeType:      ast_domain.NodeElement,
			TagName:       "p",
			Attributes:    []ast_domain.HTMLAttribute{{Name: "id", Value: "slotted"}},
			GoAnnotations: &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &alias},
		}
	}
	dynamicNode := newSlottedNode()
	dynamicNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{booleanDynamicAttribute("hidden")})
	staticSliceNode := newSlottedNode()

	em := scopedTestEmitter(t)
	ne := requireNodeEmitter(t, em)
	_, dynamicStatements, dynamicDiagnostics := ne.emit(t.Context(), materialisedFor(t, em, dynamicNode), testMainScope)
	_, staticSliceStatements, staticSliceDiagnostics := ne.emit(t.Context(), materialisedFor(t, em, staticSliceNode), testMainScope)

	require.Empty(t, dynamicDiagnostics)
	require.Empty(t, staticSliceDiagnostics)
	expected := `Name: "partial", Value: "` + effectiveScope + `"`
	assert.Contains(t, printStatements(t, dynamicStatements), expected, "the pooled path must derive the scope exactly once")
	assert.Contains(t, printStatements(t, append(staticSliceStatements, em.staticEmitter.initFunctionStatements...)), expected, "the static slice path must derive the scope exactly once")
}

func TestNodeEmitter_StaticAttributesPrecedeABooleanBinding(t *testing.T) {
	em := scopedTestEmitter(t)
	ne := requireNodeEmitter(t, em)
	staticAction := staticActionDirective()
	node := (&ast_domain.TemplateNode{
		NodeType:      ast_domain.NodeElement,
		TagName:       "piko:img",
		Attributes:    []ast_domain.HTMLAttribute{{Name: "alt", Value: "a"}},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: []ast_domain.ResponsiveVariantMetadata{{URL: "/a-1x.png", Density: "1x"}}},
	}).SetDynamicAttributes([]ast_domain.DynamicAttribute{booleanDynamicAttribute("hidden")}).SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction}})

	_, statements, diagnostics := ne.emit(t.Context(), materialisedFor(t, em, node), testMainScope)

	require.Empty(t, diagnostics)
	source := printStatements(t, statements)
	order := []string{`Name: "partial"`, `Name: "alt"`, `Name: "srcset"`, `Name: "p-on:click"`, `Name: "hidden"`}
	positions := make([]int, 0, len(order))
	for _, name := range order {
		position := strings.Index(source, name)
		require.GreaterOrEqual(t, position, 0, "%s is not emitted:\n%s", name, source)
		positions = append(positions, position)
	}
	assert.IsIncreasing(t, positions, "every static attribute is appended before the boolean binding:\n%s", source)
}

func TestNodeEmitter_KeyedLoopElementUsesAStaticSlice(t *testing.T) {
	em := scopedTestEmitter(t)
	ne := requireNodeEmitter(t, em)
	key := createTypedIdentifier("item", "string")
	variableName := "item"
	key.GoAnnotations.BaseCodeGenVarName = &variableName
	node := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "li",
		Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "item"}},
		Key:        key,
	}

	_, statements, diagnostics := ne.emit(t.Context(), node, testMainScope)

	require.Empty(t, diagnostics)
	source := printStatements(t, statements)
	assert.Contains(t, source, ".Attributes = staticAttrs_", "static attributes of a keyed element belong in a shared slice:\n%s", source)
	assert.Contains(t, source, `SetName("p-key")`, "the dynamic key stays a writer:\n%s", source)
}
