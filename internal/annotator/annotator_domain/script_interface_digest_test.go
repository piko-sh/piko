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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func interfaceDigestOf(t *testing.T, script string) string {
	t.Helper()
	source := "<template><p>x</p></template>\n<script type=\"application/x-go\">\n" + script + "\n</script>\n"
	component, _, err := ParsePK(t.Context(), []byte(source), "pages/main.pk")
	require.NoError(t, err)
	return scriptInterfaceDigest(component)
}

func TestScriptInterfaceDigest(t *testing.T) {
	t.Parallel()

	const base = `package main

import (
	"strings"
	"piko.sh/piko"
)

const Limit = 10

type Item struct{ Name string }

func helper(value string) string { return value }

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
	return piko.NoResponse{}, piko.Metadata{}, nil
}`
	baseDigest := interfaceDigestOf(t, base)
	require.NotEmpty(t, baseDigest)

	testCases := []struct {
		name        string
		script      string
		wantChanged bool
	}{
		{name: "a body-only edit keeps the digest", script: strings.ReplaceAll(base, "return value", "return value + \"!\"")},
		{name: "a comment and whitespace edit keeps the digest", script: strings.ReplaceAll(base, "const Limit = 10", "// limit\nconst Limit  =  10")},
		{name: "a constant value change alters it", script: strings.ReplaceAll(base, "const Limit = 10", "const Limit = 11"), wantChanged: true},
		{name: "an unexported signature change alters it", script: strings.ReplaceAll(base, "func helper(value string) string", "func helper(value string, extra int) string"), wantChanged: true},
		{name: "a type change alters it", script: strings.ReplaceAll(base, "Name string", "Name int"), wantChanged: true},
		{name: "a body newly using an import alters it", script: strings.ReplaceAll(base, "return value }", "return strings.ToUpper(value) }"), wantChanged: true},
		{name: "a new import alters it", script: strings.ReplaceAll(base, `"strings"`, "\"strings\"\n\t\"fmt\""), wantChanged: true},
		{name: "a variable initialiser change alters it", script: base + "\n\nvar Default = 1", wantChanged: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			digest := interfaceDigestOf(t, testCase.script)
			if testCase.wantChanged {
				assert.NotEqual(t, baseDigest, digest)
			} else {
				assert.Equal(t, baseDigest, digest)
			}
		})
	}
}
