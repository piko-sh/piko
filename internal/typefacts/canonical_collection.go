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

package typefacts

import (
	"strings"
)

// CanonicalCollectionParts splits a canonical slice, array or map type, seen through at
// most one pointer, into its map key and its element.
//
// Takes canonical (string) which is a canonical type string such as
// *map[example.org/a.K][]example.org/b.V.
//
// Returns key (string) which is the map key, or empty for a slice or array.
// Returns element (string) which is the element or map value.
// Returns ok (bool) which is false when the type is not a slice, array or map.
func CanonicalCollectionParts(canonical string) (key, element string, ok bool) {
	collection := strings.TrimPrefix(canonical, "*")
	if rest, found := strings.CutPrefix(collection, "map["); found {
		closing := matchingBracket(rest)
		if closing <= 0 || closing == len(rest)-1 {
			return "", "", false
		}
		return rest[:closing], rest[closing+1:], true
	}
	rest, found := strings.CutPrefix(collection, "[")
	if !found {
		return "", "", false
	}
	length, element, found := strings.Cut(rest, "]")
	if !found || strings.Trim(length, "0123456789") != "" || element == "" {
		return "", "", false
	}
	return "", element, true
}

// matchingBracket finds the square bracket that closes an already opened one.
//
// Takes text (string) which starts just after the opening bracket.
//
// Returns int which is the index of the closing bracket, or -1 when there is none.
func matchingBracket(text string) int {
	depth := 0
	for position, character := range text {
		switch character {
		case '[':
			depth++
		case ']':
			if depth == 0 {
				return position
			}
			depth--
		}
	}
	return -1
}
