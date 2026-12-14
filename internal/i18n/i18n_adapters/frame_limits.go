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

package i18n_adapters

import (
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

// FrameLimits bounds the binary translation manifest.
type FrameLimits struct {
	// MaxManifestBytes is the largest manifest written or read. Zero or negative uses the
	// default, ManifestMaxBytes.
	MaxManifestBytes int64
}

var (
	// i18nManifestDefault holds the limits registered for translation manifest frames.
	i18nManifestDefault = pwkframe.NewRootDefault(i18n_pwk.SetI18nManifestDefaultLimits,
		func() *wire.VerifyLimits { return i18nManifestLimits(FrameLimits{}) })
)

// ConfigureFrameLimits registers the verification limits of the translation manifest.
//
// A manifest needs a valid checksum and the reader's exact schema. The encoder checks
// every manifest against the same limits, so a manifest the server could not load fails
// the build instead. The default limits apply on first use when nothing calls it.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
func ConfigureFrameLimits(limits FrameLimits) {
	i18nManifestDefault.Set(i18nManifestLimits(limits))
}

// i18nManifestLimits returns the verification limits of translation manifest frames.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
//
// Returns *wire.VerifyLimits which requires a checksum and the exact schema.
func i18nManifestLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := cmp.Or(max(limits.MaxManifestBytes, 0), ManifestMaxBytes)
	return pwkframe.BuildOutputLimits(wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)))
}

// ManifestFrameLimits returns a copy of the limits registered for translation manifest
// frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy, based on the standard limits
// until ConfigureFrameLimits runs.
func ManifestFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return i18nManifestDefault.Limits(options...)
}
