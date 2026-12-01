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
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/typefacts"
)

func TestResolvedTypeInfo_TypeRef(t *testing.T) {
	t.Parallel()

	expression := goast.NewIdent("Cents")
	testCases := []struct {
		typeInfo *ResolvedTypeInfo
		want     typefacts.TypeRef
		name     string
	}{
		{name: "nil type info", typeInfo: nil, want: typefacts.TypeRef{}},
		{
			name: "named type",
			typeInfo: &ResolvedTypeInfo{
				TypeExpression:       expression,
				PackageAlias:         "shop",
				CanonicalPackagePath: "example.com/shop",
				UnderlyingTypeString: "int64",
				CanonicalTypeString:  "example.com/shop.Cents",
			},
			want: typefacts.TypeRef{
				Expression:           expression,
				PackageAlias:         "shop",
				CanonicalPackagePath: "example.com/shop",
				Underlying:           "int64",
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, testCase.typeInfo.TypeRef())
		})
	}
}
