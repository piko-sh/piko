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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// maxPartialScopeDepth bounds recursion when classifying partial placement.
	maxPartialScopeDepth = 10000
)

// PartialPlacementSummary holds cached partial placement facts for a component.
type PartialPlacementSummary struct {
	// GuardedKeys contains invocation keys whose occurrences all sit under a conditional
	// branch.
	GuardedKeys map[string]bool

	// LoopDependentKeys contains invocation keys that depend directly or transitively on
	// loop variables.
	LoopDependentKeys map[string]bool
}

// conditionalGuardInfo records whether an invocation key appears under a conditional and
// whether it appears unguarded.
type conditionalGuardInfo struct {
	// underCond is true when at least one occurrence sits under a conditional.
	underCond bool

	// hasUnguardedOccurrence is true when at least one occurrence sits outside every
	// conditional.
	hasUnguardedOccurrence bool
}

// AnalysePartialPlacement computes both conditionally guarded and loop-dependent partial
// invocation keys for a component.
//
// Takes template (*ast_domain.TemplateAST) which is the annotated template.
// Takes invocations ([]*annotator_dto.PartialInvocation) which lists the component's
// partial invocations.
//
// Returns PartialPlacementSummary which holds the classified key sets.
func AnalysePartialPlacement(
	template *ast_domain.TemplateAST,
	invocations []*annotator_dto.PartialInvocation,
) PartialPlacementSummary {
	guarded := ConditionallyGuardedKeys(template)
	var loopDependent map[string]bool
	if len(invocations) > 0 {
		byKey := make(map[string]*annotator_dto.PartialInvocation, len(invocations))
		for _, invocation := range invocations {
			if invocation != nil {
				byKey[invocation.InvocationKey] = invocation
			}
		}
		loopDependent = make(map[string]bool, len(byKey))
		for _, invocation := range invocations {
			if invocation == nil {
				continue
			}
			visited := make(map[string]bool)
			if PartialInvocationLoopDependent(invocation, byKey, visited) {
				loopDependent[invocation.InvocationKey] = true
			}
		}
	}
	return PartialPlacementSummary{
		GuardedKeys:       guarded,
		LoopDependentKeys: loopDependent,
	}
}

// PartialInvocationLoopDependent checks whether a partial invocation depends on loop
// variables directly via its props or indirectly via its dependencies.
//
// Takes invocation (*annotator_dto.PartialInvocation) which is the invocation to inspect.
// Takes invocationsByKey (map[string]*annotator_dto.PartialInvocation) which maps
// invocation keys to their records.
// Takes visited (map[string]bool) which prevents cycles while walking dependencies.
//
// Returns bool which is true when the invocation is loop dependent.
func PartialInvocationLoopDependent(
	invocation *annotator_dto.PartialInvocation,
	invocationsByKey map[string]*annotator_dto.PartialInvocation,
	visited map[string]bool,
) bool {
	if invocation == nil || visited[invocation.InvocationKey] {
		return false
	}
	visited[invocation.InvocationKey] = true

	for _, propVal := range invocation.PassedProps {
		if propVal.IsLoopDependent {
			return true
		}
	}
	for _, propVal := range invocation.RequestOverrides {
		if propVal.IsLoopDependent {
			return true
		}
	}
	for _, dependencyKey := range invocation.DependsOn {
		dependencyInvocation, ok := invocationsByKey[dependencyKey]
		if !ok {
			continue
		}
		if PartialInvocationLoopDependent(dependencyInvocation, invocationsByKey, visited) {
			return true
		}
	}
	return false
}

// IsConditionalNode reports whether a node carries p-if, p-else-if or p-else.
//
// Takes node (*ast_domain.TemplateNode) which is the node to test.
//
// Returns bool which is true when the node has a conditional directive.
func IsConditionalNode(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	return node.GetDirective(ast_domain.DirectiveIf) != nil ||
		node.GetDirective(ast_domain.DirectiveElseIf) != nil ||
		node.GetDirective(ast_domain.DirectiveElse) != nil
}

// ConditionalIsPartialOwnRoot reports whether a node is an inlined partial root whose
// conditional directive originates from the partial's own template root.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when the conditional belongs to the partial root.
func ConditionalIsPartialOwnRoot(node *ast_domain.TemplateNode) bool {
	if node == nil || node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return false
	}
	directive := governingConditional(node)
	if directive == nil || directive.GoAnnotations == nil {
		return false
	}
	directiveSourcePath := directive.GoAnnotations.OriginalSourcePath
	nodeSourcePath := node.GoAnnotations.OriginalSourcePath
	if directiveSourcePath == nil || nodeSourcePath == nil {
		return false
	}
	return *directiveSourcePath == *nodeSourcePath
}

// ConditionallyGuardedKeys returns the invocation keys whose occurrences all sit under a
// conditional branch.
//
// Takes template (*ast_domain.TemplateAST) which is the component's template.
//
// Returns map[string]bool which contains every conditionally guarded key.
func ConditionallyGuardedKeys(template *ast_domain.TemplateAST) map[string]bool {
	infos := make(map[string]*conditionalGuardInfo)
	if template != nil {
		for _, root := range template.RootNodes {
			collectGuardInfoRecursive(root, false, 0, infos)
		}
	}
	guarded := make(map[string]bool, len(infos))
	for key, info := range infos {
		if info.underCond && !info.hasUnguardedOccurrence {
			guarded[key] = true
		}
	}
	return guarded
}

// governingConditional returns the conditional directive that governs node.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns *ast_domain.Directive which is nil when the node has no conditional.
func governingConditional(node *ast_domain.TemplateNode) *ast_domain.Directive {
	switch {
	case node.GetDirective(ast_domain.DirectiveIf) != nil:
		return node.GetDirective(ast_domain.DirectiveIf)
	case node.GetDirective(ast_domain.DirectiveElseIf) != nil:
		return node.GetDirective(ast_domain.DirectiveElseIf)
	case node.GetDirective(ast_domain.DirectiveElse) != nil:
		return node.GetDirective(ast_domain.DirectiveElse)
	default:
		return nil
	}
}

// collectGuardInfoRecursive walks node and records whether each partial invocation sits
// under a conditional.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes underConditional (bool) which is true when an ancestor is conditional.
// Takes depth (int) which is the current recursion depth.
// Takes infos (map[string]*conditionalGuardInfo) which accumulates findings.
func collectGuardInfoRecursive(
	node *ast_domain.TemplateNode,
	underConditional bool,
	depth int,
	infos map[string]*conditionalGuardInfo,
) {
	if node == nil || depth > maxPartialScopeDepth {
		return
	}
	nodeUnderConditional := underConditional || IsConditionalNode(node)
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		occurrenceUnderConditional := underConditional || (IsConditionalNode(node) && !ConditionalIsPartialOwnRoot(node))
		recordGuardInfo(infos, node.GoAnnotations.PartialInfo.InvocationKey, occurrenceUnderConditional)
	}
	for _, child := range node.Children {
		collectGuardInfoRecursive(child, nodeUnderConditional, depth+1, infos)
	}
}

// recordGuardInfo updates the guard summary for one partial invocation key.
//
// Takes infos (map[string]*conditionalGuardInfo) which accumulates findings.
// Takes key (string) which is the invocation key.
// Takes underConditional (bool) which is true when this occurrence is guarded.
func recordGuardInfo(infos map[string]*conditionalGuardInfo, key string, underConditional bool) {
	info := infos[key]
	if info == nil {
		infos[key] = &conditionalGuardInfo{
			underCond:              underConditional,
			hasUnguardedOccurrence: !underConditional,
		}
		return
	}
	if underConditional {
		info.underCond = true
	} else {
		info.hasUnguardedOccurrence = true
	}
}
