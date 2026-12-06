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

package bootstrap

import (
	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
)

// AnnotatorMemoLimits bounds what the annotator remembers in memory between builds.
//
// Non-positive limits use the annotator defaults.
type AnnotatorMemoLimits struct {
	// VirtualisedComponentBytes bounds the estimated resident size of the rewritten
	// components kept.
	VirtualisedComponentBytes int64

	// CollectionExpansions bounds the number of collection expansions kept.
	CollectionExpansions int

	// ComponentFacts bounds the number of component fact entries kept.
	ComponentFacts int

	// ComponentParseFailures bounds the number of failed component parses remembered.
	ComponentParseFailures int

	// VirtualisedComponents bounds the number of rewritten components kept.
	VirtualisedComponents int

	// ParsedComponents bounds the number of parsed components the component cache holds.
	ParsedComponents int
}

// WithAnnotatorMemoLimits bounds what the annotator remembers in memory between builds.
//
// Takes limits (AnnotatorMemoLimits) which holds the bounds. Zero fields keep the
// defaults.
//
// Returns Option which applies the setting.
func WithAnnotatorMemoLimits(limits AnnotatorMemoLimits) Option {
	return func(c *Container) {
		c.annotatorMemoLimits = limits
	}
}

// serviceOptions returns the annotator service options the limits set.
//
// Returns []annotator_domain.AnnotatorServiceOption which holds one option per positive
// limit, with the two virtualisation limits sharing one option.
func (limits AnnotatorMemoLimits) serviceOptions() []annotator_domain.AnnotatorServiceOption {
	var options []annotator_domain.AnnotatorServiceOption
	if limits.CollectionExpansions > 0 {
		options = append(options, annotator_domain.WithCollectionExpansionMemoLimit(limits.CollectionExpansions))
	}
	if limits.ComponentFacts > 0 {
		options = append(options, annotator_domain.WithComponentFactsMemoLimit(limits.ComponentFacts))
	}
	if limits.ComponentParseFailures > 0 {
		options = append(options, annotator_domain.WithComponentParseFailureLimit(limits.ComponentParseFailures))
	}
	if limits.VirtualisedComponents > 0 || limits.VirtualisedComponentBytes > 0 {
		options = append(options, annotator_domain.WithVirtualisationMemoLimits(limits.VirtualisedComponents, limits.VirtualisedComponentBytes))
	}
	return options
}

// componentCacheOptions returns the component cache options the limits set.
//
// Returns []annotator_adapters.ComponentCacheOption which holds the size bound when it is
// positive.
func (limits AnnotatorMemoLimits) componentCacheOptions() []annotator_adapters.ComponentCacheOption {
	if limits.ParsedComponents > 0 {
		return []annotator_adapters.ComponentCacheOption{annotator_adapters.WithComponentCacheMaximumSize(limits.ParsedComponents)}
	}
	return nil
}
