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

package registry_domain

import (
	"crypto/sha256"
	"encoding/hex"

	"piko.sh/piko/internal/registry/registry_dto"
)

// ContentHash computes the hexadecimal SHA-256 digest of a source blob.
//
// Takes data ([]byte) which is the blob's content.
//
// Returns string which is the content hash.
func ContentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HoldsUnchangedSource checks whether the stored source hash and desired profiles already
// match the requested upsert.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the stored artefact, or nil when
// there is none.
// Takes data ([]byte) which is the source content an upsert would store.
// Takes desiredProfiles ([]registry_dto.NamedProfile) which are the profiles it would ask
// for.
//
// Returns bool which is true when the upsert can be skipped.
func HoldsUnchangedSource(artefact *registry_dto.ArtefactMeta, data []byte, desiredProfiles []registry_dto.NamedProfile) bool {
	if artefact == nil || !profilesMatch(artefact.DesiredProfiles, desiredProfiles) {
		return false
	}
	for i := range artefact.ActualVariants {
		if artefact.ActualVariants[i].VariantID == sourceVariantID {
			return artefact.ActualVariants[i].ContentHash == ContentHash(data)
		}
	}
	return false
}
