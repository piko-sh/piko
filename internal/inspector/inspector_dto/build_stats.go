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

package inspector_dto

import (
	"time"
)

// BuildStats counts the work one type build did, so later changes can prove their gains
// with deterministic counters instead of timings.
type BuildStats struct {
	// GoListInvocations counts go list runs. A reload of a quickpackages session, or a load
	// that reuses a persisted listing, counts zero.
	GoListInvocations int

	// ExportDecodes counts packages decoded from export data.
	ExportDecodes int

	// PackagesTypeChecked counts packages type-checked from source.
	PackagesTypeChecked int

	// PackagesEncoded counts newly encoded packages, excluding cache hits and packages
	// reused from either layer.
	PackagesEncoded int

	// PackagesReused counts the packages a layered build took from the external type store
	// or the module encode memo instead of encoding them.
	PackagesReused int

	// OverlayFilesParsed counts overlay files parsed up front. A cache hit parses lazily and
	// reports zero here.
	OverlayFilesParsed int

	// ParseDuration is the time spent parsing the overlay up front.
	ParseDuration time.Duration

	// LoadDuration measures package listing, export data decoding and type checking.
	LoadDuration time.Duration

	// EncodeDuration is the time spent encoding packages into type data.
	EncodeDuration time.Duration

	// ValidateDuration is the time spent validating the encoded type data.
	ValidateDuration time.Duration

	// FromDiskCache records that the type data came from the persisted cache.
	FromDiskCache bool

	// FromSession records that the packages came from a reload of a long-lived quickpackages
	// session instead of a full load.
	FromSession bool
}
