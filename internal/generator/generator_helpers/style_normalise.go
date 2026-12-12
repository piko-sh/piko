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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// stackStyleDeclarationCapacity is the maximum number of distinct CSS declarations held
	// on the stack before falling back to a pooled map.
	stackStyleDeclarationCapacity = 8

	// styleAttrOpenPrefix opens an HTML style attribute with its leading space and quote.
	styleAttrOpenPrefix = ` style="`

	// styleKeyValueSeparator separates a CSS property name from its value.
	styleKeyValueSeparator = ":"

	// styleDeclarationOverheadBytes counts the colon and semicolon added around each
	// declaration.
	styleDeclarationOverheadBytes = 2
)

// styleDeclaration holds a single normalised CSS property name and value pair.
type styleDeclaration struct {
	// key is the trimmed CSS property name.
	key string

	// value is the trimmed CSS property value.
	value string
}

// AppendStyleAttrFromString parses and normalises a raw CSS style string and appends the
// HTML-escaped style attribute directly to destination.
//
// When raw contains no valid declarations, destination is returned unchanged. Up to
// stackStyleDeclarationCapacity distinct declarations are handled entirely on the stack
// with zero heap allocations.
//
// Takes destination ([]byte) which receives the appended attribute bytes.
// Takes raw (string) which is the raw CSS style string to parse.
//
// Returns []byte which is destination with the style attribute appended when non-empty.
func AppendStyleAttrFromString(destination []byte, raw string) []byte {
	if raw == "" {
		return destination
	}

	firstDeclaration, rest, _ := ast_domain.CutStyleDeclaration(raw)
	if rest == "" {
		key, styleValue, found := strings.Cut(firstDeclaration, styleKeyValueSeparator)
		if !found {
			return destination
		}
		key = strings.TrimSpace(key)
		styleValue = strings.TrimSpace(styleValue)
		if key == "" || styleValue == "" {
			return destination
		}
		destination = append(destination, styleAttrOpenPrefix...)
		destination = ast_domain.AppendHTMLEscaped(destination, key)
		destination = append(destination, ':')
		destination = ast_domain.AppendHTMLEscaped(destination, styleValue)
		return append(destination, ';', '"')
	}

	var declarations [stackStyleDeclarationCapacity]styleDeclaration
	if count, ok := parseStyleDeclarationAndRestIntoStack(firstDeclaration, rest, &declarations, 0); ok {
		if count == 0 {
			return destination
		}
		destination = append(destination, styleAttrOpenPrefix...)
		for index := range count {
			destination = ast_domain.AppendHTMLEscaped(destination, declarations[index].key)
			destination = append(destination, ':')
			destination = ast_domain.AppendHTMLEscaped(destination, declarations[index].value)
			destination = append(destination, ';')
		}
		return append(destination, '"')
	}

	builder := acquireStyleBuilder()
	parseStyleStringToMap(raw, builder.stylesMap)
	destination = appendStyleAttrFromBuilder(destination, builder)
	releaseStyleBuilder(builder)
	return destination
}

// StylesFromString parses a raw style string and returns it in a clean, consistent
// format.
//
// Takes style (string) which is the raw style string to parse.
//
// Returns string which is the cleaned and formatted style string.
func StylesFromString(style string) string {
	if style == "" {
		return ""
	}

	firstDeclaration, rest, terminated := ast_domain.CutStyleDeclaration(style)
	if rest == "" {
		key, styleValue, found := strings.Cut(firstDeclaration, styleKeyValueSeparator)
		if !found {
			return ""
		}
		trimmedKey := strings.TrimSpace(key)
		trimmedValue := strings.TrimSpace(styleValue)
		if trimmedKey == "" || trimmedValue == "" {
			return ""
		}
		if terminated && len(trimmedKey) == len(key) && len(trimmedValue) == len(styleValue) {
			return style
		}
		var output strings.Builder
		output.Grow(len(trimmedKey) + len(trimmedValue) + styleDeclarationOverheadBytes)
		_, _ = output.WriteString(trimmedKey)
		_ = output.WriteByte(':')
		_, _ = output.WriteString(trimmedValue)
		_ = output.WriteByte(';')
		return output.String()
	}

	var declarations [stackStyleDeclarationCapacity]styleDeclaration
	if count, ok := parseStyleDeclarationAndRestIntoStack(firstDeclaration, rest, &declarations, 0); ok {
		return buildStyleStringFromDeclarations(declarations[:count])
	}

	builder := acquireStyleBuilder()
	parseStyleStringToMap(style, builder.stylesMap)
	result := buildStyleStringFromBuilder(builder)
	releaseStyleBuilder(builder)
	return result
}

// StylesFromStringMap creates a CSS style string from a map of style names to values.
//
// Takes styles (map[string]string) which provides the style property-value pairs to
// convert.
//
// Returns string which contains the formatted style string with properties in kebab-case
// and sorted order.
func StylesFromStringMap(styles map[string]string) string {
	if len(styles) == 0 {
		return ""
	}

	if len(styles) <= stackStyleDeclarationCapacity {
		var declarations [stackStyleDeclarationCapacity]styleDeclaration
		if count, fits := mergeStyleMapStringIntoStack(styles, &declarations, 0); fits {
			return buildStyleStringFromDeclarations(declarations[:count])
		}
	}

	builder := acquireStyleBuilder()
	mergeStyleMapString(builder.stylesMap, styles)
	result := buildStyleStringFromBuilder(builder)
	releaseStyleBuilder(builder)
	return result
}

// MergeStyles merges multiple style values into a single style string. The Piko emitter
// will attempt to call a more specific, strongly-typed helper first.
//
// Takes values (...any) which are style values to merge. Each value can be a string,
// map[string]string, or map[string]any.
//
// Returns string which contains the merged style attributes.
func MergeStyles(values ...any) string {
	if len(values) == 0 {
		return ""
	}

	if result, ok := mergeStylesStack(values); ok {
		return result
	}

	builder := acquireStyleBuilder()
	for _, dynamicValue := range values {
		switch v := dynamicValue.(type) {
		case string:
			parseStyleStringToMap(v, builder.stylesMap)
		case map[string]string:
			mergeStyleMapString(builder.stylesMap, v)
		case map[string]any:
			mergeStyleMapAny(builder.stylesMap, v)
		}
	}

	result := buildStyleStringFromBuilder(builder)
	releaseStyleBuilder(builder)
	return result
}

// insertStyleDeclaration inserts or updates a sorted declaration in
// declarations[0:count].
//
// If key already exists, its value is updated in place (last-wins). Otherwise key is
// inserted at its sorted position, shifting later entries right.
//
// Takes declarations (*[stackStyleDeclarationCapacity]styleDeclaration) which holds
// sorted declarations.
// Takes count (int) which is the current number of valid declarations.
// Takes key (string) which is the CSS property name.
// Takes value (string) which is the CSS property value.
//
// Returns nextCount (int) which is the updated number of declarations.
// Returns ok (bool) which is false if inserting a new key would exceed
// stackStyleDeclarationCapacity.
func insertStyleDeclaration(declarations *[stackStyleDeclarationCapacity]styleDeclaration, count int, key, value string) (int, bool) {
	position := 0
	for position < count && declarations[position].key < key {
		position++
	}
	if position < count && declarations[position].key == key {
		declarations[position].value = value
		return count, true
	}
	if count >= stackStyleDeclarationCapacity {
		return count, false
	}
	for index := count; index > position; index-- {
		declarations[index] = declarations[index-1]
	}
	declarations[position] = styleDeclaration{key: key, value: value}
	return count + 1, true
}

// deleteStyleDeclaration removes key from the sorted declarations in
// declarations[0:count] if present.
//
// Takes declarations (*[stackStyleDeclarationCapacity]styleDeclaration) which holds
// sorted declarations.
// Takes count (int) which is the current number of valid declarations.
// Takes key (string) which is the CSS property name to remove.
//
// Returns int which is the updated number of declarations.
func deleteStyleDeclaration(declarations *[stackStyleDeclarationCapacity]styleDeclaration, count int, key string) int {
	position := 0
	for position < count && declarations[position].key < key {
		position++
	}
	if position >= count || declarations[position].key != key {
		return count
	}
	for index := position; index+1 < count; index++ {
		declarations[index] = declarations[index+1]
	}
	declarations[count-1] = styleDeclaration{}
	return count - 1
}

// parseStyleDeclarationAndRestIntoStack inserts an already-split first declaration and
// parses any remaining semicolon-separated CSS declarations into declarations.
//
// Takes firstDeclaration (string) which is the first declaration already cut from the
// input.
// Takes rest (string) which holds the remaining semicolon-separated declarations.
// Takes declarations (*[stackStyleDeclarationCapacity]styleDeclaration) which receives up
// to stackStyleDeclarationCapacity distinct declarations in ascending key order.
// Takes count (int) which is the number of declarations already in declarations.
//
// Returns nextCount (int) which is the updated number of valid declarations.
// Returns ok (bool) which is false if more than stackStyleDeclarationCapacity distinct
// declarations are present.
func parseStyleDeclarationAndRestIntoStack(
	firstDeclaration, rest string,
	declarations *[stackStyleDeclarationCapacity]styleDeclaration,
	count int,
) (int, bool) {
	nextCount, fits := parseStyleDeclarationIntoStack(firstDeclaration, declarations, count)
	if !fits {
		return 0, false
	}
	return parseStyleStringIntoStack(rest, declarations, nextCount)
}

// parseStyleDeclarationIntoStack parses a single CSS declaration and inserts it into
// declarations when both key and value are non-empty.
//
// Takes declaration (string) which is a single CSS declaration without trailing
// semicolon.
// Takes declarations (*[stackStyleDeclarationCapacity]styleDeclaration) which receives
// sorted declarations.
// Takes count (int) which is the current number of valid declarations.
//
// Returns nextCount (int) which is the updated number of valid declarations.
// Returns ok (bool) which is false if inserting a new key would exceed
// stackStyleDeclarationCapacity.
func parseStyleDeclarationIntoStack(
	declaration string,
	declarations *[stackStyleDeclarationCapacity]styleDeclaration,
	count int,
) (int, bool) {
	key, styleValue, found := strings.Cut(declaration, styleKeyValueSeparator)
	if !found {
		return count, true
	}
	key = strings.TrimSpace(key)
	styleValue = strings.TrimSpace(styleValue)
	if key == "" || styleValue == "" {
		return count, true
	}
	return insertStyleDeclaration(declarations, count, key, styleValue)
}

// parseStyleStringIntoStack parses raw CSS declarations into a stack-allocated array,
// keeping them sorted by property name with last-wins semantics for duplicate keys.
//
// Takes raw (string) which contains semicolon-separated CSS declarations.
// Takes declarations (*[stackStyleDeclarationCapacity]styleDeclaration) which receives up
// to stackStyleDeclarationCapacity distinct declarations in ascending key order.
// Takes count (int) which is the number of declarations already in declarations.
//
// Returns nextCount (int) which is the updated number of valid declarations.
// Returns ok (bool) which is false if more than stackStyleDeclarationCapacity distinct
// declarations are present.
func parseStyleStringIntoStack(raw string, declarations *[stackStyleDeclarationCapacity]styleDeclaration, count int) (int, bool) {
	remaining := raw
	for remaining != "" {
		declaration, rest, _ := ast_domain.CutStyleDeclaration(remaining)
		remaining = rest
		nextCount, fits := parseStyleDeclarationIntoStack(declaration, declarations, count)
		if !fits {
			return 0, false
		}
		count = nextCount
	}
	return count, true
}

// mergeStyleMapStringIntoStack merges a map of CSS properties into a stack-allocated
// sorted declaration array, converting keys to kebab-case and removing empty values.
//
// Takes sourceMap (map[string]string) which provides the style entries to merge.
// Takes declarations (*[stackStyleDeclarationCapacity]styleDeclaration) which holds
// sorted declarations.
// Takes count (int) which is the number of declarations already in declarations.
//
// Returns nextCount (int) which is the updated number of valid declarations.
// Returns ok (bool) which is false if more than stackStyleDeclarationCapacity distinct
// declarations are needed.
func mergeStyleMapStringIntoStack(
	sourceMap map[string]string,
	declarations *[stackStyleDeclarationCapacity]styleDeclaration,
	count int,
) (int, bool) {
	for key, styleValue := range sourceMap {
		kebabKey := toKebabCase(key)
		if kebabKey == "" {
			continue
		}
		trimmedValue := strings.TrimSpace(styleValue)
		if trimmedValue != "" {
			nextCount, fits := insertStyleDeclaration(declarations, count, kebabKey, trimmedValue)
			if !fits {
				return 0, false
			}
			count = nextCount
		} else {
			count = deleteStyleDeclaration(declarations, count, kebabKey)
		}
	}
	return count, true
}

// mergeStylesStack merges style values on the stack when all inputs are strings or
// map[string]string and the total distinct declaration count fits in
// stackStyleDeclarationCapacity.
//
// Takes values ([]any) which contains style values to merge.
//
// Returns result (string) which is the formatted style string when ok is true.
// Returns ok (bool) which is false when the caller should fall back to the map path.
func mergeStylesStack(values []any) (string, bool) {
	var declarations [stackStyleDeclarationCapacity]styleDeclaration
	count := 0
	for _, dynamicValue := range values {
		switch typed := dynamicValue.(type) {
		case string:
			nextCount, fits := parseStyleStringIntoStack(typed, &declarations, count)
			if !fits {
				return "", false
			}
			count = nextCount
		case map[string]string:
			nextCount, fits := mergeStyleMapStringIntoStack(typed, &declarations, count)
			if !fits {
				return "", false
			}
			count = nextCount
		case map[string]any:
			return "", false
		}
	}
	return buildStyleStringFromDeclarations(declarations[:count]), true
}

// buildStyleStringFromDeclarations formats sorted style declarations as "key:value;...".
//
// Takes declarations ([]styleDeclaration) which holds the sorted declarations to format.
//
// Returns string which is the formatted style string, or empty when declarations is
// empty.
func buildStyleStringFromDeclarations(declarations []styleDeclaration) string {
	if len(declarations) == 0 {
		return ""
	}
	size := 0
	for _, declaration := range declarations {
		size += len(declaration.key) + len(declaration.value) + styleDeclarationOverheadBytes
	}
	var output strings.Builder
	output.Grow(size)
	for _, declaration := range declarations {
		_, _ = output.WriteString(declaration.key)
		_ = output.WriteByte(':')
		_, _ = output.WriteString(declaration.value)
		_ = output.WriteByte(';')
	}
	return output.String()
}

// buildStyleStringFromBuilder builds a sorted style string using a pooled styleBuilder.
//
// Takes builder (*styleBuilder) which holds the parsed CSS property-value map.
//
// Returns string which contains the style attribute value with entries joined by
// semicolons, sorted by property name.
func buildStyleStringFromBuilder(builder *styleBuilder) string {
	if len(builder.stylesMap) == 0 {
		return ""
	}

	builder.keys = builder.keys[:0]
	for key := range builder.stylesMap {
		builder.keys = append(builder.keys, key)
	}
	slices.Sort(builder.keys)

	size := 0
	for _, key := range builder.keys {
		size += len(key) + len(builder.stylesMap[key]) + styleDeclarationOverheadBytes
	}

	var output strings.Builder
	output.Grow(size)
	for _, key := range builder.keys {
		_, _ = output.WriteString(key)
		_ = output.WriteByte(':')
		_, _ = output.WriteString(builder.stylesMap[key])
		_ = output.WriteByte(';')
	}
	return output.String()
}

// appendStyleAttrFromBuilder appends the HTML-escaped style attribute from a populated
// styleBuilder onto destination.
//
// Takes destination ([]byte) which receives the appended attribute bytes.
// Takes builder (*styleBuilder) which holds the parsed style declarations.
//
// Returns []byte which is destination with the style attribute appended when non-empty.
func appendStyleAttrFromBuilder(destination []byte, builder *styleBuilder) []byte {
	if len(builder.stylesMap) == 0 {
		return destination
	}

	builder.keys = builder.keys[:0]
	for key := range builder.stylesMap {
		builder.keys = append(builder.keys, key)
	}
	slices.Sort(builder.keys)

	destination = append(destination, styleAttrOpenPrefix...)
	for _, key := range builder.keys {
		destination = ast_domain.AppendHTMLEscaped(destination, key)
		destination = append(destination, ':')
		destination = ast_domain.AppendHTMLEscaped(destination, builder.stylesMap[key])
		destination = append(destination, ';')
	}
	return append(destination, '"')
}
