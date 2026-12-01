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

package annotator_dto

import (
	"slices"
	"strconv"
	"strings"
)

// Phase1Projection records the template inputs used for type introspection.
//
// Cached introspection remains valid across template edits only when the referenced
// import aliases and virtual module directives still match.
type Phase1Projection struct {
	// Visibility is the p-public or p-private override, or nil when the template sets none.
	Visibility *bool

	// CollectionName is the p-collection name, or empty without one.
	CollectionName string

	// CollectionProvider is the p-collection provider.
	CollectionProvider string

	// CollectionParamName is the dynamic route parameter the collection fills.
	CollectionParamName string

	// ContentModulePath is the module path of the collection's content source.
	ContentModulePath string

	// RouteSourceName is the p-route-source name, or empty without one.
	RouteSourceName string

	// RouteSourceParamName is the dynamic route parameter the route source fills.
	RouteSourceParamName string

	// TemplateAliases lists referenced script import aliases in sorted order.
	TemplateAliases []string

	// TemplateUseDecls lists, sorted as "alias.member", the members the virtualiser uses to
	// keep template-only Go imports alive. The virtual file depends on them.
	TemplateUseDecls []string

	// HasCollection is true when the template carries a p-collection directive.
	HasCollection bool
}

// Equal reports whether two projections are identical.
//
// Takes other (Phase1Projection) which is the projection to compare.
//
// Returns bool which reports whether the inputs used by introspection match.
func (p Phase1Projection) Equal(other Phase1Projection) bool {
	sameVisibility := (p.Visibility == nil) == (other.Visibility == nil) &&
		(p.Visibility == nil || *p.Visibility == *other.Visibility)
	return sameVisibility &&
		p.HasCollection == other.HasCollection &&
		p.CollectionName == other.CollectionName &&
		p.CollectionProvider == other.CollectionProvider &&
		p.CollectionParamName == other.CollectionParamName &&
		p.ContentModulePath == other.ContentModulePath &&
		p.RouteSourceName == other.RouteSourceName &&
		p.RouteSourceParamName == other.RouteSourceParamName &&
		slices.Equal(sortedAliases(p.TemplateAliases), sortedAliases(other.TemplateAliases)) &&
		slices.Equal(sortedAliases(p.TemplateUseDecls), sortedAliases(other.TemplateUseDecls))
}

// Digest returns a stable text digest of the projection, for keys and comparison.
//
// Returns string which changes whenever any projected value changes.
func (p Phase1Projection) Digest() string {
	visibility := "-"
	if p.Visibility != nil {
		visibility = strconv.FormatBool(*p.Visibility)
	}
	aliases := sortedAliases(p.TemplateAliases)
	return strings.Join([]string{
		visibility,
		strconv.FormatBool(p.HasCollection), p.CollectionName, p.CollectionProvider, p.CollectionParamName,
		p.ContentModulePath, p.RouteSourceName, p.RouteSourceParamName,
		strings.Join(aliases, ","),
		strings.Join(sortedAliases(p.TemplateUseDecls), ","),
	}, "\x1f")
}

// sortedAliases returns aliases in sorted order.
//
// The result shares the input slice when it is already sorted.
//
// Takes aliases ([]string) which is left unchanged.
//
// Returns []string which holds the sorted aliases and must be treated as read-only.
func sortedAliases(aliases []string) []string {
	if slices.IsSorted(aliases) {
		return aliases
	}
	sorted := slices.Clone(aliases)
	slices.Sort(sorted)
	return sorted
}
