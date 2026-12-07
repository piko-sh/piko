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

package midend_dto

import (
	"slices"
)

const (
	// DefaultMaxRemarks is the default per-component cap on collected compiler remarks when
	// remark collection is enabled.
	DefaultMaxRemarks = 256
)

// RemarkKind classifies the outcome recorded by a compiler remark.
type RemarkKind uint8

const (
	// RemarkApplied records that a pass applied an optimisation or lowering.
	RemarkApplied RemarkKind = iota

	// RemarkMissed records that an optimisation candidate did not qualify.
	RemarkMissed

	// RemarkFallback records that lowering fell back to a runtime helper or tree hole.
	RemarkFallback

	// RemarkSkipped records that a pass or node was skipped by policy or a precondition.
	RemarkSkipped

	// RemarkInfo records informational compiler context.
	RemarkInfo
)

// Remark records one opt-in diagnostic note emitted by a midend pass.
type Remark struct {
	// Pass names the pass that emitted the remark.
	Pass PassID

	// Code is a short machine-readable identifier for the remark reason.
	Code string

	// SourcePath is the template source path, when known.
	SourcePath string

	// Detail holds a short human-readable explanation.
	Detail string

	// Line is the 1-based source line number, or zero when unknown.
	Line int

	// Column is the 1-based source column number, or zero when unknown.
	Column int

	// Kind classifies the remark outcome.
	Kind RemarkKind
}

// RemarkSink collects opt-in compiler remarks up to a bounded capacity. When disabled, it
// allocates nothing and discards every remark.
type RemarkSink struct {
	// remarks stores collected remarks up to maxRemarks.
	remarks []Remark

	// maxRemarks is the maximum number of remarks retained.
	maxRemarks int

	// dropped counts remarks discarded after reaching maxRemarks.
	dropped int

	// enabled reports whether the sink records remarks.
	enabled bool
}

// NewRemarkSink creates a bounded remark collector.
//
// When enabled is false, no backing slice is allocated. When enabled is true and
// maxRemarks is zero or negative, DefaultMaxRemarks is used.
//
// Takes enabled (bool) which turns collection on or off.
// Takes maxRemarks (int) which caps retained remarks.
//
// Returns *RemarkSink which is ready for use by midend passes.
func NewRemarkSink(enabled bool, maxRemarks int) *RemarkSink {
	if !enabled {
		return &RemarkSink{
			remarks:    nil,
			maxRemarks: 0,
			dropped:    0,
			enabled:    false,
		}
	}
	if maxRemarks <= 0 {
		maxRemarks = DefaultMaxRemarks
	}
	return &RemarkSink{
		remarks:    nil,
		maxRemarks: maxRemarks,
		dropped:    0,
		enabled:    true,
	}
}

// Enabled reports whether remark collection is active.
//
// Returns bool which is false for a nil or disabled sink.
func (sink *RemarkSink) Enabled() bool {
	return sink != nil && sink.enabled
}

// Add records a remark when the sink is enabled and below its cap. Remarks beyond the cap
// increment the dropped counter.
//
// Takes remark (Remark) which is the compiler remark to record.
func (sink *RemarkSink) Add(remark Remark) {
	if sink == nil || !sink.enabled {
		return
	}
	if len(sink.remarks) >= sink.maxRemarks {
		sink.dropped++
		return
	}
	sink.remarks = append(sink.remarks, remark)
}

// Remarks returns a copy of all retained remarks.
//
// Returns []Remark which is nil when the sink is nil or empty.
func (sink *RemarkSink) Remarks() []Remark {
	if sink == nil || len(sink.remarks) == 0 {
		return nil
	}
	return slices.Clone(sink.remarks)
}

// Count returns the number of retained remarks.
//
// Returns int which is zero for a nil or empty sink.
func (sink *RemarkSink) Count() int {
	if sink == nil {
		return 0
	}
	return len(sink.remarks)
}

// Dropped returns the number of remarks discarded after reaching the cap.
//
// Returns int which is zero for a nil sink or when the cap was not reached.
func (sink *RemarkSink) Dropped() int {
	if sink == nil {
		return 0
	}
	return sink.dropped
}

// MaxRemarks returns the configured remark cap.
//
// Returns int which is zero for a nil or disabled sink.
func (sink *RemarkSink) MaxRemarks() int {
	if sink == nil {
		return 0
	}
	return sink.maxRemarks
}

// String returns the remark kind's name.
//
// Returns string which is "applied", "missed", "fallback", "skipped", "info" or
// "unknown".
func (k RemarkKind) String() string {
	switch k {
	case RemarkApplied:
		return "applied"
	case RemarkMissed:
		return "missed"
	case RemarkFallback:
		return "fallback"
	case RemarkSkipped:
		return "skipped"
	case RemarkInfo:
		return "info"
	default:
		return "unknown"
	}
}
