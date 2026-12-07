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

package generator_dto

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"piko.sh/piko/internal/midend/midend_dto"
)

// EmissionOrigin names the entry point a component is emitted for.
type EmissionOrigin uint8

const (
	// OriginUnset is the zero origin. A policy with it was not built by a named constructor
	// and is rejected.
	OriginUnset EmissionOrigin = iota

	// OriginProduction selects code generation for compiled production builds.
	OriginProduction

	// OriginInterpreted emits for the interpreted development runner (dev-i).
	OriginInterpreted

	// OriginPlayground emits for the in-browser WASM playground.
	OriginPlayground
)

var (
	// ErrNoEmissionPolicy reports a policy that was not built by ProductionPolicy,
	// InterpretedPolicy or PlaygroundPolicy.
	ErrNoEmissionPolicy = errors.New("no emission policy: build one with ProductionPolicy, InterpretedPolicy or PlaygroundPolicy")
)

// EmissionSettings selects code generation options by component kind.
//
// Production and interpreted builds use project settings. The playground uses fixed
// settings. NoKinds disables an optimisation.
type EmissionSettings struct {
	// DisabledPasses lists optional midend passes turned off by name for bisection,
	// debugging, or site-level opt-outs.
	DisabledPasses midend_dto.DisabledPasses

	// StaticHoisting holds the kinds whose static subtrees are hoisted out of render
	// functions.
	StaticHoisting midend_dto.ComponentKinds

	// Prerendering selects statically hoisted kinds that emit HTML at build time.
	//
	// Emails and PDFs require their ASTs for CSS inlining, PML transformation and PDF
	// layout, so both kinds exclude prerendering.
	Prerendering midend_dto.ComponentKinds

	// FoldClassObjects holds the kinds whose p-class objects of boolean values are folded
	// over the static class into class parts fixed at build time. Elsewhere the object is
	// merged at render time.
	FoldClassObjects midend_dto.ComponentKinds

	// FoldStyleObjects holds the kinds whose p-style objects of string values are folded
	// over the static style into sorted declarations fixed at build time. Elsewhere the
	// object is merged at render time.
	FoldStyleObjects midend_dto.ComponentKinds

	// ElideHydrationKeys holds the kinds whose p-key attributes are left out because no
	// client runtime reads them.
	ElideHydrationKeys midend_dto.ComponentKinds

	// ElideScopeAttributes holds the kinds whose redundant partial scope attributes are
	// elided while preserving client invariants.
	ElideScopeAttributes midend_dto.ComponentKinds

	// ShortenScopes holds the kinds whose partial scope attributes use deterministic short
	// scope tokens.
	ShortenScopes midend_dto.ComponentKinds

	// PruneTreeOffline holds the kinds whose client-only directives and metadata are pruned
	// for offline email or PDF rendering.
	PruneTreeOffline midend_dto.ComponentKinds

	// Targets holds the back end each component kind is lowered by. The zero value lowers
	// every kind to a tree.
	Targets midend_dto.TargetSelection

	// StripHTMLComments removes HTML comments from emitted output.
	StripHTMLComments bool

	// DwarfLineDirectives emits valid DWARF //line directives (no space) mapping generated
	// code to its .pk source, so debuggers such as Delve can map breakpoints back. Without
	// it they are plain comments (// line, with a space).
	DwarfLineDirectives bool

	// FormatGeneratedCode runs go/format.Source on emitted code for gofmt-canonical output.
	// The unformatted output is still valid, compilable Go.
	FormatGeneratedCode bool

	// VerifyGeneratedCode reparses each generated Go file to report syntax errors during
	// emission.
	VerifyGeneratedCode bool
}

// EmissionPolicy selects the code generation settings for a build origin.
type EmissionPolicy struct {
	// EmissionSettings holds the emission options the policy applies.
	EmissionSettings

	// Origin names the entry point the policy was built for.
	Origin EmissionOrigin
}

// Validate reports whether the policy was built by a named constructor.
//
// Returns error which wraps ErrNoEmissionPolicy when the origin is unset or unknown.
func (p EmissionPolicy) Validate() error {
	switch p.Origin {
	case OriginProduction, OriginInterpreted, OriginPlayground:
		return nil
	default:
		return fmt.Errorf("emission policy origin %d: %w", p.Origin, ErrNoEmissionPolicy)
	}
}

// DifferencesFrom lists policy differences in declaration order, beginning with Origin
// when it differs.
//
// Takes reference (EmissionPolicy) which is the policy compared with, normally
// production.
//
// Returns []string which holds the names of the differing fields, empty when equal.
func (p EmissionPolicy) DifferencesFrom(reference EmissionPolicy) []string {
	differences := []string{}
	if p.Origin != reference.Origin {
		differences = append(differences, "Origin")
	}
	own := reflect.ValueOf(p.EmissionSettings)
	other := reflect.ValueOf(reference.EmissionSettings)
	for field := range reflect.TypeFor[EmissionSettings]().Fields() {
		ownField := own.FieldByIndex(field.Index)
		otherField := other.FieldByIndex(field.Index)
		if !emissionSettingFieldEqual(ownField, otherField) {
			differences = append(differences, field.Name)
		}
	}
	return differences
}

// emissionSettingFieldEqual compares two EmissionSettings field values, canonicalising
// DisabledPasses so slice order and nil-versus-empty differences are ignored.
//
// Takes left (reflect.Value) which supplies the first operand.
// Takes right (reflect.Value) which supplies the second operand.
//
// Returns bool which reports whether the settings compare equal.
func emissionSettingFieldEqual(left, right reflect.Value) bool {
	if left.Type() == reflect.TypeFor[midend_dto.DisabledPasses]() {
		leftPasses, leftOK := reflect.TypeAssert[midend_dto.DisabledPasses](left)
		rightPasses, rightOK := reflect.TypeAssert[midend_dto.DisabledPasses](right)
		if !leftOK || !rightOK {
			return false
		}
		return slices.Equal(leftPasses.Strings(), rightPasses.Strings())
	}
	return left.Equal(right)
}

// String returns the origin's name.
//
// Returns string which is "production", "interpreted", "playground" or "unset".
func (o EmissionOrigin) String() string {
	switch o {
	case OriginProduction:
		return "production"
	case OriginInterpreted:
		return "interpreted"
	case OriginPlayground:
		return "playground"
	default:
		return "unset"
	}
}

// DefaultProductionEmissionSettings returns the default emission settings used by
// production builds when no options override them.
//
// Pages and partials use HTML streaming with hydration key elision, scope attribute
// elision and scope shortening. Emails and PDFs use tree rendering with offline tree
// pruning and hydration key elision.
//
// Returns EmissionSettings with production defaults.
func DefaultProductionEmissionSettings() EmissionSettings {
	webKinds := midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)
	return EmissionSettings{
		DisabledPasses:       nil,
		StaticHoisting:       midend_dto.AllKinds,
		Prerendering:         midend_dto.NoKinds,
		FoldClassObjects:     midend_dto.AllKinds,
		FoldStyleObjects:     midend_dto.AllKinds,
		ElideHydrationKeys:   midend_dto.AllKinds,
		ElideScopeAttributes: webKinds,
		ShortenScopes:        webKinds,
		PruneTreeOffline:     midend_dto.KindsOf(midend_dto.ComponentEmail, midend_dto.ComponentPDF),
		Targets:              midend_dto.TargetSelection{}.With(midend_dto.TargetHTML, webKinds),
		StripHTMLComments:    false,
		DwarfLineDirectives:  false,
		FormatGeneratedCode:  false,
		VerifyGeneratedCode:  false,
	}
}

// ProductionPolicy configures code generation for a compiled production build.
//
// Takes settings (EmissionSettings) which are the build's configured options.
//
// Returns EmissionPolicy which is the production policy.
func ProductionPolicy(settings EmissionSettings) EmissionPolicy {
	return EmissionPolicy{EmissionSettings: settings, Origin: OriginProduction}
}

// InterpretedPolicy configures emission for the interpreted development runner. It is the
// production policy for the same settings with only the origin changed, so dev-i emits
// what production emits.
//
// Takes settings (EmissionSettings) which are the build's configured options.
//
// Returns EmissionPolicy which is the interpreted policy.
func InterpretedPolicy(settings EmissionSettings) EmissionPolicy {
	return EmissionPolicy{EmissionSettings: settings, Origin: OriginInterpreted}
}

// PlaygroundPolicy enables static hoisting and class and style folding for the WASM
// playground. All other emission options are disabled.
//
// Returns EmissionPolicy which is the playground policy.
func PlaygroundPolicy() EmissionPolicy {
	policy := EmissionPolicy{}
	policy.Origin = OriginPlayground
	policy.StaticHoisting = midend_dto.AllKinds
	policy.FoldClassObjects = midend_dto.AllKinds
	policy.FoldStyleObjects = midend_dto.AllKinds
	return policy
}
