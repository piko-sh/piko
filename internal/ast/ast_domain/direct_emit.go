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
	"errors"
	"math"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

var (
	// ErrDirectBodyNotSerialisable reports an attempt to copy or serialise a TemplateAST
	// whose body is a compiled closure. The closure has no tree to copy and captures request
	// state, so it can be neither cloned nor cached.
	ErrDirectBodyNotSerialisable = errors.New("a template with a compiled DirectBody cannot be cloned or serialised")

	// ErrDirectBodyMissing reports an attempt to run WriteDirectBody on a nil TemplateAST or
	// one without a compiled DirectBody function.
	ErrDirectBodyMissing = errors.New("template has no compiled DirectBody")

	// ErrRenderResourceAlreadyHeld reports a second HoldUntilRelease call on a TemplateAST
	// that already holds a render resource.
	ErrRenderResourceAlreadyHeld = errors.New("template already holds a render resource")

	// ErrNilTemplateAST reports an operation called on a nil TemplateAST.
	ErrNilTemplateAST = errors.New("template AST is nil")
)

// SVGSymbolRef holds the markup and identifiers for a static SVG sprite symbol.
type SVGSymbolRef struct {
	// AssetID is the canonical project asset identifier.
	AssetID string

	// EscapedID is the HTML-escaped symbol identifier used inside <use href="#...">.
	EscapedID string

	// SymbolMarkup is the pre-built <symbol>...</symbol> markup.
	SymbolMarkup string

	// DefsMarkup holds any extracted <defs> children hoisted out of the SVG, or empty.
	DefsMarkup string
}

// DirectHoleResolver handles the cold runtime holes that a compiled DirectBody cannot
// lower to direct byte writes at build time.
type DirectHoleResolver interface {
	// Nodes renders template nodes in order.
	//
	// Takes nodes ([]*TemplateNode) which contains the nodes to render.
	// Takes inherited ([]HTMLAttribute) which supplies attributes inherited from the parent.
	//
	// Returns error which reports the first rendering failure.
	Nodes(nodes []*TemplateNode, inherited []HTMLAttribute) error

	// RegisterSVGSymbol records SVG sprite markup required by the body.
	//
	// Takes symbol (SVGSymbolRef) which supplies the sprite markup.
	RegisterSVGSymbol(symbol SVGSymbolRef)

	// RegisterSVGSymbols records SVG sprite markup required by the body.
	//
	// Takes symbols ([]SVGSymbolRef) which supplies the sprite markup.
	RegisterSVGSymbols(symbols []SVGSymbolRef)

	// SVGHole renders a fallback SVG node at request time.
	//
	// Takes node (*TemplateNode) which represents the SVG element.
	//
	// Returns error which reports a rendering failure.
	SVGHole(node *TemplateNode) error

	// WriteCSRFAttrs appends request-time CSRF attributes directly onto the body buffer.
	WriteCSRFAttrs()

	// ResolveLocaleHref applies locale routing rules to a link.
	//
	// Takes rawHref (string) which holds the original link destination.
	// Takes langOverride (string) which supplies the link's language override.
	// Takes hasLang (bool) which reports whether the link specifies a language.
	//
	// Returns string which holds the resolved destination.
	ResolveLocaleHref(rawHref, langOverride string, hasLang bool) string
}

// DirectEmitContext buffers the output of a compiled template body.
//
// Callers that append to a local copy of Buf must store it before invoking a runtime hole
// and reload it afterward.
type DirectEmitContext struct {
	// holes resolves cold runtime holes such as islands, SVG sprites, CSRF and i18n.
	holes DirectHoleResolver

	// failed is the first error recorded by FailPartial.
	failed error

	// aborted is the first error recorded by Abort.
	aborted error

	// lastSVGAssetID0 caches the most recently registered SVG symbol asset identifier.
	lastSVGAssetID0 string

	// lastSVGAssetID1 caches the previous registered SVG symbol asset identifier.
	lastSVGAssetID1 string

	// Buf holds the body bytes directly as a concrete slice for inline appends.
	Buf []byte

	// Diagnostics collects any runtime diagnostics emitted while running DirectBody.
	Diagnostics []*pagecontract_dto.RuntimeDiagnostic

	// MaxBodyBytes caps the size of Buf in bytes.
	//
	// Generated loops stop once Buf exceeds the cap, and the renderer fails the body.
	// NewDirectEmitContext and Reset use math.MaxInt. A nonpositive limit is unlimited.
	MaxBodyBytes int

	// StripHTMLComments reports whether HTML comments should be omitted from output.
	StripHTMLComments bool
}

// NewDirectEmitContext returns a context that appends into buffer and delegates cold
// runtime holes to holes.
//
// Takes buffer ([]byte) which provides the initial backing slice for body bytes.
// Takes holes (DirectHoleResolver) which resolves cold runtime holes, or nil when unused.
// Takes stripHTMLComments (bool) which suppresses HTML comments when true.
//
// Returns DirectEmitContext ready for a compiled DirectBody function.
func NewDirectEmitContext(buffer []byte, holes DirectHoleResolver, stripHTMLComments bool) DirectEmitContext {
	return DirectEmitContext{
		holes:             holes,
		failed:            nil,
		aborted:           nil,
		lastSVGAssetID0:   "",
		lastSVGAssetID1:   "",
		Buf:               buffer,
		Diagnostics:       nil,
		MaxBodyBytes:      math.MaxInt,
		StripHTMLComments: stripHTMLComments,
	}
}

// Nodes renders nodes through the cold hole resolver's tree path. A render error aborts
// the body, and after an abort Nodes renders nothing.
//
// Takes nodes ([]*TemplateNode) which are the nodes to render.
// Takes inherited ([]HTMLAttribute) which are the enclosing fragment's attributes, or
// nil.
func (c *DirectEmitContext) Nodes(nodes []*TemplateNode, inherited []HTMLAttribute) {
	if c.aborted != nil || c.holes == nil {
		return
	}
	if err := c.holes.Nodes(nodes, inherited); err != nil {
		c.Abort(err)
	}
}

// RegisterSVGSymbol registers one pre-built static SVG sprite symbol with the renderer
// without allocating a slice. Repeated calls for the two most recently seen asset IDs
// return inline without crossing the DirectHoleResolver interface.
//
// Takes symbol (SVGSymbolRef) which is the symbol required by the rendered body.
func (c *DirectEmitContext) RegisterSVGSymbol(symbol SVGSymbolRef) {
	if symbol.AssetID != "" && (symbol.AssetID == c.lastSVGAssetID0 || symbol.AssetID == c.lastSVGAssetID1) {
		return
	}
	c.registerSVGSymbolSlow(symbol)
}

// RegisterSVGSymbols registers pre-built static SVG sprite symbols with the renderer.
//
// Takes symbols ([]SVGSymbolRef) which are the symbols required by the rendered body.
func (c *DirectEmitContext) RegisterSVGSymbols(symbols []SVGSymbolRef) {
	if c.aborted != nil || c.holes == nil || len(symbols) == 0 {
		return
	}
	c.holes.RegisterSVGSymbols(symbols)
}

// SVGHole delegates an uninlined or dynamic-miss <piko:svg> node to the runtime renderer.
//
// Takes node (*TemplateNode) which is the fallback SVG node to render.
func (c *DirectEmitContext) SVGHole(node *TemplateNode) {
	if c.aborted != nil || c.holes == nil || node == nil {
		return
	}
	if err := c.holes.SVGHole(node); err != nil {
		c.Abort(err)
	}
}

// WriteCSRFAttrs appends request-time CSRF attributes directly onto Buf.
func (c *DirectEmitContext) WriteCSRFAttrs() {
	if c.aborted != nil || c.holes == nil {
		return
	}
	c.holes.WriteCSRFAttrs()
}

// ResolveLocaleHref applies active locale routing rules to rawHref.
//
// Takes rawHref (string) which is the unlocalised link target.
// Takes langOverride (string) which overrides the request locale when hasLang is true.
// Takes hasLang (bool) which reports whether an explicit lang override was supplied.
//
// Returns string which is the resolved href, or rawHref when no resolver is attached.
func (c *DirectEmitContext) ResolveLocaleHref(rawHref, langOverride string, hasLang bool) string {
	if c.holes == nil {
		return rawHref
	}
	return c.holes.ResolveLocaleHref(rawHref, langOverride, hasLang)
}

// FailPartial records that a partial failed inside the body. The first error is kept; nil
// is ignored.
//
// Takes err (error) which is the partial's error.
func (c *DirectEmitContext) FailPartial(err error) {
	if c.failed == nil && err != nil {
		c.failed = err
	}
}

// Abort records that the body cannot be rendered. The first error is kept; nil is
// ignored.
//
// Takes err (error) which is the render error.
func (c *DirectEmitContext) Abort(err error) {
	if c.aborted == nil && err != nil {
		c.aborted = err
	}
}

// BodyExceedsLimit reports whether the body has grown past MaxBodyBytes, in which case
// generated loops stopped early and the body is incomplete.
//
// Returns bool which is true when MaxBodyBytes is set and Buf is longer than it.
func (c *DirectEmitContext) BodyExceedsLimit() bool {
	return c.MaxBodyBytes > 0 && len(c.Buf) > c.MaxBodyBytes
}

// Outcome reports how the body ended.
//
// Returns failed (error) which is the first FailPartial error, or nil.
// Returns aborted (error) which is the first Abort error, or nil.
func (c *DirectEmitContext) Outcome() (failed error, aborted error) {
	return c.failed, c.aborted
}

// Reset clears the emitted bytes, hole resolver reference, recorded errors, body size
// cap, comment stripping flag, and inline SVG deduplication cache so the context can be
// reused for a new render without retaining request state.
func (c *DirectEmitContext) Reset() {
	c.Buf = c.Buf[:0]
	c.Diagnostics = nil
	c.holes = nil
	c.failed = nil
	c.aborted = nil
	c.lastSVGAssetID0 = ""
	c.lastSVGAssetID1 = ""
	c.MaxBodyBytes = math.MaxInt
	c.StripHTMLComments = false
}

// ResetForRedirect clears output, diagnostics, errors and remembered SVG symbols for the
// next redirect hop.
//
// The comment setting and hole resolver are retained. A resolver implementing
// ResetForRedirect also clears its per-hop state.
func (c *DirectEmitContext) ResetForRedirect() {
	if c == nil {
		return
	}
	c.Buf = c.Buf[:0]
	c.Diagnostics = nil
	c.failed = nil
	c.aborted = nil
	c.lastSVGAssetID0 = ""
	c.lastSVGAssetID1 = ""
	if resetter, ok := c.holes.(interface{ ResetForRedirect() }); ok {
		resetter.ResetForRedirect()
	}
}

// registerSVGSymbolSlow registers an uncached symbol and remembers its nonempty asset ID.
//
// Takes symbol (SVGSymbolRef) which supplies the sprite markup.
//
//go:noinline
func (c *DirectEmitContext) registerSVGSymbolSlow(symbol SVGSymbolRef) {
	if c.aborted != nil || c.holes == nil {
		return
	}
	c.holes.RegisterSVGSymbol(symbol)
	if symbol.AssetID != "" {
		c.lastSVGAssetID1 = c.lastSVGAssetID0
		c.lastSVGAssetID0 = symbol.AssetID
	}
}
