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
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

var (
	pooledAttributeSlicePattern = regexp.MustCompile(`arena\.GetAttrSlice\((\d+)\)`)
	pooledWriterSlicePattern    = regexp.MustCompile(`arena\.GetAttrWriterSlice\((\d+)\)`)
	sharedSliceAssignPattern    = regexp.MustCompile(`tempVar1\.Attributes = staticAttrs_\d+`)
	attributeAppendPattern      = regexp.MustCompile(`tempVar1\.Attributes = append\(tempVar1\.Attributes`)
	writerAppendPattern         = regexp.MustCompile(`tempVar1\.AttributeWriters = append\(tempVar1\.AttributeWriters`)
)

func TestAttributeCapacity(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		plan midend_dto.AttributePlan
		want int
	}{
		{name: "static and runtime slots each take an entry", plan: midend_dto.AttributePlan{StaticCount: 2, RuntimeCount: 1, WriterCount: 2}, want: 3},
		{name: "writers take no Attributes entry", plan: midend_dto.AttributePlan{WriterCount: 2}, want: 0},
		{name: "an empty plan needs nothing", plan: midend_dto.AttributePlan{}, want: 0},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, attributeCapacity(&tc.plan))
		})
	}
}

func TestCanShareStaticSlice(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		plan     midend_dto.AttributePlan
		nodeType ast_domain.NodeType
		want     bool
	}{
		{name: "an element with only static slots shares", plan: midend_dto.AttributePlan{StaticCount: 1}, nodeType: ast_domain.NodeElement, want: true},
		{name: "writers never stop static attributes from sharing a slice", plan: midend_dto.AttributePlan{StaticCount: 1, WriterCount: 1}, nodeType: ast_domain.NodeElement, want: true},
		{name: "a fragment never shares", plan: midend_dto.AttributePlan{StaticCount: 1}, nodeType: ast_domain.NodeFragment, want: false},
		{name: "a runtime slot needs a slice of its own", plan: midend_dto.AttributePlan{StaticCount: 2, RuntimeCount: 1, WriterCount: 2}, nodeType: ast_domain.NodeElement, want: false},
		{name: "an element without static slots has nothing to share", plan: midend_dto.AttributePlan{}, nodeType: ast_domain.NodeElement, want: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, canShareStaticSlice(&tc.plan, tc.nodeType))
		})
	}
}

func TestAttributePlan_SharedSliceInvariant(t *testing.T) {
	t.Parallel()

	variableName := "item"
	dynamicKey := createTypedIdentifier("item", "string")
	dynamicKey.GoAnnotations.BaseCodeGenVarName = &variableName
	staticAction := staticActionDirective()

	testCases := []struct {
		node       *ast_domain.TemplateNode
		name       string
		wantShared bool
	}{
		{
			name:       "keyed loop element shares its static attributes",
			node:       &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "li", Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "item"}}, Key: dynamicKey},
			wantShared: true,
		},
		{
			name:       "static event handler shares the slice",
			node:       (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "button"}).SetOnEvents(map[string][]ast_domain.Directive{"click": {staticAction}}),
			wantShared: true,
		},
		{
			name: "p-show and a dynamic class are writers beside a shared slice",
			node: (&ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "p",
				Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "base"}, {Name: "id", Value: "x"}},
			}).SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: &ast_domain.StringLiteral{Value: "extra", GoAnnotations: createMockAnnotation("string", 0)}}).SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Expression: &ast_domain.BooleanLiteral{Value: true, GoAnnotations: createMockAnnotation("bool", 0)}}),
			wantShared: true,
		},
		{
			name:       "boolean binding needs its own slice",
			node:       (&ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "input"}).SetDynamicAttributes([]ast_domain.DynamicAttribute{booleanDynamicAttribute("disabled")}),
			wantShared: false,
		},
		{
			name:       "public partial with query props needs its own slice",
			node:       &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div", GoAnnotations: partialInvocation(testPartialScope)},
			wantShared: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			em := requireEmitter(t)
			em.AnnotationResult = annotationResultForScope(t, "pages/main.pk", testMainScope)
			em.AnnotationResult.VirtualModule.ComponentsByHash[testPartialScope] = queryPropsComponent(t)
			em.ctx = NewEmitterContext()
			em.template = &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{tc.node}}
			em.resetState()
			ne := requireNodeEmitter(t, em)

			_, statements, diagnostics := ne.emit(t.Context(), materialisedFor(t, em, tc.node), testMainScope)

			require.Empty(t, diagnostics)
			source := printStatements(t, statements)
			shared := sharedSliceAssignPattern.MatchString(source)
			assert.Equal(t, tc.wantShared, shared, source)
			attributeAppends := len(attributeAppendPattern.FindAllString(source, -1))
			writerAppends := len(writerAppendPattern.FindAllString(source, -1))
			if shared {
				assert.Zero(t, attributeAppends, "nothing may be appended to a shared static slice:\n%s", source)
			} else {
				assert.LessOrEqual(t, attributeAppends, capturedCapacity(t, pooledAttributeSlicePattern, source), source)
			}
			if writerAppends > 0 {
				assert.LessOrEqual(t, writerAppends, capturedCapacity(t, pooledWriterSlicePattern, source), source)
			}
		})
	}
}

func queryPropsComponent(t *testing.T) *annotator_dto.VirtualComponent {
	t.Helper()
	return &annotator_dto.VirtualComponent{
		HashedName:             testPartialScope,
		PartialName:            "card",
		PartialSrc:             "/partials/card",
		IsPublic:               true,
		HasPrimitiveQueryProps: true,
		RewrittenScriptAST: mustParseGoSource(t, `package card

type Props struct {
	Query string `+"`prop:\"query\" query:\"q\"`"+`
}
`),
	}
}

func capturedCapacity(t *testing.T, pattern *regexp.Regexp, source string) int {
	t.Helper()
	match := pattern.FindStringSubmatch(source)
	require.Len(t, match, 2, "no pooled slice allocated:\n%s", source)
	capacity, err := strconv.Atoi(match[1])
	require.NoError(t, err)
	return capacity
}
