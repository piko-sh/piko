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

package coordinator_domain

import (
	"slices"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// styleDependencyIndex records CSS imports by module and absolute component path.
//
// Full builds replace a module's entries. Targeted builds merge the components they
// cover. A nil index ignores writes and returns no paths.
type styleDependencyIndex struct {
	// modules records each module's stylesheet imports by component under mu.
	modules map[string]map[string][]string

	// mu guards modules.
	mu sync.RWMutex
}

// Record stores the stylesheet imports a build reported.
//
// Takes module (string) which is the built module's base directory.
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// components and the virtual module that names their sources.
// Takes full (bool) which is true when the build covered the whole module, so its record
// replaces the module's.
//
// Concurrency: Readers see the module record before or after the update.
func (x *styleDependencyIndex) Record(module string, result *annotator_dto.ProjectAnnotationResult, full bool) {
	if x == nil || result == nil || result.VirtualModule == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()

	components := x.modules[module]
	if full || components == nil {
		components = make(map[string][]string, len(result.ComponentResults))
		x.modules[module] = components
	}
	for hashedName, annotation := range result.ComponentResults {
		component := result.VirtualModule.ComponentsByHash[hashedName]
		if annotation == nil || component == nil || component.Source == nil {
			continue
		}
		if len(annotation.ImportedStylePaths) == 0 {
			delete(components, component.Source.SourcePath)
			continue
		}
		components[component.Source.SourcePath] = slices.Clone(annotation.ImportedStylePaths)
	}
}

// Union returns every stylesheet a module's components import, each once, sorted.
//
// Takes module (string) which is the module's base directory.
//
// Returns []string which holds absolute stylesheet paths, or nil when there are none.
//
// Concurrency: The index read lock protects the collection of paths.
func (x *styleDependencyIndex) Union(module string) []string {
	if x == nil {
		return nil
	}
	x.mu.RLock()
	defer x.mu.RUnlock()

	var union []string
	for _, stylesheets := range x.modules[module] {
		union = append(union, stylesheets...)
	}
	slices.Sort(union)
	return slices.Compact(union)
}

// importersOf returns the components of a module that import a stylesheet, sorted.
//
// Takes module (string) which is the module's base directory.
// Takes stylesheet (string) which is the stylesheet's absolute path.
//
// Returns []string which holds the importers' absolute source paths.
//
// Concurrency: The index read lock protects the search for importers.
func (x *styleDependencyIndex) importersOf(module, stylesheet string) []string {
	if x == nil {
		return nil
	}
	x.mu.RLock()
	defer x.mu.RUnlock()

	var importers []string
	for component, stylesheets := range x.modules[module] {
		if slices.Contains(stylesheets, stylesheet) {
			importers = append(importers, component)
		}
	}
	slices.Sort(importers)
	return importers
}

// forget removes a component's stylesheet imports from the module record.
//
// Takes module (string) which is the module's base directory.
// Takes component (string) which is the component's absolute source path.
//
// Concurrency: The index lock protects removal during builds and lookups.
func (x *styleDependencyIndex) forget(module, component string) {
	if x == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.modules[module], component)
}

// newStyleDependencyIndex creates an empty index.
//
// Returns *styleDependencyIndex which records nothing yet.
func newStyleDependencyIndex() *styleDependencyIndex {
	return &styleDependencyIndex{
		modules: make(map[string]map[string][]string),
		mu:      sync.RWMutex{},
	}
}
