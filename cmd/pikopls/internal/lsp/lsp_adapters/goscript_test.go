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

package lsp_adapters

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/sfcparser"
)

func TestGoScriptLanguage_AnswersInHostOffsets(t *testing.T) {
	source, err := os.ReadFile("../../../../../gs/goscriptc/testdata/01_counter/component.pkc")
	require.NoError(t, err)
	text := string(source)
	parsed, err := sfcparser.Parse(source)
	require.NoError(t, err)
	script, ok := parsed.GSScript()
	require.True(t, ok)

	language, err := NewGoScriptLanguage()
	require.NoError(t, err)
	defer func() { require.NoError(t, language.Close()) }()
	_, registered := clientscript.Default().Lookup(sfcparser.LangGS)
	assert.True(t, registered, "page analyses compile lang=\"gs\" through the registry while the server runs")

	request := &clientscript.Request{
		Attributes: script.Attributes, SourcePath: "/project/components/gs-counter.pkc", HostText: text,
		Content: script.Content, ContentLocation: script.ContentLocation, TagName: "gs-counter",
	}
	use := strings.Index(text, "c.state.Count++") + len("c.state.")
	hover, at, ok, err := language.Hover(t.Context(), request, use+1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Contains(t, hover, "Count")
	assert.Equal(t, use, at.Start)

	definition, ok, err := language.Definition(t.Context(), request, use+1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, strings.Index(text, "Count int32"), definition.Start)

	broken := *request
	broken.HostText = strings.Replace(text, "e.value", "e.nothing", 1)
	broken.Content = strings.Replace(script.Content, "e.value", "e.nothing", 1)
	diagnostics, err := language.Diagnostics(t.Context(), &broken)
	require.NoError(t, err)
	require.NotEmpty(t, diagnostics)
	assert.Equal(t, 1+strings.Count(broken.HostText[:strings.Index(broken.HostText, "e.nothing")], "\n"), diagnostics[0].Line)

	require.NoError(t, language.Close())
	_, registered = clientscript.Default().Lookup(sfcparser.LangGS)
	assert.False(t, registered)
	language, err = NewGoScriptLanguage()
	require.NoError(t, err)
}
