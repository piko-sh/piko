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

package annotator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPhase1Projection_EqualComparesFieldsNotTheirJoinedDigest(t *testing.T) {
	t.Parallel()

	first := Phase1Projection{CollectionName: "a\x1fb", CollectionProvider: "c"}
	second := Phase1Projection{CollectionName: "a", CollectionProvider: "b\x1fc"}

	assert.Equal(t, first.Digest(), second.Digest(), "the fixture's digests collide")
	assert.False(t, first.Equal(second), "different projections are never equal")
}

func TestPhase1Projection_EqualIgnoresAliasOrder(t *testing.T) {
	t.Parallel()

	visible, hidden := true, false
	first := Phase1Projection{TemplateAliases: []string{"strings", "piko"}, Visibility: &visible}
	second := Phase1Projection{TemplateAliases: []string{"piko", "strings"}, Visibility: &visible}

	assert.True(t, first.Equal(second))
	second.Visibility = &hidden
	assert.False(t, first.Equal(second))
	second.Visibility = nil
	assert.False(t, first.Equal(second))
}
