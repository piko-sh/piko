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

package annotator_domain

import (
	goparser "go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	sourceMapScript = `
package main

import "piko.sh/piko"

type Props struct {

    Title string


    Label string
}

type Response struct{ Body string }

type Banner struct{}


func (r Response) Title() string { return r.Body }

func (b *Banner) Title() string { return "banner" }

func init() {}

func init() {}
`
	sourceMapPrinted = `package main_abc

import "piko.sh/piko"

var _ = piko.NoProps{}

type Props struct {
	Title	string
	Label	string
}

type Response struct{ Body string }
type Banner struct{}
func (r Response) Title() string	{ return r.Body }
func (b *Banner) Title() string		{ return "banner" }
func init()				{}
func init()				{}
func Render() {}
`
)

func TestDeclarationSourceMap(t *testing.T) {
	t.Parallel()

	fileSet := token.NewFileSet()
	scriptAST, err := goparser.ParseFile(fileSet, "", sourceMapScript, goparser.ParseComments)
	require.NoError(t, err)
	sourceMap := declarationSourceMap(&annotator_dto.ParsedScript{AST: scriptAST, Fset: fileSet}, []byte(sourceMapPrinted))

	testCases := []struct {
		name    string
		printed annotator_dto.DeclarationPosition
		want    annotator_dto.DeclarationPosition
		absent  bool
	}{
		{name: "a field keeps its script line across blank lines and spaces", printed: annotator_dto.DeclarationPosition{Line: 8, Column: 2}, want: annotator_dto.DeclarationPosition{Line: 8, Column: 5}},
		{name: "a field after blank lines the printer dropped", printed: annotator_dto.DeclarationPosition{Line: 9, Column: 2}, want: annotator_dto.DeclarationPosition{Line: 11, Column: 5}},
		{name: "a method of the same name as a field maps to the method", printed: annotator_dto.DeclarationPosition{Line: 14, Column: 19}, want: annotator_dto.DeclarationPosition{Line: 19, Column: 19}},
		{name: "the same method on a second receiver maps to that receiver's", printed: annotator_dto.DeclarationPosition{Line: 15, Column: 18}, want: annotator_dto.DeclarationPosition{Line: 21, Column: 18}},
		{name: "the first of a name declared twice maps to the first", printed: annotator_dto.DeclarationPosition{Line: 16, Column: 6}, want: annotator_dto.DeclarationPosition{Line: 23, Column: 6}},
		{name: "the second of a name declared twice maps to the second", printed: annotator_dto.DeclarationPosition{Line: 17, Column: 6}, want: annotator_dto.DeclarationPosition{Line: 25, Column: 6}},
		{name: "a declaration the rewrite added has no script position", printed: annotator_dto.DeclarationPosition{Line: 18, Column: 6}, absent: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got, found := sourceMap[testCase.printed]
			if testCase.absent {
				assert.False(t, found)
				return
			}
			require.True(t, found)
			assert.Equal(t, testCase.want, got)
		})
	}
}
