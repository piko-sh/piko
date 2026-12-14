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

package schema

import (
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
)

// PersistedLimits allows compatible schema revisions in long-lived storage.
//
// Takes options (...wire.VerifyOption) which override the preset.
//
// Returns *wire.VerifyLimits which require a valid checksum.
func PersistedLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pwkframe.PersistedLimits(options...)
}

// NetworkLimits limits incoming frames to 16 MiB and each string to 1 MiB.
//
// Takes options (...wire.VerifyOption) which override the preset.
//
// Returns *wire.VerifyLimits which require a valid checksum and allow compatible schema
// revisions.
func NetworkLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pwkframe.NetworkLimits(options...)
}

// CacheLimits rejects cached frames with a different schema fingerprint.
//
// Takes options (...wire.VerifyOption) which override the preset.
//
// Returns *wire.VerifyLimits which require a valid checksum and an exact schema
// fingerprint.
func CacheLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pwkframe.CacheLimits(options...)
}

// BuildOutputLimits checks frames written at build time.
//
// Takes options (...wire.VerifyOption) which override the preset.
//
// Returns *wire.VerifyLimits which require a valid checksum and an exact schema
// fingerprint.
func BuildOutputLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pwkframe.BuildOutputLimits(options...)
}

// EmbeddedLimits uses the Periwinkle defaults for frames embedded in a binary.
//
// Takes options (...wire.VerifyOption) which override the preset.
//
// Returns *wire.VerifyLimits which verify a checksum only when present.
func EmbeddedLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pwkframe.EmbeddedLimits(options...)
}

// IsTruncated checks for an incomplete frame.
//
// Takes frame ([]byte) which failed to open.
// Takes err (error) which is the error from Open or Decode.
//
// Returns bool which reports whether err matches wire.ErrTruncated, the header is
// incomplete or a valid header declares more bytes than frame contains.
func IsTruncated(frame []byte, err error) bool {
	return pwkframe.IsTruncated(frame, err)
}

// IsSchemaMismatch checks for an incompatible schema or frame format.
//
// Takes err (error) which is the error from Open or Decode.
//
// Returns bool which is true for a schema mismatch, an unsupported version or an invalid
// Periwinkle magic number.
func IsSchemaMismatch(err error) bool {
	return pwkframe.IsSchemaMismatch(err)
}
