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

package generator_test

import (
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	playgroundGoldenDir = "golden_playground"
)

func productionGoldenSettings() generator_dto.EmissionSettings {
	return generator_dto.EmissionSettings{
		StaticHoisting:      midend_dto.AllKinds,
		Prerendering:        midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
		FoldClassObjects:    midend_dto.AllKinds,
		FoldStyleObjects:    midend_dto.AllKinds,
		ElideHydrationKeys:  midend_dto.KindsOf(midend_dto.ComponentEmail, midend_dto.ComponentPDF),
		StripHTMLComments:   false,
		DwarfLineDirectives: false,
		FormatGeneratedCode: false,
		VerifyGeneratedCode: false,
	}
}

func productionGoldenPolicy() generator_dto.EmissionPolicy {
	return generator_dto.ProductionPolicy(productionGoldenSettings())
}

func interpretedGoldenPolicy() generator_dto.EmissionPolicy {
	return generator_dto.InterpretedPolicy(productionGoldenSettings())
}

func playgroundGoldenPolicy() generator_dto.EmissionPolicy {
	return generator_dto.PlaygroundPolicy()
}
