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

package lspbench_test

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sweepRegion string

const (
	regionTemplateExpression sweepRegion = "template_expression"
	regionExpressionLiteral  sweepRegion = "expression_literal"
	regionTemplateMarkup     sweepRegion = "template_markup"
	regionGoScript           sweepRegion = "go_script"
	regionGoLiteral          sweepRegion = "go_literal_or_comment"
	regionOtherBlock         sweepRegion = "other_block"
	maxListedSweepGaps                   = 20
)

var (
	sweepBlockPattern     = regexp.MustCompile(`(?is)<(script|style)\b([^>]*)>(.*?)</(?:script|style)\s*>`)
	sweepInterpolation    = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)
	sweepDirectiveValue   = regexp.MustCompile(`\s(?:p-[\w.:-]+|:[\w.:-]+|@[\w.:-]+)\s*=\s*"([^"]*)"`)
	sweepUnresolvableName = map[string]bool{"true": true, "false": true, "nil": true}
	goKeywords            = map[string]bool{
		"break": true, "case": true, "chan": true, "const": true, "continue": true, "default": true, "defer": true,
		"else": true, "fallthrough": true, "for": true, "func": true, "go": true, "goto": true, "if": true,
		"import": true, "interface": true, "map": true, "package": true, "range": true, "return": true,
		"select": true, "struct": true, "switch": true, "type": true, "var": true,
	}
)

type sweepPosition struct {
	path        string
	token       string
	region      sweepRegion
	line        int
	character   int
	underError  bool
	goplsBridge bool
}

func (p sweepPosition) shouldResolve() bool {
	if p.underError {
		return false
	}
	switch p.region {
	case regionTemplateExpression:
		return !sweepUnresolvableName[p.token]
	case regionGoScript:
		return p.goplsBridge && !goKeywords[p.token] && !sweepUnresolvableName[p.token]
	default:
		return false
	}
}

func (p sweepPosition) emptyClass() string {
	if p.underError {
		return string(p.region) + "_under_error"
	}
	return string(p.region)
}

func (p sweepPosition) describe() string {
	return fmt.Sprintf("%s:%d:%d %q", filepath.Base(p.path), p.line+1, p.character+1, p.token)
}

type regionSpan struct {
	region sweepRegion
	start  int
	end    int
}

type sweepRegions struct {
	blocks      []regionSpan
	expressions []regionSpan
	literals    []regionSpan
	goLiterals  []regionSpan
}

func classifySweepRegions(text string) sweepRegions {
	var regions sweepRegions
	for _, match := range sweepBlockPattern.FindAllStringSubmatchIndex(text, -1) {
		region := regionOtherBlock
		attributes := strings.ToLower(text[match[4]:match[5]])
		if strings.EqualFold(text[match[2]:match[3]], "script") && (strings.Contains(attributes, "x-go") || strings.Contains(attributes, `lang="go"`)) {
			region = regionGoScript
		}
		regions.blocks = append(regions.blocks, regionSpan{region: region, start: match[6], end: match[7]})
		if region == regionGoScript {
			regions.goLiterals = append(regions.goLiterals, goLiteralsAndComments(text, match[6], match[7])...)
		}
	}
	for _, pattern := range []*regexp.Regexp{sweepInterpolation, sweepDirectiveValue} {
		for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
			if regions.blockAt(match[2]) != "" {
				continue
			}
			regions.expressions = append(regions.expressions, regionSpan{region: regionTemplateExpression, start: match[2], end: match[3]})
			regions.literals = append(regions.literals, stringLiterals(text, match[2], match[3])...)
		}
	}
	return regions
}

func stringLiterals(text string, start, end int) []regionSpan {
	var literals []regionSpan
	for offset := start; offset < end; offset++ {
		quote := text[offset]
		if quote != '"' && quote != '\'' && quote != '`' {
			continue
		}
		closing := strings.IndexByte(text[offset+1:end], quote)
		if closing < 0 {
			literals = append(literals, regionSpan{region: regionExpressionLiteral, start: offset, end: end})
			return literals
		}
		literals = append(literals, regionSpan{region: regionExpressionLiteral, start: offset, end: offset + 1 + closing + 1})
		offset += closing + 1
	}
	return literals
}

func goLiteralsAndComments(text string, start, end int) []regionSpan {
	var spans []regionSpan
	for offset := start; offset < end; offset++ {
		spanEnd := goLiteralEnd(text[offset:end])
		if spanEnd == 0 {
			continue
		}
		spans = append(spans, regionSpan{region: regionGoLiteral, start: offset, end: offset + spanEnd})
		offset += spanEnd - 1
	}
	return spans
}

func goLiteralEnd(source string) int {
	switch {
	case strings.HasPrefix(source, "//"):
		return throughTerminator(source, 2, "\n")
	case strings.HasPrefix(source, "/*"):
		return throughTerminator(source, 2, "*/")
	case source[0] == '`':
		return throughTerminator(source, 1, "`")
	case source[0] == '"' || source[0] == '\'':
		quote := source[0]
		for index := 1; index < len(source); index++ {
			switch source[index] {
			case '\\':
				index++
			case quote, '\n':
				return index + 1
			}
		}
		return len(source)
	}
	return 0
}

func throughTerminator(source string, opening int, terminator string) int {
	index := strings.Index(source[opening:], terminator)
	if index < 0 {
		return len(source)
	}
	return opening + index + len(terminator)
}

func (r sweepRegions) blockAt(offset int) sweepRegion {
	for _, span := range r.blocks {
		if offset >= span.start && offset < span.end {
			return span.region
		}
	}
	return ""
}

func (r sweepRegions) regionAt(offset int) sweepRegion {
	for _, span := range r.goLiterals {
		if offset >= span.start && offset < span.end {
			return regionGoLiteral
		}
	}
	if block := r.blockAt(offset); block != "" {
		return block
	}
	for _, span := range r.literals {
		if offset >= span.start && offset < span.end {
			return regionExpressionLiteral
		}
	}
	for _, span := range r.expressions {
		if offset >= span.start && offset < span.end {
			return regionTemplateExpression
		}
	}
	return regionTemplateMarkup
}

func identifierPositions(path, text string) []sweepPosition {
	regions := classifySweepRegions(text)
	var positions []sweepPosition
	lineStart := 0
	for lineIndex, line := range strings.Split(text, "\n") {
		column := 0
		previousIdentifier := false
		for offset := 0; offset < len(line); {
			character, width := utf8.DecodeRuneInString(line[offset:])
			identifier := width == 1 && isIdentifierByte(line[offset])
			if identifier && !previousIdentifier && (line[offset] < '0' || line[offset] > '9') {
				end := offset
				for end < len(line) && isIdentifierByte(line[end]) {
					end++
				}
				positions = append(positions, sweepPosition{
					path:      path,
					token:     line[offset:end],
					region:    regions.regionAt(lineStart + offset),
					line:      lineIndex,
					character: column,
				})
			}
			previousIdentifier = identifier
			column += len(utf16.Encode([]rune{character}))
			offset += width
		}
		lineStart += len(line) + 1
	}
	return positions
}

type sweepTally struct {
	regionCounts map[sweepRegion]int
	emptyByClass map[string]int
	gaps         []string
	shouldCount  int
}

func newSweepTally() *sweepTally {
	return &sweepTally{regionCounts: map[sweepRegion]int{}, emptyByClass: map[string]int{}}
}

func (t *sweepTally) countPosition(position sweepPosition) {
	t.regionCounts[sweepRegion(position.emptyClass())]++
	if position.shouldResolve() {
		t.shouldCount++
	}
}

func (t *sweepTally) countEmpty(method string, position sweepPosition) {
	if position.shouldResolve() {
		t.emptyByClass[method+"_empty_should_resolve"]++
		t.gaps = append(t.gaps, method+" "+position.describe())
		return
	}
	t.emptyByClass[method+"_empty_may_be_empty"]++
	t.emptyByClass[method+"_empty_"+position.emptyClass()]++
}

func (t *sweepTally) record(result *sessionResult, methods []string) {
	result.setMetric("sweep_should_resolve_positions", "count", classInfo, float64(t.shouldCount))
	for _, method := range methods {
		for _, suffix := range []string{"_empty_should_resolve", "_empty_may_be_empty"} {
			result.setMetric(method+suffix, "count", classInfo, float64(t.emptyByClass[method+suffix]))
		}
	}
	regions := make([]string, 0, len(t.regionCounts))
	for region, count := range t.regionCounts {
		regions = append(regions, fmt.Sprintf("%s=%d", region, count))
	}
	slices.Sort(regions)
	result.note("sweep positions by region: %s", strings.Join(regions, " "))
	var permitted []string
	for name, count := range t.emptyByClass {
		if strings.HasSuffix(name, "_should_resolve") || strings.HasSuffix(name, "_may_be_empty") {
			continue
		}
		permitted = append(permitted, fmt.Sprintf("%s=%d", name, count))
	}
	slices.Sort(permitted)
	if len(permitted) > 0 {
		result.note("empty results where none is required: %s", strings.Join(permitted, " "))
	}
	if len(t.gaps) == 0 {
		return
	}
	listed := slices.Clone(t.gaps[:min(len(t.gaps), maxListedSweepGaps)])
	result.flag("%d hover or definition requests returned nothing where a result is expected: %s", len(t.gaps), strings.Join(listed, "; "))
}

func TestIdentifierPositionsClassifyRegions(t *testing.T) {
	page := "<template>\n  <p class=\"x\" p-if=\"state.Show && name == 'ok'\">{{ state.Title }} text</p>\n</template>\n" +
		"<script type=\"application/x-go\">\npackage main\n</script>\n<style>.x { color: red }</style>\n"
	positions := identifierPositions("page.pk", page)
	regions := map[string]sweepRegion{}
	resolve := map[string]bool{}
	for _, position := range positions {
		regions[position.token] = position.region
		resolve[position.token] = position.shouldResolve()
	}
	assert.Equal(t, regionTemplateMarkup, regions["class"])
	assert.Equal(t, regionTemplateExpression, regions["Show"])
	assert.Equal(t, regionExpressionLiteral, regions["ok"])
	assert.Equal(t, regionTemplateExpression, regions["Title"])
	assert.Equal(t, regionTemplateMarkup, regions["text"])
	assert.Equal(t, regionGoScript, regions["package"])
	assert.Equal(t, regionOtherBlock, regions["color"])
	assert.True(t, resolve["Title"])
	assert.True(t, resolve["name"])
	assert.False(t, resolve["ok"])
	assert.False(t, resolve["package"])
}

func TestGoScriptPositionsExpectResultsOnlyThroughTheGoplsBridge(t *testing.T) {
	page := "<script type=\"application/x-go\">\npackage main\nimport \"piko.sh/piko\"\n// Note Ignored\ntype Response struct { Title string }\nvar label = `raw Text`\n</script>\n"
	byToken := map[string]sweepPosition{}
	for _, position := range identifierPositions("page.pk", page) {
		byToken[position.token] = position
	}
	assert.Equal(t, regionGoLiteral, byToken["sh"].region)
	assert.Equal(t, regionGoLiteral, byToken["Ignored"].region)
	assert.Equal(t, regionGoLiteral, byToken["Text"].region)
	assert.Equal(t, regionGoScript, byToken["Response"].region)

	response := byToken["Response"]
	assert.False(t, response.shouldResolve(), "without the bridge pikopls leaves Go script symbols to gopls")
	response.goplsBridge = true
	assert.True(t, response.shouldResolve())
	keyword := byToken["struct"]
	keyword.goplsBridge = true
	assert.False(t, keyword.shouldResolve())
	response.underError = true
	assert.False(t, response.shouldResolve(), "a symbol the analysis reports as an error may have no definition")
	assert.Equal(t, "go_script_under_error", response.emptyClass())
}

func TestSweepTallySeparatesExpectedFromPermittedEmpties(t *testing.T) {
	tally := newSweepTally()
	expression := sweepPosition{path: "/p/page.pk", token: "Title", region: regionTemplateExpression, line: 2, character: 4}
	markup := sweepPosition{path: "/p/page.pk", token: "div", region: regionTemplateMarkup}
	tally.countPosition(expression)
	tally.countPosition(markup)
	tally.countEmpty("hover", expression)
	tally.countEmpty("hover", markup)
	result := newSessionResult(&benchProject{name: "small"}, "hover_definition_sweep")
	tally.record(result, []string{"hover", "definition"})
	assert.InDelta(t, 1, result.Metrics["sweep_should_resolve_positions"].Value, 0)
	assert.InDelta(t, 1, result.Metrics["hover_empty_should_resolve"].Value, 0)
	assert.InDelta(t, 1, result.Metrics["hover_empty_may_be_empty"].Value, 0)
	assert.InDelta(t, 0, result.Metrics["definition_empty_should_resolve"].Value, 0)
	require.Len(t, result.Flags, 1)
	assert.Contains(t, result.Flags[0], `page.pk:3:5 "Title"`)
}
