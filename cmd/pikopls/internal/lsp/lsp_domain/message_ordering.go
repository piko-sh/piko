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

package lsp_domain

import (
	"context"
)

// orderingReleaseKey is the context key carrying a message's ordering release.
type orderingReleaseKey struct{}

// WithOrderingRelease attaches a function that lets the next message start before the
// current handler replies. A handler may release dispatch after reading its document
// state.
//
// Takes release (func()) which unblocks the next message and must be safe to call
// repeatedly.
//
// Returns context.Context which carries the release.
func WithOrderingRelease(ctx context.Context, release func()) context.Context {
	return context.WithValue(ctx, orderingReleaseKey{}, release)
}

// releaseOrdering lets the next message start before the current request replies. It does
// nothing for a context without a release, such as a background analysis.
func releaseOrdering(ctx context.Context) {
	if release, ok := ctx.Value(orderingReleaseKey{}).(func()); ok && release != nil {
		release()
	}
}
