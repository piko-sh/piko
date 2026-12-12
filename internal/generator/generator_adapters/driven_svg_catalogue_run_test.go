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
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	svgRunFixtureDirectory  = "../../../examples/scenarios/019_m3e_components/src"
	svgRunFixtureModuleName = "testmodule"
)

var (
	svgRunSourceAttribute = regexp.MustCompile(`<piko:svg[^>]*\bsrc="([^"]+\.svg)"`)
)

func TestSVGCatalogueAdapter_ParsesEachSVGOncePerGeneratorRun(t *testing.T) {
	t.Parallel()

	sourcesByComponent := componentSVGSources(t, svgRunFixtureDirectory)
	require.Greater(t, len(sourcesByComponent), 10, "the fixture must have many components referencing SVGs")

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, svgRunFixtureDirectory), WithSVGModuleName(svgRunFixtureModuleName))
	require.NoError(t, err)
	var minifyCalls atomic.Int64
	adapter.minifyFunc = func(raw []byte) ([]byte, error) {
		minifyCalls.Add(1)
		return svgCatalogueMinifier.Bytes(svgMimeType, raw)
	}

	distinct := make(map[string]struct{})
	references := 0
	symbolsByAsset := make(map[string]string)
	for _, sources := range sourcesByComponent {
		snapshot, _, err := adapter.LoadSnapshot(t.Context(), sources, nil)
		require.NoError(t, err)
		require.NotNil(t, snapshot)
		for _, source := range sources {
			distinct[source] = struct{}{}
			references++
		}
		for _, entry := range snapshot.Assets {
			require.True(t, entry.Valid, "%s must parse", entry.AssetID)
			if previous, seen := symbolsByAsset[entry.AssetID]; seen {
				require.Equal(t, previous, entry.SymbolMarkup, "every component must receive the same sprite for %s", entry.AssetID)
				continue
			}
			symbolsByAsset[entry.AssetID] = entry.SymbolMarkup
		}
	}

	require.Greater(t, references, len(distinct), "the fixture must reference some icons from several components")
	assert.Equal(t, int64(len(distinct)), minifyCalls.Load(),
		"%d components made %d references to %d distinct SVGs; each SVG must be parsed and minified once per run",
		len(sourcesByComponent), references, len(distinct))

	for source := range distinct {
		fresh, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, svgRunFixtureDirectory), WithSVGModuleName(svgRunFixtureModuleName))
		require.NoError(t, err)
		snapshot, _, err := fresh.LoadSnapshot(t.Context(), []string{source}, nil)
		require.NoError(t, err)
		for _, entry := range snapshot.Assets {
			assert.Equal(t, entry.SymbolMarkup, symbolsByAsset[entry.AssetID], "the run's sprite for %s must match a fresh parse", entry.AssetID)
		}
	}
}

func componentSVGSources(t *testing.T, projectDirectory string) map[string][]string {
	t.Helper()

	sourcesByComponent := make(map[string][]string)
	err := filepath.WalkDir(projectDirectory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".pk") && !strings.HasSuffix(path, ".pkc") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var sources []string
		for _, match := range svgRunSourceAttribute.FindAllStringSubmatch(string(content), -1) {
			sources = append(sources, match[1])
		}
		if len(sources) == 0 {
			return nil
		}
		slices.Sort(sources)
		sourcesByComponent[path] = slices.Compact(sources)
		return nil
	})
	require.NoError(t, err)
	return sourcesByComponent
}
