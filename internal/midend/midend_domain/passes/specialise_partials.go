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

package passes

import (
	"fmt"
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// maxSpecialiseExprDepth caps recursive rewriting depth inside expressions.
	maxSpecialiseExprDepth = 64

	// remarkCodePartialFieldSpecialised marks a partial state read replaced with a folded
	// constant or pass-through prop expression.
	remarkCodePartialFieldSpecialised = "partial-field-specialised"
)

// specialiseWalk holds mutable state for one PassSpecialisePartials traversal.
type specialiseWalk struct {
	// alloc supplies copy-on-write node and slice storage.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// byDataVar indexes invocation specialisations by generated Go state variable name
	// (<partialHashedName>Data_<invocationKey>).
	byDataVar map[string]*invocationSpecialisation

	// activeInvocations tracks nesting depth of enclosing partial invocations.
	activeInvocations map[string]int

	// shadowedByInvocation tracks loop variable names introduced inside each active partial
	// invocation that would shadow caller pass-through identifiers.
	shadowedByInvocation map[string]map[string]int

	// rewrites counts individual partial field reads specialised during the walk.
	rewrites int
}

var (
	// specialisableDirectiveKinds lists single-instance directives whose expressions may
	// safely receive folded partial state constants or pass-through props.
	specialisableDirectiveKinds = [...]ast_domain.DirectiveType{
		ast_domain.DirectiveIf,
		ast_domain.DirectiveElseIf,
		ast_domain.DirectiveText,
		ast_domain.DirectiveHTML,
		ast_domain.DirectiveClass,
		ast_domain.DirectiveStyle,
		ast_domain.DirectiveShow,
	}
)

// pushLoopShadow records loop variables declared inside any currently active partial
// invocation so caller pass-through variables with the same name are never substituted
// into a shadowed scope.
//
// Takes forExpr (*ast_domain.ForInExpression) which introduces loop variables.
//
// Returns func() which restores the previous shadow counts.
func (walk *specialiseWalk) pushLoopShadow(forExpr *ast_domain.ForInExpression) func() {
	if forExpr == nil || len(walk.activeInvocations) == 0 {
		return nil
	}
	names := collectForLoopVarNames(forExpr)
	if len(names) == 0 {
		return nil
	}
	affectedKeys := walk.incrementShadowCounts(names)
	if len(affectedKeys) == 0 {
		return nil
	}
	return func() {
		walk.decrementShadowCounts(affectedKeys, names)
	}
}

// incrementShadowCounts increments loop-shadow counts for names on every active
// invocation and returns the list of affected invocation keys.
//
// Takes names ([]string) which lists the loop variables entering or leaving scope.
//
// Returns []string which lists the invocation keys whose counts changed.
func (walk *specialiseWalk) incrementShadowCounts(names []string) []string {
	var affectedKeys []string
	for invocationKey, activeDepth := range walk.activeInvocations {
		if activeDepth <= 0 {
			continue
		}
		affectedKeys = append(affectedKeys, invocationKey)
		shadowMap := walk.shadowedByInvocation[invocationKey]
		if shadowMap == nil {
			shadowMap = make(map[string]int, len(names))
			walk.shadowedByInvocation[invocationKey] = shadowMap
		}
		for _, name := range names {
			shadowMap[name]++
		}
	}
	return affectedKeys
}

// decrementShadowCounts restores loop-shadow counts for names on affectedKeys.
//
// Takes affectedKeys ([]string) which lists the invocations whose counts must be
// restored.
// Takes names ([]string) which lists the loop variables entering or leaving scope.
func (walk *specialiseWalk) decrementShadowCounts(affectedKeys, names []string) {
	for _, invocationKey := range affectedKeys {
		shadowMap := walk.shadowedByInvocation[invocationKey]
		for _, name := range names {
			if shadowMap[name] <= 1 {
				delete(shadowMap, name)
			} else {
				shadowMap[name]--
			}
		}
	}
}

// pushActiveInvocation marks node's partial invocation key active while its subtree is
// walked and returns a cleanup callback, or nil when node is not a partial invocation
// node.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns func() which restores the previous invocation scope.
func (walk *specialiseWalk) pushActiveInvocation(node *ast_domain.TemplateNode) func() {
	if node == nil || node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return nil
	}
	invocationKey := node.GoAnnotations.PartialInfo.InvocationKey
	if invocationKey == "" {
		return nil
	}
	walk.activeInvocations[invocationKey]++
	return func() {
		if walk.activeInvocations[invocationKey] <= 1 {
			delete(walk.activeInvocations, invocationKey)
		} else {
			walk.activeInvocations[invocationKey]--
		}
	}
}

// isVarShadowed reports whether rootVar is shadowed by an inner loop inside
// invocationKey.
//
// Takes invocationKey (string) which identifies the partial invocation.
// Takes rootVar (string) which is the caller variable name to check.
//
// Returns bool which is true when rootVar is shadowed in the current scope.
func (walk *specialiseWalk) isVarShadowed(invocationKey, rootVar string) bool {
	if invocationKey == "" || rootVar == "" {
		return false
	}
	shadowMap := walk.shadowedByInvocation[invocationKey]
	return shadowMap != nil && shadowMap[rootVar] > 0
}

// rewriteNode walks node copy-on-write, replacing foldable partial state reads in dynamic
// attributes, directives, binds, rich text and children.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes depth (int) which is node's depth below the template root.
//
// Returns *ast_domain.TemplateNode which is node unchanged or a slab copy.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func (walk *specialiseWalk) rewriteNode(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("specialising partial reads %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if node.IsHoisted || node.TagName == analysis.ContentTagName {
		return node, nil
	}

	var copied *ast_domain.TemplateNode
	ensureCopy := func() *ast_domain.TemplateNode {
		if copied == nil {
			copied = walk.alloc.Node(node)
		}
		return copied
	}

	forExpr := walk.rewriteNodeForCollection(node, ensureCopy)
	if popShadow := walk.pushLoopShadow(forExpr); popShadow != nil {
		defer popShadow()
	}
	if popInvocation := walk.pushActiveInvocation(node); popInvocation != nil {
		defer popInvocation()
	}

	walk.rewriteNodeDynamicAttributes(node, ensureCopy)
	walk.rewriteNodeBinds(node, ensureCopy)
	walk.rewriteNodeDirectives(node, ensureCopy)
	walk.rewriteNodeRichText(node, ensureCopy)

	freshChildren, err := rewriteChildren(walk.alloc, node, depth, walk.rewriteNode)
	if err != nil {
		return nil, err
	}
	if freshChildren != nil {
		ensureCopy().Children = freshChildren
	}
	if copied == nil {
		return node, nil
	}
	return copied, nil
}

// rewriteNodeForCollection rewrites pass-through partial reads inside a p-for collection
// expression and returns the ForInExpression when present.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes ensureCopy (func() *ast_domain.TemplateNode) which returns a writable copy of the
// current node.
//
// Returns *ast_domain.ForInExpression which is the original loop expression, or nil when
// node has no for-in expression.
func (walk *specialiseWalk) rewriteNodeForCollection(
	node *ast_domain.TemplateNode,
	ensureCopy func() *ast_domain.TemplateNode,
) *ast_domain.ForInExpression {
	forDir := node.GetDirective(ast_domain.DirectiveFor)
	if forDir == nil {
		return nil
	}
	forExpr, ok := forDir.Expression.(*ast_domain.ForInExpression)
	if !ok {
		return nil
	}
	if rewrittenColl, changed := walk.rewriteExpr(forExpr.Collection, false, 0); changed {
		replacedFor := *forExpr
		replacedFor.Collection = rewrittenColl
		replacedDir := *forDir
		replacedDir.Expression = &replacedFor
		ensureCopy().SetDirective(ast_domain.DirectiveFor, &replacedDir)
		walk.recordApplied(node, "specialised partial field read in p-for collection")
	}
	return forExpr
}

// rewriteNodeDynamicAttributes rewrites expressions inside node's :attr dynamic
// attributes copy-on-write.
//
// Takes node (*ast_domain.TemplateNode) which is the original node.
// Takes ensureCopy (func() *ast_domain.TemplateNode) which lazily clones node.
func (walk *specialiseWalk) rewriteNodeDynamicAttributes(
	node *ast_domain.TemplateNode,
	ensureCopy func() *ast_domain.TemplateNode,
) {
	attrs := node.DynamicAttributes()
	if len(attrs) == 0 {
		return
	}
	var updated []ast_domain.DynamicAttribute
	for index := range attrs {
		rewritten, changed := walk.rewriteExpr(attrs[index].Expression, true, 0)
		if !changed {
			continue
		}
		if updated == nil {
			updated = slices.Clone(attrs)
		}
		updated[index].Expression = rewritten
		if isLiteralExpression(rewritten) {
			updated[index].GoAnnotations = literalAnnotationFrom(attrs[index].GoAnnotations)
		}
		if walk.remarks.Enabled() {
			walk.recordApplied(node, "specialised partial field read in dynamic attribute :"+attrs[index].Name)
		}
	}
	if updated != nil {
		ensureCopy().SetDynamicAttributes(updated)
	}
}

// rewriteNodeBinds rewrites expressions inside named p-bind:attr directives
// copy-on-write, skipping object spread p-bind="obj".
//
// Takes node (*ast_domain.TemplateNode) which is the original node.
// Takes ensureCopy (func() *ast_domain.TemplateNode) which lazily clones node.
func (walk *specialiseWalk) rewriteNodeBinds(
	node *ast_domain.TemplateNode,
	ensureCopy func() *ast_domain.TemplateNode,
) {
	binds := node.Binds()
	if len(binds) == 0 {
		return
	}
	var updated map[string]*ast_domain.Directive
	if walk.remarks.Enabled() {
		for _, attrName := range slices.Sorted(maps.Keys(binds)) {
			updated = walk.rewriteOneBind(node, binds, updated, attrName, binds[attrName])
		}
	} else {
		for attrName, directive := range binds {
			updated = walk.rewriteOneBind(node, binds, updated, attrName, directive)
		}
	}
	if updated != nil {
		ensureCopy().SetBinds(updated)
	}
}

// rewriteOneBind specialises a named binding without modifying the original directive.
//
// Takes node (*ast_domain.TemplateNode) which is the original node.
// Takes binds (map[string]*ast_domain.Directive) which holds all node binds.
// Takes updated (map[string]*ast_domain.Directive) which receives rewrites after the
// first change. A nil map is cloned from binds when a rewrite is needed.
// Takes attrName (string) which names the bound attribute.
// Takes directive (*ast_domain.Directive) which holds the bind expression.
//
// Returns map[string]*ast_domain.Directive which is updated with any rewrite.
func (walk *specialiseWalk) rewriteOneBind(
	node *ast_domain.TemplateNode,
	binds map[string]*ast_domain.Directive,
	updated map[string]*ast_domain.Directive,
	attrName string,
	directive *ast_domain.Directive,
) map[string]*ast_domain.Directive {
	if attrName == "" || directive == nil || directive.Expression == nil {
		return updated
	}
	rewritten, changed := walk.rewriteExpr(directive.Expression, true, 0)
	if !changed {
		return updated
	}
	if updated == nil {
		updated = maps.Clone(binds)
	}
	replaced := *directive
	replaced.Expression = rewritten
	if isLiteralExpression(rewritten) {
		replaced.GoAnnotations = literalAnnotationFrom(directive.GoAnnotations)
	}
	updated[attrName] = &replaced
	if walk.remarks.Enabled() {
		walk.recordApplied(node, "specialised partial field read in p-bind:"+attrName)
	}
	return updated
}

// rewriteNodeDirectives rewrites expressions inside safe single-instance directives
// (p-if, p-else-if, p-text, p-html, p-class, p-style, p-show).
//
// Takes node (*ast_domain.TemplateNode) which is the original node.
// Takes ensureCopy (func() *ast_domain.TemplateNode) which lazily clones node.
func (walk *specialiseWalk) rewriteNodeDirectives(
	node *ast_domain.TemplateNode,
	ensureCopy func() *ast_domain.TemplateNode,
) {
	for _, kind := range specialisableDirectiveKinds {
		directive := node.GetDirective(kind)
		if directive == nil || directive.Expression == nil {
			continue
		}
		rewritten, changed := walk.rewriteExpr(directive.Expression, true, 0)
		if !changed {
			continue
		}
		replaced := *directive
		replaced.Expression = rewritten
		if isLiteralExpression(rewritten) {
			replaced.GoAnnotations = literalAnnotationFrom(directive.GoAnnotations)
		}
		ensureCopy().SetDirective(kind, &replaced)
		walk.recordApplied(node, "specialised partial field read in directive")
	}
}

// rewriteNodeRichText rewrites expressions inside {{ ... }} interpolation parts
// copy-on-write.
//
// Takes node (*ast_domain.TemplateNode) which is the original node.
// Takes ensureCopy (func() *ast_domain.TemplateNode) which lazily clones node.
func (walk *specialiseWalk) rewriteNodeRichText(
	node *ast_domain.TemplateNode,
	ensureCopy func() *ast_domain.TemplateNode,
) {
	parts := node.RichText()
	if len(parts) == 0 {
		return
	}
	var updated []ast_domain.TextPart
	for index := range parts {
		if parts[index].IsLiteral || parts[index].Expression == nil {
			continue
		}
		rewritten, changed := walk.rewriteExpr(parts[index].Expression, true, 0)
		if !changed {
			continue
		}
		if updated == nil {
			updated = slices.Clone(parts)
		}
		updated[index].Expression = rewritten
		if isLiteralExpression(rewritten) {
			updated[index].GoAnnotations = literalAnnotationFrom(parts[index].GoAnnotations)
		}
		walk.recordApplied(node, "specialised partial field read in text interpolation")
	}
	if updated != nil {
		ensureCopy().SetRichText(updated)
	}
}

// recordApplied emits one RemarkApplied remark for PassSpecialisePartials.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes detail (string) which describes the rewrite.
func (walk *specialiseWalk) recordApplied(node *ast_domain.TemplateNode, detail string) {
	addNodeRemark(
		walk.remarks,
		midend_dto.PassSpecialisePartials,
		midend_dto.RemarkApplied,
		node,
		remarkCodePartialFieldSpecialised,
		detail,
	)
}

// rewriteExpr recursively rewrites partial state reads inside expression copy-on-write.
//
// Takes expression (ast_domain.Expression) which is the expression to rewrite.
// Takes allowConst (bool) which allows constant-literal substitution when true and
// restricts substitution to pass-through expressions when false (e.g. bases of member
// accesses).
// Takes depth (int) which bounds expression recursion depth.
//
// Returns ast_domain.Expression which holds the rewritten or original expression.
// Returns bool which is true when expression changed.
func (walk *specialiseWalk) rewriteExpr(
	expression ast_domain.Expression,
	allowConst bool,
	depth int,
) (ast_domain.Expression, bool) {
	if expression == nil || depth > maxSpecialiseExprDepth {
		return expression, false
	}

	switch typed := expression.(type) {
	case *ast_domain.MemberExpression:
		return walk.rewriteMemberExpr(typed, allowConst, depth)
	case *ast_domain.TernaryExpression:
		return walk.rewriteTernaryExpr(typed, depth)
	case *ast_domain.BinaryExpression:
		return walk.rewriteBinaryExpr(typed, depth)
	case *ast_domain.UnaryExpression:
		return walk.rewriteUnaryExpr(typed, depth)
	case *ast_domain.TemplateLiteral:
		return walk.rewriteTemplateLiteral(typed, depth)
	case *ast_domain.ObjectLiteral:
		return walk.rewriteObjectLiteral(typed, depth)
	case *ast_domain.ArrayLiteral:
		return walk.rewriteArrayLiteral(typed, depth)
	case *ast_domain.IndexExpression:
		return walk.rewriteIndexExpr(typed, depth)
	case *ast_domain.CallExpression:
		return walk.rewriteCallExpr(typed, depth)
	case *midend_dto.StaticMerge:
		rewritten, changed := walk.rewriteExpr(typed.Dynamic, true, depth+1)
		if !changed {
			return typed, false
		}
		copied := *typed
		copied.Dynamic = rewritten
		return &copied, true
	default:
		return expression, false
	}
}

// rewriteMemberExpr substitutes a direct partial state field read or recurses into
// member.Base for nested field chains such as state.Article.Title.
//
// Takes member (*ast_domain.MemberExpression) which is the member access.
// Takes allowConst (bool) which permits constant-literal replacement.
// Takes depth (int) which bounds expression recursion.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteMemberExpr(
	member *ast_domain.MemberExpression,
	allowConst bool,
	depth int,
) (ast_domain.Expression, bool) {
	if replaced, ok := walk.trySpecialiseMember(member, allowConst); ok {
		walk.rewrites++
		return replaced, true
	}

	rewrittenBase, baseChanged := walk.rewriteExpr(member.Base, false, depth+1)
	if !baseChanged {
		return member, false
	}
	copied := *member
	copied.Base = rewrittenBase
	return &copied, true
}

// trySpecialiseMember checks whether member reads a specialised partial state field and
// constructs the replacement literal or pass-through expression.
//
// Takes member (*ast_domain.MemberExpression) which is the member access.
// Takes allowConst (bool) which permits constant-literal replacement.
//
// Returns ast_domain.Expression which holds the replacement expression, or nil if the
// field cannot be specialised.
// Returns bool which reports whether the field was specialised.
func (walk *specialiseWalk) trySpecialiseMember(
	member *ast_domain.MemberExpression,
	allowConst bool,
) (ast_domain.Expression, bool) {
	if !isPlainMemberAccess(member) {
		return nil, false
	}
	baseIdent, ok := member.Base.(*ast_domain.Identifier)
	if !ok {
		return nil, false
	}
	propIdent, ok := member.Property.(*ast_domain.Identifier)
	if !ok {
		return nil, false
	}

	spec := walk.byDataVar[identVarName(baseIdent)]
	if spec == nil {
		return nil, false
	}

	field, ok := spec.fields[memberGoFieldName(member, propIdent)]
	if !ok {
		return nil, false
	}

	if field.isConst {
		if !allowConst || !isCompatibleConstType(member.GoAnnotations, field.constant) {
			return nil, false
		}
		return literalFromConst(field.constant, member)
	}

	if walk.isVarShadowed(spec.invocationKey, field.passThroughRootVar) {
		return nil, false
	}
	if !isCompatiblePassThroughType(member.GoAnnotations, field.passThroughType) {
		return nil, false
	}
	return field.passThrough.Clone(), true
}

// rewriteTernaryExpr rewrites Condition, Consequent and Alternate copy-on-write.
//
// Takes ternary (*ast_domain.TernaryExpression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteTernaryExpr(
	ternary *ast_domain.TernaryExpression,
	depth int,
) (ast_domain.Expression, bool) {
	cond, condChanged := walk.rewriteExpr(ternary.Condition, true, depth+1)
	cons, consChanged := walk.rewriteExpr(ternary.Consequent, true, depth+1)
	alt, altChanged := walk.rewriteExpr(ternary.Alternate, true, depth+1)
	if !condChanged && !consChanged && !altChanged {
		return ternary, false
	}
	copied := *ternary
	copied.Condition = cond
	copied.Consequent = cons
	copied.Alternate = alt
	return &copied, true
}

// rewriteBinaryExpr rewrites Left and Right copy-on-write.
//
// Takes binary (*ast_domain.BinaryExpression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteBinaryExpr(
	binary *ast_domain.BinaryExpression,
	depth int,
) (ast_domain.Expression, bool) {
	left, leftChanged := walk.rewriteExpr(binary.Left, true, depth+1)
	right, rightChanged := walk.rewriteExpr(binary.Right, true, depth+1)
	if !leftChanged && !rightChanged {
		return binary, false
	}
	copied := *binary
	copied.Left = left
	copied.Right = right
	return &copied, true
}

// rewriteUnaryExpr rewrites Right copy-on-write.
//
// Takes unary (*ast_domain.UnaryExpression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteUnaryExpr(
	unary *ast_domain.UnaryExpression,
	depth int,
) (ast_domain.Expression, bool) {
	right, rightChanged := walk.rewriteExpr(unary.Right, true, depth+1)
	if !rightChanged {
		return unary, false
	}
	copied := *unary
	copied.Right = right
	return &copied, true
}

// rewriteTemplateLiteral rewrites interpolation expressions inside Parts copy-on-write.
//
// Takes literal (*ast_domain.TemplateLiteral) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteTemplateLiteral(
	literal *ast_domain.TemplateLiteral,
	depth int,
) (ast_domain.Expression, bool) {
	var updated []ast_domain.TemplateLiteralPart
	for index := range literal.Parts {
		if literal.Parts[index].IsLiteral || literal.Parts[index].Expression == nil {
			continue
		}
		rewritten, changed := walk.rewriteExpr(literal.Parts[index].Expression, true, depth+1)
		if !changed {
			continue
		}
		if updated == nil {
			updated = slices.Clone(literal.Parts)
		}
		updated[index].Expression = rewritten
	}
	if updated == nil {
		return literal, false
	}
	copied := *literal
	copied.Parts = updated
	return &copied, true
}

// rewriteObjectLiteral rewrites map values inside Pairs copy-on-write.
//
// Takes object (*ast_domain.ObjectLiteral) which supplies the object literal to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteObjectLiteral(
	object *ast_domain.ObjectLiteral,
	depth int,
) (ast_domain.Expression, bool) {
	if len(object.Pairs) == 0 {
		return object, false
	}
	var updated map[string]ast_domain.Expression
	for key, value := range object.Pairs {
		rewritten, changed := walk.rewriteExpr(value, true, depth+1)
		if !changed {
			continue
		}
		if updated == nil {
			updated = maps.Clone(object.Pairs)
		}
		updated[key] = rewritten
	}
	if updated == nil {
		return object, false
	}
	copied := *object
	copied.Pairs = updated
	return &copied, true
}

// rewriteArrayLiteral rewrites elements copy-on-write.
//
// Takes array (*ast_domain.ArrayLiteral) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteArrayLiteral(
	array *ast_domain.ArrayLiteral,
	depth int,
) (ast_domain.Expression, bool) {
	var updated []ast_domain.Expression
	for index := range array.Elements {
		rewritten, changed := walk.rewriteExpr(array.Elements[index], true, depth+1)
		if !changed {
			continue
		}
		if updated == nil {
			updated = slices.Clone(array.Elements)
		}
		updated[index] = rewritten
	}
	if updated == nil {
		return array, false
	}
	copied := *array
	copied.Elements = updated
	return &copied, true
}

// rewriteIndexExpr rewrites Base (pass-through only), Index, and Indices copy-on-write.
//
// Takes indexExpr (*ast_domain.IndexExpression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteIndexExpr(
	indexExpr *ast_domain.IndexExpression,
	depth int,
) (ast_domain.Expression, bool) {
	base, baseChanged := walk.rewriteExpr(indexExpr.Base, false, depth+1)
	index, indexChanged := walk.rewriteExpr(indexExpr.Index, true, depth+1)
	var updatedIndices []ast_domain.Expression
	for position := range indexExpr.Indices {
		rewritten, changed := walk.rewriteExpr(indexExpr.Indices[position], true, depth+1)
		if !changed {
			continue
		}
		if updatedIndices == nil {
			updatedIndices = slices.Clone(indexExpr.Indices)
		}
		updatedIndices[position] = rewritten
	}
	if !baseChanged && !indexChanged && updatedIndices == nil {
		return indexExpr, false
	}
	copied := *indexExpr
	copied.Base = base
	copied.Index = index
	if updatedIndices != nil {
		copied.Indices = updatedIndices
	}
	return &copied, true
}

// rewriteCallExpr rewrites call arguments (and pass-through receiver bases) copy-on-write
// without replacing the callee with a constant literal.
//
// Takes call (*ast_domain.CallExpression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns ast_domain.Expression which is the rewritten expression or the original when
// unchanged.
// Returns bool which reports whether the expression changed.
func (walk *specialiseWalk) rewriteCallExpr(
	call *ast_domain.CallExpression,
	depth int,
) (ast_domain.Expression, bool) {
	callee, calleeChanged := walk.rewriteExpr(call.Callee, false, depth+1)
	var updatedArgs []ast_domain.Expression
	for index := range call.Args {
		rewritten, changed := walk.rewriteExpr(call.Args[index], true, depth+1)
		if !changed {
			continue
		}
		if updatedArgs == nil {
			updatedArgs = slices.Clone(call.Args)
		}
		updatedArgs[index] = rewritten
	}
	if !calleeChanged && updatedArgs == nil {
		return call, false
	}
	copied := *call
	copied.Callee = callee
	if updatedArgs != nil {
		copied.Args = updatedArgs
	}
	return &copied, true
}

// CountSpecialisePartials bounds copy-on-write slab allocations made by
// SpecialisePartials under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountSpecialisePartials(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countSpecialiseRecursive(bounds, root, 0)
	return err
}

// SpecialisePartials evaluates annotator-extracted PureRenderSummary expressions against
// compile-time constant props passed to side-effect-free partial invocations and rewrites
// matching partial state reads in template copy-on-write.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes invocations ([]*annotator_dto.PartialInvocation) which lists partial call sites.
// Takes components (map[string]*annotator_dto.VirtualComponent) which supplies
// PureRenderSummary and RenderPurity facts per component.
// Takes remarks (*midend_dto.RemarkSink) which collects optional compiler remarks.
//
// Returns PassOutcome which summarises rewritten partial field reads.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func SpecialisePartials(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	invocations []*annotator_dto.PartialInvocation,
	components map[string]*annotator_dto.VirtualComponent,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 || len(invocations) == 0 || len(components) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}

	byDataVar := buildInvocationSpecialisations(invocations, components)
	if len(byDataVar) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}

	walk := &specialiseWalk{
		alloc:                alloc,
		remarks:              remarks,
		byDataVar:            byDataVar,
		activeInvocations:    make(map[string]int),
		shadowedByInvocation: make(map[string]map[string]int),
		rewrites:             0,
	}

	for index, root := range template.RootNodes {
		rewritten, err := walk.rewriteNode(root, 0)
		if err != nil {
			return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
		}
		template.RootNodes[index] = rewritten
	}

	return PassOutcome{
		Rewrites: walk.rewrites,
		Refused:  0,
		Changed:  walk.rewrites > 0,
	}, nil
}

// countSpecialiseRecursive estimates node and child-slice slab bounds for
// SpecialisePartials under node.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes depth (int) which is node's depth below the template root.
//
// Returns bool which is true when node or any descendant may be copied.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func countSpecialiseRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, depth int) (bool, error) {
	if node == nil || node.TagName == analysis.ContentTagName {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting partial specialisation %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	changed := nodeHasSpecialisableExpressions(node)
	for _, child := range node.Children {
		childChanged, err := countSpecialiseRecursive(bounds, child, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}

// nodeHasSpecialisableExpressions reports whether node directly carries any expression
// slot inspected by SpecialisePartials.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when node carries dynamic attributes, binds, rich text or
// specialisable directives.
func nodeHasSpecialisableExpressions(node *ast_domain.TemplateNode) bool {
	if len(node.DynamicAttributes()) > 0 || len(node.Binds()) > 0 || len(node.RichText()) > 0 {
		return true
	}
	if node.GetDirective(ast_domain.DirectiveFor) != nil {
		return true
	}
	for _, kind := range specialisableDirectiveKinds {
		if directive := node.GetDirective(kind); directive != nil && directive.Expression != nil {
			return true
		}
	}
	return false
}

// collectForLoopVarNames extracts non-empty index and item variable names bound by
// forExpr.
//
// Takes forExpr (*ast_domain.ForInExpression) which contains the loop expression.
//
// Returns []string which lists the non-empty variable names bound by the loop.
func collectForLoopVarNames(forExpr *ast_domain.ForInExpression) []string {
	var names []string
	if forExpr.IndexVariable != nil && forExpr.IndexVariable.Name != "" {
		names = append(names, forExpr.IndexVariable.Name)
	}
	if forExpr.ItemVariable != nil && forExpr.ItemVariable.Name != "" {
		names = append(names, forExpr.ItemVariable.Name)
	}
	return names
}
