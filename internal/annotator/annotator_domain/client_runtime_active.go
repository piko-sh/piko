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
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// clientRuntimeTagPikoA is the SPA anchor tag name.
	clientRuntimeTagPikoA = "piko:a"

	// clientRuntimeTagPikoContent is the markdown content slot tag name.
	clientRuntimeTagPikoContent = "piko:content"

	// clientRuntimeTagPikoElement is the dynamic element tag name.
	clientRuntimeTagPikoElement = "piko:element"

	// clientRuntimeAttrIs is the tag-selecting attribute on <piko:element>.
	clientRuntimeAttrIs = "is"

	// clientRuntimeAttrPartialMode is the attribute selecting partial sync mode.
	clientRuntimeAttrPartialMode = "partial_mode"

	// clientRuntimeAttrPartialModeSync is the partial_mode value activating client sync.
	clientRuntimeAttrPartialModeSync = "sync"

	// clientRuntimeAttrModalPrefix prefixes client modal attributes (p-modal:*).
	clientRuntimeAttrModalPrefix = "p-modal:"

	// clientRuntimeAttrModal is the bare modal attribute name.
	clientRuntimeAttrModal = "p-modal"

	// clientRuntimeAttrRef is the p-ref attribute name.
	clientRuntimeAttrRef = "p-ref"

	// clientRuntimeAttrModel is the p-model attribute name.
	clientRuntimeAttrModel = "p-model"

	// clientRuntimeAttrHTML is the p-html attribute name.
	clientRuntimeAttrHTML = "p-html"

	// clientRuntimeAttrScaffold is the p-scaffold attribute name.
	clientRuntimeAttrScaffold = "p-scaffold"

	// clientRuntimeAttrTimeline is the bare p-timeline attribute name.
	clientRuntimeAttrTimeline = "p-timeline"

	// clientRuntimeAttrTimelinePrefix prefixes p-timeline:* directive attributes.
	clientRuntimeAttrTimelinePrefix = "p-timeline:"

	// clientRuntimeAttrOnPrefix prefixes p-on:* event attributes.
	clientRuntimeAttrOnPrefix = "p-on:"

	// clientRuntimeAttrEventPrefix prefixes p-event:* event attributes.
	clientRuntimeAttrEventPrefix = "p-event:"
)

// computeProjectClientRuntimeActive reports whether any component, action, or registered
// web component in the project activates the Piko client runtime.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds all project components
// and the discovered action manifest.
// Takes registry (ComponentRegistryPort) which holds registered .pkc web components, or
// nil when none is configured.
//
// Returns bool which is true when at least one client runtime trigger is present.
func computeProjectClientRuntimeActive(
	virtualModule *annotator_dto.VirtualModule,
	registry ComponentRegistryPort,
) bool {
	if virtualModule == nil {
		return false
	}
	if virtualModule.ActionManifest != nil && len(virtualModule.ActionManifest.Actions) > 0 {
		return true
	}
	if registry != nil && len(registry.All()) > 0 {
		return true
	}
	for _, component := range virtualModule.ComponentsByHash {
		if component != nil && componentHasClientRuntimeTriggers(component.Source) {
			return true
		}
	}
	return false
}

// componentHasClientRuntimeTriggers reports whether a single parsed component contains
// any client script or template construct that activates the client runtime.
//
// Takes component (*annotator_dto.ParsedComponent) which may be nil.
//
// Returns bool which is true when the component activates the client runtime.
func componentHasClientRuntimeTriggers(component *annotator_dto.ParsedComponent) bool {
	if component == nil {
		return false
	}
	if strings.TrimSpace(component.ClientScript) != "" {
		return true
	}
	if component.Template != nil {
		return templateHasClientRuntimeTriggers(component.Template)
	}
	return component.ReleasedTemplate != nil && component.ReleasedTemplate.HasClientRuntimeTriggers
}

// templateHasClientRuntimeTriggers walks a parsed template tree and reports whether any
// element, directive, or attribute activates the client runtime.
//
// Takes tree (*ast_domain.TemplateAST) which may be nil.
//
// Returns bool which is true when at least one trigger is found.
func templateHasClientRuntimeTriggers(tree *ast_domain.TemplateAST) bool {
	if tree == nil {
		return false
	}
	for _, root := range tree.RootNodes {
		if nodeTreeHasClientRuntimeTriggers(root, 0) {
			return true
		}
	}
	return false
}

// nodeTreeHasClientRuntimeTriggers checks node and its descendants up to MaxCloneDepth.
// When nesting exceeds MaxCloneDepth, it fails closed and reports true so deep templates
// keep client runtime support enabled.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes depth (int) which tracks recursion depth.
//
// Returns bool which is true when any node in the subtree triggers the client runtime or
// the depth limit is exceeded.
func nodeTreeHasClientRuntimeTriggers(node *ast_domain.TemplateNode, depth int) bool {
	if node == nil {
		return false
	}
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	if nodeHasClientRuntimeTriggers(node) {
		return true
	}
	for _, child := range node.Children {
		if nodeTreeHasClientRuntimeTriggers(child, depth+1) {
			return true
		}
	}
	return false
}

// nodeHasClientRuntimeTriggers checks a single element node for client runtime triggers.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when the node triggers the client runtime.
func nodeHasClientRuntimeTriggers(node *ast_domain.TemplateNode) bool {
	if node.NodeType != ast_domain.NodeElement {
		return false
	}
	return tagTriggersClientRuntime(node.TagName) ||
		pikoElementTriggersClientRuntime(node) ||
		directivesTriggerClientRuntime(node) ||
		bindsTriggerClientRuntime(node.Binds()) ||
		staticAttributesTriggerClientRuntime(node.Attributes) ||
		dynamicAttributesTriggerClientRuntime(node.DynamicAttributes())
}

// pikoElementTriggersClientRuntime checks whether a <piko:element> needs the runtime.
//
// Takes node (*ast_domain.TemplateNode) which is the element node to inspect.
//
// Returns bool which reports whether the element has a dynamic is binding or names a
// static tag that activates the runtime.
func pikoElementTriggersClientRuntime(node *ast_domain.TemplateNode) bool {
	if !strings.EqualFold(node.TagName, clientRuntimeTagPikoElement) {
		return false
	}
	if pikoElementHasDynamicIs(node) {
		return true
	}
	for index := range node.Attributes {
		attribute := &node.Attributes[index]
		if strings.EqualFold(attribute.Name, clientRuntimeAttrIs) && tagTriggersClientRuntime(strings.TrimSpace(attribute.Value)) {
			return true
		}
	}
	return false
}

// pikoElementHasDynamicIs reports whether node binds the is attribute dynamically via
// p-bind:is, :is, or a dynamic attribute.
//
// Takes node (*ast_domain.TemplateNode) which is a <piko:element> node.
//
// Returns bool which is true when is is dynamically bound.
func pikoElementHasDynamicIs(node *ast_domain.TemplateNode) bool {
	for arg, directive := range node.Binds() {
		if strings.EqualFold(arg, clientRuntimeAttrIs) || (directive != nil && strings.EqualFold(directive.Arg, clientRuntimeAttrIs)) {
			return true
		}
	}
	directives := node.Directives()
	for index := range directives {
		if directives[index].Type == ast_domain.DirectiveBind && strings.EqualFold(directives[index].Arg, clientRuntimeAttrIs) {
			return true
		}
	}
	dynamicAttributes := node.DynamicAttributes()
	for index := range dynamicAttributes {
		if strings.EqualFold(dynamicAttributes[index].Name, clientRuntimeAttrIs) {
			return true
		}
	}
	return false
}

// tagTriggersClientRuntime reports whether an element tag activates the client runtime.
//
// The runtime handles <piko:a>, <piko:content> and hyphenated tags outside the piko: and
// pml- namespaces.
//
// Takes tagName (string) which is the element's tag name.
//
// Returns bool which is true when the tag activates the client runtime.
func tagTriggersClientRuntime(tagName string) bool {
	if !strings.ContainsAny(tagName, ":-") {
		return false
	}
	if strings.EqualFold(tagName, clientRuntimeTagPikoA) || strings.EqualFold(tagName, clientRuntimeTagPikoContent) {
		return true
	}
	if hasFoldPrefix(tagName, "piko:") || hasFoldPrefix(tagName, "pml-") {
		return false
	}
	return strings.IndexByte(tagName, '-') >= 0
}

// directivesTriggerClientRuntime reports whether any parsed directive on node activates
// the client runtime.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when p-on:*, p-event:*, p-model, p-ref, p-html, p-scaffold,
// or p-timeline:* is set.
func directivesTriggerClientRuntime(node *ast_domain.TemplateNode) bool {
	if len(node.OnEvents()) > 0 || len(node.CustomEvents()) > 0 || len(node.TimelineDirectives()) > 0 {
		return true
	}
	if node.GetDirective(ast_domain.DirectiveModel) != nil ||
		node.GetDirective(ast_domain.DirectiveRef) != nil ||
		node.GetDirective(ast_domain.DirectiveHTML) != nil ||
		node.GetDirective(ast_domain.DirectiveScaffold) != nil {
		return true
	}
	directives := node.Directives()
	for index := range directives {
		switch directives[index].Type {
		case ast_domain.DirectiveOn,
			ast_domain.DirectiveEvent,
			ast_domain.DirectiveModel,
			ast_domain.DirectiveRef,
			ast_domain.DirectiveHTML,
			ast_domain.DirectiveScaffold,
			ast_domain.DirectiveTimeline:
			return true
		case ast_domain.DirectiveBind:
			if bindArgTriggersClientRuntime(directives[index].Arg) {
				return true
			}
		default:
			continue
		}
	}
	return false
}

// bindsTriggerClientRuntime reports whether any p-bind directive on an element activates
// the client runtime. Spread bindings (empty key) fail closed because any runtime trigger
// attribute may be injected dynamically.
//
// Takes binds (map[string]*ast_domain.Directive) which holds the element's bind map.
//
// Returns bool which is true when a spread or trigger-attribute bind is present.
func bindsTriggerClientRuntime(binds map[string]*ast_domain.Directive) bool {
	for arg, directive := range binds {
		if bindArgTriggersClientRuntime(arg) {
			return true
		}
		if directive != nil && bindArgTriggersClientRuntime(directive.Arg) {
			return true
		}
	}
	return false
}

// bindArgTriggersClientRuntime reports whether a single p-bind argument name activates
// the client runtime.
//
// Takes arg (string) which is the bound attribute name, or empty for a spread binding.
//
// Returns bool which is true for spread bindings and trigger attribute names.
func bindArgTriggersClientRuntime(arg string) bool {
	if arg == "" {
		return true
	}
	if !startsWithASCIIP(arg) {
		return false
	}
	return isAlwaysTriggerAttribute(arg) ||
		strings.EqualFold(arg, attributePartialSrc) ||
		strings.EqualFold(arg, clientRuntimeAttrPartialMode)
}

// staticAttributesTriggerClientRuntime reports whether any static HTML attribute on an
// element activates the client runtime.
//
// Takes attributes ([]ast_domain.HTMLAttribute) which are the element's static
// attributes.
//
// Returns bool which is true when a trigger attribute is present.
func staticAttributesTriggerClientRuntime(attributes []ast_domain.HTMLAttribute) bool {
	for index := range attributes {
		attribute := &attributes[index]
		if !startsWithASCIIP(attribute.Name) {
			continue
		}
		if isAlwaysTriggerAttribute(attribute.Name) {
			return true
		}
		if strings.EqualFold(attribute.Name, attributePartialSrc) && strings.TrimSpace(attribute.Value) != "" {
			return true
		}
		if strings.EqualFold(attribute.Name, clientRuntimeAttrPartialMode) && strings.EqualFold(strings.TrimSpace(attribute.Value), clientRuntimeAttrPartialModeSync) {
			return true
		}
	}
	return false
}

// dynamicAttributesTriggerClientRuntime reports whether any dynamic attribute binding on
// an element activates the client runtime.
//
// Takes attributes ([]ast_domain.DynamicAttribute) which are the element's dynamic
// attributes.
//
// Returns bool which is true when a trigger attribute is bound dynamically.
func dynamicAttributesTriggerClientRuntime(attributes []ast_domain.DynamicAttribute) bool {
	for index := range attributes {
		name := attributes[index].Name
		if !startsWithASCIIP(name) {
			continue
		}
		if isAlwaysTriggerAttribute(name) ||
			strings.EqualFold(name, attributePartialSrc) ||
			strings.EqualFold(name, clientRuntimeAttrPartialMode) {
			return true
		}
	}
	return false
}

// isAlwaysTriggerAttribute checks names that activate the client runtime regardless of
// attribute value.
//
// Takes name (string) which is the attribute name.
//
// Returns bool which reports a case-insensitive match for piko:a, p-ref, p-model, p-html,
// p-scaffold, p-modal, p-timeline or a p-modal:, p-timeline:, p-on: or p-event: prefix.
func isAlwaysTriggerAttribute(name string) bool {
	switch {
	case strings.EqualFold(name, clientRuntimeTagPikoA),
		strings.EqualFold(name, clientRuntimeAttrModal),
		strings.EqualFold(name, clientRuntimeAttrRef),
		strings.EqualFold(name, clientRuntimeAttrModel),
		strings.EqualFold(name, clientRuntimeAttrHTML),
		strings.EqualFold(name, clientRuntimeAttrScaffold),
		strings.EqualFold(name, clientRuntimeAttrTimeline),
		hasFoldPrefix(name, clientRuntimeAttrModalPrefix),
		hasFoldPrefix(name, clientRuntimeAttrTimelinePrefix),
		hasFoldPrefix(name, clientRuntimeAttrOnPrefix),
		hasFoldPrefix(name, clientRuntimeAttrEventPrefix):
		return true
	default:
		return false
	}
}

// startsWithASCIIP reports whether name starts with 'p' or 'P'.
//
// Takes name (string) which is the attribute name to check.
//
// Returns bool which is true when name is non-empty and its first byte is 'p' or 'P'.
func startsWithASCIIP(name string) bool {
	return len(name) > 0 && (name[0] == 'p' || name[0] == 'P')
}

// hasFoldPrefix reports whether value begins with prefix using case-insensitive folding.
//
// Takes value (string) which is the string to test.
// Takes prefix (string) which is the ASCII prefix to match.
//
// Returns bool which is true when value starts with prefix ignoring ASCII case.
func hasFoldPrefix(value, prefix string) bool {
	return len(value) >= len(prefix) && strings.EqualFold(value[:len(prefix)], prefix)
}
