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

package ast_domain

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTypeHasPointer(t *testing.T) {
	t.Parallel()

	type plainStruct struct {
		Name  string
		Count int
	}

	assert.True(t, TypeHasPointer(reflect.TypeFor[*string]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[**string]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[**int]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[escapeStructWithPointer]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[*escapeStructWithPointer]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[escapeCycle]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[map[*string]string]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[[]any]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[any]()))
	assert.True(t, TypeHasPointer(reflect.TypeFor[*plainStruct]()))
	assert.False(t, TypeHasPointer(reflect.TypeFor[plainStruct]()))
	assert.False(t, TypeHasPointer(reflect.TypeFor[string]()))
	assert.False(t, TypeHasPointer(nil))
}
