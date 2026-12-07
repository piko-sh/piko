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

package daemon_adapters

import (
	"piko.sh/piko/internal/registry/registry_dto"
)

// selectVariant picks the best valid variant for id for this instance.
//
// It delegates to the artefact's own selection, which skips stale variants and, for a
// derived variant, checks that its parent still carries the content it was made from and
// that its transform version is current. It prefers this instance's release when set (a
// canary serves its own release) and otherwise the newest. Selecting by name is
// validity-checked because the name is a request for the current best bytes; a
// storage-key lookup is not, because that is a request for specific bytes.
//
// Takes artefact (*registry_dto.ArtefactMeta) which owns the variants.
// Takes id (string) which is the variant ID to find.
//
// Returns *registry_dto.Variant which is the chosen valid variant, or nil when none is
// valid.
func (builder *HTTPRouterBuilder) selectVariant(artefact *registry_dto.ArtefactMeta, id string) *registry_dto.Variant {
	return artefact.SelectVariant(id, builder.instanceRelease)
}

// collectMissingVariantProfiles returns variant profile names that have not been
// generated yet.
//
// Takes artefact (*registry_dto.ArtefactMeta) which contains the desired profiles to
// check.
// Takes alreadyGenerated (string) which specifies a profile name to skip.
//
// Returns []string which contains profile names that require generation.
func collectMissingVariantProfiles(artefact *registry_dto.ArtefactMeta, alreadyGenerated string) []string {
	profiles := make([]string, 0, len(artefact.DesiredProfiles))
	for i := range artefact.DesiredProfiles {
		profileName := artefact.DesiredProfiles[i].Name
		if profileName != alreadyGenerated && profileName != variantSource {
			profiles = append(profiles, profileName)
		}
	}
	return profiles
}
