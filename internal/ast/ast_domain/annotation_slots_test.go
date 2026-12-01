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
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type annotationCollector struct {
	seen        map[uintptr]bool
	annotations map[*GoGeneratorAnnotation]bool
}

func reachableAnnotations(root any) map[*GoGeneratorAnnotation]bool {
	collector := &annotationCollector{seen: map[uintptr]bool{}, annotations: map[*GoGeneratorAnnotation]bool{}}
	collector.walk(reflect.ValueOf(root))
	return collector.annotations
}

func (c *annotationCollector) walk(value reflect.Value) {
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return
		}
		if annotation, ok := reflect.TypeAssert[*GoGeneratorAnnotation](value); ok {
			c.annotations[annotation] = true
			return
		}
		if c.seen[value.Pointer()] {
			return
		}
		c.seen[value.Pointer()] = true
		c.walk(value.Elem())
		if node, ok := reflect.TypeAssert[*TemplateNode](value); ok {
			c.walk(reflect.ValueOf(nodeSlotContents(node)))
		}
	case reflect.Interface:
		if !value.IsNil() {
			c.walk(value.Elem())
		}
	case reflect.Struct:
		for index := range value.NumField() {
			if value.Type().Field(index).IsExported() {
				c.walk(value.Field(index))
			}
		}
	case reflect.Slice, reflect.Array:
		for index := range value.Len() {
			c.walk(value.Index(index))
		}
	case reflect.Map:
		iterator := value.MapRange()
		for iterator.Next() {
			c.walk(iterator.Value())
		}
	default:
	}
}

func nodeSlotContents(node *TemplateNode) []any {
	contents := []any{
		node.CustomEvents(), node.OnEvents(), node.Binds(), node.TimelineDirectives(),
		node.RichText(), node.Diagnostics(), node.DynamicAttributes(), node.Directives(),
	}
	for _, slot := range node.directives {
		contents = append(contents, slot.directive)
	}
	return contents
}

type slotFactory struct {
	next int
}

func (f *slotFactory) annotation() *GoGeneratorAnnotation {
	f.next++
	return &GoGeneratorAnnotation{OriginalSourcePath: new("slot-" + strconv.Itoa(f.next))}
}

func (f *slotFactory) identifier() *Identifier {
	return &Identifier{Name: "x", GoAnnotations: f.annotation()}
}

func (f *slotFactory) allExpressions() []Expression {
	return []Expression{
		f.identifier(),
		&MemberExpression{Base: f.identifier(), Property: f.identifier(), GoAnnotations: f.annotation()},
		&IndexExpression{Base: f.identifier(), Index: f.identifier(), Indices: []Expression{f.identifier()}, GoAnnotations: f.annotation()},
		&UnaryExpression{Right: f.identifier(), GoAnnotations: f.annotation()},
		&BinaryExpression{Left: f.identifier(), Right: f.identifier(), GoAnnotations: f.annotation()},
		&ForInExpression{IndexVariable: f.identifier(), ItemVariable: f.identifier(), Collection: f.identifier(), GoAnnotations: f.annotation()},
		&CallExpression{Callee: f.identifier(), Args: []Expression{f.identifier()}, GoAnnotations: f.annotation()},
		&TemplateLiteral{Parts: []TemplateLiteralPart{{Expression: f.identifier()}, {Literal: "a", IsLiteral: true}}, GoAnnotations: f.annotation()},
		&LinkedMessageExpression{Path: f.identifier(), GoAnnotations: f.annotation()},
		&StringLiteral{Value: "a", GoAnnotations: f.annotation()},
		&IntegerLiteral{GoAnnotations: f.annotation()},
		&FloatLiteral{GoAnnotations: f.annotation()},
		&DecimalLiteral{GoAnnotations: f.annotation()},
		&BigIntLiteral{GoAnnotations: f.annotation()},
		&DateTimeLiteral{GoAnnotations: f.annotation()},
		&DurationLiteral{GoAnnotations: f.annotation()},
		&DateLiteral{GoAnnotations: f.annotation()},
		&RuneLiteral{GoAnnotations: f.annotation()},
		&TimeLiteral{GoAnnotations: f.annotation()},
		&BooleanLiteral{GoAnnotations: f.annotation()},
		&NilLiteral{GoAnnotations: f.annotation()},
		&ObjectLiteral{Pairs: map[string]Expression{"a": f.identifier()}, GoAnnotations: f.annotation()},
		&TernaryExpression{Condition: f.identifier(), Consequent: f.identifier(), Alternate: f.identifier(), GoAnnotations: f.annotation()},
		&ArrayLiteral{Elements: []Expression{f.identifier()}, GoAnnotations: f.annotation()},
	}
}

func (f *slotFactory) directive() *Directive {
	return &Directive{Expression: &ArrayLiteral{Elements: f.allExpressions(), GoAnnotations: f.annotation()}, ChainKey: f.identifier(), GoAnnotations: f.annotation()}
}

func (f *slotFactory) node(children ...*TemplateNode) *TemplateNode {
	return (&TemplateNode{
		Key:           f.identifier(),
		GoAnnotations: f.annotation(),
		Children:      children,
	}).SetDirective(DirectiveScaffold, f.directive()).SetDirective(DirectiveHTML, f.directive()).SetDirective(DirectiveContext, f.directive()).SetDirective(DirectiveElse, f.directive()).SetDirective(DirectiveText, f.directive()).SetDirective(DirectiveStyle, f.directive()).SetDirective(DirectiveClass, f.directive()).SetDirective(DirectiveIf, f.directive()).SetDirective(DirectiveElseIf, f.directive()).SetDirective(DirectiveFor, f.directive()).SetDirective(DirectiveShow, f.directive()).SetDirective(DirectiveRef, f.directive()).SetDirective(DirectiveMemo, f.directive()).SetDirective(DirectiveSlot, f.directive()).SetDirective(DirectiveModel, f.directive()).SetDirective(DirectiveKey, f.directive()).SetCustomEvents(map[string][]Directive{"custom": {*f.directive()}}).SetOnEvents(map[string][]Directive{"click": {*f.directive()}}).SetBinds(map[string]*Directive{"value": f.directive()}).SetTimelineDirectives(map[string]*Directive{"enter": f.directive()}).SetRichText([]TextPart{{Expression: f.identifier(), GoAnnotations: f.annotation()}}).SetDynamicAttributes([]DynamicAttribute{{Expression: f.identifier(), GoAnnotations: f.annotation(), Name: "title"}}).SetDirectives([]Directive{*f.directive()})
}

func TestRewriteAnnotations_ReachesEverySlot(t *testing.T) {
	factory := &slotFactory{}
	tree := &TemplateAST{RootNodes: []*TemplateNode{factory.node(factory.node(), factory.node())}}
	original := reachableAnnotations(tree)
	require.Greater(t, len(original), 100)

	rewritten := 0
	tree.RewriteAnnotations(func(annotation *GoGeneratorAnnotation) *GoGeneratorAnnotation {
		require.True(t, original[annotation], "rewrite receives only annotations of the tree")
		rewritten++
		return new(*annotation)
	})

	remaining := reachableAnnotations(tree)
	for annotation := range remaining {
		require.False(t, original[annotation], "an annotation slot was not rewritten: %s", *annotation.OriginalSourcePath)
	}
	require.Len(t, remaining, len(original))
	require.GreaterOrEqual(t, rewritten, len(original))
}

func TestRewriteAnnotations_IdentityWritesNothing(t *testing.T) {
	factory := &slotFactory{}
	tree := &TemplateAST{RootNodes: []*TemplateNode{factory.node()}}
	before := reachableAnnotations(tree)

	tree.RewriteAnnotations(func(annotation *GoGeneratorAnnotation) *GoGeneratorAnnotation { return annotation })

	require.Equal(t, before, reachableAnnotations(tree))
}

func TestRewriteAnnotations_LeavesPartialInvocationDetails(t *testing.T) {
	invoker := &GoGeneratorAnnotation{OriginalSourcePath: new("invoker")}
	node := &TemplateNode{GoAnnotations: &GoGeneratorAnnotation{
		PartialInfo: &PartialInvocationInfo{PassedProps: map[string]PropValue{"title": {InvokerAnnotation: invoker}}},
	}}
	tree := &TemplateAST{RootNodes: []*TemplateNode{node}}

	tree.RewriteAnnotations(func(annotation *GoGeneratorAnnotation) *GoGeneratorAnnotation { return annotation })

	require.Same(t, invoker, node.GoAnnotations.PartialInfo.PassedProps["title"].InvokerAnnotation)
}

func TestRewriteAnnotations_NilTreeAndRewrite(t *testing.T) {
	var tree *TemplateAST
	tree.RewriteAnnotations(func(annotation *GoGeneratorAnnotation) *GoGeneratorAnnotation { return annotation })
	(&TemplateAST{RootNodes: []*TemplateNode{{}}}).RewriteAnnotations(nil)
}

func TestRewriteAnnotations_NodeFieldsHoldingAnnotationsAreKnown(t *testing.T) {
	handled := map[string]bool{
		"Key": true, "GoAnnotations": true, "Children": true, "directives": true, "extras": true,
	}
	for field := range reflect.TypeFor[TemplateNode]().Fields() {
		if canHoldAnnotation(field.Type, map[reflect.Type]bool{}) {
			require.True(t, handled[field.Name], "TemplateNode.%s can hold an annotation; RewriteAnnotations must visit it", field.Name)
		}
	}
	handledExtras := map[string]bool{
		"customEvents": true, "onEvents": true, "binds": true, "timelineDirectives": true,
		"richText": true, "dynamicAttributes": true, "directives": true,
	}
	for field := range reflect.TypeFor[templateNodeExtras]().Fields() {
		if canHoldAnnotation(field.Type, map[reflect.Type]bool{}) {
			require.True(t, handledExtras[field.Name], "TemplateNode extras field %s can hold an annotation; RewriteAnnotations must visit it", field.Name)
		}
	}
}

func canHoldAnnotation(fieldType reflect.Type, visiting map[reflect.Type]bool) bool {
	if fieldType == reflect.TypeFor[*GoGeneratorAnnotation]() || fieldType == reflect.TypeFor[Expression]() {
		return true
	}
	if visiting[fieldType] {
		return false
	}
	visiting[fieldType] = true
	switch fieldType.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return canHoldAnnotation(fieldType.Elem(), visiting)
	case reflect.Struct:
		for field := range fieldType.Fields() {
			if canHoldAnnotation(field.Type, visiting) {
				return true
			}
		}
	default:
	}
	return false
}
