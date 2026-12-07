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

package midend_dto

import (
	"piko.sh/piko/internal/ast/ast_domain"
)

// IfBranch is one node belonging to a linked p-if, p-else-if or p-else chain.
type IfBranch struct {
	// Condition is the branch guard expression, or nil for a p-else branch.
	Condition ast_domain.Expression

	// Node is the template node carrying the conditional directive.
	Node *ast_domain.TemplateNode

	// DirectiveType is DirectiveIf, DirectiveElseIf or DirectiveElse.
	DirectiveType ast_domain.DirectiveType
}

// IfChain groups a p-if node with its consecutive p-else-if and p-else siblings under one
// stable ChainID.
type IfChain struct {
	// Branches lists every branch of the chain in source order, starting with the
	// originating p-if node.
	Branches []IfBranch

	// ChainID uniquely identifies this conditional chain within the compiled template,
	// independent of p-key elision.
	ChainID uint32

	// HasElse reports whether the chain terminates with a p-else branch.
	HasElse bool
}

// TreeUnit is the compiled tree representation consumed by the literal Go tree emitter
// (Email, PDF, Cache-Policy and Oracle builds).
type TreeUnit struct {
	// Template holds the normalised, rewritten AST. Changed nodes and their ancestors are
	// copied; unchanged nodes are shared read-only with input.
	Template *ast_domain.TemplateAST

	// AttributePlans caches each element's precomputed materialised attribute plan so the
	// emitter does not re-plan attributes.
	AttributePlans map[*ast_domain.TemplateNode]*AttributePlan

	// IfChains maps each ChainID to its linked conditional branches.
	IfChains map[uint32]*IfChain
}
