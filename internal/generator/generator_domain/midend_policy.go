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
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

// MidendPolicyFromEmissionSettings maps generator emission settings into the pure midend
// compiler policy.
//
// Takes settings (generator_dto.EmissionSettings) which configures optimisation passes
// and emission targets.
//
// Returns midend_dto.Policy holding the equivalent midend configuration.
func MidendPolicyFromEmissionSettings(settings generator_dto.EmissionSettings) midend_dto.Policy {
	return midend_dto.Policy{
		DisabledPasses:       settings.DisabledPasses,
		MaxRemarks:           0,
		Targets:              settings.Targets,
		StaticHoisting:       settings.StaticHoisting,
		Prerendering:         settings.Prerendering,
		FoldClassObjects:     settings.FoldClassObjects,
		FoldStyleObjects:     settings.FoldStyleObjects,
		ElideHydrationKeys:   settings.ElideHydrationKeys,
		ElideScopeAttributes: settings.ElideScopeAttributes,
		ShortenScopes:        settings.ShortenScopes,
		PruneTreeOffline:     settings.PruneTreeOffline,
		StripHTMLComments:    settings.StripHTMLComments,
		CollectRemarks:       false,
		VerifyAfterPasses:    false,
	}
}
