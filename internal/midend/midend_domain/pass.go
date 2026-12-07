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

package midend_domain

import (
	"context"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
)

// TargetMask is a bitmask of back-end targets on which a midend pass may run.
type TargetMask uint8

const (
	// TargetMaskTree runs on TargetTree builds.
	TargetMaskTree TargetMask = 1 << midend_dto.TargetTree

	// TargetMaskHTML runs on TargetHTML builds.
	TargetMaskHTML TargetMask = 1 << midend_dto.TargetHTML

	// TargetMaskBoth runs on both TargetTree and TargetHTML builds.
	TargetMaskBoth = TargetMaskTree | TargetMaskHTML
)

// Allows reports whether mask permits execution on target.
//
// Takes target (midend_dto.Target) which is the effective back-end target.
//
// Returns bool which is true when target's bit is set in mask.
func (mask TargetMask) Allows(target midend_dto.Target) bool {
	return mask&(1<<target) != 0
}

// PassMeta exposes read-only metadata describing one row of the canonical midend pass
// table.
type PassMeta struct {
	// ID is the pass's stable kebab-case identifier.
	ID midend_dto.PassID

	// Requires lists passes that must run before this pass whenever enabled.
	Requires []midend_dto.PassID

	// Preserves lists the PassContext analyses guaranteed valid when this pass mutates the
	// AST.
	Preserves AnalysisMask

	// SupportedKinds lists the component kinds this pass supports.
	SupportedKinds midend_dto.ComponentKinds

	// Targets lists the back-end targets this pass runs on.
	Targets TargetMask

	// Mandatory reports whether the pass runs unconditionally on its targets.
	Mandatory bool
}

// passEntry defines one executable row in the canonical linear pass table.
type passEntry struct {
	// run applies the pass.
	//
	// Takes dependencies (CompilerDependencies) which supplies compiler services.
	// Takes passContext (*PassContext) which holds the template and analysis state.
	//
	// Returns passes.PassOutcome which describes the rewrite.
	// Returns error which reports a failed pass.
	run func(ctx context.Context, dependencies CompilerDependencies, passContext *PassContext) (passes.PassOutcome, error)

	// setting selects the component kinds enabled by the policy, or is nil for a mandatory
	// pass.
	//
	// Takes policy (midend_dto.Policy) which configures optional passes.
	//
	// Returns midend_dto.ComponentKinds which identifies the enabled kinds.
	setting func(policy midend_dto.Policy) midend_dto.ComponentKinds

	// count estimates allocations for one root and is nil when the pass uses no slab.
	//
	// Takes bounds (*passes.SlabBounds) which receives the allocation bounds.
	// Takes root (*ast_domain.TemplateNode) which roots the subtree to count.
	//
	// Returns error which reports a failed count.
	count func(bounds *passes.SlabBounds, root *ast_domain.TemplateNode) error

	// id is the pass's stable kebab-case identifier.
	id midend_dto.PassID

	// requires lists earlier passes that must be enabled whenever this pass is.
	requires []midend_dto.PassID

	// preserves lists PassContext analyses preserved when this pass mutates Template.
	preserves AnalysisMask

	// supportedKinds holds the component kinds this pass is valid for.
	supportedKinds midend_dto.ComponentKinds

	// targets holds the back-end targets on which this pass runs.
	targets TargetMask

	// mandatory reports whether this pass cannot be turned off by policy.
	mandatory bool
}

// targetEntry defines one supported back-end target row.
type targetEntry struct {
	// name is the target's human-readable name for error messages.
	name string

	// supports holds the component kinds supported by this target.
	supports midend_dto.ComponentKinds
}
