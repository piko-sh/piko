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
	"iter"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// maxScopeReplayDepth is the deepest node a scope is computed for. The semantic analysis
	// walk stops at the same depth.
	maxScopeReplayDepth = 10000
)

// scopeReplay computes editor scopes from an annotated tree and its recorded frames,
// applying the context rules the semantic analysis applied.
type scopeReplay struct {
	// frames holds the symbols of each package context of the tree.
	frames *annotator_dto.EditorScopeFrames

	// contextManager decides context switches. It resolves no types.
	contextManager *ContextManager
}

// scopeReplayState is the scope in force below a node.
type scopeReplayState struct {
	// analysis is the context the node's children start from.
	analysis *AnalysisContext

	// invocation is the active partial invocation, or nil.
	invocation *ast_domain.PartialInvocationInfo

	// ancestors indexes the ancestor partial invocations by partial hash.
	ancestors map[string]*ast_domain.PartialInvocationInfo

	// depth is the depth of the children in the tree.
	depth int
}

// scope returns the editor scope a state describes.
//
// Returns *annotator_dto.EditorScope which shares the state's symbol table.
func (s scopeReplayState) scope() *annotator_dto.EditorScope {
	return &annotator_dto.EditorScope{
		Symbols:                  s.analysis.Symbols,
		CurrentGoFullPackagePath: s.analysis.CurrentGoFullPackagePath,
		CurrentGoSourcePath:      s.analysis.CurrentGoSourcePath,
	}
}

// rootState creates a child scope for the root nodes so a request cannot modify the
// component's shared frame.
//
// Returns scopeReplayState which is the root state.
func (r *scopeReplay) rootState() scopeReplayState {
	root := r.frames.Root()
	analysis := NewRootAnalysisContext(nil, root.CurrentGoFullPackagePath, "", root.CurrentGoSourcePath, "")
	analysis.Symbols = NewSymbolTable(root.Symbols)
	return scopeReplayState{analysis: analysis, invocation: nil, ancestors: nil, depth: 0}
}

// enter computes the state below a node from the state above it, as the semantic
// analysis's Enter does. The node's own scope is that state's scope.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes state (scopeReplayState) which is the scope in force above the node.
//
// Returns scopeReplayState which is the state for the node and its children.
// Returns bool which is false when the node enters a context with no recorded frame.
func (r *scopeReplay) enter(node *ast_domain.TemplateNode, state scopeReplayState) (scopeReplayState, bool) {
	analysis, active, ok := r.nodeContext(node, state.analysis, authoringInvocation(node, state.invocation, state.ancestors))
	if !ok {
		return state, false
	}
	return scopeReplayState{
		analysis:   loopScopeFromTree(node, analysis),
		invocation: active,
		ancestors:  withPartialInvocation(state.ancestors, active),
		depth:      state.depth + 1,
	}, true
}

// nodeContext selects a node's context as DetermineNodeContext does, taking the symbols
// of a context switched to from the recorded frames.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes parent (*AnalysisContext) which is the context above the node.
// Takes invocation (*ast_domain.PartialInvocationInfo) which is the invocation whose
// props and state the node uses, or nil.
//
// Returns *AnalysisContext which is the node's context.
// Returns *ast_domain.PartialInvocationInfo which is the active invocation below it.
// Returns bool which is false when the context switched to has no recorded frame.
func (r *scopeReplay) nodeContext(
	node *ast_domain.TemplateNode,
	parent *AnalysisContext,
	invocation *ast_domain.PartialInvocationInfo,
) (*AnalysisContext, *ast_domain.PartialInvocationInfo, bool) {
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		invocation = node.GoAnnotations.PartialInfo
	}
	switchedVirtualComp := r.contextManager.switchTarget(node, parent)
	if switchedVirtualComp == nil {
		return parent, invocation, true
	}
	frameKey, entersActivePartial := switchedFrame(switchedVirtualComp, invocation)
	frame, ok := r.frames.Frame(frameKey)
	if !ok {
		return nil, nil, false
	}
	switched := r.contextManager.createSwitchedContext(parent, switchedVirtualComp, *node.GoAnnotations.OriginalSourcePath)
	switched.Symbols.ShareCurrentScopeOf(frame.Symbols)
	if !entersActivePartial {
		invocation = nil
	}
	return switched, invocation, true
}

// yieldSubtree yields a node and its descendants with their scopes. A subtree whose
// context has no recorded frame is skipped.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree's root.
// Takes state (scopeReplayState) which is the scope in force above it.
// Takes yield (func(*ast_domain.TemplateNode, *annotator_dto.EditorScope) bool) which
// receives each node and scope.
//
// Returns bool which is false when yield asked to stop.
func (r *scopeReplay) yieldSubtree(
	node *ast_domain.TemplateNode,
	state scopeReplayState,
	yield func(*ast_domain.TemplateNode, *annotator_dto.EditorScope) bool,
) bool {
	if node == nil || state.depth > maxScopeReplayDepth {
		return true
	}
	children, ok := r.enter(node, state)
	if !ok {
		return true
	}
	if !yield(node, children.scope()) {
		return false
	}
	for _, child := range node.Children {
		if !r.yieldSubtree(child, children, yield) {
			return false
		}
	}
	return true
}

// EditorScopeOf resolves the symbols visible at one node of an annotated component.
//
// Scope follows partial invocations, slotted content and p-for variables along the node's
// path. Nil guards introduce no symbols.
//
// Takes result (*annotator_dto.AnnotationResult) which is an editor annotation with its
// tree. It is only read.
// Takes target (*ast_domain.TemplateNode) which is a node of the result's tree.
//
// Returns *annotator_dto.EditorScope which is the node's scope.
// Returns bool which is false when the result records no scopes or the node is not in its
// tree.
func EditorScopeOf(result *annotator_dto.AnnotationResult, target *ast_domain.TemplateNode) (*annotator_dto.EditorScope, bool) {
	replay, ok := newScopeReplay(result)
	if !ok || target == nil {
		return nil, false
	}
	path := pathToNode(result.AnnotatedAST.RootNodes, target, 0)
	if path == nil {
		return nil, false
	}
	state := replay.rootState()
	for _, node := range path {
		if state, ok = replay.enter(node, state); !ok {
			return nil, false
		}
	}
	return state.scope(), true
}

// EditorScopesOf yields every node of an annotated component with its editor scope, in
// pre-order.
//
// Takes result (*annotator_dto.AnnotationResult) which is an editor annotation with its
// tree. It is only read.
//
// Returns iter.Seq2[*ast_domain.TemplateNode, *annotator_dto.EditorScope] which yields
// nothing when the result records no scopes.
func EditorScopesOf(result *annotator_dto.AnnotationResult) iter.Seq2[*ast_domain.TemplateNode, *annotator_dto.EditorScope] {
	return func(yield func(*ast_domain.TemplateNode, *annotator_dto.EditorScope) bool) {
		replay, ok := newScopeReplay(result)
		if !ok {
			return
		}
		root := replay.rootState()
		for _, node := range result.AnnotatedAST.RootNodes {
			if !replay.yieldSubtree(node, root, yield) {
				return
			}
		}
	}
}

// newScopeReplay prepares the replay of a result's scopes.
//
// Takes result (*annotator_dto.AnnotationResult) which is the annotation.
//
// Returns *scopeReplay which replays the result's scopes.
// Returns bool which is false when the result has no tree or records no scopes.
func newScopeReplay(result *annotator_dto.AnnotationResult) (*scopeReplay, bool) {
	if result == nil || result.AnnotatedAST == nil || result.EditorScopes == nil || result.EditorScopes.Root() == nil {
		return nil, false
	}
	virtualModule := result.VirtualModule
	if virtualModule == nil {
		virtualModule = &annotator_dto.VirtualModule{}
	}
	return &scopeReplay{frames: result.EditorScopes, contextManager: newContextManager(nil, virtualModule)}, true
}

// loopScopeFromTree opens a node's p-for loop scope as CreateForLoopContext does, taking
// the loop variables' types from the annotations the analysis left on them.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes parent (*AnalysisContext) which is the node's context.
//
// Returns *AnalysisContext which is the loop scope, or parent when the node opens none.
func loopScopeFromTree(node *ast_domain.TemplateNode, parent *AnalysisContext) *AnalysisContext {
	forExpr, _ := loopScopeOf(node)
	if forExpr == nil {
		return parent
	}
	loop := parent.ForChildScope()
	defineLoopVariableFromTree(loop, forExpr.ItemVariable)
	defineLoopVariableFromTree(loop, forExpr.IndexVariable)
	return loop
}

// defineLoopVariableFromTree defines one loop variable with its annotated type.
//
// Takes loop (*AnalysisContext) which is the loop scope.
// Takes variable (*ast_domain.Identifier) which is the variable, or nil.
func defineLoopVariableFromTree(loop *AnalysisContext, variable *ast_domain.Identifier) {
	if variable == nil {
		return
	}
	var typeInfo *ast_domain.ResolvedTypeInfo
	if variable.GoAnnotations != nil {
		typeInfo = variable.GoAnnotations.ResolvedType
	}
	loop.Symbols.Define(Symbol{
		TypeInfo:            typeInfo,
		Name:                variable.Name,
		CodeGenVarName:      variable.Name,
		SourceInvocationKey: "",
	})
}

// pathToNode returns the nodes from a root to the target, the target last.
//
// The path is made once, at its final length, when the target is found, and filled in as
// the search returns.
//
// Takes nodes ([]*ast_domain.TemplateNode) which are the nodes to search.
// Takes target (*ast_domain.TemplateNode) which is the node to find.
// Takes depth (int) which is the number of nodes on the path above nodes.
//
// Returns []*ast_domain.TemplateNode which is nil when the target is not found.
func pathToNode(nodes []*ast_domain.TemplateNode, target *ast_domain.TemplateNode, depth int) []*ast_domain.TemplateNode {
	if depth > maxScopeReplayDepth {
		return nil
	}
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if node == target {
			path := make([]*ast_domain.TemplateNode, depth+1)
			path[depth] = node
			return path
		}
		if path := pathToNode(node.Children, target, depth+1); path != nil {
			path[depth] = node
			return path
		}
	}
	return nil
}
