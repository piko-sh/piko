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

package htmllexer

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAttributes(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "double quoted attribute",
			input: `<div class="foo">`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "class", attrVal: `"foo"`},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "single quoted attribute",
			input: `<div class='foo'>`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "class", attrVal: `'foo'`},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unquoted attribute",
			input: "<div class=foo>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "class", attrVal: "foo"},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "boolean attribute",
			input: "<input checked>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "input"},
				{tokenType: AttributeToken, text: "checked", attrValIsNil: true},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "multiple attributes",
			input: `<div id="main" class="wrapper" data-value="42">`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "id", attrVal: `"main"`},
				{tokenType: AttributeToken, text: "class", attrVal: `"wrapper"`},
				{tokenType: AttributeToken, text: "data-value", attrVal: `"42"`},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "attribute with spaces around equals",
			input: `<div class = "foo">`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "class", attrVal: `"foo"`},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "empty attribute value",
			input: `<div class="">`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "class", attrVal: `""`},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "attribute on self-closing tag",
			input: `<input type="text"/>`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "input"},
				{tokenType: AttributeToken, text: "type", attrVal: `"text"`},
				{tokenType: StartTagVoidToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "mixed boolean and valued attributes",
			input: `<input disabled type="text" required/>`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "input"},
				{tokenType: AttributeToken, text: "disabled", attrValIsNil: true},
				{tokenType: AttributeToken, text: "type", attrVal: `"text"`},
				{tokenType: AttributeToken, text: "required", attrValIsNil: true},
				{tokenType: StartTagVoidToken},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestComments(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "simple comment",
			input: "<!-- hello -->",
			expected: []expectedToken{
				{tokenType: CommentToken, text: " hello "},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "empty comment",
			input: "<!---->",
			expected: []expectedToken{
				{tokenType: CommentToken, text: ""},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "comment with bang close",
			input: "<!-- hello --!>",
			expected: []expectedToken{
				{tokenType: CommentToken, text: " hello "},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "comment between elements",
			input: "<p>a</p><!-- comment --><p>b</p>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "p"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "a"},
				{tokenType: EndTagToken, text: "p"},
				{tokenType: CommentToken, text: " comment "},
				{tokenType: StartTagToken, text: "p"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "b"},
				{tokenType: EndTagToken, text: "p"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "bogus comment with question mark",
			input: "<?xml version='1.0'?>",
			expected: []expectedToken{
				{tokenType: CommentToken},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestRawTextElements(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "script with content",
			input: "<script>var x = 1;</script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "var x = 1;"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "style with content",
			input: "<style>.foo { color: red; }</style>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "style"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: ".foo { color: red; }"},
				{tokenType: EndTagToken, text: "style"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "textarea with content",
			input: "<textarea>some text</textarea>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "textarea"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "some text"},
				{tokenType: EndTagToken, text: "textarea"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "script with angle brackets in content",
			input: "<script>if (a < b && c > d) {}</script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "if (a < b && c > d) {}"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "script with attributes",
			input: `<script type="module">import x from './y';</script>`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: AttributeToken, text: "type", attrVal: `"module"`},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "import x from './y';"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "case-insensitive raw text closing tag",
			input: "<script>x</SCRIPT>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "x"},
				{tokenType: EndTagToken, text: "SCRIPT"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "title element",
			input: "<title>Page <Title></title>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "title"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "Page <Title>"},
				{tokenType: EndTagToken, text: "title"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "empty textarea must not emit text token",
			input: "<textarea></textarea>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "textarea"},
				{tokenType: StartTagCloseToken},
				{tokenType: EndTagToken, text: "textarea"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "textarea with whitespace preserves content",
			input: "<textarea> </textarea>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "textarea"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: " "},
				{tokenType: EndTagToken, text: "textarea"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "empty style must not emit text token",
			input: "<style></style>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "style"},
				{tokenType: StartTagCloseToken},
				{tokenType: EndTagToken, text: "style"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "empty script must not emit text token",
			input: "<script></script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "empty textarea with attributes must not emit text token",
			input: `<textarea id="msg" placeholder="Type here"></textarea>`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "textarea"},
				{tokenType: AttributeToken, text: "id", attrVal: `"msg"`},
				{tokenType: AttributeToken, text: "placeholder", attrVal: `"Type here"`},
				{tokenType: StartTagCloseToken},
				{tokenType: EndTagToken, text: "textarea"},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestRawTextOpaque(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "script with html-comment-like sequence and no inner closing tag",
			input: "<script><!--comment--></script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "<!--comment-->"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "script first inner </script> closes the block regardless of preceding <!--",
			input: "<script><!--<script></script>--></script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "<!--<script>"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: TextToken, text: "-->"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "script with unclosed <!-- does not consume the closing </script>",
			input: "<script>const a = '<!--';</script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "const a = '<!--';"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "style with <!-- literal in CSS string",
			input: "<style>.x::before { content: '<!-- not a comment'; }</style>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "style"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: ".x::before { content: '<!-- not a comment'; }"},
				{tokenType: EndTagToken, text: "style"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "textarea preserves <!-- as user-visible text",
			input: "<textarea><!-- visible to user --></textarea>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "textarea"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "<!-- visible to user -->"},
				{tokenType: EndTagToken, text: "textarea"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "title preserves bare angle brackets",
			input: "<title>1 < 2 > 3</title>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "title"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "1 < 2 > 3"},
				{tokenType: EndTagToken, text: "title"},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestRawTextEndTagBoundary(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "script not closed by </scripttype>",
			input: "<script></scripttype></script>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "</scripttype>"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "style not closed by </styles>",
			input: "<style></styles></style>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "style"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "</styles>"},
				{tokenType: EndTagToken, text: "style"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "script closed by </script with trailing whitespace",
			input: "<script>x</script\t>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "x"},
				{tokenType: EndTagToken, text: "script"},
				{tokenType: ErrorToken},
			},
		},
		{

			name:  "script closed by </script/ self-closing-style",
			input: "<script>x</script/>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "x"},
				{tokenType: EndTagToken, text: "script/"},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestForeignContent(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "simple svg",
			input: `<svg><circle r="5"/></svg>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><circle r="5"/></svg>`},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "simple math",
			input: "<math><mi>x</mi></math>",
			expected: []expectedToken{
				{tokenType: MathToken, text: "<math><mi>x</mi></math>"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg with closing tag in attribute",
			input: `<svg data-x="</svg>"></svg>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg data-x="</svg>"></svg>`},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg between other content",
			input: `<div><svg><rect/></svg></div>`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: StartTagCloseToken},
				{tokenType: SVGToken, text: `<svg><rect/></svg>`},
				{tokenType: EndTagToken, text: "div"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "case-insensitive svg closing",
			input: "<svg></SVG>",
			expected: []expectedToken{
				{tokenType: SVGToken, text: "<svg></SVG>"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg with single-quoted closing tag in attribute",
			input: "<svg data-x='</svg>'></svg>",
			expected: []expectedToken{
				{tokenType: SVGToken, text: "<svg data-x='</svg>'></svg>"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "math with single-quoted closing tag in attribute",
			input: "<math data-x='</math>'></math>",
			expected: []expectedToken{
				{tokenType: MathToken, text: "<math data-x='</math>'></math>"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg with mixed quotes in attributes",
			input: `<svg class="foo" data-x='</svg>'></svg>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg class="foo" data-x='</svg>'></svg>`},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg title text with an apostrophe",
			input: `<svg role="img"><title>An svg's title</title><circle r="7"></circle></svg><p>after</p>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg role="img"><title>An svg's title</title><circle r="7"></circle></svg>`},
				{tokenType: StartTagToken, text: "p"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "after"},
				{tokenType: EndTagToken, text: "p"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg text content with a double quote",
			input: `<svg><text>say "hi</text></svg><b>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><text>say "hi</text></svg>`},
				{tokenType: StartTagToken, text: "b"},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg desc with an apostrophe and a nested tag after it",
			input: `<svg><desc>it's</desc><g data-x='</svg>'></g></svg>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><desc>it's</desc><g data-x='</svg>'></g></svg>`},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "math text content with an apostrophe",
			input: `<math><mtext>it's</mtext></math><i>`,
			expected: []expectedToken{
				{tokenType: MathToken, text: `<math><mtext>it's</mtext></math>`},
				{tokenType: StartTagToken, text: "i"},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg comment with an apostrophe and a closing tag",
			input: `<svg><!-- don't </svg> --><rect/></svg><b>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><!-- don't </svg> --><rect/></svg>`},
				{tokenType: StartTagToken, text: "b"},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "svg cdata with an apostrophe and a closing tag",
			input: `<svg><style><![CDATA[ a::after { content: '</svg>' } it's ]]></style></svg><b>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><style><![CDATA[ a::after { content: '</svg>' } it's ]]></style></svg>`},
				{tokenType: StartTagToken, text: "b"},
				{tokenType: StartTagCloseToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unclosed svg comment runs to eof",
			input: `<svg><!-- it's`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><!-- it's`},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestDoctype(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "html5 doctype is silently consumed",
			input: "<!DOCTYPE html><html></html>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "html"},
				{tokenType: StartTagCloseToken},
				{tokenType: EndTagToken, text: "html"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "lowercase doctype is silently consumed",
			input: "<!doctype html>",
			expected: []expectedToken{
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestUnclosedElements(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "unclosed comment at eof",
			input: "<!-- hello",
			expected: []expectedToken{
				{tokenType: CommentToken, text: " hello"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unclosed cdata at eof",
			input: "<![CDATA[some content",
			expected: []expectedToken{
				{tokenType: TextToken, text: "some content"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unclosed style at eof",
			input: "<style>.foo { color: red; }",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "style"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: ".foo { color: red; }"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unclosed script at eof",
			input: "<script>var x = 1;",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "var x = 1;"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unclosed script comment at eof",
			input: "<script><!-- comment",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "script"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "<!-- comment"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "attribute value truncated at eof after equals",
			input: `<div class=`,
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "div"},
				{tokenType: AttributeToken, text: "class"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "unclosed svg at eof",
			input: `<svg><rect/>`,
			expected: []expectedToken{
				{tokenType: SVGToken, text: `<svg><rect/>`},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestTruncatedMarkupDeclarations(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "truncated doctype keyword",
			input: "<!DOC>",
			expected: []expectedToken{
				{tokenType: CommentToken},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "markup declaration without match",
			input: "<!ENTITY foo>",
			expected: []expectedToken{
				{tokenType: CommentToken},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestAdditionalRawTextElements(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "xmp element",
			input: "<xmp><b>bold</b></xmp>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "xmp"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "<b>bold</b>"},
				{tokenType: EndTagToken, text: "xmp"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "iframe element",
			input: "<iframe>frame content</iframe>",
			expected: []expectedToken{
				{tokenType: StartTagToken, text: "iframe"},
				{tokenType: StartTagCloseToken},
				{tokenType: TextToken, text: "frame content"},
				{tokenType: EndTagToken, text: "iframe"},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestCDATA(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected []expectedToken
	}{
		{
			name:  "simple cdata",
			input: "<![CDATA[some content]]>",
			expected: []expectedToken{
				{tokenType: TextToken, text: "some content"},
				{tokenType: ErrorToken},
			},
		},
		{
			name:  "cdata with angle brackets",
			input: "<![CDATA[<div>not a tag</div>]]>",
			expected: []expectedToken{
				{tokenType: TextToken, text: "<div>not a tag</div>"},
				{tokenType: ErrorToken},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assertTokenSequence(t, tc.input, tc.expected)
		})
	}
}

func TestForeignContentBoundaries(t *testing.T) {
	testCases := []struct {
		name      string
		input     string
		wantText  string
		tokenType TokenType
	}{
		{name: "less-than followed by a space is text", input: `<svg><text>1 < 2 isn't</text></svg><p>after</p>`, wantText: `<svg><text>1 < 2 isn't</text></svg>`, tokenType: SVGToken},
		{name: "less-than followed by a quote is text", input: `<svg><text>a <'b</text></svg><b>`, wantText: `<svg><text>a <'b</text></svg>`, tokenType: SVGToken},
		{name: "less-than at the end of character data", input: `<svg><text>a <</text></svg><b>`, wantText: `<svg><text>a <</text></svg>`, tokenType: SVGToken},
		{name: "self-closing svg", input: `<svg/><p>after</p>`, wantText: `<svg/>`, tokenType: SVGToken},
		{name: "self-closing svg with attributes", input: `<svg viewBox="0 0 1 1" />rest`, wantText: `<svg viewBox="0 0 1 1" />`, tokenType: SVGToken},
		{name: "self-closing math", input: `<math/><p>`, wantText: `<math/>`, tokenType: MathToken},
		{name: "slash inside an unquoted root value is not self-closing", input: `<svg x=1/><rect/></svg><b>`, wantText: `<svg x=1/><rect/></svg>`, tokenType: SVGToken},
		{name: "empty comment", input: `<svg><!--></svg><b>`, wantText: `<svg><!--></svg>`, tokenType: SVGToken},
		{name: "empty comment with three dashes", input: `<svg><!---></svg><b>`, wantText: `<svg><!---></svg>`, tokenType: SVGToken},
		{name: "comment closed by bang close", input: `<svg><!-- </svg> --!></svg><b>`, wantText: `<svg><!-- </svg> --!></svg>`, tokenType: SVGToken},
		{name: "comment with extra dashes before the close", input: `<svg><!-- a ---></svg><b>`, wantText: `<svg><!-- a ---></svg>`, tokenType: SVGToken},
		{name: "comment with dashes that do not close it", input: `<svg><!-- a -- b </svg> --></svg><b>`, wantText: `<svg><!-- a -- b </svg> --></svg>`, tokenType: SVGToken},
		{name: "bogus comment", input: `<svg><!x </svg></svg><b>`, wantText: `<svg><!x </svg></svg>`, tokenType: SVGToken},
		{name: "doctype inside svg", input: `<svg><!DOCTYPE x></svg><b>`, wantText: `<svg><!DOCTYPE x></svg>`, tokenType: SVGToken},
		{name: "processing instruction", input: `<svg><?xml version="1.0"?></svg><b>`, wantText: `<svg><?xml version="1.0"?></svg>`, tokenType: SVGToken},
		{name: "end tag without a name", input: `<svg></></svg><b>`, wantText: `<svg></></svg>`, tokenType: SVGToken},
		{name: "end tag opener followed by a space", input: `<svg></ x></svg><b>`, wantText: `<svg></ x></svg>`, tokenType: SVGToken},
		{name: "closing tag with whitespace before the bracket", input: "<svg></svg\t><b>", wantText: "<svg></svg\t>", tokenType: SVGToken},
		{name: "closing tag with a slash", input: `<svg></svg/><b>`, wantText: `<svg></svg/>`, tokenType: SVGToken},
		{name: "closing tag with a longer name does not close", input: `<svg></svgx></svg><b>`, wantText: `<svg></svgx></svg>`, tokenType: SVGToken},
		{name: "closing math tag with a longer name does not close", input: `<math></mathx></math><b>`, wantText: `<math></mathx></math>`, tokenType: MathToken},
		{name: "nested svg", input: `<svg><svg></svg><rect/></svg><b>`, wantText: `<svg><svg></svg><rect/></svg>`, tokenType: SVGToken},
		{name: "nested self-closing svg", input: `<svg><svg/><rect/></svg><b>`, wantText: `<svg><svg/><rect/></svg>`, tokenType: SVGToken},
		{name: "nested svg in upper case", input: `<svg><SVG viewBox="0 0 1 1"></SVG></svg><b>`, wantText: `<svg><SVG viewBox="0 0 1 1"></SVG></svg>`, tokenType: SVGToken},
		{name: "nested math", input: `<math><math><mi>x</mi></math></math><b>`, wantText: `<math><math><mi>x</mi></math></math>`, tokenType: MathToken},
		{name: "svg inside math does not change the depth", input: `<math><svg></svg></math><b>`, wantText: `<math><svg></svg></math>`, tokenType: MathToken},
		{name: "apostrophe inside an unquoted value", input: `<svg><g data-x=it's></g></svg><b>`, wantText: `<svg><g data-x=it's></g></svg>`, tokenType: SVGToken},
		{name: "unquoted value followed by a quoted value", input: `<svg><g a=x'y b='</svg>'></g></svg><b>`, wantText: `<svg><g a=x'y b='</svg>'></g></svg>`, tokenType: SVGToken},
		{name: "quoted value after spaces round the equals sign", input: `<svg><g a = "</svg>"></g></svg><b>`, wantText: `<svg><g a = "</svg>"></g></svg>`, tokenType: SVGToken},
		{name: "attribute name starting with an equals sign", input: `<svg><g =a="</svg>"></g></svg><b>`, wantText: `<svg><g =a="</svg>"></g></svg>`, tokenType: SVGToken},
		{name: "quote inside an attribute name is ordinary", input: `<svg><g a'b></g></svg><b>`, wantText: `<svg><g a'b></g></svg>`, tokenType: SVGToken},
		{name: "stray slash inside a tag", input: `<svg><g / a></g></svg><b>`, wantText: `<svg><g / a></g></svg>`, tokenType: SVGToken},
		{name: "quoted value in an end tag", input: `<svg></g a="</svg>"></svg><b>`, wantText: `<svg></g a="</svg>"></svg>`, tokenType: SVGToken},
		{name: "style inside foreignObject", input: `<svg><foreignObject><style>a::after{content:"</svg>"}</style></foreignObject></svg><b>`, wantText: `<svg><foreignObject><style>a::after{content:"</svg>"}</style></foreignObject></svg>`, tokenType: SVGToken},
		{name: "script inside foreignObject", input: `<svg><foreignObject><script>"</svg>"</script></foreignObject></svg><b>`, wantText: `<svg><foreignObject><script>"</svg>"</script></foreignObject></svg>`, tokenType: SVGToken},
		{name: "textarea inside foreignObject", input: `<svg><foreignobject><textarea></svg></textarea></foreignobject></svg><b>`, wantText: `<svg><foreignobject><textarea></svg></textarea></foreignobject></svg>`, tokenType: SVGToken},
		{name: "title inside foreignObject", input: `<svg><foreignObject><title></svg></title></foreignObject></svg><b>`, wantText: `<svg><foreignObject><title></svg></title></foreignObject></svg>`, tokenType: SVGToken},
		{name: "raw text element with a less-than inside foreignObject", input: `<svg><foreignObject><style>a<b</style></foreignObject></svg><b>`, wantText: `<svg><foreignObject><style>a<b</style></foreignObject></svg>`, tokenType: SVGToken},
		{name: "self-closing style inside foreignObject is empty", input: `<svg><foreignObject><style/></foreignObject></svg><b>`, wantText: `<svg><foreignObject><style/></foreignObject></svg>`, tokenType: SVGToken},
		{name: "plain element inside foreignObject", input: `<svg><foreignObject><p>x</p></foreignObject></svg><b>`, wantText: `<svg><foreignObject><p>x</p></foreignObject></svg>`, tokenType: SVGToken},
		{name: "style outside foreignObject is foreign", input: `<svg><foreignObject></foreignObject><style>a</svg><b>`, wantText: `<svg><foreignObject></foreignObject><style>a</svg>`, tokenType: SVGToken},
		{name: "stray foreignObject end tag", input: `<svg></foreignObject><style>a</svg><b>`, wantText: `<svg></foreignObject><style>a</svg>`, tokenType: SVGToken},
		{name: "self-closing foreignObject", input: `<svg><foreignObject/><style>a</svg><b>`, wantText: `<svg><foreignObject/><style>a</svg>`, tokenType: SVGToken},
		{name: "style inside html annotation-xml", input: `<math><annotation-xml encoding="text/html"><style>"</math>"</style></annotation-xml></math><b>`, wantText: `<math><annotation-xml encoding="text/html"><style>"</math>"</style></annotation-xml></math>`, tokenType: MathToken},
		{name: "style inside xhtml annotation-xml", input: `<math><annotation-xml Encoding='Application/XHTML+XML'><style></math></style></annotation-xml></math><b>`, wantText: `<math><annotation-xml Encoding='Application/XHTML+XML'><style></math></style></annotation-xml></math>`, tokenType: MathToken},
		{name: "style inside non-html annotation-xml is foreign", input: `<math><annotation-xml encoding="application/x-tex"><style>a</math><b>`, wantText: `<math><annotation-xml encoding="application/x-tex"><style>a</math>`, tokenType: MathToken},
		{name: "non-html annotation-xml nested in an html one", input: `<math><annotation-xml encoding="text/html"><annotation-xml></annotation-xml><style></math></style></annotation-xml></math><b>`, wantText: `<math><annotation-xml encoding="text/html"><annotation-xml></annotation-xml><style></math></style></annotation-xml></math>`, tokenType: MathToken},
		{name: "html annotation-xml closed before a style", input: `<math><annotation-xml encoding="text/html"></annotation-xml><style>a</math><b>`, wantText: `<math><annotation-xml encoding="text/html"></annotation-xml><style>a</math>`, tokenType: MathToken},
		{name: "stray annotation-xml end tag", input: `<math></annotation-xml><style>a</math><b>`, wantText: `<math></annotation-xml><style>a</math>`, tokenType: MathToken},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			lexer := NewLexer([]byte(tc.input))

			require.Equal(t, tc.tokenType, lexer.Next())
			assert.Equal(t, tc.wantText, string(lexer.Text()))
			assert.Equal(t, len(tc.wantText), lexer.TokenEnd())
			assert.NoError(t, lexer.Err())

			lexToEnd(t, lexer)
			assert.ErrorIs(t, lexer.Err(), io.EOF)
		})
	}
}

func TestForeignContentUnterminated(t *testing.T) {
	testCases := []struct {
		name         string
		input        string
		wantText     string
		wantPosition string
		tokenType    TokenType
		wantTooDeep  bool
	}{
		{name: "svg without a closing tag", input: `<svg><rect/>`, wantText: `<svg><rect/>`, wantPosition: "<svg> at line 1, column 1", tokenType: SVGToken},
		{name: "math without a closing tag", input: `<math><mi>x</mi>`, wantText: `<math><mi>x</mi>`, wantPosition: "<math> at line 1, column 1", tokenType: MathToken},
		{name: "end of input inside the root tag", input: `<svg viewBox="0`, wantText: `<svg viewBox="0`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "end of input after the root name", input: `<svg`, wantText: `<svg`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated comment", input: `<svg><!-- it's`, wantText: `<svg><!-- it's`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated comment ending in dashes", input: `<svg><!-- a --`, wantText: `<svg><!-- a --`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated cdata", input: `<svg><![CDATA[ </svg>`, wantText: `<svg><![CDATA[ </svg>`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated bogus comment", input: `<svg><!x </svg`, wantText: `<svg><!x </svg`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated processing instruction", input: `<svg><?pi`, wantText: `<svg><?pi`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated quoted value", input: `<svg><g a="</svg>`, wantText: `<svg><g a="</svg>`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "closing tag without its bracket", input: `<svg></svg`, wantText: `<svg></svg`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "nested svg left open", input: `<svg><svg></svg>`, wantText: `<svg><svg></svg>`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "unterminated style inside foreignObject", input: `<svg><foreignObject><style></svg>`, wantText: `<svg><foreignObject><style></svg>`, wantPosition: "<svg>", tokenType: SVGToken},
		{name: "position after a newline", input: "<p>\n  <svg>", wantText: "<svg>", wantPosition: "<svg> at line 2, column 3", tokenType: SVGToken},
		{name: "upper-case root name", input: `<SVG>`, wantText: `<SVG>`, wantPosition: "<SVG> at line 1, column 1", tokenType: SVGToken},
		{name: "nesting past the depth cap", input: strings.Repeat("<svg>", maxForeignDepth+1) + "</svg><b>", wantText: strings.Repeat("<svg>", maxForeignDepth+1) + "</svg><b>", wantPosition: "<svg>", tokenType: SVGToken, wantTooDeep: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			lexer := NewLexer([]byte(tc.input))

			tokenType := lexer.Next()
			for tokenType != tc.tokenType && tokenType != ErrorToken {
				tokenType = lexer.Next()
			}

			require.Equal(t, tc.tokenType, tokenType)
			assert.Equal(t, tc.wantText, string(lexer.Text()))
			assert.Equal(t, len(tc.input), lexer.TokenEnd())
			require.ErrorIs(t, lexer.Err(), ErrUnterminatedForeignContent)
			assert.Contains(t, lexer.Err().Error(), tc.wantPosition)
			assert.Equal(t, tc.wantTooDeep, errors.Is(lexer.Err(), errForeignContentTooDeep))

			require.Equal(t, ErrorToken, lexer.Next())
			assert.ErrorIs(t, lexer.Err(), ErrUnterminatedForeignContent)
			assert.NotErrorIs(t, lexer.Err(), io.EOF)
		})
	}
}

func TestForeignContentAtDepthCap(t *testing.T) {
	input := strings.Repeat("<svg>", maxForeignDepth) + strings.Repeat("</svg>", maxForeignDepth)
	lexer := NewLexer([]byte(input))

	require.Equal(t, SVGToken, lexer.Next())
	assert.Equal(t, len(input), lexer.TokenEnd())
	assert.NoError(t, lexer.Err())
}

func TestForeignContentAdversarialInputStaysLinear(t *testing.T) {
	const repeats = 200_000

	testCases := []struct {
		name  string
		input string
	}{
		{name: "nested svg openers", input: strings.Repeat("<svg>", repeats)},
		{name: "comment openers", input: "<svg>" + strings.Repeat("<!--", repeats)},
		{name: "comment dashes without a close", input: "<svg><!--" + strings.Repeat("-- ", repeats)},
		{name: "quotes in character data", input: "<svg>" + strings.Repeat("'", repeats*5)},
		{name: "quotes in an attribute name", input: "<svg><g " + strings.Repeat("'", repeats*5)},
		{name: "unclosed tag openers", input: "<svg>" + strings.Repeat("<svg", repeats)},
		{name: "cdata openers", input: "<svg>" + strings.Repeat("<![CDATA[", repeats)},
		{name: "near-miss closing tags", input: "<svg>" + strings.Repeat("</svgx>", repeats)},
		{name: "raw text openers inside foreignObject", input: "<svg><foreignObject>" + strings.Repeat("<style>", repeats)},
		{name: "self-closing roots", input: strings.Repeat("<svg/>", repeats)},
		{name: "less-than signs", input: "<svg>" + strings.Repeat("< ", repeats*2)},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			lexer := NewLexer([]byte(tc.input))
			tokenCount := 0

			for lexer.Next() != ErrorToken {
				tokenCount++
				require.LessOrEqual(t, tokenCount, len(tc.input), "lexer did not reach the end of the input")
			}

			assert.Equal(t, len(tc.input), lexer.TokenEnd())
		})
	}
}

func FuzzParseForeignContent(f *testing.F) {
	seeds := []string{
		`<svg><text>1 < 2 isn't</text></svg><p>after</p>`,
		`<svg/><math/>`,
		`<svg><!--></svg><!---></svg>`,
		`<svg><foreignObject><style>a::after{content:"</svg>"}</style></foreignObject></svg>`,
		`<svg><svg></svg><rect/></svg>`,
		`<svg></svgx></svg>`,
		`<svg><g data-x=it's a='</svg>'></g></svg>`,
		`<math><annotation-xml encoding="text/html"><style></math></style></annotation-xml></math>`,
		`<svg><![CDATA[ </svg> ]]><?pi?><!x></svg>`,
		`<svg><!-- a -- b --!></svg>`,
		"<svg",
		"<svg><",
		"<svg></",
		"<svg>\n<g a=\"\xff\">\xe2\x82</g></svg>",
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, input []byte) {
		lexer := NewLexer(input)
		previousEnd := 0
		maximumTokens := 2*len(input) + 2

		for tokenCount := 0; ; tokenCount++ {
			require.LessOrEqual(t, tokenCount, maximumTokens, "lexer did not reach the end of the input")

			tokenType := lexer.Next()
			start, end := lexer.TokenStart(), lexer.TokenEnd()
			require.GreaterOrEqual(t, start, previousEnd, "tokens must not overlap")
			require.LessOrEqual(t, start, end, "token must not end before it starts")
			require.LessOrEqual(t, end, len(input), "token must end within the input")
			previousEnd = end

			if tokenType == ErrorToken {
				require.Equal(t, len(input), end, "the tokens must cover the whole input")
				return
			}

			if tokenType != SVGToken && tokenType != MathToken {
				continue
			}

			require.Equal(t, input[start:end], lexer.Text(), "foreign token text must be its source span")
			if errors.Is(lexer.Err(), ErrUnterminatedForeignContent) {
				require.Equal(t, len(input), end, "an unterminated foreign token must run to the end")
			} else {
				require.NoError(t, lexer.Err())
				require.Equal(t, angleBracketClose, input[end-1], "a terminated foreign token must end with '>'")
			}
		}
	})
}

func lexToEnd(t *testing.T, lexer *Lexer) {
	t.Helper()

	for range 2*len(lexer.SourceBytes()) + 2 {
		if lexer.Next() == ErrorToken {
			return
		}
	}

	require.Fail(t, "lexer did not reach the end of the input")
}
