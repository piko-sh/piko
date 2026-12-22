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

package sfcparser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_GoScriptClientScript(t *testing.T) {
	result, err := Parse([]byte("<template name=\"x-y\"><p></p></template>\n<script lang=\"go\">package main</script>\n<script lang=\"gs\">package counter</script>\n"))
	require.NoError(t, err)

	client, ok := result.ClientScript()
	require.True(t, ok)
	assert.Equal(t, LangGS, client.ClientLang())
	assert.True(t, client.IsGS())
	assert.True(t, client.HasRecognisedScriptType())
	assert.False(t, client.IsJavaScript(), "a GoScript script is not parsed as JavaScript")
	assert.False(t, client.IsGo(), "lang=\"gs\" is not the server Go block")
	assert.Equal(t, "package counter", client.Content)

	server, ok := result.GoScript()
	require.True(t, ok)
	assert.Equal(t, "package main", server.Content)

	gs, ok := result.GSScript()
	require.True(t, ok)
	assert.Equal(t, client.Content, gs.Content)
	_, ok = result.JavaScriptScript()
	assert.False(t, ok)
}

func TestScript_ClientLang(t *testing.T) {
	for _, tc := range []struct {
		attributes map[string]string
		want       string
	}{
		{map[string]string{"lang": "gs"}, LangGS},
		{map[string]string{"type": MimeGS}, LangGS},
		{map[string]string{"lang": "ts"}, LangTS},
		{map[string]string{"lang": "js"}, LangJS},
		{map[string]string{}, LangJS},
		{map[string]string{"lang": "go"}, ""},
	} {
		script := Script{Attributes: tc.attributes}
		assert.Equal(t, tc.want, script.ClientLang(), "%v", tc.attributes)
	}
}
