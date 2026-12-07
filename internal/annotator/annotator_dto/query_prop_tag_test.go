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

package annotator_dto

import (
	goast "go/ast"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
)

func queryPropField(name, tag string) *goast.Field {
	field := &goast.Field{Type: goast.NewIdent("string")}
	if name != "" {
		field.Names = []*goast.Ident{goast.NewIdent(name)}
	}
	if tag != "" {
		field.Tag = &goast.BasicLit{Kind: token.STRING, Value: "`" + tag + "`"}
	}
	return field
}

func TestQueryPropTag(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		field     *goast.Field
		name      string
		wantParam string
		wantOK    bool
	}{
		{name: "nil field", field: nil},
		{name: "no tag", field: queryPropField("Search", "")},
		{name: "embedded field", field: queryPropField("", `query:"q"`)},
		{name: "empty query tag", field: queryPropField("Search", `query:""`)},
		{name: "other tag only", field: queryPropField("Search", `json:"search"`)},
		{name: "query tag", field: queryPropField("Search", `query:"q" coerce:"true"`), wantParam: "q", wantOK: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tag, param, ok := QueryPropTag(testCase.field)

			assert.Equal(t, testCase.wantOK, ok)
			assert.Equal(t, testCase.wantParam, param)
			if ok {
				_, hasCoerce := tag.Lookup("coerce")
				assert.True(t, hasCoerce, "the whole tag is returned for reading other keys")
			}
		})
	}
}
