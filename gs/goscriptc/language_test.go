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

package goscriptc_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/gs/goscriptc"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
)

func counterRequest(t *testing.T, mutate func(string) string) *clientscript.Request {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("testdata", "01_counter", "component.pkc"))
	require.NoError(t, err)
	text := string(source)
	if mutate != nil {
		text = mutate(text)
	}
	parsed, err := sfcparser.Parse([]byte(text))
	require.NoError(t, err)
	script, ok := parsed.GSScript()
	require.True(t, ok)
	return &clientscript.Request{
		Attributes: script.Attributes, SourcePath: "components/gs-counter.pkc", HostText: text,
		Content: script.Content, ContentLocation: script.ContentLocation, TagName: "gs-counter",
	}
}

func newLanguage(t *testing.T) *goscriptc.Language {
	t.Helper()
	store, err := gsclient.OpenStore(filepath.Join(t.TempDir(), "gs"))
	require.NoError(t, err)
	backend, err := goscriptc.New(goscriptc.Options{Store: store})
	require.NoError(t, err)
	t.Cleanup(func() { _ = backend.Close() })
	return goscriptc.NewLanguage(backend)
}

func TestLanguage_HoverDefinitionAndCompletionInHostOffsets(t *testing.T) {
	language := newLanguage(t)
	request := counterRequest(t, nil)
	use := strings.Index(request.HostText, "c.state.Count++") + len("c.state.")
	declaration := strings.Index(request.HostText, "Count int32")

	text, at, ok, err := language.Hover(t.Context(), request, use+1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Contains(t, text, "Count")
	assert.True(t, at.InHost)
	assert.Equal(t, use, at.Start)

	definition, ok, err := language.Definition(t.Context(), request, use+1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, definition.InHost)
	assert.Equal(t, declaration, definition.Start)

	member := strings.Index(request.HostText, "c.state.Count--") + len("c.state.")
	items, err := language.Complete(t.Context(), request, member)
	require.NoError(t, err)
	var names []string
	for _, item := range items {
		names = append(names, item.Name)
	}
	assert.Subset(t, names, []string{"Count", "Label"}, "State's fields complete")
}

func TestLanguage_DiagnosticsUseHostLines(t *testing.T) {
	language := newLanguage(t)
	request := counterRequest(t, func(text string) string {
		return strings.Replace(text, "c.state.Label = e.value", "c.state.Label = e.missing", 1)
	})
	diagnostics, err := language.Diagnostics(t.Context(), request)
	require.NoError(t, err)
	require.NotEmpty(t, diagnostics)
	want := 1 + strings.Count(request.HostText[:strings.Index(request.HostText, "e.missing")], "\n")
	assert.Equal(t, want, diagnostics[0].Line, "%+v", diagnostics)
}
