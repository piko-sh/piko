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

package storage_schema

import (
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/storage/storage_schema/storage_meta_pwk"
	"piko.sh/safeconv"
)

const (
	// DefaultMaxObjectMetadataBytes sets the default 1 MiB limit for a metadata sidecar.
	DefaultMaxObjectMetadataBytes int64 = 1 << 20

	// DefaultMaxTransformerChainBytes sets the default 16 KiB limit for a chain frame.
	DefaultMaxTransformerChainBytes int64 = 16 << 10
)

// FrameLimits bounds the metadata frames the storage layer keeps beside stored objects.
//
// Non-positive limits use the defaults.
type FrameLimits struct {
	// MaxObjectMetadataBytes limits the size of a metadata sidecar frame.
	MaxObjectMetadataBytes int64

	// MaxTransformerChainBytes limits the size of a chain frame before base64url encoding.
	MaxTransformerChainBytes int64
}

var (
	// objectMetadataDefault holds the limits registered for object metadata frames.
	objectMetadataDefault = pwkframe.NewRootDefault(storage_meta_pwk.SetObjectMetadataDefaultLimits,
		func() *wire.VerifyLimits { return objectMetadataLimits(FrameLimits{}) })

	// transformerChainDefault holds the limits registered for transformer chain frames.
	transformerChainDefault = pwkframe.NewRootDefault(storage_meta_pwk.SetTransformerChainDefaultLimits,
		func() *wire.VerifyLimits { return transformerChainLimits(FrameLimits{}) })
)

// ConfigureFrameLimits sets the verification limits for storage metadata.
//
// Readers and writers share the limits and require valid checksums.
//
// Takes limits (FrameLimits) which sets the metadata and transformer chain size limits.
func ConfigureFrameLimits(limits FrameLimits) {
	objectMetadataDefault.Set(objectMetadataLimits(limits))
	transformerChainDefault.Set(transformerChainLimits(limits))
}

// ObjectMetadataFrameLimits copies the registered object metadata limits.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func ObjectMetadataFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return objectMetadataDefault.Limits(options...)
}

// TransformerChainFrameLimits copies the registered transformer chain limits.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TransformerChainFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return transformerChainDefault.Limits(options...)
}

// objectMetadataLimits returns the verification limits of object metadata frames.
//
// Takes limits (FrameLimits) which sets the maximum metadata frame size.
//
// Returns *wire.VerifyLimits which requires a checksum and bounds the frame size.
func objectMetadataLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := cmp.Or(max(limits.MaxObjectMetadataBytes, 0), DefaultMaxObjectMetadataBytes)
	return pwkframe.PersistedLimits(wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)))
}

// transformerChainLimits returns the verification limits of transformer chain frames.
//
// Takes limits (FrameLimits) which sets the maximum transformer chain frame size.
//
// Returns *wire.VerifyLimits which requires a checksum and bounds the frame size and the
// number of names.
func transformerChainLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := cmp.Or(max(limits.MaxTransformerChainBytes, 0), DefaultMaxTransformerChainBytes)
	return pwkframe.PersistedLimits(
		wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)),
		wire.WithMaxSliceLength(maxTransformerChainNames))
}
