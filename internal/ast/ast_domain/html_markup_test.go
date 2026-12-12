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

package ast_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestElementSelfCloses_VoidElementsAndEmptySVGShapes(t *testing.T) {
	t.Parallel()

	assert.True(t, ElementSelfCloses(&TemplateNode{TagName: "br"}))
	assert.True(t, ElementSelfCloses(&TemplateNode{TagName: "path"}))
	assert.False(t, ElementSelfCloses(&TemplateNode{TagName: "path", InnerHTML: "<title>x</title>"}))
	assert.False(t, ElementSelfCloses(&TemplateNode{TagName: "path", Children: []*TemplateNode{{NodeType: NodeText}}}))
	assert.False(t, ElementSelfCloses(&TemplateNode{TagName: "div"}))
}

func TestSelfClosesWhenEmpty_OnlySVGShapes(t *testing.T) {
	t.Parallel()

	assert.True(t, SelfClosesWhenEmpty("path"))
	assert.True(t, SelfClosesWhenEmpty("circle"))
	assert.False(t, SelfClosesWhenEmpty("br"), "a void element closes itself whatever its content")
	assert.False(t, SelfClosesWhenEmpty("div"))
}

func TestAppendElementAttributes_WritesNodeThenInheritedAttributes(t *testing.T) {
	t.Parallel()

	node := []HTMLAttribute{{Name: "class", Value: "card"}, {Name: "p-key", Value: "r.0"}}
	inherited := []HTMLAttribute{{Name: "class", Value: "ignored"}, {Name: "partial", Value: "p_1"}}

	got := AppendElementAttributes(nil, node, inherited, nil, false)

	assert.Equal(t, ` class="card" p-key="r.0" partial="p_1"`, string(got))
}

func TestAppendElementAttributes_LeavesOutAttributesAWriterReplaces(t *testing.T) {
	t.Parallel()

	node := []HTMLAttribute{{Name: "class", Value: "static"}, {Name: "id", Value: "main"}}
	inherited := []HTMLAttribute{{Name: "title", Value: "inherited"}}
	writers := []*DirectWriter{{Name: "class"}, {Name: "title"}}

	got := AppendElementAttributes(nil, node, inherited, writers, false)

	assert.Equal(t, ` id="main"`, string(got))
}

func TestAppendElementAttributes_FiltersInternalAttributesOnRequest(t *testing.T) {
	t.Parallel()

	node := []HTMLAttribute{{Name: "p-key", Value: "r.0"}, {Name: "href", Value: "/a"}, {Name: "p-ref", Value: "link"}}
	inherited := []HTMLAttribute{{Name: "partial", Value: "p_1"}}

	assert.Equal(t, ` href="/a"`, string(AppendElementAttributes(nil, node, inherited, nil, true)))
}
