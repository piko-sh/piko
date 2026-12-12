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

package interpreted_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

const (
	differenceContext = 160
)

var (
	newlineEscaper = strings.NewReplacer("\n", `\n`, "\t", `\t`)
)

func describeFirstDifference(expected, actual []byte) string {
	index := 0
	for index < len(expected) && index < len(actual) && expected[index] == actual[index] {
		index++
	}
	line := bytes.Count(expected[:index], []byte("\n")) + 1
	_, afterLastNewline, hasNewline := bytes.CutLast(expected[:index], []byte("\n"))
	column := index + 1
	if hasNewline {
		column = len(afterLastNewline) + 1
	}
	start := max(0, index-differenceContext)
	for start > 0 && start < len(expected) && !utf8.RuneStart(expected[start]) {
		start--
	}
	excerpt := func(body []byte) string {
		end := min(len(body), index+differenceContext)
		for end < len(body) && !utf8.RuneStart(body[end]) {
			end++
		}
		return newlineEscaper.Replace(string(body[min(start, end):end]))
	}
	caret := len(newlineEscaper.Replace(string(expected[start:index])))

	var out strings.Builder
	_, _ = fmt.Fprintf(&out, "first difference at byte %d (line %d, column %d); the golden is %d bytes, the render %d bytes\n",
		index, line, column, len(expected), len(actual))
	_, _ = fmt.Fprintf(&out, "golden: %s\n", excerpt(expected))
	_, _ = fmt.Fprintf(&out, "render: %s\n", excerpt(actual))
	_, _ = fmt.Fprintf(&out, "        %s^\n", strings.Repeat(" ", caret))
	return out.String()
}

func TestDescribeFirstDifference_PointsAtTheFirstDifferentByte(t *testing.T) {
	t.Parallel()

	got := describeFirstDifference([]byte("<p>one</p>\n<b>two</b>"), []byte("<p>one</p>\n<i>two</i>"))

	assert.Equal(t, "first difference at byte 12 (line 2, column 2); the golden is 21 bytes, the render 21 bytes\n"+
		`golden: <p>one</p>\n<b>two</b>`+"\n"+
		`render: <p>one</p>\n<i>two</i>`+"\n"+
		"                     ^\n", got)
}

func TestDescribeFirstDifference_ReportsATruncatedRender(t *testing.T) {
	t.Parallel()

	got := describeFirstDifference([]byte("<p>body</p>"), []byte("<p>"))

	assert.Contains(t, got, "first difference at byte 3 (line 1, column 4); the golden is 11 bytes, the render 3 bytes")
}
