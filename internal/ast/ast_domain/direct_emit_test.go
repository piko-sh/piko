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
	"runtime"
	"testing"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingResource struct {
	onRelease func()
	releases  int
}

func (r *countingResource) Release() {
	r.releases++
	if r.onRelease != nil {
		r.onRelease()
	}
}

type recordingHoleResolver struct {
	nodesErr error
	svgErr   error
	buf      *[]byte
	calls    []string
	symbols  []SVGSymbolRef
}

func (r *recordingHoleResolver) Nodes(nodes []*TemplateNode, _ []HTMLAttribute) error {
	r.calls = append(r.calls, "nodes")
	if r.nodesErr != nil {
		return r.nodesErr
	}
	for _, node := range nodes {
		*r.buf = append(*r.buf, node.TextContent...)
	}
	return nil
}

func (r *recordingHoleResolver) RegisterSVGSymbol(symbol SVGSymbolRef) {
	r.calls = append(r.calls, "register-svg-one")
	r.symbols = append(r.symbols, symbol)
}

func (r *recordingHoleResolver) RegisterSVGSymbols(symbols []SVGSymbolRef) {
	r.calls = append(r.calls, "register-svg")
	r.symbols = append(r.symbols, symbols...)
}

func (r *recordingHoleResolver) SVGHole(node *TemplateNode) error {
	r.calls = append(r.calls, "svg-hole:"+node.TagName)
	if r.svgErr != nil {
		return r.svgErr
	}
	*r.buf = append(*r.buf, "<svg></svg>"...)
	return nil
}

func (r *recordingHoleResolver) WriteCSRFAttrs() {
	r.calls = append(r.calls, "csrf")
	*r.buf = append(*r.buf, ` data-csrf="ok"`...)
}

func (r *recordingHoleResolver) ResolveLocaleHref(rawHref, langOverride string, hasLang bool) string {
	if hasLang {
		r.calls = append(r.calls, "href:"+rawHref+":lang="+langOverride)
		return "/" + langOverride + rawHref
	}
	r.calls = append(r.calls, "href:"+rawHref)
	return "/en" + rawHref
}

func directBodyAST() *TemplateAST {
	return &TemplateAST{DirectBody: func(*DirectEmitContext) {}}
}

func TestDirectEmitContext_WritesRawAndHolePartsInOrder(t *testing.T) {
	t.Parallel()

	resolver := &recordingHoleResolver{}
	ec := NewDirectEmitContext(nil, resolver, false)
	resolver.buf = &ec.Buf

	ec.Buf = append(ec.Buf, "a"...)
	ec.Buf = append(ec.Buf, "<p>"...)
	ec.Buf = append(ec.Buf, "b"...)
	ec.Buf = AppendHTMLEscaped(ec.Buf, "<&>")
	ec.Buf = AppendIntFast(ec.Buf, 42)
	ec.Buf = AppendUintFast(ec.Buf, 7)
	ec.Nodes([]*TemplateNode{{TextContent: "c"}}, nil)
	ec.WriteCSRFAttrs()
	ec.SVGHole(&TemplateNode{TagName: TagPikoSVG})
	ec.RegisterSVGSymbol(SVGSymbolRef{AssetID: "star", EscapedID: "star", SymbolMarkup: "<symbol id=\"star\"/>"})
	ec.RegisterSVGSymbols([]SVGSymbolRef{{AssetID: "home", EscapedID: "home", SymbolMarkup: "<symbol/>"}})
	assert.Equal(t, "/en/about", ec.ResolveLocaleHref("/about", "", false))
	assert.Equal(t, "/fr/about", ec.ResolveLocaleHref("/about", "fr", true))
	ec.Buf = append(ec.Buf, "</p>"...)

	assert.Equal(t, `a<p>b&lt;&amp;&gt;427c data-csrf="ok"<svg></svg></p>`, string(ec.Buf))
	assert.Equal(t, []string{"nodes", "csrf", "svg-hole:piko:svg", "register-svg-one", "register-svg", "href:/about", "href:/about:lang=fr"}, resolver.calls)
	require.Len(t, resolver.symbols, 2)
	assert.Equal(t, "star", resolver.symbols[0].AssetID)
	assert.Equal(t, "home", resolver.symbols[1].AssetID)
	failed, aborted := ec.Outcome()
	assert.NoError(t, failed)
	assert.NoError(t, aborted)
}

func TestDirectEmitContext_KeepsTheFirstFailureAndAbort(t *testing.T) {
	t.Parallel()

	first, second := errors.New("first"), errors.New("second")
	ec := NewDirectEmitContext(nil, nil, false)

	ec.FailPartial(nil)
	ec.FailPartial(first)
	ec.FailPartial(second)
	ec.Abort(nil)
	ec.Abort(second)
	ec.Abort(first)

	failed, aborted := ec.Outcome()
	assert.Same(t, first, failed)
	assert.Same(t, second, aborted)
}

func TestDirectEmitContext_NodesErrorAbortsAndStopsLaterIslands(t *testing.T) {
	t.Parallel()

	islandErr := errors.New("island failed")
	resolver := &recordingHoleResolver{nodesErr: islandErr}
	ec := NewDirectEmitContext(nil, resolver, false)
	resolver.buf = &ec.Buf

	ec.Nodes([]*TemplateNode{{TextContent: "x"}}, nil)
	ec.Nodes([]*TemplateNode{{TextContent: "y"}}, nil)

	_, aborted := ec.Outcome()
	require.ErrorIs(t, aborted, islandErr)
	assert.Equal(t, []string{"nodes"}, resolver.calls, "an aborted body renders no further islands")
}

func TestPutTree_ReleasesTheHeldResourceAfterTheArena(t *testing.T) {
	t.Parallel()

	arena := newUnpooledArena()
	tree := arena.GetTemplateAST()
	tree.SetArena(arena)
	tree.DirectBody = func(*DirectEmitContext) {}

	resource := &countingResource{}
	resource.onRelease = func() {
		assert.Nil(t, tree.arena, "the arena is released before the held resource")
	}
	require.NoError(t, tree.HoldUntilRelease(resource))

	assert.Zero(t, resource.releases, "holding does not release")
	PutTree(tree)
	assert.Equal(t, 1, resource.releases)

	PutTree(tree)
	assert.Equal(t, 1, resource.releases, "a second PutTree releases nothing")
}

func TestSetDirectBody_HandsTheBodyItsStateAndReleasesItBeforeTheHeldResource(t *testing.T) {
	t.Parallel()

	arena := newUnpooledArena()
	tree := arena.GetTemplateAST()
	tree.SetArena(arena)

	var order []string
	state := &countingResource{}
	state.onRelease = func() {
		assert.Nil(t, tree.arena, "the arena is released before the body state")
		order = append(order, "state")
	}
	held := &countingResource{}
	held.onRelease = func() { order = append(order, "held") }

	var seen *countingResource
	tree.SetDirectBody(func(*DirectEmitContext) { seen = state }, state.Release)
	require.NoError(t, tree.HoldUntilRelease(held))
	ec := NewDirectEmitContext(nil, nil, false)
	tree.WriteDirectBody(&ec)

	assert.Same(t, state, seen, "the body reads the state it was set with")
	PutTree(tree)
	assert.Equal(t, []string{"state", "held"}, order)
	assert.Nil(t, tree.DirectBody)
}

func TestHoldUntilRelease_RefusesASecondResource(t *testing.T) {
	t.Parallel()

	tree := directBodyAST()
	require.NoError(t, tree.HoldUntilRelease(&countingResource{}))
	assert.ErrorIs(t, tree.HoldUntilRelease(&countingResource{}), ErrRenderResourceAlreadyHeld)

	var nilTree *TemplateAST
	assert.ErrorIs(t, nilTree.HoldUntilRelease(&countingResource{}), ErrNilTemplateAST)
}

func TestReset_ReleasesTheHeldResource(t *testing.T) {
	t.Parallel()

	tree := directBodyAST()
	resource := &countingResource{}
	require.NoError(t, tree.HoldUntilRelease(resource))

	tree.Reset()

	assert.Equal(t, 1, resource.releases)
	assert.Nil(t, tree.DirectBody)
}

func TestDirectBody_RefusesCloning(t *testing.T) {
	t.Parallel()

	tree := directBodyAST()

	require.ErrorIs(t, tree.RequireTree(), ErrDirectBodyNotSerialisable)

	clone, err := tree.DeepCloneChecked()
	require.ErrorIs(t, err, ErrDirectBodyNotSerialisable)
	assert.Nil(t, clone)

	shallow, err := tree.Clone()
	require.ErrorIs(t, err, ErrDirectBodyNotSerialisable)
	assert.Nil(t, shallow)

	deep, err := tree.DeepClone()
	require.ErrorIs(t, err, ErrDirectBodyNotSerialisable)
	assert.Nil(t, deep)
}

func TestSetDirectBody_NilReceiverAndReleasesPreviousState(t *testing.T) {
	t.Parallel()

	var nilTree *TemplateAST
	assert.NotPanics(t, func() {
		nilTree.SetDirectBody(func(*DirectEmitContext) {}, func() {})
	})

	first := &countingResource{}
	second := &countingResource{}
	tree := &TemplateAST{}

	tree.SetDirectBody(func(*DirectEmitContext) {}, first.Release)
	assert.Equal(t, 0, first.releases)

	tree.SetDirectBody(func(*DirectEmitContext) {}, second.Release)
	assert.Equal(t, 1, first.releases, "replacing direct body releases the previous state")
	assert.Equal(t, 0, second.releases)

	PutTree(tree)
	assert.Equal(t, 1, first.releases, "previous state is not double-released on PutTree")
	assert.Equal(t, 1, second.releases)
}

func TestRequireTree_AcceptsTreesAndNil(t *testing.T) {
	t.Parallel()

	var nilTree *TemplateAST
	require.NoError(t, nilTree.RequireTree())
	require.NoError(t, (&TemplateAST{}).RequireTree())
}

func TestDirectEmitContext_RegisterSVGSymbolTwoSlotCacheAndReset(t *testing.T) {
	t.Parallel()

	resolver := &recordingHoleResolver{}
	ec := NewDirectEmitContext(make([]byte, 0, 64), resolver, false)

	starFill := SVGSymbolRef{AssetID: "star-fill.svg", EscapedID: "star-fill", SymbolMarkup: `<symbol id="star-fill"/>`}
	starEmpty := SVGSymbolRef{AssetID: "star.svg", EscapedID: "star", SymbolMarkup: `<symbol id="star"/>`}
	heart := SVGSymbolRef{AssetID: "heart.svg", EscapedID: "heart", SymbolMarkup: `<symbol id="heart"/>`}

	ec.RegisterSVGSymbol(starFill)
	ec.RegisterSVGSymbol(starFill)
	ec.RegisterSVGSymbol(starEmpty)
	ec.RegisterSVGSymbol(starFill)
	ec.RegisterSVGSymbol(starEmpty)
	require.Len(t, resolver.symbols, 2)
	assert.Equal(t, "star-fill.svg", resolver.symbols[0].AssetID)
	assert.Equal(t, "star.svg", resolver.symbols[1].AssetID)

	ec.RegisterSVGSymbol(heart)
	ec.RegisterSVGSymbol(starEmpty)
	require.Len(t, resolver.symbols, 3)
	assert.Equal(t, "heart.svg", resolver.symbols[2].AssetID)

	ec.RegisterSVGSymbol(starFill)
	require.Len(t, resolver.symbols, 4)

	ec.RegisterSVGSymbol(SVGSymbolRef{AssetID: "", EscapedID: "anon", SymbolMarkup: `<symbol/>`})
	ec.RegisterSVGSymbol(starFill)
	require.Len(t, resolver.symbols, 5)
	assert.Empty(t, resolver.symbols[4].AssetID)

	ec.Buf = append(ec.Buf, "<main/>"...)
	ec.StripHTMLComments = true
	ec.FailPartial(errors.New("partial"))
	ec.Abort(errors.New("abort"))
	ec.Reset()

	assert.Empty(t, ec.Buf)
	assert.Nil(t, ec.holes)
	assert.False(t, ec.StripHTMLComments)
	assert.Empty(t, ec.lastSVGAssetID0)
	assert.Empty(t, ec.lastSVGAssetID1)
	failed, aborted := ec.Outcome()
	assert.NoError(t, failed)
	assert.NoError(t, aborted)

	resolver.symbols = resolver.symbols[:0]
	ec.RegisterSVGSymbol(starFill)
	assert.Empty(t, resolver.symbols, "Reset must detach the previous hole resolver")

	ec = NewDirectEmitContext(ec.Buf, resolver, false)
	ec.RegisterSVGSymbol(starFill)
	ec.RegisterSVGSymbol(starEmpty)
	require.Len(t, resolver.symbols, 2, "a fresh request after Reset must register cached SVG symbols again")
	assert.Equal(t, "star-fill.svg", resolver.symbols[0].AssetID)
	assert.Equal(t, "star.svg", resolver.symbols[1].AssetID)
}

func TestWriteDirectBody_GuardsNilReceiverAndMissingBody(t *testing.T) {
	t.Parallel()

	t.Run("nil TemplateAST records ErrDirectBodyMissing", func(t *testing.T) {
		t.Parallel()

		var nilTree *TemplateAST
		ec := NewDirectEmitContext(nil, nil, false)
		nilTree.WriteDirectBody(&ec)

		failed, aborted := ec.Outcome()
		assert.NoError(t, failed)
		require.ErrorIs(t, aborted, ErrDirectBodyMissing)
	})

	t.Run("nil DirectBody records ErrDirectBodyMissing", func(t *testing.T) {
		t.Parallel()

		tree := &TemplateAST{}
		ec := NewDirectEmitContext(nil, nil, false)
		tree.WriteDirectBody(&ec)

		failed, aborted := ec.Outcome()
		assert.NoError(t, failed)
		require.ErrorIs(t, aborted, ErrDirectBodyMissing)
	})

	t.Run("nil DirectEmitContext does not panic", func(t *testing.T) {
		t.Parallel()

		var nilTree *TemplateAST
		assert.NotPanics(t, func() {
			nilTree.WriteDirectBody(nil)
			(&TemplateAST{}).WriteDirectBody(nil)
		})
	})
}

func TestDirectEmitContext_ResetReleasesHoleResolverForGC(t *testing.T) {
	t.Parallel()

	var weakResolver weak.Pointer[recordingHoleResolver]
	ec := DirectEmitContext{}
	func() {
		resolver := &recordingHoleResolver{}
		weakResolver = weak.Make(resolver)
		ec = NewDirectEmitContext(make([]byte, 0, 16), resolver, true)
		ec.Reset()
	}()

	for range 10 {
		runtime.GC()
		if weakResolver.Value() == nil {
			break
		}
	}
	assert.Nil(t, weakResolver.Value(), "DirectEmitContext.Reset must not retain its previous DirectHoleResolver")
}

func TestDirectEmitContext_RegisterSVGSymbolSkipsWhenAbortedOrNilHoles(t *testing.T) {
	t.Parallel()

	star := SVGSymbolRef{AssetID: "star.svg", EscapedID: "star", SymbolMarkup: `<symbol id="star"/>`}

	nilHoles := NewDirectEmitContext(nil, nil, false)
	nilHoles.RegisterSVGSymbol(star)
	assert.Empty(t, nilHoles.lastSVGAssetID0)

	resolver := &recordingHoleResolver{}
	aborted := NewDirectEmitContext(nil, resolver, false)
	aborted.Abort(errors.New("stop"))
	aborted.RegisterSVGSymbol(star)
	assert.Empty(t, resolver.symbols)
	assert.Empty(t, aborted.lastSVGAssetID0)
}

func TestDirectEmitContext_BodyExceedsLimit(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		body         string
		maxBodyBytes int
		want         bool
	}{
		{name: "a zero cap means no cap", body: "<p>hello</p>", maxBodyBytes: 0, want: false},
		{name: "a negative cap means no cap", body: "<p>hello</p>", maxBodyBytes: -1, want: false},
		{name: "a body at the cap is within it", body: "12345", maxBodyBytes: 5, want: false},
		{name: "a body past the cap exceeds it", body: "123456", maxBodyBytes: 5, want: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			emitContext := DirectEmitContext{Buf: []byte(testCase.body), MaxBodyBytes: testCase.maxBodyBytes}
			assert.Equal(t, testCase.want, emitContext.BodyExceedsLimit())
		})
	}
}
