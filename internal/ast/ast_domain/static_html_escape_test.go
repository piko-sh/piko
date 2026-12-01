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

func TestEscapeStaticHTML(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		value string
		want  string
	}{
		{name: "empty", value: "", want: ""},
		{name: "plain text", value: "hello", want: "hello"},
		{name: "markup", value: "<b>x</b>", want: "&lt;b&gt;x&lt;/b&gt;"},
		{name: "ampersand", value: "a & b", want: "a &amp; b"},
		{name: "quotes", value: `"double" 'single'`, want: "&quot;double&quot; &#39;single&#39;"},
		{name: "already escaped text is escaped again", value: "&lt;", want: "&amp;lt;"},
		{name: "unicode passes through", value: "café 東京 🚀", want: "café 東京 🚀"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, EscapeStaticHTML(testCase.value))
		})
	}
}
