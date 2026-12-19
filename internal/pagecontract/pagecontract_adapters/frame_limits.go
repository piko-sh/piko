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

package pagecontract_adapters

import (
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

// FrameLimits bounds the binary page manifest.
type FrameLimits struct {
	// MaxManifestBytes is the largest manifest written or read. Zero or negative uses the
	// default, DefaultManifestMaxBytes.
	MaxManifestBytes int64
}

var (
	// manifestDefault holds the limits registered for manifest frames.
	manifestDefault = pwkframe.NewRootDefault(manifest_pwk.SetManifestDefaultLimits,
		func() *wire.VerifyLimits { return manifestLimits(FrameLimits{}) })
)

// ConfigureFrameLimits registers the verification limits of the page manifest.
//
// A manifest needs a valid checksum and the reader's exact schema. EncodeManifest checks
// every manifest against the same limits, so a manifest the server could not load fails
// the build instead. The default limits apply on first use when nothing calls it.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
func ConfigureFrameLimits(limits FrameLimits) {
	manifestDefault.Set(manifestLimits(limits))
}

// manifestLimits returns the verification limits of page manifest frames.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
//
// Returns *wire.VerifyLimits which requires a checksum and the exact schema.
func manifestLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := cmp.Or(max(limits.MaxManifestBytes, 0), DefaultManifestMaxBytes)
	return pwkframe.BuildOutputLimits(wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)))
}

// ManifestFrameLimits returns a copy of the limits registered for manifest frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy, registering the preset first
// when nothing is configured.
func ManifestFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return manifestDefault.Limits(options...)
}
