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

package daemon_frontend

import (
	"strings"
)

const (
	// CoreAssetPath is the embedded asset path of the framework core. Generated code imports
	// the core from CoreServeURL, so the URL never changes; ServedAssetPath decides which
	// build's bytes answer it.
	CoreAssetPath = "built/ppframework.core.es.js"

	// CoreServeURL is the stable specifier imported by compiled components. Full
	// web pages map it to the selected immutable URL.
	CoreServeURL = "/_piko/dist/ppframework.core.es.js"
)

// ServedAssetPath selects the bytes behind an embedded bundle's stable alias.
func (assets *FrameworkAssets) ServedAssetPath(assetPath string) string {
	if name, ok := strings.CutPrefix(assetPath, "built/"); ok {
		if selected, ok := assets.paths[name]; ok && !selected.immutable {
			return selected.path
		}
	}
	return assetPath
}
