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

package telemetry_grpcpwk

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"piko.sh/periwinkle/wire"
)

const (
	// maxValueDepth limits how deeply lists and maps nest inside one field value.
	maxValueDepth = 64

	// maxValueNodes limits the total number of nodes in a field, including the root.
	maxValueNodes = 4096

	// utf8RepairGrowth bounds the size increase when U+FFFD replaces invalid bytes.
	utf8RepairGrowth = 3

	// valueTooLargeText replaces a value that exceeds a conversion limit.
	valueTooLargeText = "[value exceeds field limits]"
)

// FieldLimits bounds one typed field value.
//
// Nonpositive limits use the encoder defaults. The encoder still enforces its own limits
// if the caller sets higher ones.
type FieldLimits struct {
	// MaxStringBytes limits each string, map key and byte slice to 1 MiB by default.
	MaxStringBytes int

	// MaxDepth limits nested lists and maps to 64 levels by default.
	MaxDepth int

	// MaxNodes counts the root, list elements and map values up to a default of 4,096.
	MaxNodes int
}

// valueCaps applies string, depth and size limits to a dynamic value.
type valueCaps struct {
	// truncations counts shortened strings and dropped values, or is nil to skip counting.
	truncations *atomic.Uint64

	// maxStringBytes limits each string, map key and byte slice.
	maxStringBytes int

	// maxDepth limits list and map nesting, counting the root as depth 1.
	maxDepth int

	// maxNodes limits the number of values.
	maxNodes int
}

// normalised replaces zero or negative limits with the encoder's field limits.
//
// Returns FieldLimits which holds positive limits.
func (l FieldLimits) normalised() FieldLimits {
	if l.MaxStringBytes <= 0 {
		l.MaxStringBytes = maxStringBytes
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = maxValueDepth
	}
	if l.MaxNodes <= 0 {
		l.MaxNodes = maxValueNodes
	}
	return l
}

// apply returns value unchanged when it fits the limits, or a capped copy.
//
// The original value is never modified. Map entries are capped in key order so the same
// value always keeps the same entries.
//
// Takes value (wire.Value) which is the value to check.
//
// Returns wire.Value which fits the limits.
// Returns bool which reports whether a copy was made.
func (c valueCaps) apply(value wire.Value) (wire.Value, bool) {
	budget := c.maxNodes
	if c.fits(value, 1, &budget) {
		return value, false
	}
	budget = c.maxNodes - 1
	return c.prune(value, 1, &budget), true
}

// fits reports whether value and its descendants already meet the limits.
//
// Takes value (wire.Value) which is the node to check.
// Takes depth (int) which is the node's depth, starting at 1.
// Takes budget (*int) which counts the nodes still allowed.
//
// Returns bool which is false as soon as one limit is exceeded.
func (c valueCaps) fits(value wire.Value, depth int, budget *int) bool {
	*budget--
	if *budget < 0 {
		return false
	}
	switch value.Kind() {
	case wire.ValueString:
		text, _ := value.AsString()
		return !textNeedsCap(text, c.maxStringBytes)
	case wire.ValueBytes:
		data, _ := value.AsBytes()
		return len(data) <= c.maxStringBytes
	case wire.ValueList:
		items, _ := value.AsList()
		return depth <= c.maxDepth && !slices.ContainsFunc(items, func(item wire.Value) bool {
			return !c.fits(item, depth+1, budget)
		})
	case wire.ValueMap:
		if depth > c.maxDepth {
			return false
		}
		entries, _ := value.AsMap()
		for key, item := range entries {
			if textNeedsCap(key, c.maxStringBytes) || !c.fits(item, depth+1, budget) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

// prune copies value with strings shortened, deep containers replaced by null and
// elements past the node budget dropped.
//
// Takes value (wire.Value) which is the node to copy. The caller has already counted it.
// Takes depth (int) which is the node's depth, starting at 1.
// Takes budget (*int) which counts the nodes still allowed.
//
// Returns wire.Value which fits the limits.
func (c valueCaps) prune(value wire.Value, depth int, budget *int) wire.Value {
	switch value.Kind() {
	case wire.ValueString:
		text, _ := value.AsString()
		return wire.StringValue(c.capText(text))
	case wire.ValueBytes:
		data, _ := value.AsBytes()
		if len(data) <= c.maxStringBytes {
			return value
		}
		c.countTruncation()
		return wire.BytesValue(data[:c.maxStringBytes])
	case wire.ValueList:
		if depth > c.maxDepth {
			c.countTruncation()
			return wire.NullValue()
		}
		return c.pruneList(value, depth, budget)
	case wire.ValueMap:
		if depth > c.maxDepth {
			c.countTruncation()
			return wire.NullValue()
		}
		return c.pruneMap(value, depth, budget)
	default:
		return value
	}
}

// pruneList copies a list, dropping the elements past the node budget.
//
// Takes value (wire.Value) which holds the list.
// Takes depth (int) which is the list's depth.
// Takes budget (*int) which counts the nodes still allowed.
//
// Returns wire.Value which holds the capped list.
func (c valueCaps) pruneList(value wire.Value, depth int, budget *int) wire.Value {
	items, _ := value.AsList()
	kept := make([]wire.Value, 0, min(len(items), max(*budget, 0)))
	for _, item := range items {
		if *budget <= 0 {
			c.countTruncation()
			break
		}
		*budget--
		kept = append(kept, c.prune(item, depth+1, budget))
	}
	return wire.ListValue(kept...)
}

// pruneMap copies entries in key order until the node budget runs out.
//
// When shortened keys collide, the last retained entry for that key wins.
//
// Takes value (wire.Value) which holds the map.
// Takes depth (int) which is the map's depth.
// Takes budget (*int) which counts the nodes still allowed.
//
// Returns wire.Value which holds the capped map.
func (c valueCaps) pruneMap(value wire.Value, depth int, budget *int) wire.Value {
	entries, _ := value.AsMap()
	kept := make(map[string]wire.Value, min(len(entries), max(*budget, 0)))
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		if *budget <= 0 {
			c.countTruncation()
			break
		}
		*budget--
		kept[c.capText(key)] = c.prune(entries[key], depth+1, budget)
	}
	return wire.MapValue(kept)
}

// capText shortens a string and counts any truncation.
//
// Takes text (string) which supplies the original string.
//
// Returns string which fits maxStringBytes after UTF-8 repair.
func (c valueCaps) capText(text string) string {
	capped, truncated := capText(text, c.maxStringBytes)
	if truncated {
		c.countTruncation()
	}
	return capped
}

// countTruncation records one shortened string or dropped value.
func (c valueCaps) countTruncation() {
	if c.truncations != nil {
		c.truncations.Add(1)
	}
}

// StringField builds a field holding a string value.
//
// Takes key (string) which is the field's key.
// Takes value (string) which is the field's value.
//
// Returns Field which holds the key and string value.
func StringField(key, value string) Field {
	return Field{Key: key, Value: new(wire.StringValue(value))}
}

// FieldValue converts a Go value into a typed telemetry field.
//
// Durations become integer nanoseconds. Errors and unsupported values become text. The
// result can share plain byte slices and existing wire.Value data with the input. Keep
// that storage unchanged while the field is in use.
//
// Exceeding MaxDepth or wire.DefaultValueMaxNodes replaces the whole value with a marker
// string. MaxNodes keeps the first list elements and the first map entries in sorted key
// order.
//
// Takes value (any) which supplies the Go value to convert.
// Takes limits (FieldLimits) which bound the result.
//
// Returns wire.Value which holds the converted value.
// Returns bool which reports whether conversion repaired, shortened, dropped or replaced
// any data to meet the limits.
func FieldValue(value any, limits FieldLimits) (wire.Value, bool) {
	limits = limits.normalised()
	var converted wire.Value
	replaced := false
	switch typed := value.(type) {
	case string:
		converted = wire.StringValue(typed)
	case error:
		converted = wire.StringValue(fmt.Sprint(typed))
	default:
		var err error
		converted, err = wire.ValueFromAny(value, wire.WithValueMaxDepth(limits.MaxDepth))
		switch {
		case err == nil:
		case errors.Is(err, wire.ErrLimitExceeded):
			converted, replaced = wire.StringValue(valueTooLargeText), true
		default:
			converted = wire.StringValue(fmt.Sprint(value))
		}
	}
	caps := valueCaps{
		truncations:    nil,
		maxStringBytes: limits.MaxStringBytes,
		maxDepth:       limits.MaxDepth,
		maxNodes:       limits.MaxNodes,
	}
	capped, changed := caps.apply(converted)
	return capped, replaced || changed
}

// textNeedsCap reports whether text must be repaired or shortened to fit maxBytes.
//
// Strings up to a third of maxBytes still fit after the encoder replaces every byte with
// U+FFFD, so they skip UTF-8 validation.
//
// Takes text (string) which is the string to check.
// Takes maxBytes (int) which is the byte limit.
//
// Returns bool which is true when capText will change text.
func textNeedsCap(text string, maxBytes int) bool {
	if len(text) <= maxBytes/utf8RepairGrowth {
		return false
	}
	return len(text) > maxBytes || !utf8.ValidString(text)
}

// capText shortens text at a rune boundary so UTF-8 repair cannot exceed maxBytes.
//
// The encoder can repair strings up to a third of the limit without exceeding it. Longer
// strings are repaired before truncation.
//
// Takes text (string) which is the string to cap.
// Takes maxBytes (int) which limits the encoded length in bytes.
//
// Returns string which fits maxBytes after UTF-8 repair.
// Returns bool which reports whether the repaired text was shortened.
func capText(text string, maxBytes int) (string, bool) {
	if len(text) <= maxBytes/utf8RepairGrowth {
		return text, false
	}
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, utf8ReplacementCharacter)
	}
	return TruncateUTF8(text, maxBytes)
}
