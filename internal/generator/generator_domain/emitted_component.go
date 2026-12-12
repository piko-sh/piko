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

package generator_domain

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
)

// EmittedComponent holds a component's generated output and the annotation and component
// that produced it.
type EmittedComponent struct {
	// Result holds the output from annotation, including style blocks and asset references
	// used when building manifest entries.
	Result *annotator_dto.AnnotationResult

	// Component holds the source component metadata, or nil if not present.
	Component *annotator_dto.VirtualComponent

	// styleBlock holds the policy-adjusted CSS for manifest emission, or empty to fall back
	// to Result.StyleBlock.
	styleBlock string

	// GeneratedArtefact holds the generated output values.
	generator_dto.GeneratedArtefact
}

// effectiveStyleBlock uses the manifest CSS override when nonempty and otherwise uses the
// annotation result's CSS.
//
// Returns string which holds the CSS block for this component.
func (e *EmittedComponent) effectiveStyleBlock() string {
	if e == nil {
		return ""
	}
	if e.styleBlock != "" {
		return e.styleBlock
	}
	if e.Result != nil {
		return e.Result.StyleBlock
	}
	return ""
}

// SumEmissionStats adds up the emission counters of a set of emitted components.
//
// Takes artefacts ([]*EmittedComponent) which hold one emission's counters each. Nil
// entries are skipped.
//
// Returns generator_dto.EmissionStats which holds the totals.
func SumEmissionStats(artefacts []*EmittedComponent) generator_dto.EmissionStats {
	var total generator_dto.EmissionStats
	for _, artefact := range artefacts {
		if artefact != nil {
			total = total.Add(artefact.EmissionStats)
		}
	}
	return total
}
