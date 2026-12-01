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

package lsp_domain

import (
	"cmp"
	"slices"

	protocol "github.com/politepixels/golang-language-server"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// fallbackScope is one analysis context a lookup without a cursor node can use.
type fallbackScope struct {
	// node is the template node the context belongs to.
	node *ast_domain.TemplateNode

	// analysis is the node's analysis context.
	analysis *annotator_dto.EditorScope

	// treeOrder breaks ties by the node's position in a preorder traversal.
	treeOrder int

	// ownComponent records that the node comes from the document's own component.
	ownComponent bool
}

// fallbackScopes finds scopes for lookups without a cursor node.
//
// The document's own component comes first. Ties are resolved by source position, package
// path and tree order. Each document snapshot caches its ordered scopes.
//
// Returns []fallbackScope which holds the contexts and must be treated as read-only.
func (d *document) fallbackScopes() []fallbackScope {
	d.fallbackScopesOnce.Do(func() {
		d.orderedFallbackScopes = orderFallbackScopes(d.annotation(), d.URI)
	})
	return d.orderedFallbackScopes
}

// ownPackageScope returns the analysis context used for lookups that have no cursor node.
//
// Returns *annotator_dto.EditorScope which is the first scope in the stable order, or nil
// when the document has none.
func (d *document) ownPackageScope() *annotator_dto.EditorScope {
	scopes := d.fallbackScopes()
	if len(scopes) == 0 {
		return nil
	}
	return scopes[0].analysis
}

// orderFallbackScopes lists an annotation's analysis contexts in fallback order.
//
// Takes annotation (*annotator_dto.AnnotationResult) which holds the tree and its scope
// frames, or nil.
// Takes uri (protocol.DocumentURI) which identifies the document's own component.
//
// Returns []fallbackScope which holds the contexts, or nil when there are none.
func orderFallbackScopes(annotation *annotator_dto.AnnotationResult, uri protocol.DocumentURI) []fallbackScope {
	var ownPath string
	if uri != "" {
		ownPath = uri.Filename()
	}
	var scopes []fallbackScope
	for node, analysis := range annotator_domain.EditorScopesOf(annotation) {
		scopes = append(scopes, fallbackScope{
			node:         node,
			analysis:     analysis,
			treeOrder:    len(scopes),
			ownComponent: nodeComesFrom(node, ownPath),
		})
	}
	slices.SortStableFunc(scopes, compareFallbackScopes)
	return scopes
}

// nodeComesFrom reports whether a template node was written in the given source file.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
// Takes sourcePath (string) which is the document's file path.
//
// Returns bool which is true when the node's original source path matches.
func nodeComesFrom(node *ast_domain.TemplateNode, sourcePath string) bool {
	annotations := node.GoAnnotations
	return sourcePath != "" && annotations != nil && annotations.OriginalSourcePath != nil && *annotations.OriginalSourcePath == sourcePath
}

// compareFallbackScopes orders scopes for a deterministic fallback lookup.
//
// Takes left (fallbackScope) which is the first scope.
// Takes right (fallbackScope) which is the second scope.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareFallbackScopes(left, right fallbackScope) int {
	if left.ownComponent != right.ownComponent {
		if left.ownComponent {
			return -1
		}
		return 1
	}
	return cmp.Or(
		cmp.Compare(left.node.Location.Line, right.node.Location.Line),
		cmp.Compare(left.node.Location.Column, right.node.Location.Column),
		cmp.Compare(left.analysis.CurrentGoFullPackagePath, right.analysis.CurrentGoFullPackagePath),
		cmp.Compare(left.analysis.CurrentGoSourcePath, right.analysis.CurrentGoSourcePath),
		cmp.Compare(left.treeOrder, right.treeOrder),
	)
}
