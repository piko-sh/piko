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

// ComponentVerdict records the compilation output shape chosen for a whole component.
type ComponentVerdict uint8

const (
	// VerdictTree lowers the component to a TreeUnit because TargetTree was selected.
	VerdictTree ComponentVerdict = iota

	// VerdictHTML lowers the component to a flat StreamProgram for direct HTML byte
	// emission.
	VerdictHTML

	// VerdictTreeCachePolicy keeps a TargetHTML component on the tree target because it
	// declares a cache policy and cached ASTs must remain cloneable and serialisable.
	VerdictTreeCachePolicy
)

// PassReport summarises what one midend pass did during compilation.
type PassReport struct {
	// Pass names the pass.
	Pass PassID

	// Rewrites counts the nodes or operations the pass rewrote.
	Rewrites int

	// Refused counts candidates left unchanged because a precondition failed.
	Refused int

	// Ran reports whether the pass executed.
	Ran bool

	// Changed reports whether the pass mutated the compiled unit.
	Changed bool

	// Skipped reports whether the pass was skipped by policy or DisabledPasses.
	Skipped bool
}

// LoweringStats summarises the size and coverage of the lowered output.
type LoweringStats struct {
	// LoweredNodes counts template nodes the compiled body writes itself.
	LoweredNodes int

	// HoleCount counts the holes left to the tree path.
	HoleCount int

	// HoleNodes counts the template nodes inside those holes, including each hole's root.
	HoleNodes int

	// StaticBytes counts total static HTML bytes coalesced into StreamProgram.
	StaticBytes int

	// StaticSVGCount counts <piko:svg> elements lowered statically at build time.
	StaticSVGCount int

	// DynamicSVGCount counts <piko:svg :src> elements lowered to shared lookup helpers.
	DynamicSVGCount int
}

// CompileResult is the immutable output of compiling one component through the midend
// pipeline. It lives for one code generation pass and is never mutated after publication.
type CompileResult struct {
	// Tree holds the normalised template AST, precomputed attribute plans and tree metadata.
	// It is always populated for tree verdicts and may also be present alongside a stream
	// program for verification.
	Tree *TreeUnit

	// Stream holds the flat stream IR when Verdict is VerdictHTML, or nil otherwise.
	Stream *StreamProgram

	// SchemaVersion records the midend IR schema version that produced this result.
	SchemaVersion string

	// PassReports lists per-pass execution summaries in table order.
	PassReports []PassReport

	// Remarks holds opt-in compiler remarks, or nil when remark collection is disabled or
	// empty.
	Remarks []Remark

	// Stats summarises node lowering and static byte counts.
	Stats LoweringStats

	// RemarksDropped counts remarks discarded because the per-component cap was reached.
	RemarksDropped int

	// Target is the requested back-end target for this component.
	Target Target

	// Verdict is the effective output shape chosen for this component.
	Verdict ComponentVerdict
}

// String returns the verdict's name.
//
// Returns string which is "tree", "html", "tree (cache policy)" or "unknown".
func (verdict ComponentVerdict) String() string {
	switch verdict {
	case VerdictTree:
		return "tree"
	case VerdictHTML:
		return "html"
	case VerdictTreeCachePolicy:
		return "tree (cache policy)"
	default:
		return "unknown"
	}
}
