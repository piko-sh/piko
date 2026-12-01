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
	"time"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// IntrospectionCacheEntry represents cached introspection-phase annotation results that
// can be reused when only template, style, or i18n blocks change.
//
// The introspection phase (buildUnifiedGraph, virtualiseModule, and
// initialiseTypeResolver) is substantially more expensive than template annotation
// because it invokes packages.Load() for full Go type analysis. However, it only depends
// on script blocks from .pk files and all .go files in the project. When only template,
// style, or i18n blocks change, this cached data allows skipping expensive type
// introspection and jumping directly to per-component annotation.
type IntrospectionCacheEntry struct {
	// VirtualModule contains the complete virtual Go module with all synthetic .go files
	// generated from component script blocks. This is the foundation for type introspection.
	VirtualModule *annotator_dto.VirtualModule

	// TypeResolver holds the type inspector with all Go type data from packages.Load(). This
	// is the most costly object to recreate.
	TypeResolver *annotator_domain.TypeResolver

	// ComponentGraph contains the parsed component structure including imports,
	// dependencies, and the component dependency graph. This is relatively cheap to rebuild
	// but included for completeness.
	ComponentGraph *annotator_dto.ComponentGraph

	// Timestamp records when this cache entry was created. Useful for debugging and
	// time-based eviction.
	Timestamp time.Time

	// Version is the cache format version number. When the cache structure changes, this
	// number increases to make old entries invalid and prevent errors from data that does
	// not match the new format.
	Version int

	// ContentBase is the source index version whose sources the component contents in
	// ComponentGraph match, so a request whose change set starts there need compare only the
	// files it names, or zero when unknown.
	ContentBase uint64
}

const (
	// CurrentIntrospectionCacheVersion is the version identifier for the cache entry format.
	// Increment when making breaking changes to IntrospectionCacheEntry.
	CurrentIntrospectionCacheVersion = 1
)

// IsValid checks if this cache entry is still valid to use. It verifies the version
// number to ensure compatibility.
//
// Returns bool which is true when the entry has the current version and all required
// fields are present.
func (e *IntrospectionCacheEntry) IsValid() bool {
	if e == nil {
		return false
	}
	if e.Version != CurrentIntrospectionCacheVersion {
		return false
	}
	if e.VirtualModule == nil || e.TypeResolver == nil || e.ComponentGraph == nil {
		return false
	}
	return true
}

// newIntrospectionCacheEntry creates a new cache entry with the current version and
// timestamp.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which provides the parsed module
// representation.
// Takes typeResolver (*annotator_domain.TypeResolver) which resolves type references
// within the module.
// Takes componentGraph (*annotator_dto.ComponentGraph) which represents the component
// dependency graph.
//
// Returns *IntrospectionCacheEntry which contains all introspection data ready for
// caching.
func newIntrospectionCacheEntry(
	virtualModule *annotator_dto.VirtualModule,
	typeResolver *annotator_domain.TypeResolver,
	componentGraph *annotator_dto.ComponentGraph,
) *IntrospectionCacheEntry {
	return &IntrospectionCacheEntry{
		VirtualModule:  virtualModule,
		TypeResolver:   typeResolver,
		ComponentGraph: componentGraph,
		Timestamp:      time.Now(),
		Version:        CurrentIntrospectionCacheVersion,
		ContentBase:    0,
	}
}
