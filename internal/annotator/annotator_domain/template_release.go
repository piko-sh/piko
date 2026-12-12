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
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

const (
	// componentTypePartial is the component type of the files in the partials directory,
	// whose templates are never released.
	componentTypePartial = "partial"
)

var (
	// errReleasedTemplateLost is returned when a released template cannot be parsed again
	// from the content it was parsed from.
	errReleasedTemplateLost = errors.New("parsing a released template again yielded no template")

	// errReleasedContentMissing reports that the snapshot lacks the source for a released
	// template.
	errReleasedContentMissing = errors.New("the snapshot holds no content for the released component")

	// errNoTemplate stands for the missing template when the parse reported no error.
	errNoTemplate = errors.New("the content has no template")

	// errTemplateReleased is returned when a run reads the template of a component whose
	// template was released and not parsed again.
	errTemplateReleased = errors.New("the component's template was released and not parsed again")
)

// WithTemplateRelease releases parsed templates after annotation unless another component
// imports them or the retention policy keeps them.
//
// Snapshots, results and the component cache retain the template facts. A later
// annotation reparses released templates. Services without a component cache keep every
// template.
//
// Takes retention (annotator_dto.ParseRetention) which keeps further templates, such as
// those of documents open in the editor.
//
// Returns AnnotationOption which applies the setting.
func WithTemplateRelease(retention annotator_dto.ParseRetention) AnnotationOption {
	return func(o *annotationOptions) {
		o.releaseTemplates = true
		o.parseRetention = retention
	}
}

// templatesReleasedForRun returns a snapshot with eligible parsed templates released.
//
// Annotation reads the original snapshot. Published results refer to the released module.
// When nothing is released, both use the original snapshot.
//
// Takes options (*annotationOptions) which hold the run's release setting.
// Takes snapshot (*IntrospectionSnapshot) which is the run's snapshot.
//
// Returns *IntrospectionSnapshot which is the snapshot to publish.
func (s *AnnotatorService) templatesReleasedForRun(
	ctx context.Context,
	options *annotationOptions,
	snapshot *IntrospectionSnapshot,
) *IntrospectionSnapshot {
	if options == nil || !options.releaseTemplates || s.cache == nil {
		return snapshot
	}
	return s.releaseTemplates(ctx, snapshot, options.parseRetention)
}

// sweepParsesAfterRun reconciles cached parses with the published snapshot.
//
// For files in the snapshot, it releases the same templates and drops parses of older
// content. Other files keep their cached parses.
//
// Takes options (*annotationOptions) which hold the run's release setting and resolver.
// Takes published (*IntrospectionSnapshot) which is the snapshot the run published.
func (s *AnnotatorService) sweepParsesAfterRun(
	ctx context.Context,
	options *annotationOptions,
	published *IntrospectionSnapshot,
) {
	if options == nil || !options.releaseTemplates || s.cache == nil || published == nil || published.ComponentGraph == nil {
		return
	}
	graph := published.ComponentGraph
	current := currentComponentsByCacheKey(graph, s.getEffectiveResolver(options))
	s.cache.Sweep(ctx, func(key string, cached *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
		if cached == nil {
			return nil
		}
		if _, inGraph := graph.PathToHashedName[cached.SourcePath]; !inGraph {
			return cached
		}
		component, isCurrent := current[key]
		if !isCurrent {
			return nil
		}
		if component.ReleasedTemplate == nil || cached.ReleasedTemplate != nil {
			return cached
		}
		released := new(*cached)
		released.Template = nil
		released.ReleasedTemplate = component.ReleasedTemplate
		return released
	})
}

// currentComponentsByCacheKey maps the component cache key of each of a graph's
// components, computed from the content the graph was built from, to the component.
//
// Takes graph (*annotator_dto.ComponentGraph) which holds the components and contents.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module, as in the
// cache keys.
//
// Returns map[string]*annotator_dto.ParsedComponent which maps keys to components.
func currentComponentsByCacheKey(graph *annotator_dto.ComponentGraph, resolver resolver_domain.ResolverPort) map[string]*annotator_dto.ParsedComponent {
	current := make(map[string]*annotator_dto.ParsedComponent, len(graph.Components))
	for _, component := range graph.Components {
		if component == nil {
			continue
		}
		content, known := graph.AllSourceContents[component.SourcePath]
		if !known {
			continue
		}
		current[generateCacheKey(resolver.GetBaseDir(), resolver.GetModuleName(), component.SourcePath, content)] = component
	}
	return current
}

// releaseTemplates returns a fork of a snapshot whose releasable components hold a
// ReleasedTemplate in place of their template.
//
// A component is releasable when it has a template, is not a partial, no component
// imports it and the retention does not keep it. The snapshot itself is never written.
//
// Takes snapshot (*IntrospectionSnapshot) which is the snapshot to release.
// Takes retention (annotator_dto.ParseRetention) which keeps further templates.
//
// Returns *IntrospectionSnapshot which is the fork, or snapshot itself when nothing is
// releasable.
func (*AnnotatorService) releaseTemplates(
	ctx context.Context,
	snapshot *IntrospectionSnapshot,
	retention annotator_dto.ParseRetention,
) *IntrospectionSnapshot {
	if snapshot == nil || snapshot.ComponentGraph == nil || snapshot.VirtualModule == nil {
		return snapshot
	}
	imported := importedComponents(snapshot.VirtualModule)
	releasedComponents := make(map[string]*annotator_dto.ParsedComponent)
	for hashedName, component := range snapshot.ComponentGraph.Components {
		if !releasable(hashedName, component, imported, retention) {
			continue
		}
		releasedComponents[hashedName] = releasedCopyOf(component)
	}
	if len(releasedComponents) == 0 {
		return snapshot
	}
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Released the parsed templates of components no other component imports",
		logger_domain.Int("released_count", len(releasedComponents)),
		logger_domain.Int("component_count", len(snapshot.ComponentGraph.Components)))
	return forkIntrospectionSnapshot(snapshot, releasedComponents, nil)
}

// releasable reports whether a component's template may be released.
//
// Takes hashedName (string) which is the component's hashed name.
// Takes component (*annotator_dto.ParsedComponent) which is the component.
// Takes imported (map[string]struct{}) which holds the hashed names other components
// import.
// Takes retention (annotator_dto.ParseRetention) which keeps further templates.
//
// Returns bool which is true when the template is held, not imported and not kept.
func releasable(
	hashedName string,
	component *annotator_dto.ParsedComponent,
	imported map[string]struct{},
	retention annotator_dto.ParseRetention,
) bool {
	if component == nil || component.Template == nil || component.ComponentType == componentTypePartial {
		return false
	}
	if _, isImported := imported[hashedName]; isImported {
		return false
	}
	return !retention.Keeps(component.SourcePath)
}

// importedComponents returns the hashed names of the components another component
// imports.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
//
// Returns map[string]struct{} which holds the imported hashed names.
func importedComponents(virtualModule *annotator_dto.VirtualModule) map[string]struct{} {
	imported := make(map[string]struct{})
	for _, component := range virtualModule.ComponentsByHash {
		if component == nil {
			continue
		}
		for _, hashedName := range component.PikoAliasToHash {
			imported[hashedName] = struct{}{}
		}
	}
	return imported
}

// releasedCopyOf returns a shallow copy of a component holding the facts of its template
// in place of the template.
//
// Takes component (*annotator_dto.ParsedComponent) which has a template.
//
// Returns *annotator_dto.ParsedComponent which is the copy.
func releasedCopyOf(component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
	released := new(*component)
	released.ReleasedTemplate = releasedTemplateOf(component.Template)
	released.Template = nil
	return released
}

// releasedTemplateOf records the facts of a template that other components' analyses
// read.
//
// Takes tree (*ast_domain.TemplateAST) which is the template.
//
// Returns *annotator_dto.ReleasedTemplate which holds the facts.
func releasedTemplateOf(tree *ast_domain.TemplateAST) *annotator_dto.ReleasedTemplate {
	names := newTemplateNames()
	names.addTree(tree)
	return &annotator_dto.ReleasedTemplate{
		Refs:                     sortedNames(names.refs),
		Modals:                   sortedNames(names.modals),
		PartialNames:             sortedNames(names.partialNames),
		ModuleUses:               templateModuleUsesOf(tree),
		HasDynamicRef:            names.hasDynamicRef,
		HasDynamicModal:          names.hasDynamicModal,
		HasDynamicPartialName:    names.hasDynamicPartialName,
		HasClientRuntimeTriggers: templateHasClientRuntimeTriggers(tree),
	}
}

// templateModuleUsesOf records each root and member a template's expressions use once,
// with IsCall true when any use calls it, in order.
//
// Takes tree (*ast_domain.TemplateAST) which is the template.
//
// Returns []annotator_dto.TemplateModuleUse which lists the uses, or nil for none.
func templateModuleUsesOf(tree *ast_domain.TemplateAST) []annotator_dto.TemplateModuleUse {
	type rootMember struct {
		root   string
		member string
	}
	calls := make(map[rootMember]bool)
	walkTemplateModuleUses(tree, func(root *ast_domain.Identifier, member string, isCall bool) {
		key := rootMember{root: root.Name, member: member}
		calls[key] = calls[key] || isCall
	})
	if len(calls) == 0 {
		return nil
	}
	uses := make([]annotator_dto.TemplateModuleUse, 0, len(calls))
	for key, isCall := range calls {
		uses = append(uses, annotator_dto.TemplateModuleUse{Root: key.root, Member: key.member, IsCall: isCall})
	}
	slices.SortFunc(uses, func(left, right annotator_dto.TemplateModuleUse) int {
		return cmp.Or(cmp.Compare(left.Root, right.Root), cmp.Compare(left.Member, right.Member))
	})
	return uses
}

// restoreReleasedTemplates parses again the released templates of the components a run is
// about to annotate, in a fork of the snapshot.
//
// Takes source (componentSource) which parses through the component cache.
// Takes snapshot (*IntrospectionSnapshot) which is the run's snapshot.
// Takes toAnnotate (map[string]*annotator_dto.VirtualComponent) which are the components
// the run annotates.
//
// Returns *IntrospectionSnapshot which is the fork, or snapshot itself when none of them
// is released.
// Returns error when a released template cannot be parsed again.
func restoreReleasedTemplates(
	ctx context.Context,
	source componentSource,
	snapshot *IntrospectionSnapshot,
	toAnnotate map[string]*annotator_dto.VirtualComponent,
) (*IntrospectionSnapshot, error) {
	restored := make(map[string]*annotator_dto.ParsedComponent)
	for hashedName := range toAnnotate {
		component := snapshot.ComponentGraph.Components[hashedName]
		if component == nil || component.ReleasedTemplate == nil {
			continue
		}
		restoredComponent, err := restoreTemplate(ctx, source, snapshot.ComponentGraph, component)
		if err != nil {
			return nil, err
		}
		restored[hashedName] = restoredComponent
	}
	if len(restored) == 0 {
		return snapshot, nil
	}
	return forkIntrospectionSnapshot(snapshot, restored, nil), nil
}

// restoreTemplate restores a released template from the snapshot's source bytes.
//
// The snapshot already includes soft parse diagnostics, so a soft parse error is accepted
// when parsing yields a template.
//
// Takes source (componentSource) which parses through the component cache.
// Takes graph (*annotator_dto.ComponentGraph) which holds the snapshot's contents.
// Takes component (*annotator_dto.ParsedComponent) which is the released component.
//
// Returns *annotator_dto.ParsedComponent which is a shallow copy with the restored
// template.
// Returns error when the snapshot lacks the source, parsing fails with a hard error, or
// parsing yields no template.
func restoreTemplate(
	ctx context.Context,
	source componentSource,
	graph *annotator_dto.ComponentGraph,
	component *annotator_dto.ParsedComponent,
) (*annotator_dto.ParsedComponent, error) {
	content, known := graph.AllSourceContents[component.SourcePath]
	if !known {
		return nil, fmt.Errorf("%w: '%s': %w", errReleasedTemplateLost, component.SourcePath, errReleasedContentMissing)
	}
	fresh, err := source.component(ctx, component.SourcePath, content)
	if err != nil && !IsParseSoftError(err) {
		return nil, fmt.Errorf("parsing released component '%s' again: %w", component.SourcePath, err)
	}
	if fresh == nil || fresh.Template == nil {
		return nil, fmt.Errorf("%w: '%s': %w", errReleasedTemplateLost, component.SourcePath, cmp.Or(err, errNoTemplate))
	}
	restored := new(*component)
	restored.Template = fresh.Template
	restored.ReleasedTemplate = nil
	return restored, nil
}
