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
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func parseTestGoScript(t *testing.T, source string) *annotator_dto.RenderPurityFacts {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := goparser.ParseFile(fileSet, "script.go", source, 0)
	require.NoError(t, err)
	facts := analyseRenderPurity(file, false)
	return &facts
}

func TestAnalyseRenderPurity_DefaultRender(t *testing.T) {
	t.Parallel()

	facts := analyseRenderPurity(nil, true)
	assert.Equal(t, annotator_dto.RenderPurityFacts{
		SafeStringFields: nil,
		IsDefaultRender:  true,
		ReturnsEmptyMeta: true,
		ReturnsNilError:  true,
		IsSideEffectFree: true,
	}, facts)
}

func TestAnalyseRenderPurity_CustomRenderCases(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		source   string
		expected annotator_dto.RenderPurityFacts
	}{
		{
			name: "custom Render returning empty Metadata and nil error",
			source: `package main
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				SafeStringFields: nil,
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  true,
				IsSideEffectFree: true,
			},
		},
		{
			name: "custom Render calling r.SetCookie is not default Render",
			source: `package main
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	r.SetCookie("session", "abc")
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				SafeStringFields: nil,
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  true,
				IsSideEffectFree: false,
			},
		},
		{
			name: "defer modifying named returns disables both flags",
			source: `package main
import "errors"
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (state State, meta piko.Metadata, err error) {
	defer func() {
		meta.Title = "deferred"
		err = errors.New("boom")
	}()
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: false,
				ReturnsNilError:  false,
			},
		},
		{
			name: "defer in unnamed Render disables ReturnsNilError",
			source: `package main
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	defer func() {}()
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
			},
		},
		{
			name: "shadowed nil via short declaration disables ReturnsNilError",
			source: `package main
import "errors"
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	nil := errors.New("shadowed")
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
			},
		},
		{
			name: "shadowed nil at package level disables ReturnsNilError",
			source: `package main
import "errors"
import "piko.sh/piko"
var nil = errors.New("pkg shadowed")
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
			},
		},
		{
			name: "conditional error return disables ReturnsNilError",
			source: `package main
import "errors"
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	if r == nil {
		return State{}, piko.Metadata{}, errors.New("missing request")
	}
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
			},
		},
		{
			name: "non-empty metadata literal disables ReturnsEmptyMeta",
			source: `package main
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	return State{}, piko.Metadata{Title: "Hello"}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: false,
				ReturnsNilError:  true,
			},
		},
		{
			name: "named metadata mutation disables ReturnsEmptyMeta",
			source: `package main
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (state State, meta piko.Metadata, err error) {
	meta.Title = "mutated"
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: false,
				ReturnsNilError:  true,
			},
		},
		{
			name: "named error assignment disables ReturnsNilError",
			source: `package main
import "errors"
import "piko.sh/piko"
type State struct{}
func Render(r *piko.RequestData, props piko.NoProps) (state State, meta piko.Metadata, err error) {
	err = errors.New("assigned")
	return State{}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  false,
			},
		},
		{
			name: "multi-return forwarding disables both flags",
			source: `package main
import "piko.sh/piko"
type State struct{}
func helper() (State, piko.Metadata, error) { return State{}, piko.Metadata{}, nil }
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	return helper()
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: false,
				ReturnsNilError:  false,
			},
		},
		{
			name: "nested closure return does not interfere with Render purity",
			source: `package main
import "piko.sh/piko"
type State struct{ Count int }
func Render(r *piko.RequestData, props piko.NoProps) (State, piko.Metadata, error) {
	compute := func() int { return 42 }
	return State{Count: compute()}, piko.Metadata{}, nil
}`,
			expected: annotator_dto.RenderPurityFacts{
				IsDefaultRender:  false,
				ReturnsEmptyMeta: true,
				ReturnsNilError:  true,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			facts := parseTestGoScript(t, testCase.source)
			assert.Equal(t, testCase.expected, *facts)
		})
	}
}

func TestAnalyseRenderPurity_SideEffectFree(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		source           string
		expectedSafeList []string
		expectedPure     bool
	}{
		{
			name: "pure Render with local helper navClass",
			source: `package main
import "piko.sh/piko"
type Props struct{ Current string }
type Response struct{ HomeClass, JournalClass string }
func navClass(current, name string) string {
	if current == name {
		return "nav-link current"
	}
	return "nav-link"
}
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{
		HomeClass:    navClass(props.Current, "Home"),
		JournalClass: navClass(props.Current, "The Journal"),
	}, piko.Metadata{}, nil
}`,
			expectedPure:     true,
			expectedSafeList: []string{"HomeClass", "JournalClass"},
		},
		{
			name: "pure Render with blank request param and strconv conversions",
			source: `package main
import (
	"strconv"
	"piko.sh/piko"
)
type Props struct {
	Count int
	Big   int64
	U     uint64
	Flag  bool
	Score float64
}
type Response struct {
	CountText string
	BigText   string
	UText     string
	FlagText  string
	ScoreText string
}
func Render(_ *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{
		CountText: strconv.Itoa(props.Count),
		BigText:   strconv.FormatInt(props.Big, 10),
		UText:     strconv.FormatUint(props.U, 10),
		FlagText:  strconv.FormatBool(props.Flag),
		ScoreText: strconv.FormatFloat(props.Score, 'f', 2, 64),
	}, piko.Metadata{}, nil
}`,
			expectedPure:     true,
			expectedSafeList: []string{"BigText", "CountText", "FlagText", "ScoreText", "UText"},
		},
		{
			name: "pure local helper chain up to depth 4 succeeds",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func h4() string { return "ok" }
func h3() string { return h4() }
func h2() string { return h3() }
func h1() string { return h2() }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: h1()}, piko.Metadata{}, nil
}`,
			expectedPure:     true,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "helper chain deeper than 4 is rejected",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func h5() string { return "ok" }
func h4() string { return h5() }
func h3() string { return h4() }
func h2() string { return h3() }
func h1() string { return h2() }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: h1()}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "recursive helper is rejected",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func rec(n int) string {
	if n <= 0 {
		return "done"
	}
	return rec(n - 1)
}
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: rec(3)}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "referencing r disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Response struct{ Path, Badge string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Path: r.Path, Badge: "static-badge"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Badge"},
		},
		{
			name: "mutating package var disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
var hits int
type Response struct{ Badge string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	hits++
	return Response{Badge: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Badge"},
		},
		{
			name: "reading mutable package var disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
var globalLabel = "unsafe-global"
type Response struct{ Label string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: globalLabel}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "go statement disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func work() {}
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	go work()
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "channel send disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Props struct{ Ch chan int }
type Response struct{ Label string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	props.Ch <- 1
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "channel receive disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Props struct{ Ch chan int }
type Response struct{ Label string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	_ = <-props.Ch
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "external package call disqualifies IsSideEffectFree and SafeStringFields",
			source: `package main
import (
	"fmt"
	"piko.sh/piko"
)
type Response struct{ Label string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: fmt.Sprintf("hi")}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "global mutation with inner block shadow disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
var counter int
type Response struct{ Label string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	counter++
	if false {
		counter := 0
		_ = counter
	}
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "short declaration reading global on RHS disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
var counter int
type Response struct{ Label string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	counter := counter + 1
	_ = counter
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "pointer auto-dereference field assignment disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Shared struct{ Field string }
type Props struct{ SharedPtr *Shared }
type Response struct{ Label string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	p := props.SharedPtr
	p.Field = "mutated"
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "pointer auto-dereference field increment disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Shared struct{ Count int }
type Props struct{ SharedPtr *Shared }
type Response struct{ Label string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	p := props.SharedPtr
	p.Count++
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "props field mutation disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Props struct{ Field string }
type Response struct{ Label string }
func Render(r *piko.RequestData, props *Props) (Response, piko.Metadata, error) {
	props.Field = "mutated"
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "channel range disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Props struct{ Ch chan int }
type Response struct{ Label string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	for range props.Ch {
	}
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "iter.Seq range disqualifies IsSideEffectFree",
			source: `package main
import (
	"iter"
	"piko.sh/piko"
)
type Props struct{ Seq iter.Seq[int] }
type Response struct{ Label string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	for range props.Seq {
	}
	return Response{Label: "ok"}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: []string{"Label"},
		},
		{
			name: "legitimate slice and int range stays IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Props struct{ Items []string }
type Response struct{ Count int }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	total := 0
	for range props.Items {
		total++
	}
	for range 3 {
		total++
	}
	return Response{Count: total}, piko.Metadata{}, nil
}`,
			expectedPure:     true,
			expectedSafeList: nil,
		},
		{
			name: "map literal key referencing request parameter r disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Response struct{ Values map[any]string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Values: map[any]string{r: "x"}}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "map literal key reading package global disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
var globalKey = "k"
type Response struct{ Values map[string]string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Values: map[string]string{globalKey: "x"}}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "slice literal index key reading package global disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
var globalIdx = 0
type Response struct{ Values []string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Values: []string{globalIdx: "x"}}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "v2 import package global read disqualifies IsSideEffectFree",
			source: `package main
import (
	"example.com/metrics/v2"
	"piko.sh/piko"
)
type Response struct{ Count int }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Count: metrics.Counter}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
		{
			name: "sibling-file package global read disqualifies IsSideEffectFree",
			source: `package main
import "piko.sh/piko"
type Response struct{ Label string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Label: siblingGlobal}, piko.Metadata{}, nil
}`,
			expectedPure:     false,
			expectedSafeList: nil,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			facts := parseTestGoScript(t, testCase.source)
			assert.Equal(t, testCase.expectedPure, facts.IsSideEffectFree)
			assert.Equal(t, testCase.expectedSafeList, facts.SafeStringFields)
		})
	}
}

func TestAnalyseRenderPurity_DualStrconvImportsAreDeterministic(t *testing.T) {
	t.Parallel()

	source := `package main
import (
	"strconv"
	sc "strconv"
	"piko.sh/piko"
)
type Props struct{ Count int }
type Response struct {
	First  string
	Second string
}
func Render(_ *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{
		First:  strconv.Itoa(props.Count),
		Second: sc.Itoa(props.Count),
	}, piko.Metadata{}, nil
}`

	for range 32 {
		facts := parseTestGoScript(t, source)
		assert.True(t, facts.IsSideEffectFree)
		assert.Equal(t, []string{"First", "Second"}, facts.SafeStringFields)
	}
}

func TestAnalyseRenderPurity_SafeStringFieldsSecurityCases(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		source       string
		expectedSafe []string
	}{
		{
			name: "every HTML metacharacter disqualifies its field",
			source: `package main
import "piko.sh/piko"
type Response struct {
	Safe   string
	Amp    string
	Lt     string
	Gt     string
	DQuote string
	SQuote string
}
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{
		Safe:   "pill active-123",
		Amp:    "a&b",
		Lt:     "a<b",
		Gt:     "a>b",
		DQuote: "a\"b",
		SQuote: "a'b",
	}, piko.Metadata{}, nil
}`,
			expectedSafe: []string{"Safe"},
		},
		{
			name: "concatenation with unproven prop variable is rejected",
			source: `package main
import "piko.sh/piko"
type Props struct{ UserClass string }
type Response struct {
	SafeConcat   string
	UnsafeConcat string
}
const baseClass = "pill"
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{
		SafeConcat:   baseClass + " active",
		UnsafeConcat: baseClass + " " + props.UserClass,
	}, piko.Metadata{}, nil
}`,
			expectedSafe: []string{"SafeConcat"},
		},
		{
			name: "shadowed strconv local variable disqualifies strconv.Itoa",
			source: `package main
import (
	"strconv"
	"piko.sh/piko"
)
type fakeConv struct{}
func (fakeConv) Itoa(int) string { return "<script>" }
type Response struct{ Text string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	strconv := fakeConv{}
	return Response{Text: strconv.Itoa(1)}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "impostor strconv import path is rejected",
			source: `package main
import (
	strconv "example.com/evil/strconv"
	"piko.sh/piko"
)
type Response struct{ Text string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Text: strconv.Itoa(1)}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "defer in Render disqualifies all SafeStringFields",
			source: `package main
import "piko.sh/piko"
type Response struct{ Safe string }
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	defer func() {}()
	return Response{Safe: "pill"}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "local helper returning parameter is not HTML-safe",
			source: `package main
import "piko.sh/piko"
type Props struct{ Name string }
type Response struct{ Label string }
func passthrough(s string) string {
	if s == "" {
		return "default"
	}
	return s
}
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	return Response{Label: passthrough(props.Name)}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "field must be safe across every return branch",
			source: `package main
import "piko.sh/piko"
type Props struct {
	Flag bool
	Raw  string
}
type Response struct {
	AlwaysSafe string
	Mixed      string
	OnlyBranch string
}
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	if props.Flag {
		return Response{AlwaysSafe: "a", Mixed: "safe", OnlyBranch: "safe"}, piko.Metadata{}, nil
	}
	return Response{AlwaysSafe: "b", Mixed: props.Raw}, piko.Metadata{}, nil
}`,
			expectedSafe: []string{"AlwaysSafe"},
		},
		{
			name: "local variable safely assigned across branches is proven HTML-safe",
			source: `package main
import "piko.sh/piko"
type Props struct{ Active bool }
type Response struct{ Class string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	cls := "card"
	if props.Active {
		cls = "card active"
	}
	return Response{Class: cls}, piko.Metadata{}, nil
}`,
			expectedSafe: []string{"Class"},
		},
		{
			name: "closure mutation of local variable disqualifies SafeStringFields",
			source: `package main
import "piko.sh/piko"
type Props struct{ UserInput string }
type Response struct{ Class string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	cls := "safe"
	func() {
		cls = props.UserInput
	}()
	return Response{Class: cls}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "closure taking address of local variable disqualifies SafeStringFields",
			source: `package main
import "piko.sh/piko"
type Props struct{ UserInput string }
type Response struct{ Class string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	cls := "safe"
	func() {
		p := &cls
		*p = props.UserInput
	}()
	return Response{Class: cls}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "inner block shadowing package variable does not mark outer variable safe",
			source: `package main
import "piko.sh/piko"
var cls = "<script>alert(1)</script>"
type Props struct{ Flag bool }
type Response struct{ Class string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	if props.Flag {
		cls := "safe"
		_ = cls
	}
	return Response{Class: cls}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
		{
			name: "top-level shadow after early return reading package variable is disqualified",
			source: `package main
import "piko.sh/piko"
var cls = "<script>alert(1)</script>"
type Props struct{ Early bool }
type Response struct{ Class string }
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
	if props.Early {
		return Response{Class: cls}, piko.Metadata{}, nil
	}
	cls := "safe"
	return Response{Class: cls}, piko.Metadata{}, nil
}`,
			expectedSafe: nil,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			facts := parseTestGoScript(t, testCase.source)
			assert.Equal(t, testCase.expectedSafe, facts.SafeStringFields)
			for _, field := range testCase.expectedSafe {
				assert.True(t, facts.IsSafeStringField(field))
			}
		})
	}
}

func TestPurityDepthBoundsFailClosed(t *testing.T) {
	t.Parallel()

	t.Run("deep expression nesting fails closed in purity check", func(t *testing.T) {
		t.Parallel()

		var deepExpr goast.Expr = &goast.BasicLit{Kind: token.INT, Value: "1"}
		for range ast_domain.MaxCloneDepth + 5 {
			deepExpr = &goast.ParenExpr{X: deepExpr}
		}

		decl := &goast.FuncDecl{
			Name: goast.NewIdent("Render"),
			Type: &goast.FuncType{},
			Body: &goast.BlockStmt{
				List: []goast.Stmt{
					&goast.ExprStmt{X: deepExpr},
				},
			},
		}
		index := buildFilePurityIndex(nil)
		assert.False(t, isFuncSideEffectFree(index, decl, "", 0, make(map[string]bool)))
	})

	t.Run("deep statement nesting fails closed in purity check", func(t *testing.T) {
		t.Parallel()

		var deepStmt goast.Stmt = &goast.EmptyStmt{}
		for range ast_domain.MaxCloneDepth + 5 {
			deepStmt = &goast.BlockStmt{List: []goast.Stmt{deepStmt}}
		}

		decl := &goast.FuncDecl{
			Name: goast.NewIdent("Render"),
			Type: &goast.FuncType{},
			Body: &goast.BlockStmt{List: []goast.Stmt{deepStmt}},
		}
		index := buildFilePurityIndex(nil)
		assert.False(t, isFuncSideEffectFree(index, decl, "", 0, make(map[string]bool)))
	})

	t.Run("deep binary and paren nesting fails closed in isHTMLSafeStringExpr", func(t *testing.T) {
		t.Parallel()

		index := buildFilePurityIndex(nil)

		var deepBinary goast.Expr = &goast.BasicLit{Kind: token.STRING, Value: `"ok"`}
		for range ast_domain.MaxCloneDepth + 5 {
			deepBinary = &goast.BinaryExpr{
				X:  deepBinary,
				Op: token.ADD,
				Y:  &goast.BasicLit{Kind: token.STRING, Value: `"ok"`},
			}
		}
		assert.False(t, isHTMLSafeStringExpr(index, deepBinary, nil, nil, 0, 0, make(map[string]bool)))

		var deepParen goast.Expr = &goast.BasicLit{Kind: token.STRING, Value: `"ok"`}
		for range ast_domain.MaxCloneDepth + 5 {
			deepParen = &goast.ParenExpr{X: deepParen}
		}
		assert.False(t, isHTMLSafeStringExpr(index, deepParen, nil, nil, 0, 0, make(map[string]bool)))

		shallow := &goast.ParenExpr{
			X: &goast.BinaryExpr{
				X:  &goast.BasicLit{Kind: token.STRING, Value: `"a"`},
				Op: token.ADD,
				Y:  &goast.BasicLit{Kind: token.STRING, Value: `"b"`},
			},
		}
		assert.True(t, isHTMLSafeStringExpr(index, shallow, nil, nil, 0, 0, make(map[string]bool)))
	})
}
