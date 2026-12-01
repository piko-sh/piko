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

package templater_adapters

import (
	"cmp"
	"iter"
	"slices"
	"strings"

	"piko.sh/piko/internal/templater/templater_domain"
)

// interpretedManifestStoreView implements ManifestStoreView as a lightweight read-only
// view over the InterpretedManifestRunner's cache. The RouterManager uses it in dev-i
// mode to mount routes after each JIT build.
//
// When a compiler owns the cache, the view reads entries under the compiler's lock.
type interpretedManifestStoreView struct {
	// r references the parent runner for cache and lock access.
	r *InterpretedManifestRunner
}

// errorPageTier ranks error-page matches from most to least specific.
type errorPageTier int

const (
	// tierExact is an error page for the exact status code.
	tierExact errorPageTier = iota

	// tierRange is an error page for a status range.
	tierRange

	// tierCatchAll is the catch-all error page.
	tierCatchAll

	// tierNone marks an entry that is no error page for the status.
	tierNone
)

// GetKeys reads the sorted component keys through the runner's synchronised cache.
//
// The view can be read while requests update the compiler cache.
//
// Returns []string which contains all keys in sorted order.
func (v *interpretedManifestStoreView) GetKeys() []string {
	return v.r.cachedKeys()
}

// GetPageEntry looks up a page through the runner's synchronised cache.
//
// The view can be read while requests update the compiler cache.
//
// Takes path (string) which specifies the key to look up in the cache.
//
// Returns templater_domain.PageEntryView which holds the cached entry, or nil on a miss.
// Returns bool which reports whether the entry was found.
func (v *interpretedManifestStoreView) GetPageEntry(path string) (templater_domain.PageEntryView, bool) {
	entry, found := v.r.lookupPageEntry(path)
	if !found {
		return nil, false
	}
	return entry, true
}

// FindErrorPage looks up the most specific error page for a status code and path.
//
// It uses the same three-tier fallback chain as the compiled ManifestStore: exact
// status-code match first, then range match, then catch-all. Within each tier the
// candidate with the longest matching ScopePath wins.
//
// Takes statusCode (int) which is the HTTP status code to match.
// Takes requestPath (string) which is the URL path being requested.
//
// Returns templater_domain.PageEntryView which is the matching error page entry.
// Returns bool which is true when a matching error page was found.
func (v *interpretedManifestStoreView) FindErrorPage(statusCode int, requestPath string) (templater_domain.PageEntryView, bool) {
	return v.r.FindErrorPage(statusCode, requestPath)
}

// ListPreviewEntries reads preview entries through the runner's synchronised cache.
//
// The view can be read while requests update the compiler cache.
//
// Returns []templater_domain.PreviewCatalogueEntry which contains preview entries sorted
// by source path.
func (v *interpretedManifestStoreView) ListPreviewEntries() []templater_domain.PreviewCatalogueEntry {
	return listPreviewEntriesFromCache(v.r.liveEntries())
}

// findErrorPageInEntries selects an exact status match, then a range match, then a
// catch-all.
//
// Within a tier, the longest matching scope wins.
//
// Takes entries (iter.Seq[*PageEntry]) which yields the candidate entries without copying
// them.
// Takes statusCode (int) which is the HTTP status code to match.
// Takes requestPath (string) which is the URL path being requested.
//
// Returns templater_domain.PageEntryView which holds the matching error page, or nil when
// none matched.
// Returns bool which reports whether a page matched.
func findErrorPageInEntries(
	entries iter.Seq[*PageEntry],
	statusCode int,
	requestPath string,
) (templater_domain.PageEntryView, bool) {
	var best [tierNone]*PageEntry
	var bestLength [tierNone]int
	for entry := range entries {
		if entry == nil || entry.ErrorDispatch == nil {
			continue
		}
		dispatch := entry.ErrorDispatch
		tier := errorPageTierOf(dispatch, statusCode)
		if tier == tierNone || !strings.HasPrefix(requestPath, dispatch.ScopePath) {
			continue
		}
		if best[tier] == nil || len(dispatch.ScopePath) > bestLength[tier] {
			best[tier] = entry
			bestLength[tier] = len(dispatch.ScopePath)
		}
	}
	for _, entry := range best {
		if entry != nil {
			return entry, true
		}
	}
	return nil, false
}

// errorPageTierOf returns the tier an error page belongs to for a status code.
//
// Takes dispatch (*ErrorPageDispatch) which describes the error page.
// Takes statusCode (int) which is the HTTP status code.
//
// Returns errorPageTier which is tierNone when the page does not serve the status.
func errorPageTierOf(dispatch *ErrorPageDispatch, statusCode int) errorPageTier {
	switch {
	case dispatch.IsCatchAll:
		return tierCatchAll
	case dispatch.StatusCodeMin == 0 && dispatch.StatusCodeMax == 0 && dispatch.StatusCode == statusCode:
		return tierExact
	case dispatch.StatusCodeMin > 0 && dispatch.StatusCodeMax > 0 &&
		statusCode >= dispatch.StatusCodeMin && statusCode <= dispatch.StatusCodeMax:
		return tierRange
	default:
		return tierNone
	}
}

// listPreviewEntriesFromCache builds the preview catalogue from the supplied entry set,
// returning entries with a Preview function sorted by source path.
//
// Takes entries (map[string]*PageEntry) which holds the candidate entries to scan.
//
// Returns []templater_domain.PreviewCatalogueEntry sorted by source path.
func listPreviewEntriesFromCache(entries map[string]*PageEntry) []templater_domain.PreviewCatalogueEntry {
	var previews []templater_domain.PreviewCatalogueEntry
	for _, entry := range entries {
		if entry == nil || !entry.HasPreview || entry.previewFunc == nil {
			continue
		}
		componentType := classifyComponentType(entry.OriginalSourcePath)
		scenarios := entry.previewFunc()
		previews = append(previews, templater_domain.PreviewCatalogueEntry{
			OriginalSourcePath: entry.OriginalSourcePath,
			ComponentType:      componentType,
			Scenarios:          scenarios,
		})
	}

	slices.SortFunc(previews, func(a, b templater_domain.PreviewCatalogueEntry) int {
		return cmp.Compare(a.OriginalSourcePath, b.OriginalSourcePath)
	})

	return previews
}

// classifyComponentType determines the component type from its source path prefix.
//
// Takes sourcePath (string) which is the source path to classify.
//
// Returns string which is the component type ("page", "partial", "email", "pdf", or
// "component").
func classifyComponentType(sourcePath string) string {
	switch {
	case strings.HasPrefix(sourcePath, "pages/") || strings.HasPrefix(sourcePath, "e2e/pages/"):
		return "page"
	case strings.HasPrefix(sourcePath, "partials/") || strings.HasPrefix(sourcePath, "e2e/partials/"):
		return "partial"
	case strings.HasPrefix(sourcePath, "emails/"):
		return "email"
	case strings.HasPrefix(sourcePath, "pdfs/"):
		return "pdf"
	default:
		return "component"
	}
}

// NewInterpretedManifestStoreView creates a ManifestStoreView that uses the interpreted
// runner's in-memory cache.
//
// Takes r (*InterpretedManifestRunner) which provides the in-memory cache for manifest
// data.
//
// Returns templater_domain.ManifestStoreView which gives read access to the cached
// manifest entries.
func NewInterpretedManifestStoreView(r *InterpretedManifestRunner) templater_domain.ManifestStoreView {
	return &interpretedManifestStoreView{r: r}
}
