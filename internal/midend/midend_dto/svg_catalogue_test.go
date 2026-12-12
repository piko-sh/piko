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

func TestSVGCatalogueSnapshot_LookupAndDynamicDirectory(t *testing.T) {
	t.Parallel()

	var nilSnapshot *SVGCatalogueSnapshot
	assert.False(t, nilSnapshot.Lookup("@/icons/star.svg").Found)
	_, ok := nilSnapshot.LookupDynamicDirectory("@/icons/")
	assert.False(t, ok)

	star := SVGAssetEntry{
		AssetID:      "@/icons/star.svg",
		EscapedID:    "icon-star",
		Digest:       "abc123",
		OpenTagAttrs: `viewBox="0 0 24 24"`,
		SymbolMarkup: `<symbol id="icon-star"></symbol>`,
		ViewBox:      "0 0 24 24",
		Valid:        true,
	}

	snapshot := &SVGCatalogueSnapshot{
		Assets: map[string]SVGAssetEntry{
			"@/icons/star.svg": star,
		},
		DynamicDirectories: map[string]SVGDynamicDirectoryEntry{
			"@/icons/": {
				DirectoryPrefix: "@/icons/",
				HelperName:      "LookupSVG_icons",
				DirectoryDigest: "dir-digest",
				Entries:         []SVGAssetEntry{star},
			},
		},
		TotalBytes:          512,
		MaxEntries:          4096,
		MaxDynamicPerPrefix: 256,
	}

	hit := snapshot.Lookup("@/icons/star.svg")
	require.True(t, hit.Found)
	assert.Equal(t, star, hit.Entry)

	miss := snapshot.Lookup("@/icons/missing.svg")
	assert.False(t, miss.Found)

	directoryHit, directoryOK := snapshot.LookupDynamicDirectory("@/icons/")
	require.True(t, directoryOK)
	assert.Equal(t, "LookupSVG_icons", directoryHit.HelperName)
	require.Len(t, directoryHit.Entries, 1)

	_, directoryMissing := snapshot.LookupDynamicDirectory("@/other/")
	assert.False(t, directoryMissing)
}
