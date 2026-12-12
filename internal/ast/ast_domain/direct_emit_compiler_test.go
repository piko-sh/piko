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
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingZeroAllocResolver struct {
	svgCalls int
}

func (*countingZeroAllocResolver) Nodes([]*TemplateNode, []HTMLAttribute) error       { return nil }
func (r *countingZeroAllocResolver) RegisterSVGSymbol(SVGSymbolRef)                   { r.svgCalls++ }
func (*countingZeroAllocResolver) RegisterSVGSymbols([]SVGSymbolRef)                  {}
func (*countingZeroAllocResolver) SVGHole(*TemplateNode) error                        { return nil }
func (*countingZeroAllocResolver) WriteCSRFAttrs()                                    {}
func (*countingZeroAllocResolver) ResolveLocaleHref(rawHref, _ string, _ bool) string { return rawHref }

func TestDirectEmitInlining(t *testing.T) {
	t.Parallel()

	cmd := exec.CommandContext(t.Context(), "go", "build", "-gcflags=-m=2", ".")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "go build -gcflags=-m=2 failed: %s", string(output))

	compilerOutput := string(output)
	requiredInline := []string{
		"can inline (*DirectEmitContext).RegisterSVGSymbol",
		"can inline AppendIntFast",
		"can inline AppendUintFast",
	}
	for _, want := range requiredInline {
		assert.Truef(t, strings.Contains(compilerOutput, want),
			"expected compiler decision %q in output", want)
	}
}

func TestDirectEmitZeroAlloc(t *testing.T) {
	buf := make([]byte, 0, 256)
	resolver := &countingZeroAllocResolver{}
	ec := NewDirectEmitContext(buf, resolver, false)
	rawBytes := []byte("hello")
	starFill := SVGSymbolRef{AssetID: "star-fill.svg", EscapedID: "star-fill", SymbolMarkup: `<symbol id="star-fill"/>`}
	starEmpty := SVGSymbolRef{AssetID: "star.svg", EscapedID: "star", SymbolMarkup: `<symbol id="star"/>`}

	allocs := testing.AllocsPerRun(200, func() {
		ec.Buf = ec.Buf[:0]
		ec.Buf = append(ec.Buf, "<div class=\"card\">"...)
		ec.Buf = append(ec.Buf, rawBytes...)
		ec.Buf = AppendHTMLEscaped(ec.Buf, "plain text")
		ec.Buf = AppendHTMLEscaped(ec.Buf, "a < b & c")
		ec.Buf = AppendIntFast(ec.Buf, 7)
		ec.Buf = AppendIntFast(ec.Buf, 42)
		ec.Buf = AppendIntFast(ec.Buf, 1023)
		ec.Buf = AppendUintFast(ec.Buf, 99)
		ec.Buf = AppendUintFast(ec.Buf, 1023)
		ec.RegisterSVGSymbol(starFill)
		ec.RegisterSVGSymbol(starEmpty)
		ec.RegisterSVGSymbol(starFill)
		ec.RegisterSVGSymbol(starEmpty)
		ec.Buf = AppendFNVString(ec.Buf, "item-key")
		ec.Buf = AppendFNVInt64(ec.Buf, 123)
		ec.Buf = AppendFNVUint64(ec.Buf, 456)
		ec.Buf = append(ec.Buf, "</div>"...)
	})

	assert.Zero(t, allocs, "direct emit hot path must allocate zero bytes per run")
	assert.Equal(t, 2, resolver.svgCalls, "two alternating SVG symbols must cross the hole resolver only once each")
}
