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

package cli

import (
	"bytes"
	stdjson "encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteIndentedJSONMatchesTheStandardLayout(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
	}{
		{name: "object", input: `{"a":1,"b":"two"}`},
		{name: "nested", input: `{"a":{"b":[1,2,{"c":null}]},"d":[]}`},
		{name: "empty containers", input: `{"a":{},"b":[],"c":[{}]}`},
		{name: "strings with brackets and escapes", input: `{"a":"{[,:]}","b":"quote \" and \\","c":"\u00e9"}`},
		{name: "whitespace is dropped", input: "{ \"a\" :\n [ 1 , 2 ] }"},
		{name: "top-level array", input: `[true,false,-1.5e3]`},
		{name: "scalar", input: `"text"`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var want bytes.Buffer
			require.NoError(t, stdjson.Indent(&want, []byte(testCase.input), "", jsonIndentUnit))

			var got bytes.Buffer
			require.NoError(t, writeIndentedJSON(&got, rawJSON(testCase.input)))
			assert.Equal(t, want.String(), got.String())
		})
	}
}

func TestWriteIndentedJSONRejectsUnbalancedText(t *testing.T) {
	t.Parallel()

	for _, input := range []string{`{"a":`, `{"a":1]`, `]`, `{"a":"open}`, `[,1]`, `1,2`} {
		var output bytes.Buffer
		err := writeIndentedJSON(&output, rawJSON(input))
		require.ErrorIs(t, err, errMalformedJSON, input)
		assert.Empty(t, output.String(), "nothing is written for %q", input)
	}
}

func TestWriteIndentedJSONReportsWriteErrors(t *testing.T) {
	t.Parallel()

	writeErr := errors.New("disk full")
	err := writeIndentedJSON(failingWriter{err: writeErr}, rawJSON(`{"a":1}`))
	require.ErrorIs(t, err, writeErr)
}

func TestWriteInspectJSONReportsWriteErrors(t *testing.T) {
	t.Parallel()

	writeErr := errors.New("closed pipe")
	for _, compact := range []bool{true, false} {
		err := writeInspectJSON(failingWriter{err: writeErr}, rawJSON(`{"a":1}`), compact)
		require.ErrorIs(t, err, writeErr)
		err = writeInspectJSON(failingWriter{err: writeErr}, map[string]int{"a": 1}, compact)
		require.ErrorIs(t, err, writeErr)
	}
}

type failingWriter struct {
	err error
}

func (f failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}
