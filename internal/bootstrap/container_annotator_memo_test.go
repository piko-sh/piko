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

package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWithAnnotatorMemoLimitsSetsTheAnnotatorBounds(t *testing.T) {
	t.Parallel()

	limits := AnnotatorMemoLimits{
		VirtualisedComponentBytes: 1 << 20,
		CollectionExpansions:      8,
		ComponentFacts:            16,
		ComponentParseFailures:    4,
		VirtualisedComponents:     32,
		ParsedComponents:          64,
	}
	container := NewContainer(WithAnnotatorMemoLimits(limits))

	assert.Equal(t, limits, container.annotatorMemoLimits)
	assert.Len(t, container.annotatorMemoLimits.serviceOptions(), 4)
	assert.Len(t, container.annotatorMemoLimits.componentCacheOptions(), 1)
}

func TestAnnotatorMemoLimitsKeepTheDefaultsForNonPositiveFields(t *testing.T) {
	t.Parallel()

	limits := AnnotatorMemoLimits{CollectionExpansions: -1, ParsedComponents: -1}

	assert.Empty(t, limits.serviceOptions())
	assert.Empty(t, limits.componentCacheOptions())
	assert.Len(t, AnnotatorMemoLimits{VirtualisedComponentBytes: 1}.serviceOptions(), 1, "either virtualisation bound sets both")
}
