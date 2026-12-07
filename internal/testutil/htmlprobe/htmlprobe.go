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

// This project stands against fascism, authoritarianism, and all
// forms of oppression. We built this to empower people, not to
// enable those who would strip others of their rights and dignity.

package htmlprobe

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// ParseElementByID parses a rendered page and returns the element with the given id.
//
// Takes body ([]byte) which is the rendered page or fragment.
// Takes id (string) which identifies the element.
//
// Returns *html.Node which is the element; the test fails when there is none.
func ParseElementByID(t testing.TB, body []byte, id string) *html.Node {
	t.Helper()
	document, err := html.Parse(bytes.NewReader(body))
	require.NoError(t, err)
	element := FindElementByID(document, id)
	require.NotNil(t, element, "the rendered page has no #%s element:\n%s", id, body)
	return element
}

// FindElementByID returns the first element in node's subtree whose id is id.
//
// Takes node (*html.Node) which is the subtree to search.
// Takes id (string) which is the id to find.
//
// Returns *html.Node which is the element, or nil.
func FindElementByID(node *html.Node, id string) *html.Node {
	if node.Type == html.ElementNode && AttributeValue(node, "id") == id {
		return node
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if found := FindElementByID(child, id); found != nil {
			return found
		}
	}
	return nil
}

// AttributeValue returns the value of the named attribute, or empty.
//
// Takes node (*html.Node) which is the element.
// Takes name (string) which is the attribute name as the parser reports it.
//
// Returns string which is the value.
func AttributeValue(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}

// TextContent concatenates the text nodes in node's subtree.
//
// Takes node (*html.Node) which is the subtree.
//
// Returns string which is the text.
func TextContent(node *html.Node) string {
	var text strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.TextNode {
			text.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return text.String()
}

// ElementNames lists the tag names of every element below root in document order.
//
// Takes root (*html.Node) which is the subtree.
//
// Returns []string which holds the names.
func ElementNames(root *html.Node) []string {
	var names []string
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.ElementNode {
				names = append(names, child.Data)
			}
			walk(child)
		}
	}
	walk(root)
	return names
}

// AttributeNames lists the attribute names of an element in source order.
//
// Takes node (*html.Node) which is the element.
//
// Returns []string which holds the names.
func AttributeNames(node *html.Node) []string {
	names := make([]string, 0, len(node.Attr))
	for _, attribute := range node.Attr {
		names = append(names, attribute.Key)
	}
	return names
}

// BrowserAttributeValue returns what a browser reads from a double-quoted attribute value
// written as source.
//
// Takes source (string) which is the attribute source text, with no unescaped quote.
//
// Returns string which is the decoded value.
func BrowserAttributeValue(t testing.TB, source string) string {
	t.Helper()
	nodes := parseBodyFragment(t, `<div title="`+source+`"></div>`)
	require.Len(t, nodes, 1, "the attribute source must not close its quote")
	return ReplaceInvalidUTF8(AttributeValue(nodes[0], "title"))
}

// BrowserTextValue returns what a browser reads from text written as source inside a
// paragraph.
//
// Takes source (string) which is the text source, opening no tag.
//
// Returns string which is the decoded text.
func BrowserTextValue(t testing.TB, source string) string {
	t.Helper()
	nodes := parseBodyFragment(t, "<p>"+source+"</p>")
	require.NotEmpty(t, nodes)
	return ReplaceInvalidUTF8(TextContent(nodes[0]))
}

// AssertElementAttributes checks that the element with id carries exactly the expected
// attributes beside its id, and no children.
//
// Takes root (*html.Node) which is the subtree to search.
// Takes id (string) which identifies the element.
// Takes expected (map[string]string) which lists every other attribute and its value.
func AssertElementAttributes(t testing.TB, root *html.Node, id string, expected map[string]string) {
	t.Helper()
	element := FindElementByID(root, id)
	require.NotNil(t, element, "no #%s element", id)
	actual := make(map[string]string, len(element.Attr))
	for _, attribute := range element.Attr {
		if attribute.Key != "id" {
			actual[attribute.Key] = ReplaceInvalidUTF8(attribute.Val)
		}
	}
	assert.Equal(t, expected, actual, "#%s attributes", id)
	assert.Nil(t, element.FirstChild, "#%s must have no children", id)
}

// AssertElementText checks that the element with id holds only the expected text.
//
// Takes root (*html.Node) which is the subtree to search.
// Takes id (string) which identifies the element.
// Takes expected (string) which is the text the element must hold.
func AssertElementText(t testing.TB, root *html.Node, id string, expected string) {
	t.Helper()
	element := FindElementByID(root, id)
	require.NotNil(t, element, "no #%s element", id)
	for child := element.FirstChild; child != nil; child = child.NextSibling {
		assert.Equal(t, html.TextNode, child.Type, "#%s must hold only text", id)
	}
	assert.Equal(t, expected, ReplaceInvalidUTF8(TextContent(element)), "#%s text", id)
}

// ReplaceInvalidUTF8 replaces each invalid byte with U+FFFD, as a browser decoding the
// page does, so a value is compared as the reader sees it.
//
// Takes value (string) which may hold invalid UTF-8.
//
// Returns string which is valid UTF-8.
func ReplaceInvalidUTF8(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	var builder strings.Builder
	for index := 0; index < len(value); {
		decoded, width := utf8.DecodeRuneInString(value[index:])
		_, _ = builder.WriteRune(decoded)
		index += width
	}
	return builder.String()
}

// parseBodyFragment parses markup in a body context.
//
// Takes markup (string) which is the fragment to parse.
//
// Returns []*html.Node which holds the top-level parsed nodes.
func parseBodyFragment(t testing.TB, markup string) []*html.Node {
	t.Helper()
	context := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(markup), context)
	require.NoError(t, err)
	return nodes
}
