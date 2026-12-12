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

package midend_test

import (
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	xhtml "golang.org/x/net/html"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/internal/testutil/htmlprobe"
)

const (
	escapingParityRootID        = "escaping-parity-root"
	escapingParityIconSource    = "@/lib/icons/fuzz.svg"
	escapingParityIconAssetID   = "example.com/app/lib/icons/fuzz.svg"
	escapingParityComponentName = "page_escaping_parity"
)

type targetEscapingSeed struct {
	attribute string
	text      string
	svgRoot   string
}

var (
	targetEscapingSeeds = []targetEscapingSeed{
		{attribute: "plain", text: "plain", svgRoot: "plain"},
		{attribute: `a" onmouseover="alert(1)`, text: "<script>alert(1)</script>", svgRoot: `a" onmouseover="alert(1)`},
		{attribute: "&quot;&amp;&lt;", text: "&lt;b&gt; &amp;", svgRoot: "&quot; onload=&quot;x"},
		{attribute: "Tom & Jerry's <dog>", text: "1 < 2 && 3 > 2", svgRoot: "x&y <z> 'q'"},
		{attribute: "\xff\xfe broken \xc3", text: "broken \xe2\x82", svgRoot: "caf\xc3"},
		{attribute: "", text: "", svgRoot: ""},
	}
)

func FuzzTargetEscapingParity_StaticAndSVGAttributes(f *testing.F) {
	for _, seed := range targetEscapingSeeds {
		f.Add(seed.attribute, seed.text, seed.svgRoot)
	}

	f.Fuzz(func(t *testing.T, attribute string, text string, svgRoot string) {
		assertTargetEscapingParity(t, targetEscapingSeed{attribute: attribute, text: text, svgRoot: svgRoot})
	})
}

func TestTargetEscapingParity_StaticAndSVGAttributes(t *testing.T) {
	t.Parallel()

	for _, seed := range targetEscapingSeeds {
		t.Run(strconv.Quote(seed.attribute), func(t *testing.T) {
			t.Parallel()
			assertTargetEscapingParity(t, seed)
		})
	}
}

func assertTargetEscapingParity(t *testing.T, seed targetEscapingSeed) {
	t.Helper()
	catalogue := escapingParityCatalogue(t, seed.svgRoot)
	if catalogue == nil {
		t.Skip("the asset parser rejects this SVG root value")
	}
	template := escapingParityTemplate(seed)
	component := &annotator_dto.VirtualComponent{HashedName: escapingParityComponentName, IsPage: true}
	deps := midend_domain.CompilerDependencies{
		StaticRenderer: midend_domain.DisabledStaticRenderer(),
		SVGCatalogue:   newSVGCatalogueMock(catalogue),
	}

	for _, lane := range oracleTargetParityLanes() {
		treePolicy := lane.basePolicy()
		treePolicy.VerifyAfterPasses = true
		htmlPolicy := treePolicy
		htmlPolicy.Targets = htmlPolicy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
		request := midend_dto.CompileRequest{
			Template:            template,
			MainComponent:       component,
			SVGCatalogue:        catalogue,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
		}

		treeRequest := request
		treeRequest.Policy = treePolicy
		treeResult, err := midend_domain.Compile(t.Context(), deps, treeRequest)
		require.NoError(t, err)
		htmlRequest := request
		htmlRequest.Policy = htmlPolicy
		htmlResult, err := midend_domain.Compile(t.Context(), deps, htmlRequest)
		require.NoError(t, err)
		require.NotNil(t, htmlResult.Stream)

		orchestrator := newOracleRenderOrchestrator(false, catalogue)
		treeRendered, err := renderFragmentWithOrchestrator(t.Context(), orchestrator, mustTemplateClone(t, treeResult.Tree.Template), oracleDefaultLocale, false)
		require.NoError(t, err)
		htmlRendered, err := renderStreamWithOrchestrator(t.Context(), orchestrator, htmlResult.Stream, streamEvalEnv{
			SVGCatalogue:  catalogue,
			CurrentLocale: oracleDefaultLocale,
		}, oracleDefaultLocale, false)
		require.NoError(t, err)

		require.Equal(t, treeRendered, htmlRendered, "%s: the html target must render the tree target's bytes", lane.name)
		assertEscapingParityMeaning(t, []byte(treeRendered), seed)
	}
}

func assertEscapingParityMeaning(t *testing.T, rendered []byte, seed targetEscapingSeed) {
	t.Helper()
	root := htmlprobe.ParseElementByID(t, rendered, escapingParityRootID)
	removeScopeAttributes(root, escapingParityComponentName)
	attribute := htmlprobe.BrowserAttributeValue(t, html.EscapeString(seed.attribute))
	text := htmlprobe.BrowserTextValue(t, html.EscapeString(seed.text))
	svgRoot := htmlprobe.BrowserAttributeValue(t, html.EscapeString(strings.ToValidUTF8(seed.svgRoot, "�")))

	htmlprobe.AssertElementAttributes(t, root, "static-attribute", map[string]string{"title": attribute, "data-value": attribute})
	htmlprobe.AssertElementText(t, root, "static-text", text)

	svg := htmlprobe.FindElementByID(root, "static-svg")
	require.NotNil(t, svg, "no #static-svg element")
	assert.ElementsMatch(t, []string{"id", "title", "xmlns", "viewBox", "aria-label", "data-root"}, htmlprobe.AttributeNames(svg))
	assert.Equal(t, attribute, htmlprobe.ReplaceInvalidUTF8(htmlprobe.AttributeValue(svg, "title")))
	assert.Equal(t, svgRoot, htmlprobe.ReplaceInvalidUTF8(htmlprobe.AttributeValue(svg, "aria-label")))
	assert.Equal(t, svgRoot, htmlprobe.ReplaceInvalidUTF8(htmlprobe.AttributeValue(svg, "data-root")))
	assert.Equal(t, []string{"div", "p", "svg", "use"}, htmlprobe.ElementNames(root), "the output must hold exactly the template's elements")
}

func removeScopeAttributes(node *xhtml.Node, componentName string) {
	if node.Type == xhtml.ElementNode {
		node.Attr = slices.DeleteFunc(node.Attr, func(attribute xhtml.Attribute) bool {
			return attribute.Key == "partial" && attribute.Val == componentName
		})
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		removeScopeAttributes(child, componentName)
	}
}

func escapingParityTemplate(seed targetEscapingSeed) *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			ast_domain.NewElementNode("main", []ast_domain.HTMLAttribute{{Name: "id", Value: escapingParityRootID}}, []*ast_domain.TemplateNode{
				ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
					{Name: "id", Value: "static-attribute"},
					{Name: "title", Value: seed.attribute},
					{Name: "data-value", Value: seed.attribute},
				}, nil),
				ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{{Name: "id", Value: "static-text"}}, []*ast_domain.TemplateNode{
					ast_domain.NewTextNode(seed.text),
				}),
				ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
					{Name: "src", Value: escapingParityIconSource},
					{Name: "id", Value: "static-svg"},
					{Name: "title", Value: seed.attribute},
				}, nil),
			}),
		},
	}
}

func escapingParityCatalogue(t *testing.T, svgRoot string) *midend_dto.SVGCatalogueSnapshot {
	t.Helper()
	escapedRoot := html.EscapeString(strings.ToValidUTF8(svgRoot, "�"))
	raw := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" aria-label="` + escapedRoot + `" data-root="` + escapedRoot + `"><path d="M0 0h24v24H0z"/></svg>`
	parsed, err := svgasset.Parse([]byte(raw))
	if err != nil {
		return nil
	}
	symbol := svgasset.BuildSymbolAndDefs(escapingParityIconAssetID, parsed)
	escapedID := symbol.EscapedArtefactID
	if escapedID == "" {
		escapedID = svgasset.FormatEscapedArtefactID(escapingParityIconAssetID)
	}

	catalogue := sampleSVGCatalogue()
	assets := maps.Clone(catalogue.Assets)
	assets[escapingParityIconSource] = midend_dto.SVGAssetEntry{
		AssetID:      escapingParityIconAssetID,
		EscapedID:    escapedID,
		Digest:       "sha256:fuzz",
		OpenTagAttrs: strings.TrimPrefix(svgasset.FormatMergedSVGAttributes(parsed.RootAttributes, nil), " "),
		SymbolMarkup: symbol.Symbol,
		DefsMarkup:   symbol.Defs,
		ViewBox:      parsed.ViewBox,
		Valid:        true,
	}
	catalogue.Assets = assets
	return catalogue
}
