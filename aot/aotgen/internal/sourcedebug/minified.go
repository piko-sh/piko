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
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"unicode/utf16"
	"unicode/utf8"

	"piko.sh/json"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/sourcemapenc"
	"piko.sh/safedisk"
)

const (

	// maximumMarks is the most positions the minifier writer records.
	maximumMarks = 2_000_000

	// maximumUpstreamSources is the most sources an upstream map may list.
	maximumUpstreamSources = 100_000

	// maximumUpstreamSegments is the most segments an upstream map may hold.
	maximumUpstreamSegments = 2_000_000

	// fieldsWithoutSource is the field count of a segment with no original position.
	fieldsWithoutSource = 1

	// fieldsWithSource is the field count of a segment with an original position.
	fieldsWithSource = 4

	// fieldsWithName is the field count of a segment with an original position and a
	// name.
	fieldsWithName = 5

	// fieldGeneratedColumn is the index of a segment's generated column field.
	fieldGeneratedColumn = 0

	// fieldSource is the index of a segment's source index field.
	fieldSource = 1

	// fieldOriginalLine is the index of a segment's original line field.
	fieldOriginalLine = 2

	// fieldOriginalColumn is the index of a segment's original column field.
	fieldOriginalColumn = 3

	// noOrigin marks a write or position that has no place in the original input.
	noOrigin = -1
)

var (

	// errMappingBound is returned by the minifier writer once a limit is reached.
	errMappingBound = errors.New("minifier diagnostic exceeds the mapping limit")

	// errUpstreamMap is returned when the upstream map cannot be composed.
	errUpstreamMap = errors.New("invalid upstream source map")
)

type MinifiedOutput = buildcapture.MinifiedOutput

// minifiedMark is a position in the minified output, and the input offset of the
// bytes written there or noOrigin.
type minifiedMark struct {
	// line is the zero-based output line.
	line int

	// column is the UTF-16 output column.
	column int

	// origin is the input offset, or noOrigin.
	origin int
}

// minifiedWriter collects the minifier's output and records, for each write, whether
// the bytes are an unchanged slice of the input.
type minifiedWriter struct {
	// input is the minifier's input buffer.
	input []byte

	// marks holds the recorded positions.
	marks []minifiedMark

	// buffer holds the output written so far.
	buffer bytes.Buffer

	// line is the current zero-based output line.
	line int

	// column is the current UTF-16 output column.
	column int

	// maximum is the largest output the writer accepts.
	maximum int

	// maximumMarks is the most positions the writer records.
	maximumMarks int

	// tooLarge is set once a limit is reached.
	tooLarge bool

	// afterCarriageReturn is set when the last character written was "\r", so that a
	// following "\n" does not start a second line.
	afterCarriageReturn bool
}

// minifiedOrigin is one segment of the upstream map.
type minifiedOrigin struct {
	// line is the zero-based generated line.
	line int

	// column is the UTF-16 generated column.
	column int

	// source is the source index, or noOrigin for a segment with no original position.
	source int

	// originalLine is the zero-based original line.
	originalLine int

	// originalColumn is the UTF-16 original column.
	originalColumn int
}

// minifiedSourceMap is a parsed upstream map: its raw fields, which are carried into
// the composed map, and its decoded segments.
type minifiedSourceMap struct {
	// raw holds every field of the map, including ones the composer does not know.
	raw map[string]any

	// segments holds the decoded segments in generated order.
	segments []minifiedOrigin
}

// Write records p as output, and whether p is an unchanged slice of the input.
//
// Takes p ([]byte) which is the output to write.
//
// Returns int which is the number of bytes written.
// Returns error which is errMappingBound once a limit is reached.
func (w *minifiedWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if w.tooLarge || w.buffer.Len()+len(p) > w.maximum {
		w.tooLarge = true
		return 0, errMappingBound
	}
	if !w.mark(inputOffset(w.input, p)) {
		return 0, errMappingBound
	}
	written, err := w.buffer.Write(p)
	if err != nil {
		return written, fmt.Errorf("buffering minified output: %w", err)
	}
	if !w.advance(p) || !w.mark(noOrigin) {
		return written, errMappingBound
	}
	return written, nil
}

// mark records the current position with origin, replacing a mark already at the
// same position.
//
// Takes origin (int) which is the input offset, or noOrigin.
//
// Returns bool which is false once the mark limit is reached.
func (w *minifiedWriter) mark(origin int) bool {
	current := minifiedMark{line: w.line, column: w.column, origin: origin}
	if count := len(w.marks); count > 0 && w.marks[count-1].line == current.line && w.marks[count-1].column == current.column {
		w.marks[count-1] = current
		return true
	}
	if len(w.marks) >= w.maximumMarks {
		w.tooLarge = true
		return false
	}
	w.marks = append(w.marks, current)
	return true
}

// advance moves the current position past p, starting a new line at every
// JavaScript line terminator.
//
// Takes p ([]byte) which is the output just written.
//
// Returns bool which is false once the mark limit is reached.
func (w *minifiedWriter) advance(p []byte) bool {
	for len(p) > 0 {
		character, size := utf8.DecodeRune(p)
		p = p[size:]
		switch {
		case character == '\n' && w.afterCarriageReturn:
			w.afterCarriageReturn = false
		case sourcemapenc.IsLineTerminator(character):
			w.line++
			w.column = 0
			w.afterCarriageReturn = character == '\r'
			if !w.mark(noOrigin) {
				return false
			}
		default:
			w.column += utf16.RuneLen(character)
			w.afterCarriageReturn = false
		}
	}
	return true
}

// find returns the segment that covers a generated position, when it has an original
// position.
//
// Takes line (int) which is the zero-based generated line.
// Takes column (int) which is the UTF-16 generated column.
//
// Returns minifiedOrigin which is the covering segment.
// Returns bool which is true when the segment is on that line and has an origin.
func (m minifiedSourceMap) find(line, column int) (minifiedOrigin, bool) {
	index := sort.Search(len(m.segments), func(candidate int) bool {
		segment := m.segments[candidate]
		return segment.line > line || segment.line == line && segment.column > column
	}) - 1
	if index < 0 {
		return minifiedOrigin{}, false
	}
	segment := m.segments[index]
	return segment, segment.line == line && segment.source >= 0
}

// MinifyWithMap minifies input once and, when source-map capture is on for ctx,
// records a map for the output that is built on the input's stored map.
//
// Only output bytes that are an unchanged slice of the input buffer are mapped.
// Renamed identifiers, generated punctuation, folded expressions and copied or escaped
// literals have no provable origin and stay unmapped. If the minifier changes the
// input buffer, every position on a changed input line is left unmapped too. When no
// map can be built the reason is recorded instead, and MapError says why.
//
// Takes input ([]byte) which is the JavaScript to minify.
// Takes minify (func(io.Writer, io.Reader) error) which runs the minifier. It must
// read a *bytes.Buffer without copying it, as the tdewolff minifier does.
//
// Returns MinifiedOutput which holds the output and any map error.
// Returns error when the minifier fails.
func MinifyWithMap(ctx context.Context, input []byte, minify func(io.Writer, io.Reader) error) (MinifiedOutput, error) {
	directory := directoryFrom(ctx)
	if directory == "" || len(input) > maximumMapBytes || !addressProvenance {
		return minifyWithReason(ctx, input, minify, unmappableReason(directory, input))
	}
	// The tdewolff parser reads a *bytes.Buffer's bytes in place and appends one
	// sentinel byte, so spare capacity keeps that append from moving the buffer.
	original := make([]byte, len(input), len(input)+1)
	copy(original, input)
	writer := &minifiedWriter{
		input:               original,
		marks:               nil,
		buffer:              bytes.Buffer{},
		line:                0,
		column:              0,
		maximum:             maximumMapBytes,
		maximumMarks:        maximumMarks,
		tooLarge:            false,
		afterCarriageReturn: false,
	}
	err := minify(writer, bytes.NewBuffer(original))
	if writer.tooLarge {
		return minifyWithReason(ctx, input, minify, minifierReasonPrefix+"diagnostic mapping limit exceeded")
	}
	if err != nil {
		return MinifiedOutput{}, fmt.Errorf("minifying with source positions: %w", err)
	}
	output := writer.buffer.Bytes()
	mapErr := withStore(directory, func(store safedisk.Sandbox) error {
		return composeMinifiedMap(store, input, original, output, writer.marks)
	})
	return MinifiedOutput{MapError: mapErr, Output: output}, nil
}

// unmappableReason says why a minify cannot be mapped, or "" when capture is off.
//
// Takes directory (string) which is the store directory, or "".
// Takes input ([]byte) which is the JavaScript to minify.
//
// Returns string which is the reason to record.
func unmappableReason(directory string, input []byte) string {
	switch {
	case directory == "":
		return ""
	case len(input) > maximumMapBytes:
		return minifierReasonPrefix + "input exceeds the mapping size limit"
	default:
		return minifierReasonPrefix + "token positions need the default build"
	}
}

// minifyWithReason minifies input without positions and, when reason is set, records
// it as the reason the output has no map.
//
// Takes input ([]byte) which is the JavaScript to minify.
// Takes minify (func(io.Writer, io.Reader) error) which runs the minifier.
// Takes reason (string) which explains the missing map, or "" for none.
//
// Returns MinifiedOutput which holds the output and any error recording the reason.
// Returns error when the minifier fails.
func minifyWithReason(ctx context.Context, input []byte, minify func(io.Writer, io.Reader) error, reason string) (MinifiedOutput, error) {
	var output bytes.Buffer
	if err := minify(&output, bytes.NewReader(input)); err != nil {
		return MinifiedOutput{}, fmt.Errorf("minifying: %w", err)
	}
	if reason == "" {
		return MinifiedOutput{MapError: nil, Output: output.Bytes()}, nil
	}
	mapErr := WriteUnavailable(ctx, output.String(), reason)
	return MinifiedOutput{MapError: errors.Join(errors.New(reason), mapErr), Output: output.Bytes()}, nil
}

// composeMinifiedMap builds the output's map from the writer's marks and the input's
// stored map, and stores it, or records why it cannot be built.
//
// Takes store (safedisk.Sandbox) which is the store.
// Takes input ([]byte) which is the input as given.
// Takes original ([]byte) which is the minifier's input buffer after the run.
// Takes output ([]byte) which is the minified output.
// Takes marks ([]minifiedMark) which are the writer's positions.
//
// Returns error which says why no map was stored.
func composeMinifiedMap(store safedisk.Sandbox, input, original, output []byte, marks []minifiedMark) error {
	unavailable := func(reason string) error {
		recordErr := writeUnavailable(store, string(output), boundedReason(minifierReasonPrefix+reason))
		return errors.Join(errors.New(reason), recordErr)
	}
	upstream, reason, err := Read(store, digest(input))
	if err != nil {
		return fmt.Errorf("reading the source map of the minifier input: %w", err)
	}
	if len(upstream) == 0 {
		return unavailable("input has no unique preserved source map: " + reason)
	}
	parsed, err := parseMinifiedSourceMap(upstream)
	if err != nil {
		return unavailable(err.Error())
	}
	lines := sourcemapenc.NewLineIndex(string(input))
	mutatedLines := findMutatedLines(lines, input, original)
	mappings, mapped := encodeMinifiedMarks(lines, parsed, marks, mutatedLines)
	if mapped == 0 {
		return unavailable("no unchanged tokens on unmutated input lines intersect an upstream mapped region")
	}
	parsed.raw["mappings"] = string(mappings)
	parsed.raw["names"] = []string{}
	delete(parsed.raw, "file")
	parsed.raw["x_piko_upstream_precision"] = parsed.raw["x_piko_precision"]
	parsed.raw["x_piko_precision"] = "partial-minifier-token-anchors"
	parsed.raw["x_piko_mapping_precision"] = "partial unchanged-token anchors on unmutated input lines composed through upstream mappings; renamed/generated tokens unmapped"
	parsed.raw["x_piko_input_sha256"] = digest(input)
	parsed.raw["x_piko_generated_sha256"] = digest(output)
	parsed.raw["x_piko_mapped_anchors"] = mapped
	parsed.raw["x_piko_mutated_input_lines"] = len(mutatedLines)
	encoded, err := json.Marshal(parsed.raw)
	if err != nil {
		return fmt.Errorf("encoding the minified source map: %w", err)
	}
	return writeMapForHash(store, digest(output), string(encoded))
}

// findMutatedLines finds the input lines the minifier changed in its buffer.
//
// Takes lines (*sourcemapenc.LineIndex) which indexes the input.
// Takes input ([]byte) which is the input as given.
// Takes original ([]byte) which is the minifier's buffer after the run.
//
// Returns map[int]bool which holds each changed line.
func findMutatedLines(lines *sourcemapenc.LineIndex, input, original []byte) map[int]bool {
	mutated := make(map[int]bool)
	if bytes.Equal(input, original) {
		return mutated
	}
	for offset := range input {
		if input[offset] != original[offset] {
			line, _ := lines.Position(offset)
			mutated[line] = true
		}
	}
	return mutated
}

// encodeMinifiedMarks encodes the writer's marks as source map mappings, giving each
// mark that is an unchanged input slice the upstream origin of its input position.
//
// Takes lines (*sourcemapenc.LineIndex) which indexes the input.
// Takes upstream (minifiedSourceMap) which is the input's map.
// Takes marks ([]minifiedMark) which are the writer's positions, in output order.
// Takes mutatedLines (map[int]bool) which holds the input lines the minifier changed.
//
// Returns []byte which is the encoded mappings.
// Returns int which is the number of marks given an origin.
func encodeMinifiedMarks(lines *sourcemapenc.LineIndex, upstream minifiedSourceMap, marks []minifiedMark, mutatedLines map[int]bool) ([]byte, int) {
	var mappings []byte
	previousLine, previousColumn, previousSource, previousOriginalLine, previousOriginalColumn := 0, 0, 0, 0, 0
	mapped := 0
	firstOnLine := true
	for _, mark := range marks {
		for previousLine < mark.line {
			mappings = append(mappings, ';')
			previousLine++
			previousColumn = 0
			firstOnLine = true
		}
		if !firstOnLine {
			mappings = append(mappings, ',')
		}
		firstOnLine = false
		mappings = sourcemapenc.AppendVLQ(mappings, mark.column-previousColumn)
		previousColumn = mark.column
		if mark.origin == noOrigin {
			continue
		}
		sourceLine, sourceColumn := lines.Position(mark.origin)
		if mutatedLines[sourceLine] {
			continue
		}
		origin, ok := upstream.find(sourceLine, sourceColumn)
		if !ok {
			continue
		}
		mappings = sourcemapenc.AppendVLQ(mappings, origin.source-previousSource)
		previousSource = origin.source
		mappings = sourcemapenc.AppendVLQ(mappings, origin.originalLine-previousOriginalLine)
		previousOriginalLine = origin.originalLine
		mappings = sourcemapenc.AppendVLQ(mappings, origin.originalColumn-previousOriginalColumn)
		previousOriginalColumn = origin.originalColumn
		mapped++
	}
	return mappings, mapped
}

// boundedReason cuts reason to the longest reason the store accepts, on a character
// boundary.
//
// Takes reason (string) which is the reason to cut.
//
// Returns string which fits the limit.
func boundedReason(reason string) string {
	if len(reason) <= maximumReasonBytes {
		return reason
	}
	end := maximumReasonBytes
	for end > 0 && !utf8.RuneStart(reason[end]) {
		end--
	}
	return reason[:end]
}

// parseMinifiedSourceMap reads an upstream Source Map v3 and decodes its segments.
//
// Takes data ([]byte) which is the map.
//
// Returns minifiedSourceMap which holds the raw fields and segments.
// Returns error which wraps errUpstreamMap when the map cannot be composed.
func parseMinifiedSourceMap(data []byte) (minifiedSourceMap, error) {
	var parsed minifiedSourceMap
	if err := json.Unmarshal(data, &parsed.raw); err != nil {
		return parsed, fmt.Errorf("%w: %w", errUpstreamMap, err)
	}
	version, ok := parsed.raw["version"].(float64)
	if !ok || version != sourcemapenc.SourceMapVersion || parsed.raw["sections"] != nil {
		return parsed, fmt.Errorf("%w: only ordinary Source Map v3 can be composed", errUpstreamMap)
	}
	sources, ok := parsed.raw["sources"].([]any)
	if !ok || len(sources) > maximumUpstreamSources {
		return parsed, fmt.Errorf("%w: missing or oversized sources", errUpstreamMap)
	}
	mappings, ok := parsed.raw["mappings"].(string)
	if !ok {
		return parsed, fmt.Errorf("%w: missing mappings", errUpstreamMap)
	}
	segments, err := decodeUpstreamSegments(mappings, len(sources))
	if err != nil {
		return parsed, err
	}
	parsed.segments = segments
	return parsed, nil
}

// decodeUpstreamSegments decodes an upstream map's mappings.
//
// Takes mappings (string) which is the encoded mappings.
// Takes sourceCount (int) which is the number of sources the map lists.
//
// Returns []minifiedOrigin which holds the segments in generated order.
// Returns error which wraps errUpstreamMap or a VLQ error for bad mappings.
func decodeUpstreamSegments(mappings string, sourceCount int) ([]minifiedOrigin, error) {
	var segments []minifiedOrigin
	var state minifiedOrigin
	for position := 0; position < len(mappings); {
		if mappings[position] == ';' {
			state.line++
			state.column = 0
			position++
			continue
		}
		fields, next, err := readSegmentFields(mappings, position)
		if err != nil {
			return nil, err
		}
		segment, err := applySegment(&state, fields, sourceCount)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
		if len(segments) > maximumUpstreamSegments {
			return nil, fmt.Errorf("%w: too many segments", errUpstreamMap)
		}
		position, err = skipSegmentSeparator(mappings, next)
		if err != nil {
			return nil, err
		}
	}
	return segments, nil
}

// skipSegmentSeparator moves past the "," that may follow a segment.
//
// Takes mappings (string) which is the encoded mappings.
// Takes position (int) which is the position just after a segment.
//
// Returns int which is where the next segment or line starts.
// Returns error which wraps errUpstreamMap when a "," is not followed by a segment.
func skipSegmentSeparator(mappings string, position int) (int, error) {
	if position >= len(mappings) || mappings[position] != ',' {
		return position, nil
	}
	position++
	if position == len(mappings) || mappings[position] == ';' {
		return position, fmt.Errorf("%w: empty segment", errUpstreamMap)
	}
	return position, nil
}

// readSegmentFields reads the VLQ fields of one segment.
//
// Takes mappings (string) which is the encoded mappings.
// Takes position (int) which is where the segment starts.
//
// Returns []int which holds the fields.
// Returns int which is the position after the segment.
// Returns error when a field is malformed or the field count is wrong.
func readSegmentFields(mappings string, position int) ([]int, int, error) {
	fields := make([]int, 0, fieldsWithName)
	for position < len(mappings) && mappings[position] != ',' && mappings[position] != ';' {
		if len(fields) == fieldsWithName {
			return nil, position, fmt.Errorf("%w: too many segment fields", errUpstreamMap)
		}
		value, next, err := sourcemapenc.DecodeVLQ(mappings, position)
		if err != nil {
			return nil, position, fmt.Errorf("%w: %w", errUpstreamMap, err)
		}
		fields = append(fields, value)
		position = next
	}
	switch len(fields) {
	case fieldsWithoutSource, fieldsWithSource, fieldsWithName:
		return fields, position, nil
	default:
		return nil, position, fmt.Errorf("%w: invalid segment field count", errUpstreamMap)
	}
}

// applySegment applies one segment's relative fields to the running state.
//
// Takes state (*minifiedOrigin) which is the running decode state.
// Takes fields ([]int) which are the segment's fields.
// Takes sourceCount (int) which is the number of sources the map lists.
//
// Returns minifiedOrigin which is the decoded segment.
// Returns error which wraps errUpstreamMap for an out-of-order or out-of-range segment.
func applySegment(state *minifiedOrigin, fields []int, sourceCount int) (minifiedOrigin, error) {
	if fields[fieldGeneratedColumn] < 0 {
		return minifiedOrigin{}, fmt.Errorf("%w: unordered segment", errUpstreamMap)
	}
	state.column += fields[fieldGeneratedColumn]
	segment := minifiedOrigin{line: state.line, column: state.column, source: noOrigin, originalLine: 0, originalColumn: 0}
	if len(fields) == fieldsWithoutSource {
		return segment, nil
	}
	state.source += fields[fieldSource]
	state.originalLine += fields[fieldOriginalLine]
	state.originalColumn += fields[fieldOriginalColumn]
	if state.source < 0 || state.source >= sourceCount || state.originalLine < 0 || state.originalColumn < 0 {
		return minifiedOrigin{}, fmt.Errorf("%w: segment outside the original source", errUpstreamMap)
	}
	segment.source = state.source
	segment.originalLine = state.originalLine
	segment.originalColumn = state.originalColumn
	return segment, nil
}
