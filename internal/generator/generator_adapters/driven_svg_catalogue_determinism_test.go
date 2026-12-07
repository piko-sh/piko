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
	"fmt"
	"html"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	catalogueDeterminismRepeats = 6
)

type catalogueLoad struct {
	snapshot *midend_dto.SVGCatalogueSnapshot
	digests  map[string]string
	err      string
}

func writeDeterminismCatalogue(t *testing.T, projectDirectory string, attributeValue string, text string) []string {
	t.Helper()
	escapedValue := html.EscapeString(attributeValue)
	escapedText := html.EscapeString(text)
	files := map[string]string{
		"icons/a.svg":        fmt.Sprintf(`<svg viewBox="0 0 24 24" data-label="%s" class="icon %s"><title>%s</title><path d="M0 0h24"/></svg>`, escapedValue, escapedValue, escapedText),
		"icons/b.svg":        fmt.Sprintf(`<svg viewBox="0 0 16 16" aria-label="%s"><defs><linearGradient id="g"><stop offset="0%%"/></linearGradient></defs><rect fill="url(#g)" width="16" height="16"/></svg>`, escapedValue),
		"icons/c.svg":        testArrowSVG,
		"icons/nested/d.svg": fmt.Sprintf(`<svg viewBox="0 0 8 8" title="%s"><circle r="4"/></svg>`, escapedText),
		"icons/broken.svg":   `<svg viewBox="0 0 24 24"><path d="M0 0"></g>` + escapedText + `</svg>`,
		"other/e.svg":        testStarSVG,
	}
	staticPaths := make([]string, 0, len(files)+1)
	for relativePath, content := range files {
		writeTestSVGFile(t, projectDirectory, relativePath, content)
		staticPaths = append(staticPaths, "@/"+relativePath)
	}
	staticPaths = append(staticPaths, "@/icons/missing.svg")
	slices.Sort(staticPaths)
	return staticPaths
}

func loadDeterminismCatalogue(
	t *testing.T,
	adapter *SVGCatalogueAdapter,
	staticPaths []string,
	dynamicDirectories []string,
	project bool,
) catalogueLoad {
	t.Helper()
	load := adapter.LoadSnapshot
	if project {
		load = adapter.LoadProjectSnapshot
	}
	snapshot, digests, err := load(t.Context(), staticPaths, dynamicDirectories)
	result := catalogueLoad{snapshot: snapshot, digests: digests}
	if err != nil {
		result.err = err.Error()
	}
	return result
}

func assertCatalogueIsDeterministic(t *testing.T, seed uint64, attributeValue string, text string) {
	t.Helper()
	for _, options := range [][]SVGCatalogueOption{
		nil,
		{WithSVGMaxEntries(3), WithSVGMaxDynamicPerPrefix(2), WithSVGMaxProjectSVGs(2)},
	} {
		assertCatalogueIsDeterministicWithOptions(t, seed, attributeValue, text, options)
	}
}

func assertCatalogueIsDeterministicWithOptions(t *testing.T, seed uint64, attributeValue string, text string, options []SVGCatalogueOption) {
	t.Helper()
	projectDirectory := t.TempDir()
	staticPaths := writeDeterminismCatalogue(t, projectDirectory, attributeValue, text)
	dynamicDirectories := []string{"@/icons/", "@/icons/nested/", "@/other"}
	sandbox := openTestReadOnlySandbox(t, projectDirectory)
	random := rand.New(rand.NewPCG(seed, seed^0x5bd1e995))

	for _, project := range []bool{false, true} {
		reference, err := NewSVGCatalogueAdapter(sandbox, options...)
		require.NoError(t, err)
		want := loadDeterminismCatalogue(t, reference, staticPaths, dynamicDirectories, project)
		require.NotNil(t, want.snapshot)
		require.NotEmpty(t, want.snapshot.Assets)

		reused, err := NewSVGCatalogueAdapter(sandbox, options...)
		require.NoError(t, err)
		for repeat := range catalogueDeterminismRepeats {
			shuffledPaths := slices.Clone(staticPaths)
			random.Shuffle(len(shuffledPaths), func(i, j int) { shuffledPaths[i], shuffledPaths[j] = shuffledPaths[j], shuffledPaths[i] })
			shuffledDirectories := slices.Clone(dynamicDirectories)
			random.Shuffle(len(shuffledDirectories), func(i, j int) {
				shuffledDirectories[i], shuffledDirectories[j] = shuffledDirectories[j], shuffledDirectories[i]
			})

			fresh, freshErr := NewSVGCatalogueAdapter(sandbox, options...)
			require.NoError(t, freshErr)
			assert.Equal(t, want, loadDeterminismCatalogue(t, fresh, shuffledPaths, shuffledDirectories, project),
				"a fresh adapter on load %d (project %t) must match the first load", repeat, project)
			assert.Equal(t, want, loadDeterminismCatalogue(t, reused, shuffledPaths, shuffledDirectories, project),
				"a reused adapter on load %d (project %t) must match the first load", repeat, project)
		}
	}
}

func TestSVGCatalogueAdapter_LoadsTheSameSnapshotWhateverThePathOrder(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		attributeValue string
		text           string
	}{
		{name: "plain values", attributeValue: "star", text: "Star"},
		{name: "markup characters", attributeValue: `Tom & "Jerry" <b>`, text: "1 < 2 & 3 > 0"},
		{name: "entity-like text", attributeValue: "&amp;lt; &#39; &notit;", text: "&copy; &#x26;"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assertCatalogueIsDeterministic(t, 1, testCase.attributeValue, testCase.text)
		})
	}
}

func FuzzSVGCatalogueAdapter_LoadsTheSameSnapshotWhateverThePathOrder(f *testing.F) {
	f.Add(uint64(1), "star", "Star")
	f.Add(uint64(2), `Tom & "Jerry" <b>`, "1 < 2 & 3 > 0")
	f.Add(uint64(3), "&amp;lt; &#39; &notit;", "&copy; &#x26;")
	f.Add(uint64(4), "\xff\xfe invalid", "\x00\x01")
	f.Add(uint64(5), "", "")

	f.Fuzz(func(t *testing.T, seed uint64, attributeValue string, text string) {
		if len(attributeValue)+len(text) > 4096 {
			t.Skip("long values add nothing over short ones")
		}
		assertCatalogueIsDeterministic(t, seed, attributeValue, text)
	})
}
