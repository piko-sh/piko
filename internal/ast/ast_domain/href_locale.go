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
	"strings"
)

// ShouldSkipHrefLocaleTransform reports whether an href is left alone by locale-aware
// link rewriting: empty, absolute http or https, fragment-only, mailto: or tel: links.
//
// The midend's build-time <piko:a> lowering and the runtime link transform share it, so
// both paths agree on which links receive a locale prefix.
//
// Takes href (string) which is the link target.
//
// Returns bool which is true when the href must not be rewritten.
func ShouldSkipHrefLocaleTransform(href string) bool {
	if href == "" {
		return true
	}
	return strings.HasPrefix(href, "http://") ||
		strings.HasPrefix(href, "https://") ||
		strings.HasPrefix(href, "#") ||
		strings.HasPrefix(href, "mailto:") ||
		strings.HasPrefix(href, "tel:")
}
