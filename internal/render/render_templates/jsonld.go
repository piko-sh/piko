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

package render_templates

import (
	"slices"
)

const (
	// jsonLDEscapeGrowth reserves space for unicode escape sequences when special characters
	// are found in a JSON-LD payload.
	jsonLDEscapeGrowth = 16

	// utf8LineSepLead is the leading byte of UTF-8 sequences for U+2028 and U+2029.
	utf8LineSepLead = 0xe2

	// utf8LineSepMid is the second byte of UTF-8 sequences for U+2028 and U+2029.
	utf8LineSepMid = 0x80

	// utf8LineSepTrail is the third byte of UTF-8 U+2028 (LINE SEPARATOR).
	utf8LineSepTrail = 0xa8

	// utf8ParaSepTrail is the third byte of UTF-8 U+2029 (PARAGRAPH SEPARATOR).
	utf8ParaSepTrail = 0xa9

	// utf8LineSepLen is the byte length of UTF-8 U+2028 and U+2029.
	utf8LineSepLen = 3
)

// AppendSafeJSONLD escapes script-breaking JSON-LD characters for HTML.
//
// The escapes match encoding/json's HTML-safe output.
//
// Takes destination ([]byte) which receives the escaped bytes.
// Takes jsonLD (string) which is the validated JSON-LD payload.
//
// Returns []byte which contains destination followed by the escaped payload.
func AppendSafeJSONLD(destination []byte, jsonLD string) []byte {
	last := 0
	for index := 0; index < len(jsonLD); index++ {
		replacement, step := jsonLDEscapeAt(jsonLD, index)
		if replacement == "" {
			continue
		}
		if last == 0 {
			destination = slices.Grow(destination, len(jsonLD)+jsonLDEscapeGrowth)
		}
		destination = append(destination, jsonLD[last:index]...)
		destination = append(destination, replacement...)
		index += step - 1
		last = index + 1
	}
	if last == 0 {
		return append(destination, jsonLD...)
	}
	return append(destination, jsonLD[last:]...)
}

// jsonLDEscapeAt finds the HTML-safe JSON escape for the character at index.
//
// Takes jsonLD (string) which contains the payload.
// Takes index (int) which is the byte offset of the character.
//
// Returns string which contains the escape, or is empty for a byte to copy as is.
// Returns int which is the number of bytes consumed, or one when no escape is needed.
func jsonLDEscapeAt(jsonLD string, index int) (string, int) {
	switch jsonLD[index] {
	case '<':
		return `\u003c`, 1
	case '>':
		return `\u003e`, 1
	case '&':
		return `\u0026`, 1
	case utf8LineSepLead:
		return utf8SeparatorEscape(jsonLD, index)
	default:
		return "", 1
	}
}

// utf8SeparatorEscape escapes a UTF-8 line or paragraph separator at index.
//
// Takes text (string) which contains the payload.
// Takes index (int) which points to the first byte of the candidate separator.
//
// Returns string which contains the escape, or is empty without a complete separator.
// Returns int which is the number of bytes consumed, or one when no escape is needed.
func utf8SeparatorEscape(text string, index int) (string, int) {
	if index+utf8LineSepLen > len(text) || text[index+1] != utf8LineSepMid {
		return "", 1
	}
	switch text[index+2] {
	case utf8LineSepTrail:
		return `\u2028`, utf8LineSepLen
	case utf8ParaSepTrail:
		return `\u2029`, utf8LineSepLen
	default:
		return "", 1
	}
}
