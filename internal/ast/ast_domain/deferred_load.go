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

package ast_domain

import "strings"

const (
	// DeferredLoadAttribute names the component load policy attribute. A custom element
	// carrying piko:load="idle" or piko:load="manual" has its module left out of the page's
	// critical path and listed in the deferred component manifest instead.
	DeferredLoadAttribute = "piko:load"

	// DeferredLoadIdle loads the module after the page has first content.
	DeferredLoadIdle = "idle"

	// DeferredLoadManual leaves loading to the application.
	DeferredLoadManual = "manual"
)

// DeferredComponentPolicies returns the custom element tags a template defers and the
// load policy each carries.
//
// The policy is per tag and eager wins: one occurrence of a tag without piko:load, or
// with any value other than "idle" or "manual", keeps every occurrence of that tag
// eager, because an element upgraded at first paint must not depend on a later load.
// Values are matched case-insensitively after trimming.
//
// A template without the attribute allocates nothing.
//
// Takes tree (*TemplateAST) which is the template to read; it may be nil.
//
// Returns map[string]string which maps each deferred tag to "idle" or "manual", or nil
// when nothing is deferred.
func DeferredComponentPolicies(tree *TemplateAST) map[string]string {
	if tree == nil {
		return nil
	}
	var deferred map[string]string
	for _, node := range tree.RootNodes {
		deferred = collectDeferredLoads(node, deferred)
	}
	if len(deferred) == 0 {
		return nil
	}
	for _, node := range tree.RootNodes {
		removeEagerLoads(node, deferred)
	}
	if len(deferred) == 0 {
		return nil
	}
	return deferred
}

// deferredLoadPolicy reads the load policy of one element.
//
// Takes node (*TemplateNode) which is the element to read.
//
// Returns policy (string) which is "idle" or "manual" when the element defers.
// Returns isCustom (bool) which is false for a tag that is not a custom element.
func deferredLoadPolicy(node *TemplateNode) (policy string, isCustom bool) {
	if !strings.Contains(node.TagName, "-") {
		return "", false
	}
	for index := range node.Attributes {
		attr := &node.Attributes[index]
		if !strings.EqualFold(attr.Name, DeferredLoadAttribute) {
			continue
		}
		value := strings.ToLower(strings.TrimSpace(attr.Value))
		if value == DeferredLoadIdle || value == DeferredLoadManual {
			policy = value
			continue
		}
		return "", true
	}
	return policy, true
}

// collectDeferredLoads records every deferring occurrence in a subtree. Where one tag
// carries both policies the last occurrence in document order wins.
//
// Takes node (*TemplateNode) which is the subtree to read.
// Takes deferred (map[string]string) which accumulates the policies; it may be nil.
//
// Returns map[string]string which is deferred, allocated on the first deferring tag.
func collectDeferredLoads(node *TemplateNode, deferred map[string]string) map[string]string {
	if node == nil {
		return deferred
	}
	if policy, _ := deferredLoadPolicy(node); policy != "" {
		if deferred == nil {
			deferred = make(map[string]string)
		}
		deferred[node.TagName] = policy
	}
	for _, child := range node.Children {
		deferred = collectDeferredLoads(child, deferred)
	}
	return deferred
}

// removeEagerLoads deletes every tag with an eager occurrence in a subtree.
//
// Takes node (*TemplateNode) which is the subtree to read.
// Takes deferred (map[string]string) which is pruned in place.
func removeEagerLoads(node *TemplateNode, deferred map[string]string) {
	if node == nil {
		return
	}
	if policy, isCustom := deferredLoadPolicy(node); isCustom && policy == "" {
		delete(deferred, node.TagName)
	}
	for _, child := range node.Children {
		removeEagerLoads(child, deferred)
	}
}
