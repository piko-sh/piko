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

package htmlprobe

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

const (
	probePage = `<!doctype html><html><body>` +
		`<div id="card" class="panel" data-state="open"></div>` +
		`<p id="greeting">Hello <b>there</b>, friend</p>` +
		`<span id="plain">just text</span>` +
		`<svg id="icon" viewBox="0 0 1 1"></svg>` +
		`</body></html>`
)

func TestParseElementByID(t *testing.T) {
	t.Parallel()

	element := ParseElementByID(t, []byte(probePage), "card")

	assert.Equal(t, "div", element.Data)
	assert.Equal(t, "panel", AttributeValue(element, "class"))
}

func TestFindElementByID(t *testing.T) {
	t.Parallel()

	document := parseProbePage(t)

	testCases := []struct {
		name     string
		id       string
		wantData string
	}{
		{name: "finds a top-level element", id: "card", wantData: "div"},
		{name: "finds a foreign element", id: "icon", wantData: "svg"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			element := FindElementByID(document, testCase.id)

			require.NotNil(t, element)
			assert.Equal(t, testCase.wantData, element.Data)
		})
	}

	t.Run("returns nil for an unknown id", func(t *testing.T) {
		t.Parallel()

		assert.Nil(t, FindElementByID(document, "missing"))
	})
}

func TestAttributeValue(t *testing.T) {
	t.Parallel()

	element := FindElementByID(parseProbePage(t), "card")
	require.NotNil(t, element)

	assert.Equal(t, "open", AttributeValue(element, "data-state"))
	assert.Empty(t, AttributeValue(element, "title"))
}

func TestAttributeNames(t *testing.T) {
	t.Parallel()

	element := FindElementByID(parseProbePage(t), "card")
	require.NotNil(t, element)

	assert.Equal(t, []string{"id", "class", "data-state"}, AttributeNames(element))
	assert.Equal(t, "viewBox", AttributeNames(FindElementByID(parseProbePage(t), "icon"))[1],
		"the parser adjusts attribute names in foreign content")
}

func TestTextContent(t *testing.T) {
	t.Parallel()

	element := FindElementByID(parseProbePage(t), "greeting")
	require.NotNil(t, element)

	assert.Equal(t, "Hello there, friend", TextContent(element))
}

func TestElementNames(t *testing.T) {
	t.Parallel()

	element := FindElementByID(parseProbePage(t), "greeting")
	require.NotNil(t, element)

	assert.Equal(t, []string{"b"}, ElementNames(element))
	assert.Empty(t, ElementNames(FindElementByID(parseProbePage(t), "plain")))
}

func TestBrowserAttributeValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		source string
		want   string
	}{
		{name: "keeps plain text", source: "plain", want: "plain"},
		{name: "decodes named entities", source: "a &amp; b &lt;c&gt;", want: "a & b <c>"},
		{name: "decodes numeric entities", source: "&#39;&#x22;", want: `'"`},
		{name: "normalises a carriage return", source: "one\r\ntwo", want: "one\ntwo"},
		{name: "replaces invalid UTF-8", source: "bad\xffbyte", want: "bad�byte"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, BrowserAttributeValue(t, testCase.source))
		})
	}
}

func TestBrowserTextValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		source string
		want   string
	}{
		{name: "keeps plain text", source: "plain", want: "plain"},
		{name: "decodes entities", source: "fish &amp; chips", want: "fish & chips"},
		{name: "replaces invalid UTF-8", source: "bad\xfe", want: "bad�"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, BrowserTextValue(t, testCase.source))
		})
	}
}

func TestAssertElementAttributes(t *testing.T) {
	t.Parallel()

	AssertElementAttributes(t, parseProbePage(t), "card", map[string]string{
		"class":      "panel",
		"data-state": "open",
	})
}

func TestAssertElementText(t *testing.T) {
	t.Parallel()

	AssertElementText(t, parseProbePage(t), "plain", "just text")
}

func TestReplaceInvalidUTF8(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		value string
		want  string
	}{
		{name: "returns valid text unchanged", value: "héllo", want: "héllo"},
		{name: "replaces each invalid byte", value: "a\xff\xfeb", want: "a��b"},
		{name: "replaces a cut multi-byte rune", value: "caf\xc3", want: "caf�"},
		{name: "returns empty text unchanged", value: "", want: ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, ReplaceInvalidUTF8(testCase.value))
		})
	}
}

func parseProbePage(t *testing.T) *html.Node {
	t.Helper()

	element := ParseElementByID(t, []byte(probePage), "card")
	for element.Parent != nil {
		element = element.Parent
	}
	return element
}
