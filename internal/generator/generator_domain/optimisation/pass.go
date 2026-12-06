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
	"context"

	"piko.sh/piko/internal/generator/generator_dto"
)

// PassName names one optimisation pass.
type PassName uint8

const (
	// HoistStaticSubtrees builds static subtrees, and the static bodies of conditional
	// branches and loops, once as package variables instead of on every request.
	HoistStaticSubtrees PassName = iota

	// PrerenderStaticSubtrees renders hoisted static subtrees to HTML bytes at build time.
	PrerenderStaticSubtrees

	// FoldClassObjects folds a p-class object of boolean values over the static class into
	// guarded class parts.
	FoldClassObjects

	// FoldStyleObjects folds a p-style object of string values over the static style into
	// sorted style declarations.
	FoldStyleObjects

	// passCount is the number of passes.
	passCount
)

// ComponentKind identifies the kind of component being emitted.
type ComponentKind uint8

const (
	// ComponentPage is a page.
	ComponentPage ComponentKind = iota + 1

	// ComponentPartial is a partial, or any other component that is neither a page, an email
	// nor a PDF.
	ComponentPartial

	// ComponentEmail is an email template.
	ComponentEmail

	// ComponentPDF is a PDF template.
	ComponentPDF
)

// componentKinds is a set of component kinds, one bit per ComponentKind.
type componentKinds uint8

// pass defines an optimisation and the conditions under which it runs.
type pass struct {
	// rewrite applies the pass to the unit's template copy.
	//
	// Takes unit (*unit) which holds the template to rewrite.
	//
	// Returns rewrites (int) which counts the rewritten nodes on success.
	// Returns err (error) which reports a failed rewrite.
	rewrite func(ctx context.Context, unit *unit) (rewrites int, err error)

	// setting checks whether the emission settings enable the pass.
	//
	// Takes settings (generator_dto.EmissionSettings) which configures emission.
	//
	// Returns bool which reports whether the pass is enabled.
	setting func(settings generator_dto.EmissionSettings) bool

	// name is the pass's stable name, used in differences and errors.
	name string

	// requires lists the passes that must be selected whenever this pass is.
	requires []PassName

	// excludes lists the component kinds the pass never runs for.
	excludes componentKinds
}

// Set is a set of selected passes, one bit per PassName.
type Set uint64

// has reports whether the set holds a component kind.
//
// Takes kind (ComponentKind) which is the kind to look for.
//
// Returns bool which is true when the kind is in the set.
func (set componentKinds) has(kind ComponentKind) bool {
	return set&(1<<kind) != 0
}

// kinds builds a set of component kinds.
//
// Takes members (...ComponentKind) which are the kinds in the set.
//
// Returns componentKinds which holds one bit per member.
func kinds(members ...ComponentKind) componentKinds {
	var set componentKinds
	for _, member := range members {
		set |= 1 << member
	}
	return set
}
