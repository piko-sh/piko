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

package daemon_dto

import (
	"net/http"
	"strings"
)

const (
	// pageHeaderCacheControl is the canonical Cache-Control response header key.
	pageHeaderCacheControl = "Cache-Control"

	// cacheDirectiveNoStore is the Cache-Control directive that forbids storing a response.
	cacheDirectiveNoStore = "no-store"

	// cacheDirectiveSeparator separates the directives of a Cache-Control value.
	cacheDirectiveSeparator = ","
)

// PageContentLengthAllowed reports whether a rendered page may be sent with a
// Content-Length that the page writer adds itself.
//
// A page that already carries a length or a Content-Encoding is left alone. A page whose
// Cache-Control forbids storing it is also sent without a length, so it goes out chunked.
// The SPA client reads a page with a known length as a stream so it can report progress,
// and Chromium reports a streamed read of a no-store response as an aborted request
// (net::ERR_ABORTED) even though every byte arrived. Without a length the client reads
// the page in one go and the request completes cleanly.
//
// Takes header (http.Header) which holds the response headers set so far.
//
// Returns bool which is true when the writer may add a Content-Length.
func PageContentLengthAllowed(header http.Header) bool {
	if len(header[wholePageHeaderContentLength]) > 0 || len(header[wholePageHeaderContentEncoding]) > 0 {
		return false
	}
	return !cacheControlForbidsStore(header[pageHeaderCacheControl])
}

// cacheControlForbidsStore reports whether any Cache-Control value holds the no-store
// directive, compared case-insensitively.
//
// Takes values ([]string) which are the Cache-Control header values.
//
// Returns bool which is true when a no-store directive is present.
func cacheControlForbidsStore(values []string) bool {
	for _, value := range values {
		for directive := range strings.SplitSeq(value, cacheDirectiveSeparator) {
			if strings.EqualFold(strings.TrimSpace(directive), cacheDirectiveNoStore) {
				return true
			}
		}
	}
	return false
}
