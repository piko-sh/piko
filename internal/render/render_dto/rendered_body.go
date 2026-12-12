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

package render_dto

import (
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

// RenderedBodySession is the renderer's per-request state behind a RenderedBody: the
// render context the body was written with and the pooled buffer holding it. Only the
// renderer that made the body reads it.
type RenderedBodySession interface {
	// ReleaseBody returns the render context and the buffer to their pools.
	ReleaseBody()
}

// RenderedBody is a compiled page body rendered ahead of its shell.
//
// Rendering the body first lets a partial that fails inside it produce the same empty
// page as the tree path, and lets cookies set inside it reach the response headers. The
// renderer that made it takes it back when rendering the page; a caller that does not
// render the page must call Release.
//
// Ownership contract: the pointer the renderer hands out points into its pooled
// per-request carrier, so it is valid only until ownership ends. Ownership ends exactly
// once, either when the pointer is passed back to the renderer to render the page or when
// Release is called. After that the holder must drop the pointer and must not read its
// fields, copy it or call Release on it again, because the carrier may already be serving
// another request and a late Release would hand that request's buffer back to the pool.
// Release clears Session, so calling it twice in a row on a body nobody has reused is
// harmless, but that is a guard against mistakes rather than permission. A RenderedBody
// must never be copied by value: a copy keeps the Session and a Release through it would
// release the carrier a second time. The contract is not checked at run time, so that
// handing out and releasing a body allocates nothing on the hot path.
type RenderedBody struct {
	// Session is the renderer state that owns the body's bytes and render context.
	Session RenderedBodySession

	// Failed is the error of a partial that failed inside the body, or nil. When set, the
	// body is empty and the page fails with this error, as it does on the tree path.
	Failed error

	// Diagnostics holds any runtime diagnostics emitted while running DirectBody.
	Diagnostics []*pagecontract_dto.RuntimeDiagnostic
}

// Release returns the body's render context and buffer to their pools and ends the
// holder's ownership of the body (see RenderedBody for the ownership contract).
//
// It does nothing on a nil body or on one already released, but it must not be called
// once the body has been passed back to the renderer, or through a copy of the body.
func (b *RenderedBody) Release() {
	if b == nil || b.Session == nil {
		return
	}
	session := b.Session
	b.Session = nil
	b.Diagnostics = nil
	session.ReleaseBody()
}
