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

package render_domain

import (
	"bytes"
	"testing"

	qt "github.com/valyala/quicktemplate"

	"piko.sh/piko/internal/ast/ast_domain"
)

func BenchmarkRenderPikoSvg_CachedAttrs(b *testing.B) {
	const iconID = "icons/heroicons/outline/shopping-cart.svg"
	builder := newTestRegistryBuilder().withSVG(iconID, "<path d=\"M0 0h24v24H0z\"/>",
		ast_domain.HTMLAttribute{Name: "viewBox", Value: "0 0 24 24"})
	registry := builder.build()
	renderCtx := NewTestRenderContextBuilder().WithRegistry(registry).Build()
	node := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "piko:svg",
		Attributes: []ast_domain.HTMLAttribute{{Name: "src", Value: iconID}, {Name: "class", Value: "icon"}},
	}
	var buffer bytes.Buffer
	qw := qt.AcquireWriter(&buffer)
	defer qt.ReleaseWriter(qw)
	_ = renderPikoSvg(nil, node, qw, renderCtx)

	b.ReportAllocs()
	for b.Loop() {
		buffer.Reset()
		_ = renderPikoSvg(nil, node, qw, renderCtx)
	}
}
