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

package analysis

import (
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

// ifChainBuilder walks sibling lists and builds the template's IfChain table.
type ifChainBuilder struct {
	// chains maps each ChainID to its linked IfChain.
	chains map[uint32]*midend_dto.IfChain

	// nextFallbackID allocates synthetic chain IDs when analysing a template whose
	// conditional directives do not yet carry ChainIDs.
	nextFallbackID uint32
}

// walkSiblings groups conditional chains across one sibling slice and recurses into each
// node's children.
//
// Takes siblings ([]*ast_domain.TemplateNode) which is the sibling list.
// Takes depth (int) which is the current nesting depth.
//
// Returns error which is non-nil when depth exceeds ast_domain.MaxCloneDepth.
func (builder *ifChainBuilder) walkSiblings(siblings []*ast_domain.TemplateNode, depth int) error {
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("analysing conditional chains %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	var currentIf *ast_domain.TemplateNode
	var currentChain *midend_dto.IfChain

	for _, node := range siblings {
		if node == nil {
			continue
		}
		currentIf, currentChain = builder.advance(node, currentIf, currentChain)
		if len(node.Children) > 0 {
			if err := builder.walkSiblings(node.Children, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// advance updates the active conditional chain state for one sibling node.
//
// Takes node (*ast_domain.TemplateNode) which is the current sibling.
// Takes currentIf (*ast_domain.TemplateNode) which is the active p-if root.
// Takes currentChain (*midend_dto.IfChain) which is the active chain record.
//
// Returns *ast_domain.TemplateNode which is the updated active p-if root.
// Returns *midend_dto.IfChain which is the updated active chain record.
func (builder *ifChainBuilder) advance(
	node *ast_domain.TemplateNode,
	currentIf *ast_domain.TemplateNode,
	currentChain *midend_dto.IfChain,
) (*ast_domain.TemplateNode, *midend_dto.IfChain) {
	if ifDir := node.GetDirective(ast_domain.DirectiveIf); ifDir != nil {
		chainID := builder.allocateID(ifDir.ChainID)
		chain := &midend_dto.IfChain{
			Branches: []midend_dto.IfBranch{
				{
					Condition:     ifDir.Expression,
					Node:          node,
					DirectiveType: ast_domain.DirectiveIf,
				},
			},
			ChainID: chainID,
			HasElse: false,
		}
		builder.chains[chainID] = chain
		return node, chain
	}
	if elseIfDir := node.GetDirective(ast_domain.DirectiveElseIf); elseIfDir != nil {
		if currentIf != nil && currentChain != nil && !currentChain.HasElse && BranchMatchesChain(currentIf, elseIfDir) {
			currentChain.Branches = append(currentChain.Branches, midend_dto.IfBranch{
				Condition:     elseIfDir.Expression,
				Node:          node,
				DirectiveType: ast_domain.DirectiveElseIf,
			})
			return currentIf, currentChain
		}
		return nil, nil
	}
	if elseDir := node.GetDirective(ast_domain.DirectiveElse); elseDir != nil {
		if currentIf != nil && currentChain != nil && !currentChain.HasElse && BranchMatchesChain(currentIf, elseDir) {
			currentChain.Branches = append(currentChain.Branches, midend_dto.IfBranch{
				Condition:     nil,
				Node:          node,
				DirectiveType: ast_domain.DirectiveElse,
			})
			currentChain.HasElse = true
		}
		return nil, nil
	}
	if IsIfChainTrivia(node) {
		return currentIf, currentChain
	}
	return nil, nil
}

// allocateID returns an existing unused non-zero chain ID or allocates the next unused
// synthetic ID.
//
// Takes existing (uint32) which is the directive's current ChainID.
//
// Returns uint32 which is a unique non-zero chain identifier.
func (builder *ifChainBuilder) allocateID(existing uint32) uint32 {
	if existing != 0 {
		if _, exists := builder.chains[existing]; !exists {
			if existing >= builder.nextFallbackID {
				builder.nextFallbackID = existing + 1
			}
			return existing
		}
	}
	for {
		candidate := builder.nextFallbackID
		builder.nextFallbackID++
		if _, exists := builder.chains[candidate]; !exists {
			return candidate
		}
	}
}

// BuildIfChains discovers every p-if, p-else-if and p-else chain in template, using
// Directive.ChainID first and falling back safely to ChainKey and Key.
//
// Takes template (*ast_domain.TemplateAST) which is the template to analyse.
//
// Returns map[uint32]*midend_dto.IfChain which is keyed by ChainID, or nil when no
// conditional chains exist.
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func BuildIfChains(template *ast_domain.TemplateAST) (map[uint32]*midend_dto.IfChain, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return nil, nil
	}
	builder := &ifChainBuilder{
		chains:         make(map[uint32]*midend_dto.IfChain),
		nextFallbackID: 1,
	}
	if err := builder.walkSiblings(template.RootNodes, 0); err != nil {
		return nil, err
	}
	if len(builder.chains) == 0 {
		return nil, nil
	}
	return builder.chains, nil
}

// BranchMatchesChain reports whether a p-else-if or p-else directive belongs to
// startNode's p-if chain. It checks non-zero ChainID first, then falls back to matching
// ChainKey against startNode.Key, or treats adjacent unkeyed branches without ChainKey as
// linked.
//
// Takes startNode (*ast_domain.TemplateNode) which is the active p-if node.
// Takes branchDir (*ast_domain.Directive) which is the p-else-if or p-else directive.
//
// Returns bool which is true when branchDir belongs to startNode's chain.
func BranchMatchesChain(startNode *ast_domain.TemplateNode, branchDir *ast_domain.Directive) bool {
	if startNode == nil || branchDir == nil {
		return false
	}
	ifDir := startNode.GetDirective(ast_domain.DirectiveIf)
	if ifDir == nil {
		return false
	}
	if ifDir.ChainID != 0 && branchDir.ChainID != 0 {
		return branchDir.ChainID == ifDir.ChainID
	}
	if branchDir.ChainKey != nil {
		return startNode.Key != nil && branchDir.ChainKey.String() == startNode.Key.String()
	}
	return startNode.Key == nil && ifDir.ChainID == 0 && branchDir.ChainID == 0
}

// IsIfChainTrivia reports whether a sibling node may appear between branches of a
// conditional chain without breaking it.
//
// Takes node (*ast_domain.TemplateNode) which is the sibling node to test.
//
// Returns bool which is true for comments and whitespace-only text nodes.
func IsIfChainTrivia(node *ast_domain.TemplateNode) bool {
	return node != nil && (node.NodeType == ast_domain.NodeComment || node.IsWhitespaceOnlyText())
}
