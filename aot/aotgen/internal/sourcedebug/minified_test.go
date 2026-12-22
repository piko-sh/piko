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

package sourcedebug

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tdewolff/minify/v2/js"

	"piko.sh/json"
)

// minifyForMap runs the tdewolff JavaScript minifier.
//
// Takes writer (io.Writer) which receives the output.
// Takes reader (io.Reader) which supplies the input.
//
// Returns error when minification fails.
func minifyForMap(writer io.Writer, reader io.Reader) error {
	return js.Minify(nil, writer, reader, nil)
}

// upstreamMap builds a map of input that maps the start of every line, and returns it
// with the minified output.
//
// Takes input (string) which is the JavaScript.
//
// Returns []byte which is the map.
// Returns string which is the minified output.
func upstreamMap(t *testing.T, input string) ([]byte, string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"version":        3,
		"sources":        []string{"original.ts"},
		"sourcesContent": []string{input},
		"names":          []string{},
		"mappings":       strings.Repeat("AAAA;", strings.Count(input, "\n")) + "AAAA",
	})
	require.NoError(t, err)
	var output bytes.Buffer
	require.NoError(t, minifyForMap(&output, strings.NewReader(input)))
	return data, output.String()
}

func TestMinifyWithMap_WithCaptureOffOnlyMinifies(t *testing.T) {
	result, err := MinifyWithMap(t.Context(), []byte("let a = 1 ;"), minifyForMap)

	require.NoError(t, err)
	assert.NoError(t, result.MapError)
	assert.Equal(t, "let a=1", string(result.Output))
}

func TestMinifyWithMap_ReportsMinifierErrors(t *testing.T) {
	failing := func(io.Writer, io.Reader) error { return errors.New("minifier broke") }
	ctx, _, _ := newTestStore(t)

	_, err := MinifyWithMap(ctx, []byte("x"), failing)
	assert.ErrorContains(t, err, "minifier broke")

	_, err = MinifyWithMap(t.Context(), []byte("x"), failing)
	assert.ErrorContains(t, err, "minifier broke")
}

func TestMinifyWithMap_RecordsAnOversizedInput(t *testing.T) {
	ctx, _, _ := newTestStore(t)
	input := bytes.Repeat([]byte(" "), maximumMapBytes+1)

	result, err := MinifyWithMap(ctx, input, func(writer io.Writer, _ io.Reader) error {
		_, err := writer.Write([]byte("x"))
		return err
	})

	require.NoError(t, err)
	assert.ErrorContains(t, result.MapError, "size limit")
}

func TestUnmappableReason_DescribesEachCase(t *testing.T) {
	assert.Empty(t, unmappableReason("", nil))
	assert.Contains(t, unmappableReason("store", make([]byte, maximumMapBytes+1)), "size limit")
	assert.Contains(t, unmappableReason("store", nil), "default build")
}

func TestParseMinifiedSourceMap_RejectsMapsItCannotCompose(t *testing.T) {
	for _, document := range []string{
		`{`,
		`{"version":2,"sources":[],"mappings":""}`,
		`{"version":3,"sections":[],"sources":[],"mappings":""}`,
		`{"version":3,"mappings":""}`,
		`{"version":3,"sources":[]}`,
	} {
		_, err := parseMinifiedSourceMap([]byte(document))
		assert.Error(t, err, document)
	}
	for _, mappings := range []string{"!", "g", "A,,A", "AAAA,", "AAAA,;", "D", "AA", "AAAAAA", "ACAA"} {
		data, err := json.Marshal(map[string]any{"version": 3, "sources": []string{"s"}, "mappings": mappings})
		require.NoError(t, err)
		_, err = parseMinifiedSourceMap(data)
		assert.Error(t, err, mappings)
	}
}

func TestMinifiedSourceMap_FindHonoursUnmappedBoundaries(t *testing.T) {
	parsed, err := parseMinifiedSourceMap([]byte(`{"version":3,"sources":["source.ts"],"mappings":"AAAA,K,KAAC"}`))
	require.NoError(t, err)

	_, found := parsed.find(0, 4)
	assert.True(t, found)
	_, found = parsed.find(0, 8)
	assert.False(t, found)
	origin, found := parsed.find(0, 10)
	require.True(t, found)
	assert.Equal(t, 1, origin.originalColumn)
	_, found = parsed.find(1, 0)
	assert.False(t, found)

	empty := minifiedSourceMap{}
	_, found = empty.find(0, 0)
	assert.False(t, found)
}

func TestMinifiedWriter_CountsUTF16ColumnsAndJavaScriptLines(t *testing.T) {
	writer := &minifiedWriter{maximum: 100, maximumMarks: 100}

	_, err := writer.Write([]byte("a😀\r"))
	require.NoError(t, err)
	_, err = writer.Write([]byte("\nb c"))
	require.NoError(t, err)

	assert.Equal(t, 2, writer.line, "a split CRLF is one line break")
	assert.Equal(t, 1, writer.column)
	written, err := writer.Write(nil)
	assert.NoError(t, err)
	assert.Zero(t, written)
}

func TestMinifiedWriter_StopsAtTheMarkLimitWithinOneWrite(t *testing.T) {
	writer := &minifiedWriter{maximum: 1 << 20, maximumMarks: 10}

	_, err := writer.Write(bytes.Repeat([]byte("\n"), 100))

	assert.ErrorIs(t, err, errMappingBound)
	assert.True(t, writer.tooLarge)
	assert.LessOrEqual(t, len(writer.marks), 10)
	_, err = writer.Write([]byte("x"))
	assert.ErrorIs(t, err, errMappingBound)
}

func TestMinifiedWriter_StopsAtTheMarkLimitOnANewWrite(t *testing.T) {
	writer := &minifiedWriter{maximum: 1 << 20, maximumMarks: 1}
	_, err := writer.Write([]byte("a"))
	require.ErrorIs(t, err, errMappingBound)

	writer = &minifiedWriter{maximum: 1 << 20, maximumMarks: 2}
	_, err = writer.Write([]byte("a"))
	require.NoError(t, err)
	_, err = writer.Write([]byte("b"))
	assert.ErrorIs(t, err, errMappingBound)
}

func TestMinifiedWriter_CannotBypassPositionsThroughOptionalInterfaces(t *testing.T) {
	writer := &minifiedWriter{maximum: 100, maximumMarks: 100}

	_, err := io.WriteString(writer, "generated")
	require.NoError(t, err)
	_, err = io.Copy(writer, strings.NewReader("prefix"))
	require.NoError(t, err)

	assert.Equal(t, 15, writer.column)
	assert.Equal(t, "generatedprefix", writer.buffer.String())
}
