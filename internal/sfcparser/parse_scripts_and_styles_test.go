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

package sfcparser_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sfcparser"
)

func FuzzParseScriptsAndStylesMatchesParse(f *testing.F) {
	fixtures, err := filepath.Glob(filepath.Join("testdata", "*.pk"))
	require.NoError(f, err)
	for _, fixture := range fixtures {
		data, err := os.ReadFile(fixture)
		require.NoError(f, err)
		f.Add(data)
	}
	f.Add([]byte(`<template><div>{{ a }}</div></template><script type="application/x-go">package main</script>`))
	f.Add([]byte(`<template></template><template p-x="1"><p>second</p></template><script>s</script>`))
	f.Add([]byte(`<TEMPLATE><Template><p>nested</p></TEMPLATE></Template><STYLE>a{}</STYLE>`))
	f.Add([]byte(`<i18n>{"a":1}</i18n><piko:timeline media="x">t</piko:timeline><script>z</script>`))
	f.Add([]byte("<template><!-- never closed <script>x</script>"))
	f.Add([]byte("<template>\n\xff\x80</template><script"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, input []byte) {
		full, fullErr := sfcparser.Parse(input)
		partial, partialErr := sfcparser.ParseScriptsAndStyles(input)
		require.Equal(t, fullErr == nil, partialErr == nil)
		if fullErr != nil {
			return
		}
		assert.Equal(t, full.Scripts, partial.Scripts)
		assert.Equal(t, full.Styles, partial.Styles)
		assert.Equal(t, full.Diagnostics, partial.Diagnostics)
		assert.Equal(t, full.TemplateAttributes, partial.TemplateAttributes)
		assert.Equal(t, full.TemplateLocation, partial.TemplateLocation)
		assert.Empty(t, partial.Template)
		require.Len(t, partial.I18nBlocks, len(full.I18nBlocks))
		require.Len(t, partial.Timelines, len(full.Timelines))
		for index := range full.I18nBlocks {
			assert.Equal(t, full.I18nBlocks[index].Location, partial.I18nBlocks[index].Location)
			assert.Empty(t, partial.I18nBlocks[index].Content)
		}
	})
}
