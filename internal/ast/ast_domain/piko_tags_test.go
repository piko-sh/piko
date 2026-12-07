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
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHasResponsiveImageAttribute(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		attributes []HTMLAttribute
		want       bool
	}{
		{name: "no attributes", attributes: nil, want: false},
		{name: "src only", attributes: []HTMLAttribute{{Name: "src", Value: "/img/x.png"}}, want: false},
		{name: "sizes", attributes: []HTMLAttribute{{Name: "sizes", Value: "100vw"}}, want: true},
		{name: "densities", attributes: []HTMLAttribute{{Name: "densities", Value: "x1,x2"}}, want: true},
		{name: "formats", attributes: []HTMLAttribute{{Name: "formats", Value: "webp"}}, want: true},
		{name: "widths", attributes: []HTMLAttribute{{Name: "widths", Value: "320"}}, want: true},
		{name: "name in another case", attributes: []HTMLAttribute{{Name: "Widths", Value: "320"}}, want: true},
		{name: "empty value", attributes: []HTMLAttribute{{Name: "widths", Value: ""}}, want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			node := &TemplateNode{TagName: TagPikoImg, Attributes: testCase.attributes}
			assert.Equal(t, testCase.want, HasResponsiveImageAttribute(node))
		})
	}
}
