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

const (
	// nodeDirectiveFieldCount is the number of single directive fields on a template node.
	nodeDirectiveFieldCount = 16
)

// AnnotationRewrite returns the annotation to keep in a slot that holds annotation.
//
// Takes annotation (*GoGeneratorAnnotation) which is the slot's non-nil annotation.
//
// Returns *GoGeneratorAnnotation which replaces it. Returning annotation keeps the slot
// unchanged.
type AnnotationRewrite func(annotation *GoGeneratorAnnotation) *GoGeneratorAnnotation

// RewriteAnnotations replaces annotations on nodes, directives, keys, attributes, text
// parts and expressions.
//
// Returning the original annotation leaves that slot untouched. Annotations in partial
// invocation details are preserved.
//
// Takes rewrite (AnnotationRewrite) which chooses each slot's annotation.
func (ast *TemplateAST) RewriteAnnotations(rewrite AnnotationRewrite) {
	if ast == nil || rewrite == nil {
		return
	}
	ast.Walk(func(node *TemplateNode) bool {
		rewriteNodeAnnotations(node, rewrite)
		return true
	})
}

// rewriteNodeAnnotations rewrites the annotation slots that belong to one node.
//
// Takes node (*TemplateNode) which holds the slots.
// Takes rewrite (AnnotationRewrite) which chooses each slot's annotation.
func rewriteNodeAnnotations(node *TemplateNode, rewrite AnnotationRewrite) {
	rewriteSlot(&node.GoAnnotations, rewrite)
	rewriteExpressionAnnotations(node.Key, rewrite, 0)
	for _, directive := range nodeDirectiveFields(node) {
		rewriteDirectiveAnnotations(directive, rewrite)
	}
	for index := range node.Directives() {
		rewriteDirectiveAnnotations(&node.Directives()[index], rewrite)
	}
	rewriteDirectiveListMap(node.OnEvents(), rewrite)
	rewriteDirectiveListMap(node.CustomEvents(), rewrite)
	for _, directive := range node.Binds() {
		rewriteDirectiveAnnotations(directive, rewrite)
	}
	for _, directive := range node.TimelineDirectives() {
		rewriteDirectiveAnnotations(directive, rewrite)
	}
	for index := range node.DynamicAttributes() {
		attribute := &node.DynamicAttributes()[index]
		rewriteSlot(&attribute.GoAnnotations, rewrite)
		rewriteExpressionAnnotations(attribute.Expression, rewrite, 0)
	}
	for index := range node.RichText() {
		part := &node.RichText()[index]
		rewriteSlot(&part.GoAnnotations, rewrite)
		rewriteExpressionAnnotations(part.Expression, rewrite, 0)
	}
}

// nodeDirectiveFields lists a node's single directive fields.
//
// Takes node (*TemplateNode) which holds the fields.
//
// Returns [nodeDirectiveFieldCount]*Directive which holds each field, nil where unset.
func nodeDirectiveFields(node *TemplateNode) [nodeDirectiveFieldCount]*Directive {
	return [nodeDirectiveFieldCount]*Directive{
		node.GetDirective(DirectiveIf), node.GetDirective(DirectiveElseIf), node.GetDirective(DirectiveElse),
		node.GetDirective(DirectiveFor), node.GetDirective(DirectiveShow), node.GetDirective(DirectiveModel),
		node.GetDirective(DirectiveRef), node.GetDirective(DirectiveMemo), node.GetDirective(DirectiveSlot),
		node.GetDirective(DirectiveClass), node.GetDirective(DirectiveStyle), node.GetDirective(DirectiveText),
		node.GetDirective(DirectiveHTML), node.GetDirective(DirectiveKey), node.GetDirective(DirectiveContext),
		node.GetDirective(DirectiveScaffold),
	}
}

// rewriteDirectiveListMap rewrites every directive of an event directive map.
//
// Takes directives (map[string][]Directive) which holds the directives.
// Takes rewrite (AnnotationRewrite) which chooses each slot's annotation.
func rewriteDirectiveListMap(directives map[string][]Directive, rewrite AnnotationRewrite) {
	for _, list := range directives {
		for index := range list {
			rewriteDirectiveAnnotations(&list[index], rewrite)
		}
	}
}

// rewriteDirectiveAnnotations rewrites a directive's annotation and its expressions.
//
// Takes directive (*Directive) which may be nil.
// Takes rewrite (AnnotationRewrite) which chooses each slot's annotation.
func rewriteDirectiveAnnotations(directive *Directive, rewrite AnnotationRewrite) {
	if directive == nil {
		return
	}
	rewriteSlot(&directive.GoAnnotations, rewrite)
	rewriteExpressionAnnotations(directive.Expression, rewrite, 0)
	rewriteExpressionAnnotations(directive.ChainKey, rewrite, 0)
}

// rewriteSlot replaces one slot's annotation when rewrite returns a different one.
//
// Takes slot (**GoGeneratorAnnotation) which is the slot.
// Takes rewrite (AnnotationRewrite) which chooses the annotation.
func rewriteSlot(slot **GoGeneratorAnnotation, rewrite AnnotationRewrite) {
	current := *slot
	if current == nil {
		return
	}
	if replacement := rewrite(current); replacement != current && replacement != nil {
		*slot = replacement
	}
}

// rewriteExpressionAnnotations rewrites the annotation of an expression and of every
// expression below it, loop variables included, stopping below maxWalkDepth.
//
// Takes expression (Expression) which may be nil.
// Takes rewrite (AnnotationRewrite) which chooses each slot's annotation.
// Takes depth (int) which is the expression's depth below the slot it hangs from.
func rewriteExpressionAnnotations(expression Expression, rewrite AnnotationRewrite, depth int) {
	if isNilExpression(expression) || depth > maxWalkDepth {
		return
	}
	if current := expression.GetGoAnnotation(); current != nil {
		if replacement := rewrite(current); replacement != current && replacement != nil {
			expression.SetGoAnnotation(replacement)
		}
	}
	forEachChildExpression(expression, func(child Expression, _ bool) {
		rewriteExpressionAnnotations(child, rewrite, depth+1)
	})
}

// isNilExpression reports whether an expression is nil or holds a nil pointer.
//
// Takes expression (Expression) which is checked.
//
// Returns bool which is true when there is no expression to visit.
func isNilExpression(expression Expression) bool {
	return expression == nil || isNil(expression)
}
