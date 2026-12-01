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

const (
	// AnalysisBuildConstraint is the build constraint prepended to all generated dist files.
	// It excludes physical dist files from type-checking when the "piko_analysis" build tag
	// is active (used by the LSP inspector), while keeping them included during normal
	// builds where the tag is absent.
	AnalysisBuildConstraint = "//go:build !piko_analysis\n\n"

	// EmbedBuildConstraint is the build constraint for the embedded runtime payload.
	EmbedBuildConstraint = "//go:build piko_embed && !piko_analysis\n\n"
)

// GeneratedArtefact holds a component's generated Go source, destination, client script
// and emission counters.
type GeneratedArtefact struct {
	// SuggestedPath is the relative file path where this artefact should be written.
	SuggestedPath string

	// JSArtefactID is the registry artefact ID for the client-side JavaScript file, or empty
	// if the component has no client script.
	JSArtefactID string

	// OutputKey is the page output key the artefact was emitted or reused under, or empty
	// when the generator always regenerates or the component has no key.
	OutputKey string

	// Content holds the generated Go source code as bytes.
	Content []byte

	// JSCode holds the compiled client-side JavaScript stored under JSArtefactID when the
	// generation is published, or nil if the component has no client script.
	JSCode []byte

	// EmissionStats counts the work the emitter did for this artefact, or zero for artefacts
	// not produced by the code emitter, including reused outputs.
	EmissionStats EmissionStats

	// ReusedOutput marks a retained generated file. Content is nil when the file is reused.
	ReusedOutput bool
}
