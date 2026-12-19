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

package registry_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

const (
	pinnedArtefactMetaV1CompatibilityID uint64 = 0x4230b0d6d7381893
)

func TestArtefactMetaV1CompatibilityIDIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedArtefactMetaV1CompatibilityID, artefact_meta_pwk.ExpectedArtefactMetadataV1SchemaCompatibilityID,
		"artefact_meta/v1_init.pwk changed incompatibly; add a new lineage revision instead")
	assert.Equal(t, pinnedArtefactMetaV1CompatibilityID, artefact_meta_pwk.ExpectedProfileSettingsV1SchemaCompatibilityID,
		"the profile settings root shares the artefact_meta revision identity")
}
