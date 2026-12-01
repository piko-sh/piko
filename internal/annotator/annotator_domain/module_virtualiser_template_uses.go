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
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// walkTemplateModuleUses visits template expressions rooted at an identifier.
//
// Each visit identifies the member accessed and whether the expression calls it.
//
// Takes template (*ast_domain.TemplateAST) which supplies the template to walk, or is nil
// for no visits.
// Takes visit (func(root *ast_domain.Identifier, member string, isCall bool)) which
// receives each identifier, member name and call flag.
func walkTemplateModuleUses(template *ast_domain.TemplateAST, visit func(root *ast_domain.Identifier, member string, isCall bool)) {
	if template == nil {
		return
	}
	template.Walk(func(node *ast_domain.TemplateNode) bool {
		walkModuleNodeExpressions(node, func(expression ast_domain.Expression) {
			if root, member, isCall := getModuleRootAndMemberWithCallInfo(expression); root != nil {
				visit(root, member, isCall)
			}
		})
		return true
	})
}

// templateImportAliases lists, sorted, the script import aliases (Go and Piko) a
// component's template references.
//
// Takes component (*annotator_dto.ParsedComponent) which holds the template and script.
//
// Returns []string which holds the referenced aliases.
func templateImportAliases(component *annotator_dto.ParsedComponent) []string {
	known := make(map[string]struct{})
	if component.Script != nil && component.Script.AST != nil {
		for _, spec := range component.Script.AST.Imports {
			known[getAliasFromSpec(spec)] = struct{}{}
		}
	}
	for _, pikoImport := range component.PikoImports {
		known[pikoImport.Alias] = struct{}{}
	}

	used := make(map[string]struct{})
	walkTemplateModuleUses(component.Template, func(root *ast_domain.Identifier, _ string, _ bool) {
		if _, ok := known[root.Name]; ok {
			used[root.Name] = struct{}{}
		}
	})

	return slices.Sorted(maps.Keys(used))
}
