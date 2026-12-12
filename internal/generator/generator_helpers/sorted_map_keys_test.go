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
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSortedMapKeys_OrdersNamedMapsDeterministically(t *testing.T) {
	t.Parallel()

	type label string
	type scores map[label]int
	type point struct{ X, Y int }

	assert.Nil(t, SortedMapKeys(scores(nil)))
	assert.Equal(t, []label{"a", "b", "c"}, SortedMapKeys(scores{"c": 3, "a": 1, "b": 2}))
	assert.Equal(t, []int{-2, 0, 7}, SortedMapKeys(map[int]string{7: "", -2: "", 0: ""}))
	assert.Equal(t, []uint8{1, 9}, SortedMapKeys(map[uint8]bool{9: true, 1: true}))
	assert.Equal(t, []bool{false, true}, SortedMapKeys(map[bool]int{true: 1, false: 0}))
	floats := SortedMapKeys(map[float64]int{2.5: 0, math.Inf(-1): 0, 1: 0})
	assert.Equal(t, []float64{math.Inf(-1), 1, 2.5}, floats)
	assert.Equal(t, []point{{X: 1, Y: 2}, {X: 3, Y: 0}}, SortedMapKeys(map[point]int{{X: 3}: 0, {X: 1, Y: 2}: 0}))
}

func TestSortedMapKeys_OrdersInterfaceKeysOfMixedTypes(t *testing.T) {
	t.Parallel()

	keys := map[any]int{"b": 0, int64(1): 0, "a": 0, 1: 0, true: 0, 1.5: 0, "1": 0, uint8(3): 0}
	want := "[]interface {}{true, 1, 1, 0x3, 1.5, \"1\", \"a\", \"b\"}"
	for range 64 {
		assert.Equal(t, want, fmt.Sprintf("%#v", SortedMapKeys(keys)))
	}
}

func TestSortedMapKeys_BreaksTextTiesBetweenDistinctStructKeys(t *testing.T) {
	t.Parallel()

	type holder struct{ Value any }
	keys := map[holder]int{{Value: 1}: 0, {Value: "1"}: 0, {Value: int8(1)}: 0}
	first := fmt.Sprintf("%#v", SortedMapKeys(keys))
	for range 64 {
		assert.Equal(t, first, fmt.Sprintf("%#v", SortedMapKeys(keys)))
	}
}

func TestSortedMapKeys_FastPathsMatchReflectOrder(t *testing.T) {
	t.Parallel()

	type namedString string
	type namedInt int16
	type namedFloat float32

	assert.Equal(t, []string{"a", "b", "c"}, SortedMapKeys(map[string]int{"c": 0, "a": 0, "b": 0}))
	assert.Equal(t, []namedString{"a", "b", "c"}, SortedMapKeys(map[namedString]int{"c": 0, "a": 0, "b": 0}))
	assert.Equal(t, []int16{-3, 0, 4}, SortedMapKeys(map[int16]int{4: 0, -3: 0, 0: 0}))
	assert.Equal(t, []namedInt{-3, 0, 4}, SortedMapKeys(map[namedInt]int{4: 0, -3: 0, 0: 0}))
	assert.Equal(t, []uint64{1, 2, math.MaxUint64}, SortedMapKeys(map[uint64]int{math.MaxUint64: 0, 2: 0, 1: 0}))
	assert.Equal(t, []float32{-1.5, 0, 2}, SortedMapKeys(map[float32]int{2: 0, -1.5: 0, 0: 0}))
	assert.Equal(t, []namedFloat{-1.5, 0, 2}, SortedMapKeys(map[namedFloat]int{2: 0, -1.5: 0, 0: 0}))
}

func TestSortedMapKeys_FloatKeysPutNaNFirst(t *testing.T) {
	t.Parallel()

	type namedFloat float64
	keys := SortedMapKeys(map[namedFloat]int{2: 0, namedFloat(math.NaN()): 0, -1: 0})
	require.Len(t, keys, 3)
	assert.True(t, math.IsNaN(float64(keys[0])))
	assert.Equal(t, []namedFloat{-1, 2}, keys[1:])
}

func TestSortedMapKeyValues_MatchesGenericOrder(t *testing.T) {
	t.Parallel()

	type label string
	type labels map[label]int
	source := labels{"c": 3, "a": 1, "b": 2}

	keys := SortedMapKeyValues(reflect.ValueOf(source), reflect.TypeFor[label]())

	require.Equal(t, reflect.Slice, keys.Kind())
	assert.Equal(t, SortedMapKeys(source), keys.Interface())
}

func TestSortedMapKeyValues_ConvertsKeysToTheGivenType(t *testing.T) {
	t.Parallel()

	type level int
	keys := SortedMapKeyValues(reflect.ValueOf(map[level]string{3: "", -1: "", 2: ""}), reflect.TypeFor[int]())

	assert.Equal(t, []int{-1, 2, 3}, keys.Interface())
}

func TestSortedMapKeyValues_ReturnsNilSliceWhenNothingToSort(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		keyType reflect.Type
		value   reflect.Value
		name    string
	}{
		{name: "empty map", value: reflect.ValueOf(map[string]int{}), keyType: reflect.TypeFor[string]()},
		{name: "nil map", value: reflect.ValueOf(map[string]int(nil)), keyType: reflect.TypeFor[string]()},
		{name: "not a map", value: reflect.ValueOf([]string{"a"}), keyType: reflect.TypeFor[string]()},
		{name: "invalid value", value: reflect.Value{}, keyType: reflect.TypeFor[string]()},
		{name: "keys not convertible", value: reflect.ValueOf(map[string]int{"a": 1}), keyType: reflect.TypeFor[bool]()},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			keys := SortedMapKeyValues(testCase.value, testCase.keyType)

			require.Equal(t, reflect.SliceOf(testCase.keyType), keys.Type())
			assert.True(t, keys.IsNil())
		})
	}
}

func BenchmarkSortedMapKeys(b *testing.B) {
	type label string
	type point struct{ X, Y int }

	stringKeys := make(map[string]int, 64)
	labels := make(map[label]int, 64)
	points := make(map[point]int, 64)
	for index := range 64 {
		stringKeys[strconv.Itoa(index)] = index
		labels[label(strconv.Itoa(index))] = index
		points[point{X: index % 8, Y: index / 8}] = index
	}

	b.Run("string", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = SortedMapKeys(stringKeys)
		}
	})
	b.Run("named string", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = SortedMapKeys(labels)
		}
	})
	b.Run("struct", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = SortedMapKeys(points)
		}
	})
}

func FuzzSortedMapKeys_IsDeterministic(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 'a', 1, 1, 2, 1, 3, 'a'})
	f.Add([]byte{4, 0xff, 4, 0x7f, 4, 0x80, 5, 0, 5, 1, 6, 0})
	f.Add([]byte{7, '1', 7, 1, 1, 1, 2, 1, 0, '1'})
	f.Add([]byte{3, 0xc0, 3, 0x7f, 4, 0xc0, 0, 0, 6, 9})
	f.Add([]byte{7, '1', 8, 1, 6, 0, 2, 1})
	f.Add([]byte{4, 0xfd, 4, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		keys := fuzzedMapKeys(data)
		forwards := make(map[any]int, len(keys))
		backwards := make(map[any]int, len(keys))
		for index, key := range keys {
			forwards[key] = index
		}
		for index, key := range slices.Backward(keys) {
			backwards[key] = index
		}

		wantForwards := fmt.Sprintf("%#v", SortedMapKeys(forwards))
		wantBackwards := fmt.Sprintf("%#v", SortedMapKeys(backwards))
		for range 8 {
			assert.Equal(t, wantForwards, fmt.Sprintf("%#v", SortedMapKeys(forwards)))
			assert.Equal(t, wantBackwards, fmt.Sprintf("%#v", SortedMapKeys(backwards)))
		}
		assert.Len(t, SortedMapKeys(forwards), len(forwards))
		assert.Len(t, SortedMapKeys(backwards), len(forwards))
		reflected := SortedMapKeyValues(reflect.ValueOf(backwards), reflect.TypeFor[any]())
		assert.Equal(t, wantBackwards, fmt.Sprintf("%#v", reflected.Interface()))
	})
}

type fuzzedKeyHolder struct{ Value any }

func fuzzedMapKeys(data []byte) []any {
	keys := make([]any, 0, len(data)/2)
	for index := 0; index+1 < len(data); index += 2 {
		value := data[index+1]
		switch data[index] % 9 {
		case 0:
			keys = append(keys, string(rune(value)))
		case 1:
			keys = append(keys, int(int8(value)))
		case 2:
			keys = append(keys, int64(int8(value)))
		case 3:
			keys = append(keys, uint8(value))
		case 4:
			keys = append(keys, fuzzedFloatKey(value))
		case 5:
			keys = append(keys, value%2 == 0)
		case 6:
			keys = append(keys, nil)
		case 7:
			keys = append(keys, fuzzedKeyHolder{Value: string(rune(value))})
		default:
			keys = append(keys, fuzzedKeyHolder{Value: int(value)})
		}
	}
	return keys
}

func fuzzedFloatKey(value byte) float64 {
	switch value {
	case 0xff:
		return math.Inf(1)
	case 0xfe:
		return math.Inf(-1)
	case 0xfd:
		return math.Copysign(0, -1)
	default:
		return float64(int8(value)) / 4
	}
}
