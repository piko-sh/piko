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

package optimisation

import (
	"errors"
	"fmt"

	"piko.sh/piko/internal/generator/generator_dto"
)

const (
	// NoPasses selects no pass, so only the stage's normalisation runs.
	NoPasses Set = 0
)

var (
	// ErrPassRequirement reports settings that turn a pass on without a pass it requires.
	ErrPassRequirement = errors.New("an optimisation requires one that is turned off")
)

// Has reports whether the set holds a pass.
//
// Takes name (PassName) which is the pass to look for.
//
// Returns bool which is true when the pass is selected.
func (s Set) Has(name PassName) bool {
	return s&(1<<name) != 0
}

// names lists the selected passes by name, in pass order.
//
// Returns []string which holds the names, empty when no pass is selected.
func (s Set) names() []string {
	names := []string{}
	for name := range PassName(passCount) {
		if s.Has(name) {
			names = append(names, passes[name].name)
		}
	}
	return names
}

// DifferencesFrom names the passes whose selection differs from a reference set, in pass
// order.
//
// Takes reference (Set) which is the set compared with, normally production's.
//
// Returns []string which holds the names of the differing passes, empty when equal.
func (s Set) DifferencesFrom(reference Set) []string {
	return (s ^ reference).names()
}

// Select resolves the enabled passes for a component kind. It validates dependencies
// before applying kind-specific exclusions.
//
// Takes policy (generator_dto.EmissionPolicy) which holds the emission settings.
// Takes component (ComponentKind) which is the kind of component being emitted.
//
// Returns Set which holds the selected passes.
// Returns error when a turned-on pass requires one that is turned off, wrapping
// ErrPassRequirement.
func Select(policy generator_dto.EmissionPolicy, component ComponentKind) (Set, error) {
	var enabled Set
	for name := range PassName(passCount) {
		if passes[name].setting(policy.EmissionSettings) {
			enabled |= 1 << name
		}
	}
	for name := range PassName(passCount) {
		for _, required := range passes[name].requires {
			if enabled.Has(name) && !enabled.Has(required) {
				return NoPasses, fmt.Errorf("%s requires %s: %w", passes[name].name, passes[required].name, ErrPassRequirement)
			}
		}
	}
	selected := enabled
	for name := range PassName(passCount) {
		if passes[name].excludes.has(component) {
			selected &^= 1 << name
		}
	}
	return selected, nil
}

// ComponentKindOf names the kind of component a generation request emits.
//
// Takes request (generator_dto.GenerateRequest) which describes the component.
//
// Returns ComponentKind which is email or PDF before page, and partial for the rest.
func ComponentKindOf(request generator_dto.GenerateRequest) ComponentKind {
	switch {
	case request.IsEmail:
		return ComponentEmail
	case request.IsPdf:
		return ComponentPDF
	case request.IsPage:
		return ComponentPage
	default:
		return ComponentPartial
	}
}
