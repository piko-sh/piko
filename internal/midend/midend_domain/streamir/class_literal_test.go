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
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/generator/generator_helpers"
)

func TestAppendNormalisedClassLiteral_MatchesRuntimeMerge(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		static  string
		dynamic string
	}{
		{name: "both empty", static: "", dynamic: ""},
		{name: "whitespace only", static: "  ", dynamic: "\t\n"},
		{name: "static only", static: "a b", dynamic: ""},
		{name: "dynamic only", static: "", dynamic: " b  c "},
		{name: "duplicates and spacing", static: "a b", dynamic: " b  c "},
		{name: "repeated static tokens", static: "a a b", dynamic: "b a"},
		{name: "escaping", static: `x"y`, dynamic: "<z> & w"},
		{name: "many tokens", static: manyClassTokens(200), dynamic: manyClassTokens(300)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t,
				string(generator_helpers.AppendMergedClassAttrStrings(nil, testCase.static, testCase.dynamic)),
				string(appendNormalisedClassLiteral(nil, testCase.static, testCase.dynamic)))
		})
	}
}

func FuzzAppendNormalisedClassLiteral_MatchesRuntimeMerge(f *testing.F) {
	f.Add("a b", " b  c ")
	f.Add("", "")
	f.Add("x\x01y", "y\x7fz")
	f.Fuzz(func(t *testing.T, static, dynamic string) {
		assert.Equal(t,
			string(generator_helpers.AppendMergedClassAttrStrings(nil, static, dynamic)),
			string(appendNormalisedClassLiteral(nil, static, dynamic)))
	})
}

func manyClassTokens(count int) string {
	tokens := make([]string, 0, count)
	for index := range count {
		tokens = append(tokens, "c"+strconv.Itoa(index/2))
	}
	return strings.Join(tokens, " ")
}
