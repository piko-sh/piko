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

package generator_helpers

import (
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSVGCatalogueHelperName(t *testing.T) {
	t.Parallel()

	t.Run("is deterministic and valid Go identifier", func(t *testing.T) {
		t.Parallel()

		first := SVGCatalogueHelperName("@/lib/icons/")
		second := SVGCatalogueHelperName("@/lib/icons/")

		assert.Equal(t, first, second)
		assert.True(t, strings.HasPrefix(first, "LookupSVG_lib_icons_"))
		assert.True(t, token.IsIdentifier(first))
	})

	t.Run("avoids collisions across punctuation variants", func(t *testing.T) {
		t.Parallel()

		slashName := SVGCatalogueHelperName("@/a/b/")
		dashName := SVGCatalogueHelperName("@/a-b/")
		underscoreName := SVGCatalogueHelperName("@/a_b/")

		assert.NotEqual(t, slashName, dashName)
		assert.NotEqual(t, slashName, underscoreName)
		assert.NotEqual(t, dashName, underscoreName)
	})

	t.Run("caps long slugs and falls back to root for empty prefix", func(t *testing.T) {
		t.Parallel()

		longPrefix := "@/" + strings.Repeat("segment/", 20)
		longName := SVGCatalogueHelperName(longPrefix)
		assert.True(t, token.IsIdentifier(longName))
		assert.LessOrEqual(t, len(longName), len(svgHelperPrefix)+svgHelperMaxSlugLen+1+svgHelperHashBytes*2)

		rootName := SVGCatalogueHelperName("@/")
		assert.True(t, strings.HasPrefix(rootName, "LookupSVG_root_"))
		assert.True(t, token.IsIdentifier(rootName))
	})
}
