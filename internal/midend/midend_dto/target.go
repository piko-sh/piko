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

package midend_dto

// Target names a back end that lowers a compiled template to Go.
type Target uint8

const (
	// TargetTree emits a BuildAST function that builds a TemplateNode tree, which the
	// renderer walks per request. Every component kind supports it.
	TargetTree Target = iota

	// TargetHTML emits a body that writes the component's HTML bytes directly, with the
	// renderer filling in only the elements that need request-time services.
	TargetHTML
)

// TargetSelection holds the back end chosen for each component kind. Its zero value
// selects the tree target everywhere.
type TargetSelection [ComponentPDF + 1]Target

// For returns the target selected for a component kind.
//
// Takes kind (ComponentKind) which is the kind being compiled.
//
// Returns Target which is the selected back end, or TargetTree when none was chosen.
func (s TargetSelection) For(kind ComponentKind) Target {
	if int(kind) >= len(s) {
		return TargetTree
	}
	return s[kind]
}

// With returns a copy of the selection that uses a target for the given kinds.
//
// Takes target (Target) which is the back end to select.
// Takes kinds (ComponentKinds) which holds the kinds that use it.
//
// Returns TargetSelection which is the updated copy.
func (s TargetSelection) With(target Target, kinds ComponentKinds) TargetSelection {
	for kind := ComponentPage; kind <= ComponentPDF; kind++ {
		if kinds.Has(kind) {
			s[kind] = target
		}
	}
	return s
}

// KindsUsing returns the component kinds that select a target.
//
// Takes target (Target) which is the back end to look for.
//
// Returns ComponentKinds which holds the kinds that use it.
func (s TargetSelection) KindsUsing(target Target) ComponentKinds {
	var kinds ComponentKinds
	for kind := ComponentPage; kind <= ComponentPDF; kind++ {
		if s.For(kind) == target {
			kinds |= KindsOf(kind)
		}
	}
	return kinds
}

// String returns the target's name.
//
// Returns string which is "tree", "html" or "unknown".
func (t Target) String() string {
	switch t {
	case TargetTree:
		return "tree"
	case TargetHTML:
		return "html"
	default:
		return "unknown"
	}
}
