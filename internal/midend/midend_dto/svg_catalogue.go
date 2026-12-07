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

package midend_dto

const (
	// SVGProjectDirectoryPrefix is the reserved DynamicDirectories key holding the bounded
	// whole-project SVG catalogue for variable <piko:svg :src="expr"> lookups.
	SVGProjectDirectoryPrefix = ""

	// SVGProjectHelperName is the generated lookup helper identifier for the whole-project
	// SVG catalogue.
	SVGProjectHelperName = "LookupSVG_project"
)

// SVGAssetEntry holds one pre-parsed build-time SVG asset ready for inline stream
// lowering and sprite registration.
type SVGAssetEntry struct {
	// AssetID is the canonical project-relative asset identifier.
	AssetID string

	// RelativePath is the slash-normalised path relative to the project root, used to match
	// "@/" alias paths alongside AssetID in dynamic lookup helpers.
	RelativePath string

	// EscapedID is the HTML-escaped symbol identifier used inside <use href>.
	EscapedID string

	// Digest is the content hash of the source SVG file for cache invalidation.
	Digest string

	// OpenTagAttrs holds canonical root <svg> attributes merged at build time.
	OpenTagAttrs string

	// SymbolMarkup holds the pre-built <symbol>...</symbol> sprite markup.
	SymbolMarkup string

	// DefsMarkup holds any extracted <defs> children hoisted out of the SVG, or empty.
	DefsMarkup string

	// ViewBox holds the root viewBox attribute value, if any.
	ViewBox string

	// Width holds the root width attribute value, if any.
	Width string

	// Height holds the root height attribute value, if any.
	Height string

	// Valid reports whether the source SVG parsed cleanly. Invalid entries force fallback to
	// the runtime SVG hole.
	Valid bool
}

// SVGDynamicDirectoryEntry holds the bounded snapshot of SVG assets under one dynamic
// :src directory prefix.
type SVGDynamicDirectoryEntry struct {
	// DirectoryPrefix is the normalised directory prefix (for example "@/lib/icons/").
	DirectoryPrefix string

	// HelperName is the Go identifier of the shared generated lookup helper.
	HelperName string

	// DirectoryDigest digests the directory listing and member hashes for per-component
	// cache invalidation.
	DirectoryDigest string

	// Entries lists valid SVG assets in sorted AssetID order, capped by MaxDynamicPerPrefix.
	Entries []SVGAssetEntry

	// Truncated reports that the directory held more assets than MaxDynamicPerPrefix.
	Truncated bool
}

// SVGLookupResult reports the outcome of looking up one static SVG path in a snapshot.
type SVGLookupResult struct {
	// Entry holds the matched SVG asset when Found is true.
	Entry SVGAssetEntry

	// Found reports whether the path existed in the snapshot.
	Found bool
}

// SVGCatalogueSnapshot is an immutable, bounded snapshot of build-time SVG assets handed
// to the pure midend compiler.
type SVGCatalogueSnapshot struct {
	// Assets maps normalised static SVG source paths to parsed asset entries.
	Assets map[string]SVGAssetEntry

	// DynamicDirectories maps normalised directory prefixes to bounded directory snapshots
	// for dynamic <piko:svg :src> lookups.
	DynamicDirectories map[string]SVGDynamicDirectoryEntry

	// TotalBytes records total SVG source bytes read while building the snapshot.
	TotalBytes int64

	// MaxEntries records the configured entry cap applied when building the snapshot.
	MaxEntries int

	// MaxDynamicPerPrefix records the configured per-directory cap applied to
	// DynamicDirectories entries.
	MaxDynamicPerPrefix int

	// Truncated reports that a configured entry or byte limit was reached.
	Truncated bool
}

// Lookup looks up one normalised SVG path in the snapshot.
//
// Takes assetPath (string) which is the normalised source path.
//
// Returns SVGLookupResult which has Found set to false when the snapshot is nil or the
// path is absent.
func (snapshot *SVGCatalogueSnapshot) Lookup(assetPath string) SVGLookupResult {
	if snapshot == nil || len(snapshot.Assets) == 0 {
		return SVGLookupResult{Entry: SVGAssetEntry{}, Found: false}
	}
	entry, ok := snapshot.Assets[assetPath]
	if !ok {
		return SVGLookupResult{Entry: SVGAssetEntry{}, Found: false}
	}
	return SVGLookupResult{Entry: entry, Found: true}
}

// LookupDynamicDirectory looks up one normalised directory prefix in the snapshot.
//
// Takes prefix (string) which is the normalised directory prefix.
//
// Returns SVGDynamicDirectoryEntry which holds the bounded directory snapshot.
// Returns bool which is true when the prefix was found.
func (snapshot *SVGCatalogueSnapshot) LookupDynamicDirectory(prefix string) (SVGDynamicDirectoryEntry, bool) {
	if snapshot == nil || len(snapshot.DynamicDirectories) == 0 {
		return SVGDynamicDirectoryEntry{}, false
	}
	entry, ok := snapshot.DynamicDirectories[prefix]
	return entry, ok
}
