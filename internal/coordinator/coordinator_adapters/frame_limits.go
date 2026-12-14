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

package coordinator_adapters

import (
	"cmp"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

// FrameLimits bounds the persisted annotation entry frames.
type FrameLimits struct {
	// MaxEntryBytes bounds one uncompressed entry frame. Zero or negative uses the store's
	// default entry size.
	MaxEntryBytes int64

	// MaxStringBytes limits one string inside an entry frame. Zero or negative uses the
	// default, which bounds strings only by the frame size.
	MaxStringBytes int64

	// MaxDepth limits how deeply an entry frame may nest. Zero keeps the depth a persisted
	// render summary needs.
	MaxDepth uint32
}

var (
	// annotationEntryDefault holds the limits registered for annotation entry frames.
	annotationEntryDefault = pwkframe.NewRootDefault(annotation_entry_pwk.SetAnnotationEntryDefaultLimits,
		func() *wire.VerifyLimits { return annotationEntryLimits(FrameLimits{}) })
)

// ConfigureFrameLimits registers the verification limits of annotation entry frames.
//
// An entry needs a valid checksum and the reader's exact schema, so an entry written by
// another build reads as a miss. Writers check entries against the same limits. The
// default limits apply on first use when nothing calls it.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
func ConfigureFrameLimits(limits FrameLimits) {
	annotationEntryDefault.Set(annotationEntryLimits(limits))
}

// AnnotationEntryFrameLimits returns a copy of the limits registered for annotation entry
// frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func AnnotationEntryFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return annotationEntryDefault.Limits(options...)
}

// annotationEntryLimits returns the verification limits of annotation entry frames.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
//
// Returns *wire.VerifyLimits which requires a checksum and the exact schema.
func annotationEntryLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := cmp.Or(max(limits.MaxEntryBytes, 0), defaultMaxAnnotationEntryBytes)
	return pwkframe.CacheLimits(
		wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)),
		wire.WithMaxDepth(cmp.Or(limits.MaxDepth, maxPersistedPureSummaryDepth+1)),
		wire.WithMaxStringBytes(safeconv.Int64ToUint32(max(limits.MaxStringBytes, 0))),
	)
}
