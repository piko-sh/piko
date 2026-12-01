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
	goast "go/ast"
	"maps"
	"slices"
)

// bodyPackageUses lists, sorted, the import aliases a script's function bodies use, using
// the same selector walk the virtualiser uses to decide which imports survive.
//
// Takes file (*goast.File) which is the script.
//
// Returns []string which holds the aliases used inside function bodies.
func bodyPackageUses(file *goast.File) []string {
	aliases := make(map[string]struct{}, len(file.Imports))
	for _, spec := range file.Imports {
		aliases[getAliasFromSpec(spec)] = struct{}{}
	}
	used := make(map[string]struct{})
	for _, declaration := range file.Decls {
		if function, ok := declaration.(*goast.FuncDecl); ok && function.Body != nil {
			recordAliasUses(function.Body, aliases, used)
		}
	}
	return slices.Sorted(maps.Keys(used))
}

// recordAliasUses records every import alias a function body selects through.
//
// Takes body (*goast.BlockStmt) which is the function body.
// Takes aliases (map[string]struct{}) which holds the file's import aliases.
// Takes used (map[string]struct{}) which receives the aliases found.
func recordAliasUses(body *goast.BlockStmt, aliases, used map[string]struct{}) {
	for node := range goast.Preorder(body) {
		selector, isSelector := node.(*goast.SelectorExpr)
		if !isSelector {
			continue
		}
		if identifier, isIdent := selector.X.(*goast.Ident); isIdent {
			if _, isAlias := aliases[identifier.Name]; isAlias {
				used[identifier.Name] = struct{}{}
			}
		}
	}
}
