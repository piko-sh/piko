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
	"context"
	goast "go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// templateNodeTypeName is the type name for template nodes in generated code.
	templateNodeTypeName = "TemplateNode"

	// initialStatementCapacity is the pre-allocation size for statement slices (typically:
	// init, NodeType, and optional content).
	initialStatementCapacity = 3

	// prerenderedCacheKeySuffix separates the prerendered form of a subtree from its hoisted
	// form.
	prerenderedCacheKeySuffix = ":prerendered"
)

// staticEmitter creates static code declarations and init functions. It stores a mapping
// of node hashes to variable names.
type staticEmitter struct {
	// emitter provides variable naming and source mapping helpers.
	emitter *emitter

	// staticNodeCache maps node hashes to their root variable names.
	staticNodeCache map[string]string

	// staticAttrCache maps attribute content hashes to variable names. This avoids
	// duplicating attribute sets across nodes.
	staticAttrCache map[string]string

	// allStaticVarDecls maps variable names to their ValueSpec for the var block.
	allStaticVarDecls map[string]*goast.ValueSpec

	// staticAttrVarDecls maps variable names to their ValueSpec for attribute slices.
	staticAttrVarDecls map[string]*goast.ValueSpec

	// initFunctionStatements holds the statements to add to the init() function.
	initFunctionStatements []goast.Stmt
}

// registerStaticNode registers a hoisted node once per subtree and scope, and returns the
// identifier of the package variable that holds it.
//
// A node the optimisation stage prerendered carries its bytes and becomes a stub that
// writes them. Any other node is built in the init function. The two forms of one subtree
// never share a variable.
//
// Takes node (*ast_domain.TemplateNode) which is the hoisted node.
// Takes partialScopeID (string) which is the scope chain its parent hands it.
//
// Returns *goast.Ident which is the identifier for the registered static node.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from building the node.
func (se *staticEmitter) registerStaticNode(ctx context.Context, node *ast_domain.TemplateNode, partialScopeID string) (*goast.Ident, []*ast_domain.Diagnostic) {
	nodeHash := staticNodeCacheKey(node, partialScopeID)
	if node.PrerenderedHTML != nil {
		nodeHash += prerenderedCacheKeySuffix
	}
	if existingVarName, ok := se.staticNodeCache[nodeHash]; ok {
		return cachedIdent(existingVarName), nil
	}

	rootVarName := se.emitter.nextStaticVarName()
	se.staticNodeCache[nodeHash] = rootVarName

	if node.PrerenderedHTML != nil {
		se.initFunctionStatements = append(se.initFunctionStatements, se.buildPrerenderedNodeStatements(node, rootVarName)...)
		return cachedIdent(rootVarName), nil
	}

	statements, diagnostics := se.buildStaticNodeRecursive(ctx, node, rootVarName, partialScopeID)
	se.initFunctionStatements = append(se.initFunctionStatements, statements...)
	return cachedIdent(rootVarName), diagnostics
}

// buildPrerenderedNodeStatements emits a template node containing only its type and
// prerendered bytes.
//
// Takes node (*ast_domain.TemplateNode) which is the prerendered node. It provides the
// bytes and the source mapping.
// Takes varName (string) which is the variable name for this node.
//
// Returns []goast.Stmt which contains the initialisation statements.
func (se *staticEmitter) buildPrerenderedNodeStatements(node *ast_domain.TemplateNode, varName string) []goast.Stmt {
	nodeVarIdent := cachedIdent(varName)

	se.allStaticVarDecls[varName] = &goast.ValueSpec{
		Comment: se.emitter.sourceMappingCommentGroup(node),
		Names:   []*goast.Ident{nodeVarIdent},
		Type:    &goast.StarExpr{X: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(templateNodeTypeName)}},
	}

	statements := make([]goast.Stmt, 0, initialStatementCapacity)

	initExpr := &goast.UnaryExpr{
		Op: token.AND,
		X:  &goast.CompositeLit{Type: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(templateNodeTypeName)}},
	}
	statements = append(statements,
		assignExpression(varName, initExpr),
		&goast.AssignStmt{
			Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("NodeType")}},
			Tok: token.ASSIGN,
			Rhs: []goast.Expr{&goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(node.NodeType.String())}},
		},
		&goast.AssignStmt{
			Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("IsHoisted")}},
			Tok: token.ASSIGN,
			Rhs: []goast.Expr{cachedIdent("true")},
		},
		&goast.AssignStmt{
			Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("PrerenderedHTML")}},
			Tok: token.ASSIGN,
			Rhs: []goast.Expr{byteLit(node.PrerenderedHTML)},
		})

	return statements
}

// buildStaticNodeRecursive generates Go statements for a static template node by
// delegating to specialised helpers for declaration, initialisation, and population of
// the node and its children.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to process.
// Takes varName (string) which is the variable name to use for this node.
// Takes partialScopeID (string) which is the scope chain the node's parent hands its
// children.
//
// Returns []goast.Stmt which contains the generated statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics encountered.
func (se *staticEmitter) buildStaticNodeRecursive(ctx context.Context, node *ast_domain.TemplateNode, varName string, partialScopeID string) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	var statements []goast.Stmt
	var allDiags []*ast_domain.Diagnostic
	nodeVarIdent := cachedIdent(varName)

	se.registerStaticVarDecl(node, varName, nodeVarIdent)

	statements = append(statements, se.createNodeInitialisation(varName))

	se.setBasicNodeProperties(node, nodeVarIdent, &statements)

	if se.isContainerNode(node) {
		plan := se.emitter.attributePlanOf(node, partialScopeID)
		attributeStatements, attributeDiagnostics := se.buildStaticAttributes(node, nodeVarIdent, &plan)
		statements = append(statements, attributeStatements...)
		allDiags = append(allDiags, attributeDiagnostics...)

		childStmts, childDiags := se.buildStaticChildren(ctx, node, nodeVarIdent, varName, se.emitter.childContextScopeID(node, plan.ScopeID))
		statements = append(statements, childStmts...)
		allDiags = append(allDiags, childDiags...)
	}

	return statements, allDiags
}

// registerStaticVarDecl creates and registers a variable declaration for a static node.
//
// Takes node (*ast_domain.TemplateNode) which provides the source mapping.
// Takes varName (string) which names the variable in the declaration map.
// Takes nodeVarIdent (*goast.Ident) which is the identifier for the variable.
func (se *staticEmitter) registerStaticVarDecl(node *ast_domain.TemplateNode, varName string, nodeVarIdent *goast.Ident) {
	se.allStaticVarDecls[varName] = &goast.ValueSpec{
		Comment: se.emitter.sourceMappingCommentGroup(node),
		Names:   []*goast.Ident{nodeVarIdent},
		Type:    &goast.StarExpr{X: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(templateNodeTypeName)}},
	}
}

// createNodeInitialisation creates the initialisation statement for a static node.
//
// Takes varName (string) which specifies the variable name for the node.
//
// Returns goast.Stmt which is the assignment statement that sets up the node.
func (*staticEmitter) createNodeInitialisation(varName string) goast.Stmt {
	initExpr := &goast.UnaryExpr{
		Op: token.AND,
		X:  &goast.CompositeLit{Type: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(templateNodeTypeName)}},
	}
	return assignExpression(varName, initExpr)
}

// setBasicNodeProperties sets the basic runtime properties on a node variable. These
// properties are NodeType, TagName, and TextContent.
//
// Takes node (*ast_domain.TemplateNode) which provides the source node data.
// Takes nodeVarIdent (*goast.Ident) which identifies the target variable.
// Takes statements (*[]goast.Stmt) which collects the generated assignment statements.
func (*staticEmitter) setBasicNodeProperties(node *ast_domain.TemplateNode, nodeVarIdent *goast.Ident, statements *[]goast.Stmt) {
	addStmt := func(leftHandSide string, rightHandSide goast.Expr) {
		*statements = append(*statements, &goast.AssignStmt{
			Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent(leftHandSide)}},
			Tok: token.ASSIGN,
			Rhs: []goast.Expr{rightHandSide},
		})
	}

	addStmt("NodeType", &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(node.NodeType.String())})
	addStmt("IsHoisted", cachedIdent("true"))
	if node.TagName != "" {
		addStmt("TagName", strLit(node.TagName))
	}
	if node.TextContent != "" {
		addStmt("TextContent", strLit(node.TextContent))
	}
}

// isContainerNode checks if a node can contain attributes and children.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true if the node is an element or fragment.
func (*staticEmitter) isContainerNode(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeElement || node.NodeType == ast_domain.NodeFragment
}

// buildStaticAttributes emits initialisers for a hoisted node's attributes. All slots
// must be static because every render shares the node.
//
// Takes node (*ast_domain.TemplateNode) which is the hoisted node.
// Takes nodeVarIdent (*goast.Ident) which identifies the Go variable for the node.
// Takes plan (*midend_dto.AttributePlan) which is the node's attribute plan.
//
// Returns []goast.Stmt which contains the attribute assignment statements.
// Returns []*ast_domain.Diagnostic which reports a slot that needs render-time work.
func (*staticEmitter) buildStaticAttributes(node *ast_domain.TemplateNode, nodeVarIdent *goast.Ident, plan *midend_dto.AttributePlan) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if slot, ok := plan.FirstRenderTimeSlot(); ok {
		return nil, []*ast_domain.Diagnostic{renderTimeSlotDiagnostic(node, slot)}
	}

	attrs := plan.StaticEntries()
	if len(attrs) == 0 {
		return nil, nil
	}

	statements := make([]goast.Stmt, 0, len(attrs)+1)

	statements = append(statements, &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("Attributes")}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{&goast.CallExpr{
			Fun:  cachedIdent(MakeFuncName),
			Args: []goast.Expr{&goast.ArrayType{Elt: cachedIdent(qualifiedHTMLAttributeType)}, intLit(0), intLit(len(attrs))},
		}},
	})

	attributeSlice := &goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("Attributes")}

	for _, attr := range attrs {
		statements = append(statements, appendToSlice(attributeSlice, createHTMLAttributeLiteral(attr.Name, attr.Value)))
	}

	return statements, nil
}

// renderTimeSlotDiagnostic reports a hoisted node whose attribute plan holds a slot that
// needs render-time work.
//
// Takes node (*ast_domain.TemplateNode) which is the hoisted node.
// Takes slot (midend_dto.AttributeSlot) which is the offending slot.
//
// Returns *ast_domain.Diagnostic which is the internal error.
func renderTimeSlotDiagnostic(node *ast_domain.TemplateNode, slot midend_dto.AttributeSlot) *ast_domain.Diagnostic {
	if slot.Source == midend_dto.AttributeSourceKey {
		return ast_domain.NewDiagnostic(ast_domain.Error, "Internal Emitter Error: a static node's key was not a StringLiteral", slot.Key.String(), node.Location, "")
	}
	return ast_domain.NewDiagnostic(ast_domain.Error, "Internal Emitter Error: a static node's "+slot.Name+" attribute needs render-time work", slot.Name, node.Location, "")
}

// buildStaticChildren creates code to build child nodes for a parent node.
//
// Only creates the Children slice when there are children. This saves 24 bytes per node
// by not creating empty slice headers.
//
// Takes node (*ast_domain.TemplateNode) which is the parent node whose children will be
// built.
// Takes nodeVarIdent (*goast.Ident) which is the identifier for the parent node variable
// in the generated code.
// Takes varName (string) which is the base name for child variable names.
// Takes partialScopeID (string) which is the scope chain the parent hands its children.
//
// Returns []goast.Stmt which contains the generated statements for building all child
// nodes.
// Returns []*ast_domain.Diagnostic which contains any problems found while building child
// nodes.
func (se *staticEmitter) buildStaticChildren(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	nodeVarIdent *goast.Ident,
	varName string,
	partialScopeID string,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if len(node.Children) == 0 {
		return nil, nil
	}

	estimatedCapacity := 1 + (len(node.Children) * 2)
	statements := make([]goast.Stmt, 0, estimatedCapacity)
	var diagnostics []*ast_domain.Diagnostic

	statements = append(statements, &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("Children")}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{&goast.CallExpr{
			Fun:  cachedIdent(MakeFuncName),
			Args: []goast.Expr{&goast.ArrayType{Elt: &goast.StarExpr{X: cachedIdent(qualifiedTemplateNodeType)}}, intLit(0), intLit(len(node.Children))},
		}},
	})

	childrenSliceExpr := &goast.SelectorExpr{X: nodeVarIdent, Sel: cachedIdent("Children")}
	for i, child := range node.Children {
		childVarName := varName + "_child_" + strconv.Itoa(i)
		childStmts, childDiags := se.buildStaticNodeRecursive(ctx, child, childVarName, partialScopeID)
		statements = append(statements, childStmts...)
		diagnostics = append(diagnostics, childDiags...)
		statements = append(statements, appendToSlice(childrenSliceExpr, cachedIdent(childVarName)))
	}

	return statements, diagnostics
}

// registerStaticAttributes registers a shared slice of static attributes. All renders
// that use the slice must treat it as read-only.
//
// Takes node (*ast_domain.TemplateNode) which provides the source mapping.
// Takes attrs ([]midend_dto.AttributeEntry) which are the plan's static entries in
// canonical order.
//
// Returns string which is the variable name for the static attribute slice, or empty when
// there are no entries.
func (se *staticEmitter) registerStaticAttributes(node *ast_domain.TemplateNode, attrs []midend_dto.AttributeEntry) string {
	if len(attrs) == 0 {
		return ""
	}

	hashKey := computeAttrHash(attrs)

	if existingVarName, ok := se.staticAttrCache[hashKey]; ok {
		return existingVarName
	}

	varName := se.emitter.nextStaticAttrVarName()
	se.staticAttrCache[hashKey] = varName

	se.staticAttrVarDecls[varName] = &goast.ValueSpec{
		Names:   []*goast.Ident{cachedIdent(varName)},
		Type:    &goast.ArrayType{Elt: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("HTMLAttribute")}},
		Comment: se.emitter.sourceMappingCommentGroup(node),
	}

	varIdent := cachedIdent(varName)

	elts := make([]goast.Expr, len(attrs))
	for i, attr := range attrs {
		elts[i] = createHTMLAttributeLiteral(attr.Name, attr.Value)
	}

	initStmt := &goast.AssignStmt{
		Lhs: []goast.Expr{varIdent},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{
			&goast.CompositeLit{
				Type: &goast.ArrayType{Elt: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("HTMLAttribute")}},
				Elts: elts,
			},
		},
	}
	se.initFunctionStatements = append(se.initFunctionStatements, initStmt)

	return varName
}

// buildDeclarations creates the top-level var block for all static nodes and static
// attribute slices. It sorts variable names to ensure consistent output.
//
// Returns goast.Decl which is the generated declaration block, or nil if there are no
// static variable declarations.
func (se *staticEmitter) buildDeclarations() goast.Decl {
	totalDecls := len(se.allStaticVarDecls) + len(se.staticAttrVarDecls)
	if totalDecls == 0 {
		return nil
	}

	sortedNames := make([]string, 0, totalDecls)
	for name := range se.allStaticVarDecls {
		sortedNames = append(sortedNames, name)
	}
	for name := range se.staticAttrVarDecls {
		sortedNames = append(sortedNames, name)
	}
	slices.Sort(sortedNames)

	specs := make([]goast.Spec, len(sortedNames))
	for i, name := range sortedNames {
		if spec, ok := se.allStaticVarDecls[name]; ok {
			specs[i] = spec
		} else {
			specs[i] = se.staticAttrVarDecls[name]
		}
	}

	return &goast.GenDecl{
		Tok:    token.VAR,
		Lparen: 1,
		Specs:  specs,
	}
}

// buildInitFunction creates the init function that holds all setup statements for the
// static nodes.
//
// Returns goast.Decl which is the init function declaration, or nil if there are no setup
// statements.
func (se *staticEmitter) buildInitFunction() goast.Decl {
	if len(se.initFunctionStatements) == 0 {
		return nil
	}

	return &goast.FuncDecl{
		Name: cachedIdent("init"),
		Type: &goast.FuncType{Params: &goast.FieldList{}},
		Body: &goast.BlockStmt{List: se.initFunctionStatements},
	}
}

// newStaticEmitter creates a new static emitter with empty caches.
//
// Takes emitter (*emitter) which provides the base emitter functions and the attribute
// planner.
//
// Returns *staticEmitter which is ready for use.
func newStaticEmitter(emitter *emitter) *staticEmitter {
	return &staticEmitter{
		emitter:                emitter,
		staticNodeCache:        make(map[string]string),
		staticAttrCache:        make(map[string]string),
		allStaticVarDecls:      make(map[string]*goast.ValueSpec),
		staticAttrVarDecls:     make(map[string]*goast.ValueSpec),
		initFunctionStatements: make([]goast.Stmt, 0),
	}
}

// byteLit creates a Go AST expression for a byte slice literal from bytes. Uses string
// literal conversion for readability: []byte("content").
//
// Takes b ([]byte) which provides the bytes to convert to a literal.
//
// Returns goast.Expr which is the byte slice literal expression.
func byteLit(b []byte) goast.Expr {
	return &goast.CallExpr{
		Fun:  &goast.ArrayType{Elt: cachedIdent(ByteTypeName)},
		Args: []goast.Expr{strLit(string(b))},
	}
}

// staticNodeCacheKey identifies a static subtree by its scope, Go representation without
// static attributes, and static attributes in preorder. Length prefixes keep adjacent
// attribute fields distinct.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes partialScopeID (string) which is the scope chain its parent hands it.
//
// Returns string which is the key.
func staticNodeCacheKey(node *ast_domain.TemplateNode, partialScopeID string) string {
	var builder strings.Builder
	builder.WriteString(ast_domain.SerialiseNodeStringWithoutAttributes(node))
	writeSubtreeAttributesKey(&builder, node)
	builder.WriteString(":")
	builder.WriteString(partialScopeID)
	return builder.String()
}

// writeSubtreeAttributesKey writes the attributes of a subtree's nodes in pre-order,
// bracketing each node so the key keeps the tree's shape.
//
// Takes builder (*strings.Builder) which receives the key.
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
func writeSubtreeAttributesKey(builder *strings.Builder, node *ast_domain.TemplateNode) {
	builder.WriteByte('[')
	for i := range node.Attributes {
		attribute := &node.Attributes[i]
		writeLengthPrefixed(builder, attribute.Name)
		writeLengthPrefixed(builder, attribute.Value)
		for _, position := range [...]int32{attribute.Location.Line, attribute.Location.Column, attribute.NameLocation.Line, attribute.NameLocation.Column} {
			builder.WriteString(strconv.FormatInt(int64(position), 10))
			builder.WriteByte(',')
		}
	}
	for _, child := range node.Children {
		writeSubtreeAttributesKey(builder, child)
	}
	builder.WriteByte(']')
}

// writeLengthPrefixed writes a value preceded by its length.
//
// Takes builder (*strings.Builder) which receives the value.
// Takes value (string) which is the value.
func writeLengthPrefixed(builder *strings.Builder, value string) {
	builder.WriteString(strconv.Itoa(len(value)))
	builder.WriteByte(':')
	builder.WriteString(value)
}

// computeAttrHash builds a unique key from a list of attributes.
//
// Takes attrs ([]midend_dto.AttributeEntry) which contains the attributes to turn into a
// key.
//
// Returns string which is a key for finding duplicate attribute sets.
func computeAttrHash(attrs []midend_dto.AttributeEntry) string {
	var builder strings.Builder
	for _, a := range attrs {
		builder.WriteString(a.Name)
		_ = builder.WriteByte(0)
		builder.WriteString(a.Value)
		_ = builder.WriteByte(0)
	}
	return builder.String()
}
