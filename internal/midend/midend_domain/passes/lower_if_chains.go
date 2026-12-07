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

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// ifChainLowerWalk assigns explicit non-zero ChainIDs across every p-if, p-else-if and
// p-else chain via copy-on-write.
type ifChainLowerWalk struct {
	// alloc supplies copy-on-write node and slice storage.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// usedIDs tracks chain IDs already assigned to earlier chains so duplicate IDs across
	// subtrees are disambiguated.
	usedIDs map[uint32]struct{}

	// rewrites counts conditional directives updated with a fresh ChainID.
	rewrites int

	// nextChainID supplies the next unused non-zero chain identifier.
	nextChainID uint32
}

// siblings walks one sibling slice, assigning ChainIDs to unlinked or colliding
// conditional chains via copy-on-write.
//
// Takes nodes ([]*ast_domain.TemplateNode) which is the sibling slice.
// Takes depth (int) which is the current nesting depth.
//
// Returns []*ast_domain.TemplateNode which holds a fresh slice when any sibling changed,
// or nil when all siblings are unchanged.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func (walk *ifChainLowerWalk) siblings(nodes []*ast_domain.TemplateNode, depth int) ([]*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("lowering conditional chains %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	var currentIf *ast_domain.TemplateNode
	var currentChainID uint32
	var rewritten []*ast_domain.TemplateNode

	for index, original := range nodes {
		if original == nil {
			continue
		}
		var targetType ast_domain.DirectiveType
		var assignedID uint32
		currentIf, currentChainID, targetType, assignedID = walk.advanceState(original, currentIf, currentChainID)

		updated, err := walk.rewriteNode(original, depth, targetType, assignedID)
		if err != nil {
			return nil, err
		}
		if updated != original && rewritten == nil {
			rewritten = walk.alloc.ChildSlice(len(nodes))
			copy(rewritten[:index], nodes[:index])
		}
		if rewritten != nil {
			rewritten[index] = updated
		}
	}
	return rewritten, nil
}

// advanceState updates active chain tracking for one sibling and reports whether its
// conditional directive needs a ChainID update.
//
// Takes node (*ast_domain.TemplateNode) which is the current sibling.
// Takes currentIf (*ast_domain.TemplateNode) which is the active p-if node.
// Takes currentChainID (uint32) which is the active chain identifier.
//
// Returns *ast_domain.TemplateNode which holds the updated active p-if node.
// Returns uint32 which holds the updated active chain identifier.
// Returns ast_domain.DirectiveType which identifies the directive to update.
// Returns uint32 which holds the ChainID to write, or zero when no write is needed.
func (walk *ifChainLowerWalk) advanceState(
	node *ast_domain.TemplateNode,
	currentIf *ast_domain.TemplateNode,
	currentChainID uint32,
) (*ast_domain.TemplateNode, uint32, ast_domain.DirectiveType, uint32) {
	if ifDir := node.GetDirective(ast_domain.DirectiveIf); ifDir != nil {
		return walk.advanceIfBranch(node, ifDir)
	}
	if elseIfDir := node.GetDirective(ast_domain.DirectiveElseIf); elseIfDir != nil {
		return advanceContinuationBranch(currentIf, currentChainID, elseIfDir, ast_domain.DirectiveElseIf, false)
	}
	if elseDir := node.GetDirective(ast_domain.DirectiveElse); elseDir != nil {
		return advanceContinuationBranch(currentIf, currentChainID, elseDir, ast_domain.DirectiveElse, true)
	}
	if analysis.IsIfChainTrivia(node) {
		return currentIf, currentChainID, 0, 0
	}
	return nil, 0, 0, 0
}

// advanceIfBranch starts a new active conditional chain at node.
//
// Takes node (*ast_domain.TemplateNode) which carries p-if.
// Takes ifDir (*ast_domain.Directive) which is node's p-if directive.
//
// Returns *ast_domain.TemplateNode which is the active opening branch.
// Returns uint32 which identifies the active chain.
// Returns ast_domain.DirectiveType which identifies the directive to stamp.
// Returns uint32 which is the ID to stamp, or zero when no stamp is needed.
func (walk *ifChainLowerWalk) advanceIfBranch(
	node *ast_domain.TemplateNode,
	ifDir *ast_domain.Directive,
) (*ast_domain.TemplateNode, uint32, ast_domain.DirectiveType, uint32) {
	chainID, changed := walk.claimChainID(ifDir.ChainID)
	if changed {
		return node, chainID, ast_domain.DirectiveIf, chainID
	}
	return node, chainID, 0, 0
}

// claimChainID reserves existing when it is non-zero and unused, or allocates a fresh
// non-zero ChainID.
//
// Takes existing (uint32) which is the directive's current ChainID.
//
// Returns uint32 which holds the reserved chain ID.
// Returns bool which is true when a new ID was allocated.
func (walk *ifChainLowerWalk) claimChainID(existing uint32) (uint32, bool) {
	if existing != 0 {
		if _, taken := walk.usedIDs[existing]; !taken {
			walk.usedIDs[existing] = struct{}{}
			if existing >= walk.nextChainID {
				walk.nextChainID = existing + 1
			}
			return existing, false
		}
	}
	for {
		candidate := walk.nextChainID
		walk.nextChainID++
		if _, taken := walk.usedIDs[candidate]; !taken {
			walk.usedIDs[candidate] = struct{}{}
			return candidate, true
		}
	}
}

// rewriteNode recurses into node's children and copies node only when a child changed or
// its conditional directive needs assignedID.
//
// Takes node (*ast_domain.TemplateNode) which is the node to process.
// Takes depth (int) which is node's nesting depth.
// Takes targetType (ast_domain.DirectiveType) which is the directive to update.
// Takes assignedID (uint32) which is the ChainID to assign, or zero.
//
// Returns *ast_domain.TemplateNode which is original when unchanged, or a copy.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func (walk *ifChainLowerWalk) rewriteNode(
	node *ast_domain.TemplateNode,
	depth int,
	targetType ast_domain.DirectiveType,
	assignedID uint32,
) (*ast_domain.TemplateNode, error) {
	var fresh []*ast_domain.TemplateNode
	if len(node.Children) > 0 {
		var err error
		fresh, err = walk.siblings(node.Children, depth+1)
		if err != nil {
			return nil, err
		}
	}
	if fresh == nil && assignedID == 0 {
		return node, nil
	}
	copied := walk.alloc.Node(node)
	if fresh != nil {
		copied.Children = fresh
	}
	if assignedID != 0 {
		if existing := copied.GetDirective(targetType); existing != nil {
			directiveCopy := *existing
			directiveCopy.ChainID = assignedID
			copied.SetDirective(targetType, &directiveCopy)
			walk.rewrites++
			walk.recordRemark(node, assignedID)
		}
	}
	return copied, nil
}

// recordRemark emits an opt-in remark when a ChainID is assigned.
//
// Takes node (*ast_domain.TemplateNode) which is the rewritten branch node.
// Takes chainID (uint32) which is the assigned chain identifier.
func (walk *ifChainLowerWalk) recordRemark(node *ast_domain.TemplateNode, chainID uint32) {
	if !walk.remarks.Enabled() {
		return
	}
	addNodeRemark(
		walk.remarks,
		midend_dto.PassLowerIfChains,
		midend_dto.RemarkApplied,
		node,
		"assigned-chain-id",
		fmt.Sprintf("assigned ChainID %d on <%s>", chainID, node.TagName),
	)
}

// CountLowerIfChains bounds the copies lower-if-chains may allocate under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountLowerIfChains(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countLowerIfChainsRecursive(bounds, root, 0)
	return err
}

// LowerIfChains guarantees that every linked p-if, p-else-if and p-else branch carries a
// unique non-zero Directive.ChainID so downstream passes and emitters never depend on
// hydration keys.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises updated conditional branches.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func LowerIfChains(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &ifChainLowerWalk{
		alloc:       alloc,
		remarks:     remarks,
		usedIDs:     make(map[uint32]struct{}),
		rewrites:    0,
		nextChainID: 1,
	}
	rewrittenRoots, err := walk.siblings(template.RootNodes, 0)
	if err != nil {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	if rewrittenRoots != nil {
		copy(template.RootNodes, rewrittenRoots)
	}
	return PassOutcome{
		Rewrites: walk.rewrites,
		Refused:  0,
		Changed:  walk.rewrites > 0,
	}, nil
}

// advanceContinuationBranch links a p-else-if or p-else branch onto the active
// conditional chain when it matches currentIf.
//
// Takes currentIf (*ast_domain.TemplateNode) which is the active p-if node.
// Takes currentChainID (uint32) which is the active ChainID.
// Takes branchDir (*ast_domain.Directive) which is the continuation directive.
// Takes directiveType (ast_domain.DirectiveType) which is ElseIf or Else.
// Takes closesChain (bool) which is true for p-else.
//
// Returns *ast_domain.TemplateNode which is the next active opening branch.
// Returns uint32 which identifies the next active chain.
// Returns ast_domain.DirectiveType which identifies the directive to stamp.
// Returns uint32 which is the ID to stamp, or zero when no stamp is needed.
func advanceContinuationBranch(
	currentIf *ast_domain.TemplateNode,
	currentChainID uint32,
	branchDir *ast_domain.Directive,
	directiveType ast_domain.DirectiveType,
	closesChain bool,
) (*ast_domain.TemplateNode, uint32, ast_domain.DirectiveType, uint32) {
	if currentIf == nil || currentChainID == 0 || !analysis.BranchMatchesChain(currentIf, branchDir) {
		return nil, 0, 0, 0
	}
	nextIf, nextChainID := currentIf, currentChainID
	if closesChain {
		nextIf, nextChainID = nil, 0
	}
	if branchDir.ChainID != currentChainID {
		return nextIf, nextChainID, directiveType, currentChainID
	}
	return nextIf, nextChainID, 0, 0
}

// countLowerIfChainsRecursive bounds slab allocations needed to assign missing ChainIDs
// under node.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes node (*ast_domain.TemplateNode) which is the current subtree root.
// Takes depth (int) which is node's nesting depth.
//
// Returns bool which is true when any node in the subtree may be copied.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func countLowerIfChainsRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, depth int) (bool, error) {
	if node == nil {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting conditional chains %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	changed := false
	for _, child := range node.Children {
		childChanged, err := countLowerIfChainsRecursive(bounds, child, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if analysis.IsConditionalNode(node) {
		changed = true
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}
