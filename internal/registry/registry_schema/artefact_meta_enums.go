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
	"errors"
	"fmt"
	"math"

	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

var (
	// ErrArtefactMetaUnknownValue is returned when a status, origin or priority has no
	// member in the schema, so encoding it would lose the value.
	ErrArtefactMetaUnknownValue = errors.New("artefact metadata holds a value the schema cannot store")

	// variantStatuses maps variant statuses to their schema codes and back.
	variantStatuses = newTextEnum[registry_dto.VariantStatus, artefact_meta_pwk.VariantStatus]("variant status", []registry_dto.VariantStatus{
		artefact_meta_pwk.VariantStatusUnspecified: "",
		artefact_meta_pwk.VariantStatusReady:       registry_dto.VariantStatusReady,
		artefact_meta_pwk.VariantStatusStale:       registry_dto.VariantStatusStale,
		artefact_meta_pwk.VariantStatusPending:     registry_dto.VariantStatusPending,
	})

	// variantOrigins maps variant origins to their schema codes and back.
	variantOrigins = newTextEnum[registry_dto.VariantOrigin, artefact_meta_pwk.VariantOrigin]("variant origin", []registry_dto.VariantOrigin{
		artefact_meta_pwk.VariantOriginUnspecified: "",
		artefact_meta_pwk.VariantOriginBuild:       registry_dto.VariantOriginBuild,
		artefact_meta_pwk.VariantOriginRuntime:     registry_dto.VariantOriginRuntime,
	})

	// profilePriorities maps profile priorities to their schema codes and back.
	profilePriorities = newTextEnum[registry_dto.ProfilePriority, artefact_meta_pwk.ProfilePriority]("profile priority", []registry_dto.ProfilePriority{
		artefact_meta_pwk.ProfilePriorityUnspecified: "",
		artefact_meta_pwk.ProfilePriorityNeed:        registry_dto.PriorityNeed,
		artefact_meta_pwk.ProfilePriorityWant:        registry_dto.PriorityWant,
	})
)

// textEnum converts between a DTO text value and its schema enum member.
type textEnum[D ~string, R ~uint8] struct {
	// records maps each DTO text to its schema member.
	records map[D]R

	// label names the value in errors.
	label string

	// names holds the text for each enum number.
	names []D
}

// newTextEnum builds a converter from the DTO text of each schema member.
//
// Takes label (string) which names the value in errors.
// Takes names ([]D) which holds the DTO text of each member, indexed by enum number.
//
// Returns textEnum[D, R] which converts in both directions.
func newTextEnum[D ~string, R ~uint8](label string, names []D) textEnum[D, R] {
	records := make(map[D]R, len(names))
	for index, name := range names[:min(len(names), math.MaxUint8+1)] {
		records[name] = R(index)
	}
	return textEnum[D, R]{records: records, label: label, names: names}
}

// toRecord converts a DTO value to its schema member.
//
// Takes value (D) which is the DTO value.
//
// Returns R which is the schema member.
// Returns error which wraps ErrArtefactMetaUnknownValue when the value has no member.
func (e textEnum[D, R]) toRecord(value D) (R, error) {
	record, ok := e.records[value]
	if !ok {
		return 0, fmt.Errorf("%w: %s %q", ErrArtefactMetaUnknownValue, e.label, value)
	}
	return record, nil
}

// fromRecord converts a schema member to its DTO value.
//
// An unknown member written by a newer schema becomes the empty value.
//
// Takes record (R) which is the schema member.
//
// Returns D which is the DTO value.
func (e textEnum[D, R]) fromRecord(record R) D {
	if int(record) >= len(e.names) {
		return ""
	}
	return e.names[record]
}

// producerToRecord converts a DTO producer to its schema enum. A value outside the
// schema's range becomes the unknown producer.
//
// Takes producer (registry_dto.VariantProducer) which is the DTO producer.
//
// Returns artefact_meta_pwk.VariantProducer which is the schema producer.
func producerToRecord(producer registry_dto.VariantProducer) artefact_meta_pwk.VariantProducer {
	converted := artefact_meta_pwk.VariantProducer(producer)
	if !converted.Valid() {
		return artefact_meta_pwk.VariantProducerUnknown
	}
	return converted
}

// producerFromRecord converts a schema producer and maps unrecognised values to the
// unknown producer.
//
// Takes producer (artefact_meta_pwk.VariantProducer) which is the schema producer.
//
// Returns registry_dto.VariantProducer which is the DTO producer.
func producerFromRecord(producer artefact_meta_pwk.VariantProducer) registry_dto.VariantProducer {
	if !producer.Valid() {
		return registry_dto.ProducerUnknown
	}
	return registry_dto.VariantProducer(producer)
}

// kindToRecord converts a DTO kind to its schema enum. A value outside the schema's range
// becomes the unknown kind.
//
// Takes kind (registry_dto.VariantKind) which is the DTO kind.
//
// Returns artefact_meta_pwk.VariantKind which is the schema kind.
func kindToRecord(kind registry_dto.VariantKind) artefact_meta_pwk.VariantKind {
	converted := artefact_meta_pwk.VariantKind(kind)
	if !converted.Valid() {
		return artefact_meta_pwk.VariantKindUnknown
	}
	return converted
}

// kindFromRecord converts a schema kind to its DTO counterpart. An invalid value becomes
// the unknown kind.
//
// Takes kind (artefact_meta_pwk.VariantKind) which is the schema kind.
//
// Returns registry_dto.VariantKind which is the DTO kind.
func kindFromRecord(kind artefact_meta_pwk.VariantKind) registry_dto.VariantKind {
	if !kind.Valid() {
		return registry_dto.KindUnknown
	}
	return registry_dto.VariantKind(kind)
}
