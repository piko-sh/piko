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
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

func TestArtefactMetaEnums_RoundTripEveryKnownValue(t *testing.T) {
	t.Parallel()

	for _, status := range []registry_dto.VariantStatus{"", registry_dto.VariantStatusReady, registry_dto.VariantStatusStale, registry_dto.VariantStatusPending} {
		record, err := variantStatuses.toRecord(status)
		require.NoError(t, err)
		assert.Equal(t, status, variantStatuses.fromRecord(record))
	}
	for _, origin := range []registry_dto.VariantOrigin{"", registry_dto.VariantOriginBuild, registry_dto.VariantOriginRuntime} {
		record, err := variantOrigins.toRecord(origin)
		require.NoError(t, err)
		assert.Equal(t, origin, variantOrigins.fromRecord(record))
	}
	for _, priority := range []registry_dto.ProfilePriority{"", registry_dto.PriorityNeed, registry_dto.PriorityWant} {
		record, err := profilePriorities.toRecord(priority)
		require.NoError(t, err)
		assert.Equal(t, priority, profilePriorities.fromRecord(record))
	}
}

func TestArtefactMetaEnums_RejectUnknownText(t *testing.T) {
	t.Parallel()

	_, err := variantStatuses.toRecord("FAILED")
	require.ErrorIs(t, err, ErrArtefactMetaUnknownValue)
	_, err = variantOrigins.toRecord("elsewhere")
	require.ErrorIs(t, err, ErrArtefactMetaUnknownValue)
	_, err = profilePriorities.toRecord("MAYBE")
	require.ErrorIs(t, err, ErrArtefactMetaUnknownValue)
}

func TestArtefactMetaEnums_UnknownMembersBecomeEmpty(t *testing.T) {
	t.Parallel()

	assert.Empty(t, variantStatuses.fromRecord(artefact_meta_pwk.VariantStatus(200)))
	assert.Empty(t, variantOrigins.fromRecord(artefact_meta_pwk.VariantOrigin(200)))
	assert.Empty(t, profilePriorities.fromRecord(artefact_meta_pwk.ProfilePriority(200)))
}

func TestArtefactMetaEnums_ProducerAndKindClamp(t *testing.T) {
	t.Parallel()

	assert.Equal(t, artefact_meta_pwk.VariantProducerUnknown, producerToRecord(registry_dto.VariantProducer(200)))
	assert.Equal(t, registry_dto.ProducerUnknown, producerFromRecord(artefact_meta_pwk.VariantProducer(200)))
	assert.Equal(t, artefact_meta_pwk.VariantKindUnknown, kindToRecord(registry_dto.VariantKind(200)))
	assert.Equal(t, registry_dto.KindUnknown, kindFromRecord(artefact_meta_pwk.VariantKind(200)))
	assert.Equal(t, registry_dto.ProducerBuild, producerFromRecord(producerToRecord(registry_dto.ProducerBuild)))
	assert.Equal(t, registry_dto.KindDerived, kindFromRecord(kindToRecord(registry_dto.KindDerived)))
}
