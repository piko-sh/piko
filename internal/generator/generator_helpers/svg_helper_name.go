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

package generator_helpers

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"piko.sh/piko/internal/assetpath"
)

const (
	// svgHelperPrefix prefixes generated Go lookup helper names for dynamic SVG directories.
	svgHelperPrefix = "LookupSVG_"

	// svgHelperRootSlug is used when a dynamic directory prefix resolves to the project
	// root.
	svgHelperRootSlug = "root"

	// svgHelperMaxSlugLen caps the readable slug portion of a dynamic SVG helper identifier.
	svgHelperMaxSlugLen = 48

	// svgHelperHashBytes is the number of SHA-256 bytes appended as hex to disambiguate
	// dynamic SVG helper identifiers.
	svgHelperHashBytes = 4
)

// SVGCatalogueHelperName derives the deterministic, collision-resistant exported Go
// function name for a dynamic SVG directory prefix.
//
// Takes directoryPrefix (string) which is the normalised directory prefix.
//
// Returns string holding a valid exported Go identifier starting with "LookupSVG_".
func SVGCatalogueHelperName(directoryPrefix string) string {
	trimmed := strings.TrimPrefix(directoryPrefix, assetpath.ModuleAliasPrefix)
	trimmed = strings.Trim(trimmed, "/")

	var slug strings.Builder
	slug.Grow(min(len(trimmed), svgHelperMaxSlugLen))
	lastUnderscore := true
	for index := range len(trimmed) {
		if slug.Len() >= svgHelperMaxSlugLen {
			break
		}
		character := trimmed[index]
		if isASCIIAlphaNumeric(character) {
			slug.WriteByte(character)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			slug.WriteByte('_')
			lastUnderscore = true
		}
	}

	cleanSlug := strings.Trim(slug.String(), "_")
	if cleanSlug == "" {
		cleanSlug = svgHelperRootSlug
	}

	sum := sha256.Sum256([]byte(directoryPrefix))
	return svgHelperPrefix + cleanSlug + "_" + hex.EncodeToString(sum[:svgHelperHashBytes])
}

// isASCIIAlphaNumeric reports whether b is an ASCII letter or decimal digit.
//
// Takes b (byte) which supplies the byte to classify.
//
// Returns bool which is false for every non-ASCII byte.
func isASCIIAlphaNumeric(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
