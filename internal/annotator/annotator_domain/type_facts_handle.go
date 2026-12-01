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

package annotator_domain

import (
	"weak"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
)

// PreparedTypeFacts is the TypeFacts handle over a type builder's prepared types.
type PreparedTypeFacts struct {
	// prepared is the type build the handle refers to.
	prepared *inspector_domain.PreparedTypes
}

var (
	_ annotator_dto.TypeFacts = PreparedTypeFacts{}

	_ annotator_dto.WeakTypeFacts = weakPreparedTypeFacts{}
)

// newPreparedTypeFacts wraps prepared types in a TypeFacts handle.
//
// Takes prepared (*inspector_domain.PreparedTypes) which is the type build.
//
// Returns PreparedTypeFacts which is the handle.
func newPreparedTypeFacts(prepared *inspector_domain.PreparedTypes) PreparedTypeFacts {
	return PreparedTypeFacts{prepared: prepared}
}

// TypeFactsKey returns the cache key of the type build.
//
// Returns string which identifies the build.
func (f PreparedTypeFacts) TypeFactsKey() string {
	return f.prepared.Key()
}

// Prepared returns the prepared types the handle refers to.
//
// Returns *inspector_domain.PreparedTypes which is the type build.
func (f PreparedTypeFacts) Prepared() *inspector_domain.PreparedTypes {
	return f.prepared
}

// Weaken returns a reference that does not keep the prepared types alive.
//
// Returns annotator_dto.WeakTypeFacts which resolves while another owner holds them.
func (f PreparedTypeFacts) Weaken() annotator_dto.WeakTypeFacts {
	return weakPreparedTypeFacts{key: f.prepared.Key(), pointer: weak.Make(f.prepared)}
}

// weakPreparedTypeFacts refers to prepared types without pinning them.
type weakPreparedTypeFacts struct {
	// pointer refers to the prepared types.
	pointer weak.Pointer[inspector_domain.PreparedTypes]

	// key is the type build's cache key.
	key string
}

// TypeFactsKey returns the cache key of the type build.
//
// Returns string which identifies the build.
func (w weakPreparedTypeFacts) TypeFactsKey() string {
	return w.key
}

// Strengthen returns the prepared types if they are still in memory.
//
// Returns annotator_dto.TypeFacts which is the strong handle.
// Returns bool which is false once the prepared types were collected.
func (w weakPreparedTypeFacts) Strengthen() (annotator_dto.TypeFacts, bool) {
	prepared := w.pointer.Value()
	if prepared == nil {
		return nil, false
	}
	return PreparedTypeFacts{prepared: prepared}, true
}
