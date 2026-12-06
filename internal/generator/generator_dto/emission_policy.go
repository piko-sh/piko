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

// EmissionSettings configures code generation for a build. Production and interpreted
// builds use the project configuration, while the playground uses fixed settings.
type EmissionSettings struct {
	// StaticHoisting hoists static subtrees out of render functions.
	StaticHoisting bool

	// Prerendering emits static HTML at build time and requires StaticHoisting. Emails and
	// PDFs retain their ASTs for CSS inlining, PML transformation and PDF layout.
	Prerendering bool

	// FoldClassObjects folds a p-class object of boolean values over the static class into
	// class parts fixed at build time. Without it the object is merged at render time.
	FoldClassObjects bool

	// FoldStyleObjects folds a p-style object of string values over the static style into
	// sorted declarations fixed at build time. Without it the object is merged at render
	// time.
	FoldStyleObjects bool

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
		if !own.FieldByIndex(field.Index).Equal(other.FieldByIndex(field.Index)) {
			differences = append(differences, field.Name)
		}
	}
	return differences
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
	policy.StaticHoisting = true
	policy.FoldClassObjects = true
	policy.FoldStyleObjects = true
	return policy
}
