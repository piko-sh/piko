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
	"cmp"
	"fmt"
	"reflect"
	"slices"
)

// SortedMapKeys sorts the keys of a map for p-for iteration.
//
// Strings sort lexically, numbers numerically with NaN first, and booleans with false
// first. Other keys sort by fmt text, with Go-syntax text breaking ties. Interface keys
// sort first by dynamic kind and type name. Keys that still tie may appear in map
// iteration order. Address-based keys may sort differently across processes.
//
// Takes m (map[K]V) which is the map to iterate, including named map types.
//
// Returns []K which holds the sorted keys, or nil for an empty or nil map.
func SortedMapKeys[K comparable, V any](m map[K]V) []K {
	if len(m) == 0 {
		return nil
	}
	keys := make([]K, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sortKeys(keys)
	return keys
}

// SortedMapKeyValues sorts reflected map keys using the comparator from SortedMapKeys.
//
// Takes m (reflect.Value) which is the map to iterate.
// Takes keyType (reflect.Type) which is the type to convert each key to.
//
// Returns reflect.Value which holds the sorted slice, or a nil slice for an empty, nil or
// non-map value or an incompatible key type.
func SortedMapKeyValues(m reflect.Value, keyType reflect.Type) reflect.Value {
	sliceType := reflect.SliceOf(keyType)
	if m.Kind() != reflect.Map || m.Len() == 0 || !m.Type().Key().ConvertibleTo(keyType) {
		return reflect.Zero(sliceType)
	}
	keys := reflect.MakeSlice(sliceType, m.Len(), m.Len())
	iterator := m.MapRange()
	for index := 0; iterator.Next(); index++ {
		key := iterator.Key()
		if !key.Type().AssignableTo(keyType) {
			key = key.Convert(keyType)
		}
		keys.Index(index).Set(key)
	}
	sortKeyValues(keys)
	return keys
}

// sortKeys sorts keys in place, using slices.Sort for unnamed string and number keys and
// the reflect comparator for every other key type.
//
// Takes keys ([]K) which is the slice to sort.
func sortKeys[K comparable](keys []K) {
	switch typed := any(keys).(type) {
	case []string:
		slices.Sort(typed)
	case []int:
		slices.Sort(typed)
	case []int8:
		slices.Sort(typed)
	case []int16:
		slices.Sort(typed)
	case []int32:
		slices.Sort(typed)
	case []int64:
		slices.Sort(typed)
	case []uint:
		slices.Sort(typed)
	case []uint8:
		slices.Sort(typed)
	case []uint16:
		slices.Sort(typed)
	case []uint32:
		slices.Sort(typed)
	case []uint64:
		slices.Sort(typed)
	case []uintptr:
		slices.Sort(typed)
	case []float64:
		slices.Sort(typed)
	case []float32:
		slices.Sort(typed)
	default:
		sortKeyValues(reflect.ValueOf(keys))
	}
}

// sortKeyValues sorts a slice held in a reflect.Value in place, picking the comparator
// once from the element kind so each comparison reads the keys without boxing them. Keys
// that compare equal keep their original order.
//
// Takes keys (reflect.Value) which holds the slice to sort.
func sortKeyValues(keys reflect.Value) {
	length := keys.Len()
	if length < 2 {
		return
	}
	compare := comparatorForKind(keys.Type().Elem().Kind())
	order := make([]int, length)
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(left, right int) int {
		return compare(keys.Index(left), keys.Index(right))
	})
	sorted := reflect.MakeSlice(keys.Type(), length, length)
	for position, index := range order {
		sorted.Index(position).Set(keys.Index(index))
	}
	reflect.Copy(keys, sorted)
}

// comparatorForKind selects a comparator for keys of one kind.
//
// Takes kind (reflect.Kind) which is the kind of both keys passed to the comparator.
//
// Returns func(reflect.Value, reflect.Value) int which orders two keys of that kind.
func comparatorForKind(kind reflect.Kind) func(left, right reflect.Value) int {
	switch kind {
	case reflect.String:
		return compareStringKeys
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return compareIntKeys
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return compareUintKeys
	case reflect.Float32, reflect.Float64:
		return compareFloatKeys
	case reflect.Bool:
		return compareBoolKeys
	case reflect.Interface:
		return compareInterfaceKeys
	default:
		return compareFormattedKeys
	}
}

// compareStringKeys orders two string keys lexically.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareStringKeys(left, right reflect.Value) int {
	return cmp.Compare(left.String(), right.String())
}

// compareIntKeys orders two signed integer keys numerically.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareIntKeys(left, right reflect.Value) int {
	return cmp.Compare(left.Int(), right.Int())
}

// compareUintKeys orders two unsigned integer keys numerically.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareUintKeys(left, right reflect.Value) int {
	return cmp.Compare(left.Uint(), right.Uint())
}

// compareFloatKeys orders two float keys numerically, with NaN first.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareFloatKeys(left, right reflect.Value) int {
	return cmp.Compare(left.Float(), right.Float())
}

// compareBoolKeys orders two boolean keys with false first.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareBoolKeys(left, right reflect.Value) int {
	return cmp.Compare(boolRank(left.Bool()), boolRank(right.Bool()))
}

// compareInterfaceKeys orders two keys of an interface key type by their dynamic type
// first, then with the comparator for that type's kind.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareInterfaceKeys(left, right reflect.Value) int {
	leftElement, rightElement := left.Elem(), right.Elem()
	if byType := compareKeyTypes(leftElement, rightElement); byType != 0 || !leftElement.IsValid() {
		return byType
	}
	return comparatorForKind(leftElement.Kind())(leftElement, rightElement)
}

// compareFormattedKeys orders two keys of a kind with no natural order by their fmt text,
// with their Go-syntax text breaking ties.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is negative, zero or positive as left sorts before, with or after
// right.
func compareFormattedKeys(left, right reflect.Value) int {
	leftKey, rightKey := left.Interface(), right.Interface()
	return cmp.Or(
		cmp.Compare(fmt.Sprint(leftKey), fmt.Sprint(rightKey)),
		cmp.Compare(fmt.Sprintf("%#v", leftKey), fmt.Sprintf("%#v", rightKey)),
	)
}

// compareKeyTypes orders two key values by their dynamic kind and then by their type
// name, so keys of an interface key type that hold different types never reach a
// kind-specific comparison meant for one kind.
//
// Takes left (reflect.Value) which is the first key.
// Takes right (reflect.Value) which is the second key.
//
// Returns int which is zero when both keys have the same type, including when both are
// nil interfaces.
func compareKeyTypes(left, right reflect.Value) int {
	if !left.IsValid() || !right.IsValid() {
		return cmp.Compare(validityRank(left), validityRank(right))
	}
	if left.Type() == right.Type() {
		return 0
	}
	return cmp.Or(cmp.Compare(left.Kind(), right.Kind()), cmp.Compare(left.Type().String(), right.Type().String()))
}

// validityRank maps an invalid reflect.Value, the value of a nil interface key, to 0 and
// any other value to 1, so a nil key sorts first.
//
// Takes value (reflect.Value) which is the key.
//
// Returns int which is 0 for a nil interface key and 1 otherwise.
func validityRank(value reflect.Value) int {
	if value.IsValid() {
		return 1
	}
	return 0
}

// boolRank maps false to 0 and true to 1 for ordering.
//
// Takes value (bool) which is the boolean to rank.
//
// Returns int which is 0 for false and 1 for true.
func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}
