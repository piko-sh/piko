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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemarkSink_NilAndDisabledBehaviour(t *testing.T) {
	t.Parallel()

	var nilSink *RemarkSink
	assert.False(t, nilSink.Enabled())
	assert.Equal(t, 0, nilSink.Count())
	assert.Equal(t, 0, nilSink.Dropped())
	assert.Equal(t, 0, nilSink.MaxRemarks())
	assert.Nil(t, nilSink.Remarks())
	nilSink.Add(Remark{Pass: PassLowerStreamIR, Code: "hole"})

	disabled := NewRemarkSink(false, 10)
	assert.False(t, disabled.Enabled())
	assert.Equal(t, 0, disabled.MaxRemarks())
	disabled.Add(Remark{Pass: PassLowerStreamIR, Code: "hole"})
	assert.Equal(t, 0, disabled.Count())
	assert.Equal(t, 0, disabled.Dropped())
	assert.Nil(t, disabled.Remarks())
}

func TestRemarkSink_EnforcesCapAndReturnsCopy(t *testing.T) {
	t.Parallel()

	defaultCap := NewRemarkSink(true, 0)
	assert.True(t, defaultCap.Enabled())
	assert.Equal(t, DefaultMaxRemarks, defaultCap.MaxRemarks())

	sink := NewRemarkSink(true, 2)
	assert.Equal(t, 2, sink.MaxRemarks())

	first := Remark{Pass: PassLowerStreamIR, Code: "tree-hole", Kind: RemarkFallback, Line: 12, Column: 4}
	second := Remark{Pass: PassFoldClassObjects, Code: "class-folded", Kind: RemarkApplied, Line: 20, Column: 8}
	third := Remark{Pass: PassFoldStyleObjects, Code: "style-missed", Kind: RemarkMissed, Line: 30, Column: 2}

	sink.Add(first)
	sink.Add(second)
	sink.Add(third)

	assert.Equal(t, 2, sink.Count())
	assert.Equal(t, 1, sink.Dropped())

	remarks := sink.Remarks()
	require.Len(t, remarks, 2)
	assert.Equal(t, first, remarks[0])
	assert.Equal(t, second, remarks[1])

	remarks[0].Code = "mutated"
	assert.Equal(t, "tree-hole", sink.Remarks()[0].Code, "Remarks must return a copy")
}

func TestRemarkKind_StringNamesAllKinds(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "applied", RemarkApplied.String())
	assert.Equal(t, "missed", RemarkMissed.String())
	assert.Equal(t, "fallback", RemarkFallback.String())
	assert.Equal(t, "skipped", RemarkSkipped.String())
	assert.Equal(t, "info", RemarkInfo.String())
	assert.Equal(t, "unknown", RemarkKind(99).String())
}
