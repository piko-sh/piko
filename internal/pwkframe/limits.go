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

package pwkframe

import (
	"piko.sh/periwinkle/wire"
)

const (
	// networkMaxBytes limits network frames to 16 MiB by default.
	networkMaxBytes = 16 << 20

	// networkMaxStringBytes limits each string in a network frame to 1 MiB by default.
	networkMaxStringBytes = 1 << 20
)

// NetworkLimits requires a valid checksum and limits frames to 16 MiB and strings to 1
// MiB.
//
// Compatible schemas may have different fingerprints so senders and receivers can upgrade
// independently.
//
// Takes options (...wire.VerifyOption) which are applied after the preset.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func NetworkLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(append([]wire.VerifyOption{
		wire.WithMaxBytes(networkMaxBytes),
		wire.WithMaxStringBytes(networkMaxStringBytes),
		wire.WithRequireChecksum(true),
	}, options...)...))
}

// CacheLimits requires a valid checksum and exact schema fingerprint for cached frames.
//
// Takes options (...wire.VerifyOption) which are applied after the preset.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func CacheLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return exactSchemaLimits(options)
}

// PersistedLimits requires a valid checksum and accepts compatible schema revisions.
//
// Stored records can outlive the Piko build that wrote them, so the schema fingerprint
// need not match exactly.
//
// Takes options (...wire.VerifyOption) which are applied after the preset.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func PersistedLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(append([]wire.VerifyOption{
		wire.WithRequireChecksum(true),
	}, options...)...))
}

// BuildOutputLimits requires a valid checksum and exact schema fingerprint for build
// outputs.
//
// Takes options (...wire.VerifyOption) which are applied after the preset.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func BuildOutputLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return exactSchemaLimits(options)
}

// EmbeddedLimits verifies checksums when present and accepts embedded frames without one.
//
// Takes options (...wire.VerifyOption) which are applied after the defaults.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func EmbeddedLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(options...))
}

// exactSchemaLimits requires a valid checksum and the reader's exact schema fingerprint.
//
// Takes overrides ([]wire.VerifyOption) which are applied after the preset.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func exactSchemaLimits(overrides []wire.VerifyOption) *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(append([]wire.VerifyOption{
		wire.WithRequireChecksum(true),
		wire.WithRequireFingerprint(),
	}, overrides...)...))
}
