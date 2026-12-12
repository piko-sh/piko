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
package generator_adapters

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	minifyMaxInputBytes = 1 << 20
	minifyRepeats       = 3
	spareCapacityFill   = 0xA5
)

var (
	minifyCachedSVGInputs = []string{
		testStarSVG,
		testArrowSVG,
		testGradientSVG,
		testMalformedSVG,
		`<svg viewBox="0 0 10 10"><path d="M 0.000 0.000 L 10.000 10.000 Z"/><!-- note --></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><g><circle cx="5.00" cy="5.00" r="2.50"/></g></svg>`,
		`<svg><style>.a{fill:#ff0000}</style><text>a &amp; b</text></svg>`,
	}
)

func TestSVGCatalogueAdapter_MinifyLeavesTheCachedBytesUnchanged(t *testing.T) {
	t.Parallel()

	for _, svg := range minifyCachedSVGInputs {
		for _, spare := range []int{0, 1, 16, 64, len(svg), 2 * len(svg)} {
			assertMinifyLeavesCachedBytesUnchanged(t, svg, spare)
		}
	}
}

func FuzzSVGCatalogueAdapter_MinifyLeavesTheCachedBytesUnchanged(f *testing.F) {
	for index, svg := range minifyCachedSVGInputs {
		f.Add(svg, uint16(index*len(svg)))
	}

	f.Fuzz(func(t *testing.T, svg string, spare uint16) {
		assertMinifyLeavesCachedBytesUnchanged(t, svg, int(spare))
	})
}

func assertMinifyLeavesCachedBytesUnchanged(t *testing.T, svg string, spare int) {
	t.Helper()
	cached := make([]byte, len(svg), len(svg)+spare)
	copy(cached, svg)
	backing := cached[:cap(cached)]
	for index := len(svg); index < len(backing); index++ {
		backing[index] = spareCapacityFill
	}
	before := bytes.Clone(backing)

	adapter := DisabledSVGCatalogue()
	first := adapter.minifyAndReparseSVG(t.Context(), "fuzzed", cached, minifyMaxInputBytes, nil)
	for range minifyRepeats {
		again := adapter.minifyAndReparseSVG(t.Context(), "fuzzed", cached, minifyMaxInputBytes, nil)
		assert.Equal(t, first, again, "minifying the same cached bytes must give the same result for %q", svg)
	}
	assert.Equal(t, before, backing, "minifying must not write into the cached bytes or their spare capacity for %q", svg)
}
