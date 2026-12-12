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
	"bufio"
	"bytes"
	"io"
	"testing"

	qt "github.com/valyala/quicktemplate"

	"piko.sh/piko/internal/ast/ast_domain"
)

func BenchmarkWriteNodeAndFragmentAttributes(b *testing.B) {
	nodeAttrs := []ast_domain.HTMLAttribute{
		{Name: "class", Value: "card card--featured"},
		{Name: "id", Value: "product-42"},
		{Name: "data-sku", Value: "SKU-0042"},
		{Name: "role", Value: "article"},
		{Name: "aria-labelledby", Value: "product-42-title"},
		{Name: "title", Value: "static title"},
	}
	fragmentAttrs := []ast_domain.HTMLAttribute{
		{Name: "class", Value: "ignored"},
		{Name: "data-pk", Value: "r.0:1:4"},
	}
	writers := []*ast_domain.DirectWriter{{Name: "title"}}
	rctx := NewTestRenderContextBuilder().Build()

	b.Run("bytes.Buffer", func(b *testing.B) {
		var buffer bytes.Buffer
		qw := qt.AcquireWriter(&buffer)
		defer qt.ReleaseWriter(qw)
		b.ReportAllocs()
		for b.Loop() {
			buffer.Reset()
			writeNodeAndFragmentAttributes(nodeAttrs, fragmentAttrs, writers, qw, rctx)
		}
	})
	b.Run("bufio.Writer", func(b *testing.B) {
		buffered := bufio.NewWriterSize(io.Discard, 4096)
		qw := qt.AcquireWriter(buffered)
		defer qt.ReleaseWriter(qw)
		b.ReportAllocs()
		for b.Loop() {
			writeNodeAndFragmentAttributes(nodeAttrs, fragmentAttrs, writers, qw, rctx)
		}
	})
}
