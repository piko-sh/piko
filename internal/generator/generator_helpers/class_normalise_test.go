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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestAppendClassAttrFromString_MatchesClassesFromStringBytesArena(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace only omitted", raw: "   \t\n\r  ", want: ""},
		{name: "single class trimmed", raw: "  btn  ", want: ` class="btn"`},
		{name: "deduplicates preserving order", raw: "btn  active\tbtn\nprimary active", want: ` class="btn active primary"`},
		{name: "escapes html metacharacters", raw: `a"b c<d`, want: ` class="a&quot;b c&lt;d"`},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := string(AppendClassAttrFromString(nil, tc.raw))
			assert.Equal(t, tc.want, got)

			arena := ast_domain.GetArena()
			defer ast_domain.PutArena(arena)
			treeBytes := ClassesFromStringBytesArena(arena, tc.raw)
			var wantFromTree string
			if treeBytes != nil && len(*treeBytes) > 0 {
				wantFromTree = ` class="` + string(ast_domain.AppendHTMLEscapedBytes(nil, *treeBytes)) + `"`
			}
			assert.Equal(t, wantFromTree, got, "TargetHTML class helper must match TargetTree byte-for-byte")
		})
	}
}

func TestAppendMergedClassAttrStrings_MatchesMergeClassesBytesArena(t *testing.T) {
	t.Parallel()

	many := make([]string, 0, stackClassTokenCap+5)
	for index := range stackClassTokenCap + 5 {
		many = append(many, fmt.Sprintf("c%d", index))
	}
	manyInput := strings.Join(many, " ") + " c0 c3"

	testCases := []struct {
		name    string
		static  string
		dynamic string
	}{
		{name: "both empty", static: "", dynamic: ""},
		{name: "both whitespace", static: "  ", dynamic: "\t\n"},
		{name: "static only with whitespace dynamic", static: "btn primary", dynamic: "   "},
		{name: "deduplicates across static and dynamic", static: "btn primary", dynamic: "primary active btn"},
		{name: "escapes quotes and ampersands", static: `a&b`, dynamic: `"quoted" a&b`},
		{name: "exceeds stack token cap", static: "c0", dynamic: manyInput},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := string(AppendMergedClassAttrStrings(nil, tc.static, tc.dynamic))

			arena := ast_domain.GetArena()
			defer ast_domain.PutArena(arena)
			treeBytes := MergeClassesBytesArena(arena, tc.static, tc.dynamic)
			var wantFromTree string
			if treeBytes != nil && len(*treeBytes) > 0 {
				wantFromTree = ` class="` + string(ast_domain.AppendHTMLEscapedBytes(nil, *treeBytes)) + `"`
			}
			assert.Equal(t, wantFromTree, got, "TargetHTML merged class helper must match TargetTree byte-for-byte")
		})
	}
}
