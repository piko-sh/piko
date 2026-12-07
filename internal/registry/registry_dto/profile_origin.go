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

package registry_dto

const (
	// TagProfileOrigin is the custom resulting tag that records who registered a desired
	// profile.
	TagProfileOrigin = "profileOrigin"

	// ProfileOriginRender marks a desired profile registered while a page rendered, as
	// opposed to one a build registered.
	ProfileOriginRender = "render"
)

// MarkRenderRegistered records on profile that a render registered it.
//
// Builds own the profiles they register and replace them on every run, but a profile a
// render registered is never registered again by a build, so the registry keeps it when a
// build replaces the artefact's profiles.
//
// Takes profile (*DesiredProfile) which is the profile to mark.
func MarkRenderRegistered(profile *DesiredProfile) {
	if profile == nil {
		return
	}
	profile.ResultingTags.SetByName(TagProfileOrigin, ProfileOriginRender)
}

// IsRenderRegistered reports whether a render registered profile.
//
// Takes profile (*DesiredProfile) which is the profile to inspect.
//
// Returns bool which is true when MarkRenderRegistered marked the profile.
func IsRenderRegistered(profile *DesiredProfile) bool {
	if profile == nil {
		return false
	}
	origin, found := profile.ResultingTags.GetByName(TagProfileOrigin)
	return found && origin == ProfileOriginRender
}
