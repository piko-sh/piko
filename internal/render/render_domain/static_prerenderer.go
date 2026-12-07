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
	"context"
	"errors"
	"fmt"

	qt "github.com/valyala/quicktemplate"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/render/render_dto"
)

var (
	// errStaticPrerenderDiagnostics is returned when a static subtree rendered but reported
	// warnings or errors, such as an unresolved piko:svg asset.
	errStaticPrerenderDiagnostics = errors.New("static node render reported problems")
)

// RenderStaticNode renders a static subtree to HTML at build time.
//
// Text and attribute values are written verbatim. Supply the same escaped values as the
// runtime renderer to get byte-identical HTML.
//
// Takes node (*ast_domain.TemplateNode) which contains the static subtree.
// Takes options (render_dto.StaticRenderOptions) which holds the render's settings.
//
// Returns []byte which contains the rendered HTML.
// Returns error when rendering fails or the buffer cannot be flushed.
func (ro *RenderOrchestrator) RenderStaticNode(ctx context.Context, node *ast_domain.TemplateNode, options render_dto.StaticRenderOptions) ([]byte, error) {
	var buffer bytes.Buffer
	const staticNodeBufferSize = 256
	buffer.Grow(staticNodeBufferSize)

	bufWriter := bufio.NewWriter(&buffer)
	qw := qt.AcquireWriter(bufWriter)
	defer qt.ReleaseWriter(qw)

	rctx := &renderContext{}
	rctx.originalCtx = ctx
	rctx.stripHTMLComments = options.StripHTMLComments

	if err := ro.renderNode(ctx, node, qw, rctx); err != nil {
		return nil, fmt.Errorf("rendering static node: %w", err)
	}
	if count := len(rctx.diagnostics.Errors) + len(rctx.diagnostics.Warnings); count > 0 {
		return nil, fmt.Errorf("rendering static node: %w (%d reported, first: %s)",
			errStaticPrerenderDiagnostics, count, rctx.diagnostics.firstProblem())
	}

	if err := bufWriter.Flush(); err != nil {
		return nil, fmt.Errorf("flushing static node buffer: %w", err)
	}

	return buffer.Bytes(), nil
}
