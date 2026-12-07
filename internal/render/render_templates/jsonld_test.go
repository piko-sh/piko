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

package render_templates

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAppendSafeJSONLD(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "plain json unchanged",
			input: `{"@context":"https://schema.org","@type":"WebPage"}`,
			want:  `{"@context":"https://schema.org","@type":"WebPage"}`,
		},
		{
			name:  "escapes script close and comment markers",
			input: `{"name":"</script><script>alert(1)</script>&<!--"}`,
			want:  `{"name":"\u003c/script\u003e\u003cscript\u003ealert(1)\u003c/script\u003e\u0026\u003c!--"}`,
		},
		{
			name:  "escapes unicode line and paragraph separators",
			input: "{\"text\":\"a\u2028b\u2029c\"}",
			want:  `{"text":"a\u2028b\u2029c"}`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, string(AppendSafeJSONLD(nil, testCase.input)))
		})
	}
}
