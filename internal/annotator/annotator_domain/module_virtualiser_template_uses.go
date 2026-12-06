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

// componentTemplateModuleUses visits the template expressions of a component rooted at an
// identifier, from its template or, when the template was released, from the uses
// recorded when it was released.
//
// Takes component (*annotator_dto.ParsedComponent) which is the component, or nil for no
// visits.
// Takes visit (func(root, member string, isCall bool)) which receives each root name,
// member name and call flag. A released template visits each root and member once with
// isCall true when any use called it, which every reader folds the same way.
func componentTemplateModuleUses(component *annotator_dto.ParsedComponent, visit func(root, member string, isCall bool)) {
	if component == nil {
		return
	}
	if component.ReleasedTemplate != nil {
		for _, use := range component.ReleasedTemplate.ModuleUses {
			visit(use.Root, use.Member, use.IsCall)
		}
		return
	}
	walkTemplateModuleUses(component.Template, func(root *ast_domain.Identifier, member string, isCall bool) {
		visit(root.Name, member, isCall)
	})
}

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
	componentTemplateModuleUses(component, func(root, _ string, _ bool) {
		if _, ok := known[root]; ok {
			used[root] = struct{}{}
		}
	})

	return slices.Sorted(maps.Keys(used))
}

// templateUseDecls lists a template's Go import references in sorted order.
//
// Each alias contributes its alphabetically first non-call member in the form
// alias.member. These references affect the generated virtual file and its introspection
// digest.
//
// Takes component (*annotator_dto.ParsedComponent) which holds the template and script.
//
// Returns []string which holds the declarations the template implies.
func templateUseDecls(component *annotator_dto.ParsedComponent) []string {
	if component.Script == nil || component.Script.AST == nil {
		return nil
	}
	goAliases := make(map[string]struct{}, len(component.Script.AST.Imports))
	for _, spec := range component.Script.AST.Imports {
		goAliases[getAliasFromSpec(spec)] = struct{}{}
	}

	uses := make(map[string]map[string]templateMemberInfo)
	componentTemplateModuleUses(component, func(root, member string, isCall bool) {
		if _, ok := goAliases[root]; ok {
			recordTemplateUse(uses, root, member, isCall)
		}
	})

	decls := make([]string, 0, len(uses))
	for alias, members := range uses {
		if member := firstNonCallMember(members); member != "" {
			decls = append(decls, alias+"."+member)
		}
	}
	slices.Sort(decls)
	return decls
}

// firstNonCallMember returns the alphabetically first member used without a call.
//
// Takes members (map[string]templateMemberInfo) which records how each member is used.
//
// Returns string which is the member, or empty when every member is called.
func firstNonCallMember(members map[string]templateMemberInfo) string {
	var chosen string
	for member, info := range members {
		if !info.isCall && (chosen == "" || member < chosen) {
			chosen = member
		}
	}
	return chosen
}
