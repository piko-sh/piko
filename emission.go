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

package piko

import (
	"piko.sh/piko/internal/midend/midend_dto"
)

// ComponentKind identifies which templates a compiler setting applies to.
type ComponentKind = midend_dto.ComponentKind

// OptimisationPass identifies a compiler optimisation.
type OptimisationPass = midend_dto.PassID

// EmissionTarget selects how a compiled component produces its output.
type EmissionTarget = midend_dto.Target

const (
	// ComponentPage is a page.
	ComponentPage = midend_dto.ComponentPage

	// ComponentPartial is a partial.
	ComponentPartial = midend_dto.ComponentPartial

	// ComponentEmail is an email template.
	ComponentEmail = midend_dto.ComponentEmail

	// ComponentPDF is a PDF template.
	ComponentPDF = midend_dto.ComponentPDF

	// PassHoistStaticSubtrees reuses static subtrees across renders.
	PassHoistStaticSubtrees = midend_dto.PassHoistStaticSubtrees

	// PassPrerenderStaticSubtrees renders hoisted static subtrees to HTML at build time.
	PassPrerenderStaticSubtrees = midend_dto.PassPrerenderStaticSubtrees

	// PassFoldClassObjects folds boolean p-class objects at build time.
	PassFoldClassObjects = midend_dto.PassFoldClassObjects

	// PassFoldStyleObjects folds string-valued p-style objects at build time.
	PassFoldStyleObjects = midend_dto.PassFoldStyleObjects

	// PassElideHydrationKeys leaves out p-key attributes no client runtime reads.
	PassElideHydrationKeys = midend_dto.PassElideHydrationKeys

	// PassElideScopeAttributes drops partial scope attributes that no CSS or client uses.
	PassElideScopeAttributes = midend_dto.PassElideScopeAttributes

	// PassShortenScopes replaces component scope hashes with short deterministic tokens.
	PassShortenScopes = midend_dto.PassShortenScopes

	// PassPruneTreeOffline removes client-only metadata from email and PDF render trees.
	PassPruneTreeOffline = midend_dto.PassPruneTreeOffline

	// PassOptimiseSVGRegistration consolidates static SVG sprite registrations for
	// TargetHTML.
	PassOptimiseSVGRegistration = midend_dto.PassOptimiseSVGRegistration

	// PassDeduplicateStreamExpressions reuses repeated pure expressions and p-key values
	// inside TargetHTML loops.
	PassDeduplicateStreamExpressions = midend_dto.PassDeduplicateStreamExpressions

	// PassHoistLoopInvariants evaluates loop-invariant pure expressions and partials once
	// per non-empty TargetHTML loop.
	PassHoistLoopInvariants = midend_dto.PassHoistLoopInvariants

	// PassEliminateDeadStreamCode folds constant branches at build time and removes unused
	// bindings and pure partial calls whose results are unused on TargetHTML.
	PassEliminateDeadStreamCode = midend_dto.PassEliminateDeadStreamCode

	// PassElideStreamEscapes skips runtime escaping for TargetHTML expressions proved safe
	// to write as HTML.
	PassElideStreamEscapes = midend_dto.PassElideStreamEscapes

	// PassSpecialisePartials folds constant-prop pure partial state reads into compile-time
	// literals on TargetHTML templates.
	PassSpecialisePartials = midend_dto.PassSpecialisePartials

	// TargetTree builds a render tree for any component and is the default for emails and
	// PDFs.
	TargetTree = midend_dto.TargetTree

	// TargetHTML writes HTML directly and is the default for pages and partials.
	TargetHTML = midend_dto.TargetHTML
)
