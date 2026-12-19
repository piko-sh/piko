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

package inspector_adapters

import (
	"cmp"
	"sync/atomic"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/piko/internal/pwkframe"
)

// FrameLimits bounds the frames the persisted type cache writes and reads.
type FrameLimits struct {
	// MaxFileBytes limits each cache file and uncompressed frame to the given size, or 256
	// MiB when non-positive.
	MaxFileBytes int64
}

var (
	// typeDataDefault holds the limits registered for cached type data frames.
	typeDataDefault = pwkframe.NewRootDefault(type_data_pwk.SetTypeDataDefaultLimits,
		func() *wire.VerifyLimits { return typeDataLimits(FrameLimits{}) })

	// typeCacheHeaderDefault holds the limits registered for cache header frames.
	typeCacheHeaderDefault = pwkframe.NewRootDefault(type_data_pwk.SetTypeCacheHeaderDefaultLimits,
		func() *wire.VerifyLimits { return typeCacheHeaderLimits(FrameLimits{}) })

	// registeredFileBytes stores the configured file size limit, or zero before
	// configuration.
	registeredFileBytes atomic.Int64
)

// ConfigureFrameLimits sets the size limits for type cache files and frames.
//
// Readers and writers require a valid checksum and an exact schema match. Embedded
// bundles have separate limits.
//
// Takes limits (FrameLimits) which sets the maximum size or selects the default when
// MaxFileBytes is non-positive.
func ConfigureFrameLimits(limits FrameLimits) {
	typeDataDefault.Set(typeDataLimits(limits))
	typeCacheHeaderDefault.Set(typeCacheHeaderLimits(limits))
	registeredFileBytes.Store(maxCacheFileBytes(limits))
}

// TypeDataFrameLimits returns a copy of the limits registered for type data frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TypeDataFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return typeDataDefault.Limits(options...)
}

// TypeCacheHeaderFrameLimits returns a copy of the limits registered for type cache
// header frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TypeCacheHeaderFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return typeCacheHeaderDefault.Limits(options...)
}

// typeDataLimits sets verification limits for cached type data frames.
//
// Takes limits (FrameLimits) which sets the maximum frame size.
//
// Returns *wire.VerifyLimits which requires a checksum and an exact schema match.
func typeDataLimits(limits FrameLimits) *wire.VerifyLimits {
	return pwkframe.CacheLimits(typeDataSizeLimits(maxCacheFileBytes(limits))...)
}

// typeCacheHeaderLimits sets verification limits for cache header frames.
//
// Takes limits (FrameLimits) which sets the maximum frame size.
//
// Returns *wire.VerifyLimits which bounds strings and requires a checksum and an exact
// schema match.
func typeCacheHeaderLimits(limits FrameLimits) *wire.VerifyLimits {
	return pwkframe.CacheLimits(append(typeDataSizeLimits(maxCacheFileBytes(limits)),
		wire.WithMaxStringBytes(maxTypeCacheHeaderStringBytes))...)
}

// maxCacheFileBytes resolves the cache file size limit.
//
// Takes limits (FrameLimits) which supplies the configured maximum.
//
// Returns int64 which is MaxFileBytes when positive or the default size in bytes
// otherwise.
func maxCacheFileBytes(limits FrameLimits) int64 {
	return cmp.Or(max(limits.MaxFileBytes, 0), defaultTypeCacheMaxFileBytes)
}

// registeredMaxCacheFileBytes looks up the current file size limit.
//
// Returns int64 which is the limit in bytes or the default before configuration.
func registeredMaxCacheFileBytes() int64 {
	return cmp.Or(registeredFileBytes.Load(), defaultTypeCacheMaxFileBytes)
}
