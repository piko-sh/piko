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
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/ast/ast_domain"
)

type formatInner struct {
	Label string
}

type formatWithPointer struct {
	Ref  *string
	Name string
}

type formatWithNestedPointer struct {
	Inner *formatInner
	Items []formatWithPointer
}

type formatPlain struct {
	Name  string
	Count int
}

type formatCycle struct {
	Next *formatCycle
	Name string
}

func TestValueToString_NestedPointersAreStable(t *testing.T) {
	t.Parallel()

	first, second := "reference", "reference"
	left := ValueToString(formatWithPointer{Name: "a", Ref: &first})
	right := ValueToString(formatWithPointer{Name: "a", Ref: &second})

	assert.Equal(t, left, right, "two values with equal data but different addresses give the same text")
	assert.Equal(t, "{&reference a}", left)
	assert.NotContains(t, left, "0x")

	ptrLeft := ValueToString(&formatWithPointer{Name: "a", Ref: &first})
	ptrRight := ValueToString(&formatWithPointer{Name: "a", Ref: &second})
	assert.Equal(t, ptrLeft, ptrRight)
	assert.Equal(t, "&{&reference a}", ptrLeft)
	assert.NotContains(t, ptrLeft, "0x")
}

func TestValueToString_DoublePointersDoNotLeakAddresses(t *testing.T) {
	t.Parallel()

	firstStr, secondStr := "hello", "hello"
	firstStrPtr, secondStrPtr := &firstStr, &secondStr
	gotStrLeft := ValueToString(&firstStrPtr)
	gotStrRight := ValueToString(&secondStrPtr)
	assert.Equal(t, gotStrLeft, gotStrRight)
	assert.Equal(t, "&&hello", gotStrLeft)
	assert.NotContains(t, gotStrLeft, "0x")

	firstInt, secondInt := 42, 42
	firstIntPtr, secondIntPtr := &firstInt, &secondInt
	gotIntLeft := ValueToString(&firstIntPtr)
	gotIntRight := ValueToString(&secondIntPtr)
	assert.Equal(t, gotIntLeft, gotIntRight)
	assert.Equal(t, "&&42", gotIntLeft)
	assert.NotContains(t, gotIntLeft, "0x")

	var nilDoubleStr **string
	assert.Empty(t, ValueToString(nilDoubleStr), "a nil pointer formats as empty text on every render path")
	assert.NotContains(t, ValueToString(nilDoubleStr), "0x")

	var nilInnerStr *string
	gotNilInner := ValueToString(&nilInnerStr)
	assert.Equal(t, "&<nil>", gotNilInner)
	assert.NotContains(t, gotNilInner, "0x")
}

func TestValueToString_ValuesWithoutNestedPointersKeepFmtOutput(t *testing.T) {
	t.Parallel()

	plain := formatPlain{Name: "a", Count: 2}
	assert.Equal(t, fmt.Sprintf("%v", plain), ValueToString(plain))
	assert.Equal(t, fmt.Sprintf("%v", &plain), ValueToString(&plain), "a top-level pointer to a pointer-free struct is unchanged")
}

func TestFormatDereferenced(t *testing.T) {
	t.Parallel()

	value := "v"
	assert.Equal(t, "{&{in} [{&v x} {<nil> y}]}", ast_domain.FormatDereferenced(formatWithNestedPointer{
		Items: []formatWithPointer{{Name: "x", Ref: &value}, {Name: "y"}},
		Inner: &formatInner{Label: "in"},
	}))
	assert.Equal(t, "map[a:&v b:<nil>]", ast_domain.FormatDereferenced(map[string]*string{"b": nil, "a": &value}), "map entries are sorted")
	assert.Equal(t, "map[]", ast_domain.FormatDereferenced(map[string]*string(nil)))
	assert.Equal(t, "[]", ast_domain.FormatDereferenced([]*string(nil)))

	cycle := &formatCycle{Name: "loop"}
	cycle.Next = cycle
	assert.Contains(t, ast_domain.FormatDereferenced(cycle), "...", "a pointer cycle stops at the depth limit")
}

func TestValueToString_MapPointerKeysAndInterfaceSlicesAreStable(t *testing.T) {
	t.Parallel()

	firstKey, secondKey := "alpha", "alpha"
	leftMap := ValueToString(map[*string]string{&firstKey: "one"})
	rightMap := ValueToString(map[*string]string{&secondKey: "one"})
	assert.Equal(t, leftMap, rightMap)
	assert.Equal(t, "map[&alpha:one]", leftMap)
	assert.NotContains(t, leftMap, "0x")

	firstVal, secondVal := "beta", "beta"
	leftSlice := ValueToString([]any{&firstVal, 42})
	rightSlice := ValueToString([]any{&secondVal, 42})
	assert.Equal(t, leftSlice, rightSlice)
	assert.Equal(t, "[&beta 42]", leftSlice)
	assert.NotContains(t, leftSlice, "0x")
}
