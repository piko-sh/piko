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

package analysis

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStylePropertyNameAndDeclarationsFromString(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "background-color", StylePropertyName("backgroundColor"))
	assert.Equal(t, "color", StylePropertyName("color"))
	assert.Equal(t, map[string]string{"color": "blue", "margin": "0"}, StyleDeclarationsFromString("color: red; margin: 0; color: blue;"))
}

func TestStyleDeclarationsFromString_PreservesQuotedAndDataURISemicolons(t *testing.T) {
	t.Parallel()

	style := `background-image: url(data:image/svg+xml;base64,PHN2Zz4=); content: "a;b\"c"; font-family: 'a;b'; color: red; malformed;`
	got := StyleDeclarationsFromString(style)
	assert.Equal(t, map[string]string{
		"background-image": "url(data:image/svg+xml;base64,PHN2Zz4=)",
		"content":          `"a;b\"c"`,
		"font-family":      `'a;b'`,
		"color":            "red",
	}, got)
	assert.Empty(t, StyleDeclarationsFromString(""))
}
