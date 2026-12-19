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

package testutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPinLocalReplaces(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name: "single-line directive",
			input: "module testmodule\n\nrequire piko.sh/piko v0.0.0\n\n" +
				"replace piko.sh/piko => ../../../../../../\n",
			expected: "module testmodule\n\nrequire piko.sh/piko v0.0.0\n\n" +
				"replace piko.sh/piko => /work/piko\n",
		},
		{
			name: "replace block entries keep their indentation and leave other modules alone",
			input: "replace (\n\tpiko.sh/piko => ../..\n" +
				"\tpiko.sh/piko/wdk/browser => ../../wdk/browser\n)\n",
			expected: "replace (\n\tpiko.sh/piko => /work/piko\n" +
				"\tpiko.sh/piko/wdk/browser => ../../wdk/browser\n)\n",
		},
		{
			name:     "versioned replace keeps its version and trailing comment",
			input:    "replace piko.sh/piko v0.0.0 => ../../.. // local\n",
			expected: "replace piko.sh/piko v0.0.0 => /work/piko // local\n",
		},
		{
			name:     "content without a trailing newline is not extended",
			input:    "require piko.sh/piko v0.0.0\n\nreplace piko.sh/piko => ../../",
			expected: "require piko.sh/piko v0.0.0\n\nreplace piko.sh/piko => /work/piko",
		},
		{
			name:     "released periwinkle requirement is left untouched",
			input:    "module testmodule\n\nrequire piko.sh/piko v0.0.0\n\tpiko.sh/periwinkle v0.2.0 // indirect\n",
			expected: "module testmodule\n\nrequire piko.sh/piko v0.0.0\n\tpiko.sh/periwinkle v0.2.0 // indirect\n",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, PinLocalReplaces(testCase.input, "/work/piko"))
		})
	}
}

func TestPinLocalReplacesQuotesPathsWithSpaces(t *testing.T) {
	t.Parallel()

	input := "replace piko.sh/piko => ../..\n"
	expected := "replace piko.sh/piko => \"/my work/piko\"\n"
	assert.Equal(t, expected, PinLocalReplaces(input, "/my work/piko"))
}
