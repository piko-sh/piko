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

package annotationparity

import (
	"fmt"
	goast "go/ast"
	"go/printer"
	"go/token"
	"reflect"
	"slices"
	"strings"
)

const (
	// maxDifferenceDepth bounds the comparison's recursion.
	maxDifferenceDepth = 512
)

var (
	// goExprType is the go/ast expression interface.
	goExprType = reflect.TypeFor[goast.Expr]()
)

// visitedPair records a pair of pointers already compared, so shared and cyclic values
// are compared once.
type visitedPair struct {
	// valueType is the pointed-to type.
	valueType reflect.Type

	// original is the first value's address.
	original uintptr

	// reloaded is the second value's address.
	reloaded uintptr
}

// comparison holds the state of one comparison.
type comparison struct {
	// visited holds the pointer pairs already compared.
	visited map[visitedPair]struct{}
}

// Difference describes the first difference between two values, or returns an empty
// string when they are equal.
//
// Exported fields are compared recursively. Unexported fields are skipped. Nil and empty
// slices and maps are equal. Go type expressions are compared by their printed form.
// Interface values holding numbers of different types compare by their printed value,
// matching a JSON round trip.
//
// Takes original (any) which is the value as built.
// Takes reloaded (any) which is the value after a round trip.
//
// Returns string which names the path and values of the first difference.
func Difference(original, reloaded any) string {
	return (&comparison{visited: make(map[visitedPair]struct{})}).compare(reflect.ValueOf(original), reflect.ValueOf(reloaded), "$", 0)
}

// compare compares two values at a path.
//
// Takes original (reflect.Value) which is the first value.
// Takes reloaded (reflect.Value) which is the second value.
// Takes path (string) which names the values.
// Takes depth (int) which is the recursion depth.
//
// Returns string which describes the first difference, or is empty.
func (c *comparison) compare(original, reloaded reflect.Value, path string, depth int) string {
	if depth > maxDifferenceDepth {
		return path + ": nested beyond the comparison bound"
	}
	if !original.IsValid() || !reloaded.IsValid() {
		if original.IsValid() == reloaded.IsValid() {
			return ""
		}
		return fmt.Sprintf("%s: one side is missing", path)
	}
	if isGoExpression(original) && isGoExpression(reloaded) {
		return compareGoExpressions(original, reloaded, path)
	}
	if original.Type() != reloaded.Type() {
		return fmt.Sprintf("%s: type %s versus %s", path, original.Type(), reloaded.Type())
	}
	switch original.Kind() {
	case reflect.Pointer:
		return c.comparePointers(original, reloaded, path, depth)
	case reflect.Interface:
		return c.compareInterfaces(original, reloaded, path, depth)
	case reflect.Struct:
		return c.compareStructs(original, reloaded, path, depth)
	case reflect.Slice, reflect.Array:
		return c.compareSequences(original, reloaded, path, depth)
	case reflect.Map:
		return c.compareMaps(original, reloaded, path, depth)
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return ""
	default:
		if original.Interface() != reloaded.Interface() {
			return fmt.Sprintf("%s: %v versus %v", path, original.Interface(), reloaded.Interface())
		}
		return ""
	}
}

// comparePointers compares two pointers by what they point at.
//
// Takes original (reflect.Value) which is the first pointer.
// Takes reloaded (reflect.Value) which is the second pointer.
// Takes path (string) which names the values.
// Takes depth (int) which is the recursion depth.
//
// Returns string which describes the first difference, or is empty.
func (c *comparison) comparePointers(original, reloaded reflect.Value, path string, depth int) string {
	if original.IsNil() || reloaded.IsNil() {
		if original.IsNil() == reloaded.IsNil() {
			return ""
		}
		return fmt.Sprintf("%s: nil versus non-nil (original nil: %t)", path, original.IsNil())
	}
	pair := visitedPair{original: original.Pointer(), reloaded: reloaded.Pointer(), valueType: original.Type()}
	if _, seen := c.visited[pair]; seen {
		return ""
	}
	c.visited[pair] = struct{}{}
	return c.compare(original.Elem(), reloaded.Elem(), path, depth+1)
}

// compareInterfaces compares two interface values by their dynamic values.
//
// Takes original (reflect.Value) which is the first value.
// Takes reloaded (reflect.Value) which is the second value.
// Takes path (string) which names the values.
// Takes depth (int) which is the recursion depth.
//
// Returns string which describes the first difference, or is empty.
func (c *comparison) compareInterfaces(original, reloaded reflect.Value, path string, depth int) string {
	if original.IsNil() || reloaded.IsNil() {
		if original.IsNil() == reloaded.IsNil() {
			return ""
		}
		return fmt.Sprintf("%s: nil versus non-nil (original nil: %t)", path, original.IsNil())
	}
	originalElement, reloadedElement := original.Elem(), reloaded.Elem()
	if originalElement.Type() != reloadedElement.Type() && isNumber(originalElement) && isNumber(reloadedElement) {
		if fmt.Sprint(originalElement.Interface()) != fmt.Sprint(reloadedElement.Interface()) {
			return fmt.Sprintf("%s: %v versus %v", path, originalElement.Interface(), reloadedElement.Interface())
		}
		return ""
	}
	return c.compare(originalElement, reloadedElement, path, depth+1)
}

// compareStructs compares the exported fields of two structs.
//
// Takes original (reflect.Value) which is the first struct.
// Takes reloaded (reflect.Value) which is the second struct.
// Takes path (string) which names the values.
// Takes depth (int) which is the recursion depth.
//
// Returns string which describes the first difference, or is empty.
func (c *comparison) compareStructs(original, reloaded reflect.Value, path string, depth int) string {
	for index := range original.NumField() {
		field := original.Type().Field(index)
		if !field.IsExported() {
			continue
		}
		if difference := c.compare(original.Field(index), reloaded.Field(index), path+"."+field.Name, depth+1); difference != "" {
			return difference
		}
	}
	return ""
}

// compareSequences compares elements in order and treats empty and nil sequences as
// equal.
//
// Takes original (reflect.Value) which is the first sequence.
// Takes reloaded (reflect.Value) which is the second sequence.
// Takes path (string) which names the values.
// Takes depth (int) which is the recursion depth.
//
// Returns string which describes the first difference, or is empty.
func (c *comparison) compareSequences(original, reloaded reflect.Value, path string, depth int) string {
	if original.Len() != reloaded.Len() {
		return fmt.Sprintf("%s: length %d versus %d", path, original.Len(), reloaded.Len())
	}
	for index := range original.Len() {
		if difference := c.compare(original.Index(index), reloaded.Index(index), fmt.Sprintf("%s[%d]", path, index), depth+1); difference != "" {
			return difference
		}
	}
	return ""
}

// compareMaps compares entries in key order and treats empty and nil maps as equal.
//
// Takes original (reflect.Value) which is the first map.
// Takes reloaded (reflect.Value) which is the second map.
// Takes path (string) which names the values.
// Takes depth (int) which is the recursion depth.
//
// Returns string which describes the first difference, or is empty.
func (c *comparison) compareMaps(original, reloaded reflect.Value, path string, depth int) string {
	if original.Len() != reloaded.Len() {
		return fmt.Sprintf("%s: %d entries versus %d", path, original.Len(), reloaded.Len())
	}
	keys := original.MapKeys()
	slices.SortFunc(keys, func(left, right reflect.Value) int {
		return strings.Compare(fmt.Sprint(left.Interface()), fmt.Sprint(right.Interface()))
	})
	for _, key := range keys {
		reloadedValue := reloaded.MapIndex(key)
		entryPath := fmt.Sprintf("%s[%v]", path, key.Interface())
		if !reloadedValue.IsValid() {
			return entryPath + ": missing after the round trip"
		}
		if difference := c.compare(original.MapIndex(key), reloadedValue, entryPath, depth+1); difference != "" {
			return difference
		}
	}
	return ""
}

// compareGoExpressions compares two Go type expressions by their printed form.
//
// Takes original (reflect.Value) which is the first expression.
// Takes reloaded (reflect.Value) which is the second expression.
// Takes path (string) which names the values.
//
// Returns string which describes the difference, or is empty.
func compareGoExpressions(original, reloaded reflect.Value, path string) string {
	originalText, reloadedText := printGoExpression(original), printGoExpression(reloaded)
	if originalText != reloadedText {
		return fmt.Sprintf("%s: %s versus %s", path, originalText, reloadedText)
	}
	return ""
}

// printGoExpression prints a Go expression held in a reflect value.
//
// Takes value (reflect.Value) which holds a go/ast expression.
//
// Returns string which is the printed expression, "<nil>", or "<unprintable: ...>" when
// the printer fails.
func printGoExpression(value reflect.Value) string {
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return "<nil>"
	}
	expression, ok := reflect.TypeAssert[goast.Expr](value)
	if !ok || expression == nil {
		return "<nil>"
	}
	var printed strings.Builder
	if err := printer.Fprint(&printed, token.NewFileSet(), expression); err != nil {
		return fmt.Sprintf("<unprintable: %v>", err)
	}
	return printed.String()
}

// isGoExpression reports whether a value is a concrete Go type expression.
//
// Takes value (reflect.Value) which is the value.
//
// Returns bool which is true for a non-interface value implementing go/ast.Expr.
func isGoExpression(value reflect.Value) bool {
	return value.Kind() != reflect.Interface && value.Type().Implements(goExprType)
}

// isNumber reports whether a value is of a numeric kind.
//
// Takes value (reflect.Value) which is the value.
//
// Returns bool which is true for integer, unsigned and floating-point kinds.
func isNumber(value reflect.Value) bool {
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}
