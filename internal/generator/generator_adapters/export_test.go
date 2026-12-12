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

package generator_adapters

func WithSVGMaxEntries(limit int) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.maxEntries = limit
		}
	}
}

func WithSVGMaxTotalBytes(limit int64) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.maxTotalBytes = limit
		}
	}
}

func WithSVGMaxFileBytes(limit int64) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.maxFileBytes = limit
		}
	}
}

func WithSVGMaxDynamicPerPrefix(limit int) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.maxDynamicPerPrefix = limit
		}
	}
}

func WithSVGMaxProjectSVGs(limit int) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.maxProjectSVGs = limit
		}
	}
}

func WithSVGEntryCacheMaxEntries(limit int) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.entryCacheMaxEntries = limit
		}
	}
}

func WithSVGEntryCacheMaxBytes(limit int64) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		if limit > 0 {
			adapter.entryCacheMaxBytes = limit
		}
	}
}
