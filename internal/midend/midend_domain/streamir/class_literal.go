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

package streamir

import (
	"piko.sh/piko/internal/ast/ast_domain"
)

// appendNormalisedClassLiteral appends a class attribute holding the distinct
// whitespace-separated tokens of first and then second, in first-seen order and
// HTML-escaped, or nothing when neither holds a token.
//
// This copies the normalisation of generator_helpers.AppendMergedClassAttrStrings, which
// the midend may not import; class_literal_test.go keeps the two in step.
//
// Takes destination ([]byte) which receives the attribute.
// Takes first (string) which is the first class list.
// Takes second (string) which is the second class list.
//
// Returns []byte which is destination with any class attribute appended.
func appendNormalisedClassLiteral(destination []byte, first, second string) []byte {
	seen := make(map[string]struct{})
	tokens := appendDistinctClassTokens(nil, seen, first)
	tokens = appendDistinctClassTokens(tokens, seen, second)
	if len(tokens) == 0 {
		return destination
	}
	destination = append(destination, classAttrOpenPrefix...)
	for index, token := range tokens {
		if index > 0 {
			destination = append(destination, ' ')
		}
		destination = ast_domain.AppendHTMLEscaped(destination, token)
	}
	return append(destination, attrValueCloseQuote...)
}

// appendDistinctClassTokens appends the tokens of input not already in tokens, splitting
// on ASCII whitespace and control bytes as the runtime class tokeniser does.
//
// Takes tokens ([]string) which holds the tokens seen so far, in first-seen order.
// Takes seen (map[string]struct{}) which holds the same tokens for quick lookup and gains
// each token appended.
// Takes input (string) which is the class list to split.
//
// Returns []string which is tokens with input's new tokens appended.
func appendDistinctClassTokens(tokens []string, seen map[string]struct{}, input string) []string {
	for position := 0; position < len(input); {
		for position < len(input) && input[position] <= ' ' {
			position++
		}
		start := position
		for position < len(input) && input[position] > ' ' {
			position++
		}
		if start == position {
			continue
		}
		token := input[start:position]
		if _, duplicate := seen[token]; duplicate {
			continue
		}
		seen[token] = struct{}{}
		tokens = append(tokens, token)
	}
	return tokens
}
