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
)

func TestTargetSelection_SelectsTheTreeByDefault(t *testing.T) {
	t.Parallel()

	var selection TargetSelection
	for kind := ComponentPage; kind <= ComponentPDF; kind++ {
		assert.Equal(t, TargetTree, selection.For(kind), "kind %s", kind)
	}
	assert.Equal(t, AllKinds, selection.KindsUsing(TargetTree))
	assert.Equal(t, TargetTree, selection.For(ComponentKind(0)))
	assert.Equal(t, TargetTree, selection.For(ComponentKind(99)))
}

func TestTargetSelection_WithChangesOnlyTheNamedKinds(t *testing.T) {
	t.Parallel()

	var original TargetSelection
	changed := original.With(TargetHTML, KindsOf(ComponentPage, ComponentPartial))

	assert.Equal(t, TargetHTML, changed.For(ComponentPage))
	assert.Equal(t, TargetHTML, changed.For(ComponentPartial))
	assert.Equal(t, TargetTree, changed.For(ComponentEmail))
	assert.Equal(t, TargetTree, changed.For(ComponentPDF))
	assert.Equal(t, KindsOf(ComponentPage, ComponentPartial), changed.KindsUsing(TargetHTML))
	assert.Equal(t, KindsOf(ComponentEmail, ComponentPDF), changed.KindsUsing(TargetTree))
	assert.Equal(t, TargetTree, original.For(ComponentPage), "With returns a copy")
}

func TestTarget_StringNamesTheTarget(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "tree", TargetTree.String())
	assert.Equal(t, "html", TargetHTML.String())
	assert.Equal(t, "unknown", Target(9).String())
}
