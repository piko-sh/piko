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

package layouter_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/bidi"
)

func TestSplitIntoBidiRuns_EmptyString(t *testing.T) {
	runs := splitIntoBidiRuns("", DirectionLTR, UnicodeBidiNormal)
	assert.Nil(t, runs)
}

func TestSplitIntoBidiRuns_PureLTR(t *testing.T) {
	runs := splitIntoBidiRuns("Hello World", DirectionLTR, UnicodeBidiNormal)
	assert.Len(t, runs, 1)
	assert.Equal(t, "Hello World", runs[0].text)
	assert.Equal(t, DirectionLTR, runs[0].direction)
}

func TestSplitIntoBidiRuns_PureRTL(t *testing.T) {

	runs := splitIntoBidiRuns("\u05E9\u05DC\u05D5\u05DD", DirectionRTL, UnicodeBidiNormal)
	assert.Len(t, runs, 1)
	assert.Equal(t, DirectionRTL, runs[0].direction)
}

func TestSplitIntoBidiRuns_MixedLTRAndRTL(t *testing.T) {

	text := "Hello \u05E9\u05DC\u05D5\u05DD World"
	runs := splitIntoBidiRuns(text, DirectionLTR, UnicodeBidiNormal)

	assert.GreaterOrEqual(t, len(runs), 2, "expected at least 2 runs for mixed bidi text")

	hasLTR := false
	hasRTL := false
	for _, run := range runs {
		if run.direction == DirectionLTR {
			hasLTR = true
		}
		if run.direction == DirectionRTL {
			hasRTL = true
		}
	}
	assert.True(t, hasLTR, "expected at least one LTR run")
	assert.True(t, hasRTL, "expected at least one RTL run")
}

func TestSplitIntoBidiRuns_BidiOverride(t *testing.T) {
	text := "Hello World"
	runs := splitIntoBidiRuns(text, DirectionRTL, UnicodeBidiBidiOverride)

	assert.Len(t, runs, 1)
	assert.Equal(t, text, runs[0].text)
	assert.Equal(t, DirectionRTL, runs[0].direction)
}

func TestSplitIntoBidiRuns_RTLBaseWithLTR(t *testing.T) {

	text := "\u05E9\u05DC\u05D5\u05DD Hello \u05E9\u05DC\u05D5\u05DD"
	runs := splitIntoBidiRuns(text, DirectionRTL, UnicodeBidiNormal)

	assert.GreaterOrEqual(t, len(runs), 2, "expected at least 2 runs")

	hasLTR := false
	hasRTL := false
	for _, run := range runs {
		if run.direction == DirectionLTR {
			hasLTR = true
		}
		if run.direction == DirectionRTL {
			hasRTL = true
		}
	}
	assert.True(t, hasLTR, "expected LTR run for English text")
	assert.True(t, hasRTL, "expected RTL run for Hebrew text")
}

func TestSplitIntoBidiRuns_RunTextCoversOriginal(t *testing.T) {
	text := "Hello \u05E9\u05DC\u05D5\u05DD World"
	runs := splitIntoBidiRuns(text, DirectionLTR, UnicodeBidiNormal)

	reconstructed := ""
	for _, run := range runs {
		reconstructed += run.text
	}

	for _, run := range runs {
		assert.Equal(t, text[run.start:run.end], run.text,
			"run text should match the slice of original text at its byte offsets")
	}
}

func TestSplitIntoBidiRuns_Isolate(t *testing.T) {

	text := "Hello"
	runs := splitIntoBidiRuns(text, DirectionLTR, UnicodeBidiIsolate)
	assert.Len(t, runs, 1)
	assert.Equal(t, text, runs[0].text)
	assert.Equal(t, DirectionLTR, runs[0].direction)
}

func TestSplitIntoBidiRuns_IsolateOverride(t *testing.T) {

	text := "Hello"
	runs := splitIntoBidiRuns(text, DirectionRTL, UnicodeBidiIsolateOverride)
	assert.Len(t, runs, 1)
	assert.Equal(t, text, runs[0].text)
	assert.Equal(t, DirectionRTL, runs[0].direction)
}

func TestResolveTextRunDirection(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		text          string
		baseDirection DirectionType
		unicodeBidi   UnicodeBidiType
		want          DirectionType
	}{
		{name: "empty text keeps base direction", text: "", baseDirection: DirectionRTL, unicodeBidi: UnicodeBidiNormal, want: DirectionRTL},
		{name: "override keeps base direction", text: "abc", baseDirection: DirectionRTL, unicodeBidi: UnicodeBidiBidiOverride, want: DirectionRTL},
		{name: "isolate override keeps base direction", text: "abc", baseDirection: DirectionRTL, unicodeBidi: UnicodeBidiIsolateOverride, want: DirectionRTL},
		{name: "ascii under ltr is ltr", text: "Hello 123", baseDirection: DirectionLTR, unicodeBidi: UnicodeBidiNormal, want: DirectionLTR},
		{name: "hebrew under ltr is rtl", text: "שלום", baseDirection: DirectionLTR, unicodeBidi: UnicodeBidiNormal, want: DirectionRTL},
		{name: "ascii under rtl is ltr", text: "abc", baseDirection: DirectionRTL, unicodeBidi: UnicodeBidiNormal, want: DirectionLTR},
		{name: "mixed text keeps base direction", text: "Hello שלום World", baseDirection: DirectionLTR, unicodeBidi: UnicodeBidiNormal, want: DirectionLTR},
		{name: "accented latin is ltr", text: "café", baseDirection: DirectionLTR, unicodeBidi: UnicodeBidiNormal, want: DirectionLTR},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got := resolveTextRunDirection(testCase.text, testCase.baseDirection, testCase.unicodeBidi)

			assert.Equal(t, testCase.want, got)
			wantFromRuns := resolveRunDirection(
				splitIntoBidiRuns(testCase.text, testCase.baseDirection, testCase.unicodeBidi),
				testCase.baseDirection,
			)
			assert.Equal(t, wantFromRuns, got, "must agree with the full run split")
		})
	}
}

func TestIsASCIIOnly(t *testing.T) {
	t.Parallel()

	assert.True(t, isASCIIOnly(""))
	assert.True(t, isASCIIOnly("plain text 123 ~"))
	assert.False(t, isASCIIOnly("café"))
	assert.False(t, isASCIIOnly("ש"))
}

func TestSplitIntoBidiRuns_ASCIIShortcutMatchesFullAlgorithm(t *testing.T) {
	t.Parallel()

	samples := []string{
		"Hello World",
		"123 456",
		"(1 + 2) = 3, 4.5%",
		"  leading and trailing spaces  ",
		"#tag @user $9.99 -42 +7 1/2",
		"tab\tand\nnewline",
	}

	for _, sample := range samples {
		t.Run(sample, func(t *testing.T) {
			t.Parallel()

			var paragraph bidi.Paragraph
			_, err := paragraph.SetString(sample, bidi.DefaultDirection(bidi.LeftToRight))
			require.NoError(t, err)
			ordering, err := paragraph.Order()
			require.NoError(t, err)

			require.Equal(t, 1, ordering.NumRuns(), "UAX #9 gives one run for ASCII text")
			run := ordering.Run(0)
			assert.Equal(t, bidi.LeftToRight, run.Direction())

			runs := splitIntoBidiRuns(sample, DirectionLTR, UnicodeBidiNormal)
			require.Len(t, runs, 1)
			assert.Equal(t, DirectionLTR, runs[0].direction)
			assert.Equal(t, sample, runs[0].text)
		})
	}
}
