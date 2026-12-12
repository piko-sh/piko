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
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// stackClassTokenCap is the maximum number of distinct class tokens deduplicated on the
	// stack before falling back to a pooled classBuilder.
	stackClassTokenCap = 16

	// classAttrOpenPrefix opens an HTML class attribute with its leading space and quote.
	classAttrOpenPrefix = ` class="`
)

// AppendClassAttrFromString splits raw on ASCII whitespace, removes duplicate tokens in
// first-seen order, and appends the HTML-escaped class attribute directly to destination.
//
// When raw contains no non-whitespace tokens, destination is returned unchanged. Up to
// stackClassTokenCap distinct tokens are handled entirely on the stack with zero heap
// allocations.
//
// Takes destination ([]byte) which receives the appended attribute bytes.
// Takes raw (string) which is the raw CSS class string to process.
//
// Returns []byte which is destination with the class attribute appended when non-empty.
func AppendClassAttrFromString(destination []byte, raw string) []byte {
	if raw == "" {
		return destination
	}
	return appendNormalisedClassAttr(destination, raw, "")
}

// AppendMergedClassAttrStrings merges staticClass and dynamicClass by splitting both on
// ASCII whitespace, removing duplicate tokens in first-seen order, and appending the
// HTML-escaped class attribute directly to destination.
//
// When both inputs contain no non-whitespace tokens, destination is returned unchanged.
// Up to stackClassTokenCap distinct tokens are handled entirely on the stack with zero
// heap allocations.
//
// Takes destination ([]byte) which receives the appended attribute bytes.
// Takes staticClass (string) which is the static class attribute value.
// Takes dynamicClass (string) which is the dynamic class attribute value.
//
// Returns []byte which is destination with the class attribute appended when non-empty.
func AppendMergedClassAttrStrings(destination []byte, staticClass, dynamicClass string) []byte {
	if staticClass == "" && dynamicClass == "" {
		return destination
	}
	return appendNormalisedClassAttr(destination, staticClass, dynamicClass)
}

// appendNormalisedClassAttr deduplicates and appends tokens from first and second onto
// destination using a stack array fast path and falling back to a pooled classBuilder for
// large token counts.
//
// Takes destination ([]byte) which receives the encoded class attribute.
// Takes first (string) which supplies the first class list.
// Takes second (string) which supplies the second class list.
//
// Returns []byte which contains destination with any nonempty class attribute appended.
func appendNormalisedClassAttr(destination []byte, first, second string) []byte {
	var seen [stackClassTokenCap]string
	count := 0

	if first != "" {
		var ok bool
		count, ok = collectStackClassTokens(first, &seen, count)
		if !ok {
			return appendClassAttrViaBuilder(destination, first, second)
		}
	}
	if second != "" {
		var ok bool
		count, ok = collectStackClassTokens(second, &seen, count)
		if !ok {
			return appendClassAttrViaBuilder(destination, first, second)
		}
	}
	if count == 0 {
		return destination
	}

	destination = append(destination, classAttrOpenPrefix...)
	for index := range count {
		if index > 0 {
			destination = append(destination, ' ')
		}
		destination = ast_domain.AppendHTMLEscaped(destination, seen[index])
	}
	return append(destination, '"')
}

// collectStackClassTokens adds unseen class names to a fixed-size token array.
//
// Takes input (string) which contains whitespace-separated class names.
// Takes seen (*[stackClassTokenCap]string) which stores names in encounter order.
// Takes count (int) which counts occupied entries before scanning.
//
// Returns int which counts occupied entries after scanning.
// Returns bool which reports whether all distinct names fit.
func collectStackClassTokens(input string, seen *[stackClassTokenCap]string, count int) (int, bool) {
	tokeniser := stringTokeniser{input: input, position: 0}
	for token, ok := tokeniser.next(); ok; token, ok = tokeniser.next() {
		if slices.Contains(seen[:count], token) {
			continue
		}
		if count >= stackClassTokenCap {
			return count, false
		}
		seen[count] = token
		count++
	}
	return count, true
}

// appendClassAttrViaBuilder handles inputs with more than stackClassTokenCap distinct
// tokens using the pooled classBuilder so behaviour matches buildClassString exactly.
//
// Takes destination ([]byte) which receives the encoded class attribute.
// Takes first (string) which supplies the first class list.
// Takes second (string) which supplies the second class list.
//
// Returns []byte which contains destination with the deduplicated attribute appended.
func appendClassAttrViaBuilder(destination []byte, first, second string) []byte {
	builder := acquireClassBuilder()
	if first != "" {
		processClassString(builder, first)
	}
	if second != "" {
		processClassString(builder, second)
	}
	if builder.buffer.Len() == 0 {
		releaseClassBuilder(builder)
		return destination
	}
	destination = append(destination, classAttrOpenPrefix...)
	destination = ast_domain.AppendHTMLEscapedBytes(destination, builder.buffer.Bytes())
	releaseClassBuilder(builder)
	return append(destination, '"')
}
