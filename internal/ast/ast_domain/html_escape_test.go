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

package ast_domain

import (
	"html"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func referenceEscapeHTML(input string) string {
	return strings.ReplaceAll(html.EscapeString(input), "&#34;", "&quot;")
}

func TestAppendHTMLEscaped_MatchesQuicktemplateForEveryByte(t *testing.T) {
	t.Parallel()

	for value := range 256 {
		input := string([]byte{byte(value)})
		expected := referenceEscapeHTML(input)

		assert.Equal(t, expected, string(AppendHTMLEscaped(nil, input)), "byte 0x%02x", value)
		assert.Equal(t, expected, string(AppendHTMLEscapedBytes(nil, []byte{byte(value)})), "bytes 0x%02x", value)
	}
}

func TestAppendHTMLEscaped_Cases(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
	}{
		{name: "empty", input: ""},
		{name: "plain ASCII", input: "Hello, World! 12345"},
		{name: "UTF-8 multibyte", input: "Café crème & «brûlée» € 日本語"},
		{name: "all special bytes", input: `"'&<>`},
		{name: "script injection", input: `<script>alert("xss" & 'test')</script>`},
		{name: "special at start", input: `<div class="a">`},
		{name: "special at end", input: `plain text &`},
		{name: "repeated special bytes", input: strings.Repeat(`<>&"'`, 64)},
		{name: "long clean string", input: strings.Repeat("abcdefghij0123456789", 100)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			prefix := []byte("prefix:")
			expected := "prefix:" + referenceEscapeHTML(testCase.input)

			gotString := AppendHTMLEscaped(append([]byte(nil), prefix...), testCase.input)
			gotBytes := AppendHTMLEscapedBytes(append([]byte(nil), prefix...), []byte(testCase.input))

			assert.Equal(t, expected, string(gotString))
			assert.Equal(t, expected, string(gotBytes))
		})
	}
}

func TestAppendHTMLEscaped_ZeroAllocationsIntoPreSizedBuffer(t *testing.T) {
	buffer := make([]byte, 0, 256)
	clean := "Plain text with no HTML entities at all"
	dirty := `Tom & Jerry <script>"quoted" 'single'</script>`

	cleanAllocs := testing.AllocsPerRun(100, func() {
		buffer = AppendHTMLEscaped(buffer[:0], clean)
	})
	assert.Zero(t, cleanAllocs, "clean string escape must not allocate")

	dirtyAllocs := testing.AllocsPerRun(100, func() {
		buffer = AppendHTMLEscaped(buffer[:0], dirty)
	})
	assert.Zero(t, dirtyAllocs, "dirty string escape into pre-sized buffer must not allocate")
}

func FuzzAppendHTMLEscaped(f *testing.F) {
	for _, seed := range []string{"", "hello", `<a href="x&y">it's</a>`, "café", "\x00\x7f\xff"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		expected := referenceEscapeHTML(input)
		assert.Equal(t, expected, string(AppendHTMLEscaped(nil, input)))
		assert.Equal(t, expected, string(AppendHTMLEscapedBytes(nil, []byte(input))))
	})
}

type escapePointerStringer struct {
	text string
}

func (s *escapePointerStringer) String() string {
	return s.text
}

type escapeStructWithPointer struct {
	Ref  *string
	Name string
}

type escapeCycle struct {
	Next *escapeCycle
	Name string
}

func TestAppendValueEscaped_Float32AndTypedNilAndPointers(t *testing.T) {
	t.Parallel()

	t.Run("float32 uses 32-bit precision", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "0.1", string(AppendValueEscaped(nil, float32(0.1))))
		assert.Equal(t, "0.1", string(AppendValueEscaped(nil, new(float32(0.1)))))
	})

	t.Run("typed-nil fmt.Stringer does not panic and leaves dst unchanged", func(t *testing.T) {
		t.Parallel()
		var nilStringer *escapePointerStringer
		prefix := []byte("keep:")
		assert.NotPanics(t, func() {
			got := AppendValueEscaped(prefix, nilStringer)
			assert.Equal(t, "keep:", string(got))
		})
	})

	t.Run("non-nil fmt.Stringer is HTML-escaped", func(t *testing.T) {
		t.Parallel()
		value := &escapePointerStringer{text: "<b>ok & 'yes'</b>"}
		assert.Equal(t, "&lt;b&gt;ok &amp; &#39;yes&#39;&lt;/b&gt;", string(AppendValueEscaped(nil, value)))
	})

	t.Run("nil pointers leave dst unchanged", func(t *testing.T) {
		t.Parallel()
		var (
			nilStr     *string
			nilInt     *int
			nilInt8    *int8
			nilInt16   *int16
			nilInt32   *int32
			nilInt64   *int64
			nilUint    *uint
			nilUint8   *uint8
			nilUint16  *uint16
			nilUint32  *uint32
			nilUint64  *uint64
			nilBool    *bool
			nilFloat32 *float32
			nilFloat64 *float64
			nilStruct  *escapeStructWithPointer
			nilDouble  **int
		)
		for _, value := range []any{
			nil, nilStr, nilInt, nilInt8, nilInt16, nilInt32, nilInt64,
			nilUint, nilUint8, nilUint16, nilUint32, nilUint64,
			nilBool, nilFloat32, nilFloat64, nilStruct, nilDouble,
		} {
			got := AppendValueEscaped([]byte("p:"), value)
			assert.Equal(t, "p:", string(got))
		}
	})

	t.Run("non-nil primitive pointers format dereferenced values", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "&lt;tag&gt;", string(AppendValueEscaped(nil, new("<tag>"))))
		assert.Equal(t, "-42", string(AppendValueEscaped(nil, new(int(-42)))))
		assert.Equal(t, "-8", string(AppendValueEscaped(nil, new(int8(-8)))))
		assert.Equal(t, "-16", string(AppendValueEscaped(nil, new(int16(-16)))))
		assert.Equal(t, "-32", string(AppendValueEscaped(nil, new(int32(-32)))))
		assert.Equal(t, "-64", string(AppendValueEscaped(nil, new(int64(-64)))))
		assert.Equal(t, "7", string(AppendValueEscaped(nil, new(uint(7)))))
		assert.Equal(t, "8", string(AppendValueEscaped(nil, new(uint8(8)))))
		assert.Equal(t, "16", string(AppendValueEscaped(nil, new(uint16(16)))))
		assert.Equal(t, "32", string(AppendValueEscaped(nil, new(uint32(32)))))
		assert.Equal(t, "64", string(AppendValueEscaped(nil, new(uint64(64)))))
		assert.Equal(t, "true", string(AppendValueEscaped(nil, new(true))))
		assert.Equal(t, "3.14", string(AppendValueEscaped(nil, new(float64(3.14)))))
	})

	t.Run("nested pointers and cycles format deterministically without heap addresses", func(t *testing.T) {
		t.Parallel()
		first, second := "ref", "ref"
		left := string(AppendValueEscaped(nil, escapeStructWithPointer{Ref: &first, Name: "item"}))
		right := string(AppendValueEscaped(nil, escapeStructWithPointer{Ref: &second, Name: "item"}))
		assert.Equal(t, left, right)
		assert.Equal(t, "{&amp;ref item}", left)
		assert.NotContains(t, left, "0x")

		inner := 42
		innerPtr := &inner
		doubleGot := string(AppendValueEscaped(nil, &innerPtr))
		assert.Equal(t, "&amp;&amp;42", doubleGot)
		assert.NotContains(t, doubleGot, "0x")

		innerStr := "<hi>"
		innerStrPtr := &innerStr
		doubleStrGot := string(AppendValueEscaped(nil, &innerStrPtr))
		assert.Equal(t, "&amp;&amp;&lt;hi&gt;", doubleStrGot)
		assert.NotContains(t, doubleStrGot, "0x")

		var nilDoubleStr **string
		assert.Equal(t, "p:", string(AppendValueEscaped([]byte("p:"), nilDoubleStr)))

		var nilInnerStr *string
		nilInnerDoubleGot := string(AppendValueEscaped(nil, &nilInnerStr))
		assert.Equal(t, "&amp;&lt;nil&gt;", nilInnerDoubleGot)
		assert.NotContains(t, nilInnerDoubleGot, "0x")

		structPtrLeft := string(AppendValueEscaped(nil, &escapeStructWithPointer{Ref: &first, Name: "item"}))
		structPtrRight := string(AppendValueEscaped(nil, &escapeStructWithPointer{Ref: &second, Name: "item"}))
		assert.Equal(t, structPtrLeft, structPtrRight)
		assert.Equal(t, "&amp;{&amp;ref item}", structPtrLeft)
		assert.NotContains(t, structPtrLeft, "0x")

		cycle := &escapeCycle{Name: "loop"}
		cycle.Next = cycle
		cycleGot := string(AppendValueEscaped(nil, cycle))
		assert.Contains(t, cycleGot, formatDepthMarker)
		assert.NotContains(t, cycleGot, "0x")
	})

	t.Run("FormatDereferenced fast-paths primitive kinds accurately", func(t *testing.T) {
		t.Parallel()

		type allPrimitives struct {
			S   string
			B   bool
			I   int
			I8  int8
			I16 int16
			I32 int32
			I64 int64
			U   uint
			U8  uint8
			U16 uint16
			U32 uint32
			U64 uint64
			Up  uintptr
			F32 float32
			F64 float64
		}
		sample := allPrimitives{
			S:   "ok",
			B:   true,
			I:   -1,
			I8:  -8,
			I16: -16,
			I32: -32,
			I64: -64,
			U:   1,
			U8:  8,
			U16: 16,
			U32: 32,
			U64: 64,
			Up:  99,
			F32: 1.5,
			F64: 3.25,
		}
		assert.Equal(t, "{ok true -1 -8 -16 -32 -64 1 8 16 32 64 99 1.5 3.25}", FormatDereferenced(sample))
		assert.Equal(t, "&{ok true -1 -8 -16 -32 -64 1 8 16 32 64 99 1.5 3.25}", FormatDereferenced(&sample))
	})
}

type sampleMustStringer struct {
	text string
}

func (s sampleMustStringer) MustString() string {
	return s.text
}

type pointerMustStringer struct {
	text string
}

func (s *pointerMustStringer) MustString() string {
	return s.text
}

func TestAppendValueEscaped_MustStringer(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "0.3", string(AppendValueEscaped(nil, sampleMustStringer{text: "0.3"})))
	assert.Equal(t, "&lt;10&gt;", string(AppendValueEscaped(nil, sampleMustStringer{text: "<10>"})))
	assert.Equal(t, "42.50", string(AppendValueEscaped(nil, &pointerMustStringer{text: "42.50"})))

	var typedNil *pointerMustStringer
	assert.Equal(t, "", string(AppendValueEscaped(nil, typedNil)))

	assert.Equal(t, string(AppendFNVString(nil, "0.3")), string(AppendFNVAny(nil, sampleMustStringer{text: "0.3"})))
	assert.Equal(t, string(AppendFNVString(nil, formatNil)), string(AppendFNVAny(nil, typedNil)))
}
