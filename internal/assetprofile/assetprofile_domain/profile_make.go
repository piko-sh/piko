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

package assetprofile_domain

import (
	"piko.sh/piko/internal/registry/registry_dto"
)

// MakeProfile creates a NamedProfile with the given parameters.
//
// Takes name (string) which specifies the unique identifier for the profile.
// Takes priority (registry_dto.ProfilePriority) which sets the execution order.
// Takes capability (string) which identifies the capability this profile uses.
// Takes dependsOn (string) which specifies a dependency profile name, or empty for no
// dependency.
// Takes tags (map[string]string) which provides key-value pairs for the resulting tags.
// Takes params (map[string]string) which provides key-value configuration parameters.
//
// Returns registry_dto.NamedProfile which is the constructed profile ready for use in
// component and compression chain building.
func MakeProfile(name string, priority registry_dto.ProfilePriority, capability string, dependsOn string, tags map[string]string, params map[string]string) registry_dto.NamedProfile {
	var resultingTags registry_dto.Tags
	for k, v := range tags {
		resultingTags.SetByName(k, v)
	}

	var dependencies registry_dto.Dependencies
	if dependsOn != "" {
		dependencies.Add(dependsOn)
	}

	var profileParams registry_dto.ProfileParams
	for k, v := range params {
		profileParams.SetByName(k, v)
	}

	return registry_dto.NamedProfile{
		Name: name,
		Profile: registry_dto.DesiredProfile{
			Priority:       priority,
			CapabilityName: capability,
			Params:         profileParams,
			DependsOn:      dependencies,
			ResultingTags:  resultingTags,
		},
	}
}
