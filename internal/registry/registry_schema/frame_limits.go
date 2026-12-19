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
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
	"piko.sh/safeconv"
)

const (
	// DefaultMaxMetadataBytes sets the default 64 MiB limit for a registry frame.
	DefaultMaxMetadataBytes int64 = 64 << 20
)

// FrameLimits bounds the registry metadata frames stored in database rows.
//
// Non-positive limits use the defaults.
type FrameLimits struct {
	// MaxMetadataBytes limits the size of an artefact metadata or profile settings frame.
	MaxMetadataBytes int64
}

var (
	// artefactMetaDefault holds the limits registered for artefact metadata frames.
	artefactMetaDefault = pwkframe.NewRootDefault(artefact_meta_pwk.SetArtefactMetadataDefaultLimits,
		func() *wire.VerifyLimits { return metadataLimits(FrameLimits{}) })

	// profileSettingsDefault holds the limits registered for profile settings frames.
	profileSettingsDefault = pwkframe.NewRootDefault(artefact_meta_pwk.SetProfileSettingsDefaultLimits,
		func() *wire.VerifyLimits { return metadataLimits(FrameLimits{}) })
)

// ConfigureFrameLimits sets the verification limits for registry metadata.
//
// Readers and writers share the limits and require checksums. Readers accept
// compatible schema revisions because stored rows can outlive the build that wrote them.
//
// Takes limits (FrameLimits) which sets the maximum frame size.
func ConfigureFrameLimits(limits FrameLimits) {
	artefactMetaDefault.Set(metadataLimits(limits))
	profileSettingsDefault.Set(metadataLimits(limits))
}

// ArtefactMetaFrameLimits copies the registered artefact metadata limits.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func ArtefactMetaFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return artefactMetaDefault.Limits(options...)
}

// ProfileSettingsFrameLimits copies the registered profile settings limits.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func ProfileSettingsFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return profileSettingsDefault.Limits(options...)
}

// metadataLimits returns the verification limits of registry metadata frames.
//
// Takes limits (FrameLimits) which sets the maximum frame size.
//
// Returns *wire.VerifyLimits which requires a checksum, bounds the frame size and accepts
// compatible schema revisions.
func metadataLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := cmp.Or(max(limits.MaxMetadataBytes, 0), DefaultMaxMetadataBytes)
	return pwkframe.PersistedLimits(wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)))
}
