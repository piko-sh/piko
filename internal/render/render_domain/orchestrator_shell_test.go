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

package render_domain

import (
	"bytes"
	"context"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/embedded"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/testutil/allocbudget"
)

var (
	updateShellGoldenFiles = flag.Bool("update", false, "update page shell golden files")
	coreRuntimeURLPattern  = regexp.MustCompile(`/_piko/dist/(?:[0-9a-f]{16}/)?ppframework\.core\.es\.js`)
)

type recordingFloat64Histogram struct {
	embedded.Float64Histogram
	enabled bool
	records int
}

func (h *recordingFloat64Histogram) Record(_ context.Context, _ float64, _ ...metric.RecordOption) {
	h.records++
}

func (h *recordingFloat64Histogram) Enabled(_ context.Context) bool {
	return h.enabled
}

type discardWholePageWriter struct {
	header http.Header
}

func (w *discardWholePageWriter) Header() http.Header       { return w.header }
func (*discardWholePageWriter) Write(p []byte) (int, error) { return len(p), nil }
func (*discardWholePageWriter) WriteHeader(int)             {}
func (*discardWholePageWriter) WriteWholePage(int, []byte, []byte, []byte) error {
	return nil
}

func assertShellGolden(t *testing.T, goldenName string, got []byte) {
	t.Helper()

	got = normaliseCoreRuntimeURL(got)
	goldenPath := filepath.Join("testdata", "shell", goldenName+".golden.html")
	if *updateShellGoldenFiles {
		require.NoError(t, os.MkdirAll(filepath.Dir(goldenPath), 0o750))
		require.NoError(t, os.WriteFile(goldenPath, got, 0o600))
		return
	}

	want, err := os.ReadFile(goldenPath)
	require.NoError(t, err, "reading golden file %s; run with -update to create it", goldenPath)
	assert.Equal(t, string(want), string(got), "shell output differs from golden file %s; run with -update if the change is intentional", goldenPath)
}

func normaliseCoreRuntimeURL(page []byte) []byte {
	return coreRuntimeURLPattern.ReplaceAll(page, []byte("/_piko/dist/{core-hash}/ppframework.core.es.js"))
}

func richShellMetadata() *templater_dto.InternalMetadata {
	return &templater_dto.InternalMetadata{
		Language:     "en-GB",
		Title:        "Shell Parity",
		Description:  "Full metadata test",
		Keywords:     "go,piko,html",
		RobotsRule:   `noindex, "quoted" & <special>`,
		CanonicalURL: "https://example.com/parity",
		AlternateLinks: []map[string]string{
			{"hreflang": "en", "href": "https://example.com/en/parity"},
			{"hreflang": "fr", "href": "https://example.com/fr/parity"},
		},
		MetaTags: []templater_dto.MetaTag{
			{Name: "author", Content: "PolitePixels"},
		},
		OGTags: []templater_dto.OGTag{
			{Property: "og:title", Content: "Shell Parity"},
		},
		TwitterCards: []templater_dto.MetaTag{
			{Name: "twitter:card", Content: "summary"},
		},
		StructuredData: []string{
			`{"@context":"https://schema.org","@type":"WebPage"}`,
			`{not-valid-json`,
		},
		JSScriptMetas: []templater_dto.JSScriptMeta{
			{URL: "/_piko/assets/pk-js/page.js", SRIHash: "sha384-pagesri", PartialName: ""},
			{URL: "/_piko/assets/pk-js/partial.js", SRIHash: "", PartialName: "hero"},
		},
	}
}

func richSiteConfig() *config.WebsiteConfig {
	return &config.WebsiteConfig{
		Fonts: []config.FontDefinition{
			{URL: "https://fonts.googleapis.com/css2?family=Inter", Instant: false},
			{URL: "/fonts/mono.css", Instant: true},
		},
		Favicons: []config.FaviconDefinition{
			{Rel: "icon", Href: "/favicon.svg", Type: "image/svg+xml"},
			{Rel: "apple-touch-icon", Href: "/apple.png", Sizes: "180x180"},
		},
	}
}

func TestShellPrebake_FullPageMatchesGolden(t *testing.T) {
	prevPreload := daemon_frontend.GetModulePreloadHTML()
	prevScript := daemon_frontend.GetModuleScriptHTML()
	prevConfig := daemon_frontend.GetModuleConfigHTML()
	prevDevWidget := daemon_frontend.GetDevWidgetHTML()
	prevSRI := daemon_frontend.IsSRIEnabled()
	t.Cleanup(func() {
		daemon_frontend.SetModuleHTML(prevPreload, prevScript, prevConfig)
		daemon_frontend.SetDevWidgetHTML(prevDevWidget)
		daemon_frontend.SetSRIEnabled(prevSRI)
		ClearHTMLLinksCache()
	})

	testCases := []struct {
		name               string
		goldenName         string
		cspToken           string
		preloadHTML        string
		scriptHTML         string
		modulePreload      string
		moduleScript       string
		moduleConfig       string
		devWidget          string
		sriEnabled         bool
		prodBuild          bool
		viewTransitionsOff bool
		withRichMeta       bool
		withSiteConfig     bool
		withCaptchaAndSVG  bool
	}{
		{
			name:       "minimal page without CSP or SRI",
			goldenName: "full_page_minimal",
		},
		{
			name:               "rich metadata with base64 CSP token, SRI, modules, dev widget, captcha, and SVG",
			goldenName:         "full_page_rich",
			cspToken:           "dGVzdC10b2tlbi0xMjM0NTY=",
			preloadHTML:        `<link rel="modulepreload" href="/_piko/assets/c.js">`,
			scriptHTML:         `<script type="module" src="/_piko/assets/c.js"></script>`,
			modulePreload:      `<link rel="modulepreload" href="/_piko/dist/ppframework.modals.es.js">`,
			moduleScript:       `<script type="module" src="/_piko/dist/ppframework.modals.es.js"></script>`,
			moduleConfig:       `<script id="pk-module-config" type="application/json">{"modals":{}}</script>`,
			devWidget:          `<piko-dev-widget></piko-dev-widget>`,
			sriEnabled:         true,
			prodBuild:          true,
			viewTransitionsOff: true,
			withRichMeta:       true,
			withSiteConfig:     true,
			withCaptchaAndSVG:  true,
		},
		{
			name:           "CSP token requiring HTML escaping",
			goldenName:     "full_page_escaped_csp_token",
			cspToken:       `tok"en<1>&'2'`,
			preloadHTML:    `<link rel="modulepreload" href="/_piko/assets/x.js">`,
			scriptHTML:     `<script type="module" src="/_piko/assets/x.js"></script>`,
			modulePreload:  `<link rel="modulepreload" href="/_piko/dist/mod.js">`,
			moduleScript:   `<script type="module" src="/_piko/dist/mod.js"></script>`,
			withRichMeta:   true,
			withSiteConfig: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ClearHTMLLinksCache()
			daemon_frontend.SetSRIEnabled(testCase.sriEnabled)
			if testCase.sriEnabled {
				daemon_frontend.SetSRIHash("built/ppframework.core.min.es.js", "sha384-coremin")
				daemon_frontend.SetSRIHash("pk-js/pk/actions.gen.js", "sha384-actions")
				daemon_frontend.SetSRIHash("theme.css", "sha384-theme")
			}
			daemon_frontend.SetModuleHTML(testCase.modulePreload, testCase.moduleScript, testCase.moduleConfig)
			daemon_frontend.SetDevWidgetHTML(testCase.devWidget)

			var orchestratorOptions []RenderOrchestratorOption
			if testCase.prodBuild {
				orchestratorOptions = append(orchestratorOptions, WithCoreRuntimeBuild(daemon_frontend.CoreRuntimeBuildProduction))
			}
			if testCase.viewTransitionsOff {
				orchestratorOptions = append(orchestratorOptions, WithoutViewTransitions())
			}
			ro := NewRenderOrchestrator(nil, nil, nil, newTestCSRFMock(), orchestratorOptions...)

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/parity", nil)
			if testCase.cspToken != "" {
				request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
					CSPToken: testCase.cspToken,
				}))
			}

			meta := &templater_dto.InternalMetadata{}
			if testCase.withRichMeta {
				meta = richShellMetadata()
			}
			var siteConfig *config.WebsiteConfig
			if testCase.withSiteConfig {
				siteConfig = richSiteConfig()
			}

			options := RenderASTOptions{
				Metadata:   meta,
				SiteConfig: siteConfig,
				PageID:     "pages/parity.pk",
				Styling:    ".hero{color:red}",
			}

			makeRenderCtx := func() *renderContext {
				renderCtx := ro.getRenderContext(t.Context(), options.PageID, httptest.NewRecorder(), request, siteConfig)
				if testCase.withCaptchaAndSVG {
					renderCtx.requiredSvgSymbols = append(renderCtx.requiredSvgSymbols, svgSymbolEntry{
						id:           "check-icon",
						staticSymbol: `<symbol id="check-icon"><path d="M0 0"/></symbol>`,
					})
					renderCtx.collectedCaptchaScripts = map[string]*captchaScriptInfo{
						"turnstile": {
							InitScriptArtefactID: "captcha/init-turnstile.js",
							SDKScriptURLs:        []string{"https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit&foo=1"},
						},
					}
				}
				return renderCtx
			}

			prebakeRenderCtx := makeRenderCtx()
			defer ro.putRenderContext(prebakeRenderCtx)
			prebake := ro.getShellPrebake()
			var cspAttrStack [cspTokenAttrStackSize]byte
			cspAttr := appendCSPTokenAttribute(cspAttrStack[:0], prebakeRenderCtx.cspToken())
			var got []byte
			got = ro.appendFullPageHeader(t.Context(), got, prebakeRenderCtx, options, pageShellAssets{prebake: prebake, preloadHTML: testCase.preloadHTML}, cspAttr)
			got = append(got, "<main>ok</main>"...)
			got = ro.appendFullPageFooter(t.Context(), got, prebakeRenderCtx, options, prebake, testCase.scriptHTML, cspAttr)

			assertShellGolden(t, testCase.goldenName, got)
		})
	}
}

func TestShellPrebake_FragmentMatchesGolden(t *testing.T) {
	t.Parallel()

	ro := NewRenderOrchestrator(nil, nil, nil, newTestCSRFMock(), WithoutViewTransitions())
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/frag", nil)
	request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
		CSPToken: "frag-token-123",
	}))

	options := RenderASTOptions{
		Metadata:   richShellMetadata(),
		PageID:     "pages/frag.pk",
		Styling:    ".frag{display:block}",
		IsFragment: true,
	}

	makeRenderCtx := func() *renderContext {
		renderCtx := ro.getRenderContext(t.Context(), options.PageID, httptest.NewRecorder(), request, nil)
		renderCtx.requiredSvgSymbols = append(renderCtx.requiredSvgSymbols, svgSymbolEntry{
			id:           "frag-icon",
			staticSymbol: `<symbol id="frag-icon"><path d="M1 1"/></symbol>`,
		})
		renderCtx.collectedCaptchaScripts = map[string]*captchaScriptInfo{
			"hcaptcha": {
				InitScriptArtefactID: "captcha/init-hcaptcha.js",
				SDKScriptURLs:        []string{"https://js.hcaptcha.com/1/api.js"},
			},
		}
		return renderCtx
	}

	scriptHTML := `<script type="module" src="/_piko/assets/c.js"></script>`

	prebakeRenderCtx := makeRenderCtx()
	defer ro.putRenderContext(prebakeRenderCtx)
	var cspAttrStack [cspTokenAttrStackSize]byte
	cspAttr := appendCSPTokenAttribute(cspAttrStack[:0], prebakeRenderCtx.cspToken())
	var got []byte
	got = ro.appendFragmentHeader(t.Context(), got, prebakeRenderCtx, options, "")
	got = append(got, "<section>hi</section>"...)
	got = ro.appendFragmentFooter(t.Context(), got, prebakeRenderCtx, options, scriptHTML, cspAttr)

	assertShellGolden(t, "fragment_rich", got)
}

func TestShellPrebake_InvalidatesWhenFrontendAssetsChange(t *testing.T) {
	prevPreload := daemon_frontend.GetModulePreloadHTML()
	prevScript := daemon_frontend.GetModuleScriptHTML()
	prevConfig := daemon_frontend.GetModuleConfigHTML()
	prevDevWidget := daemon_frontend.GetDevWidgetHTML()
	prevSRI := daemon_frontend.IsSRIEnabled()
	t.Cleanup(func() {
		daemon_frontend.SetModuleHTML(prevPreload, prevScript, prevConfig)
		daemon_frontend.SetDevWidgetHTML(prevDevWidget)
		daemon_frontend.SetSRIEnabled(prevSRI)
		ClearHTMLLinksCache()
	})

	daemon_frontend.SetSRIEnabled(false)
	daemon_frontend.SetModuleHTML("", "", "")
	daemon_frontend.SetDevWidgetHTML("")
	ro := NewRenderOrchestrator(nil, nil, nil, nil)

	first := ro.getShellPrebake()
	assert.Same(t, first, ro.getShellPrebake(), "unchanged generation must reuse cached shellPrebake pointer")
	assert.False(t, first.hasDevWidget)
	assert.NotContains(t, string(first.headThemeCSS), "integrity=")

	daemon_frontend.SetSRIEnabled(true)
	daemon_frontend.SetSRIHash("theme.css", "sha384-updatedtheme")
	daemon_frontend.SetDevWidgetHTML(`<piko-dev-widget></piko-dev-widget>`)

	second := ro.getShellPrebake()
	assert.NotSame(t, first, second, "generation change must rebuild shellPrebake")
	assert.True(t, second.hasDevWidget)
	assert.Contains(t, string(second.headThemeCSS), `integrity="sha384-updatedtheme"`)
	assert.Contains(t, string(second.footerClosing), `<piko-dev-widget></piko-dev-widget></body></html>`)

	siteConfig := &config.WebsiteConfig{
		Fonts: []config.FontDefinition{{URL: "/fonts/v1.css", Instant: true}},
	}
	fontsV1, _ := ro.getCachedHTMLLinks(siteConfig)
	assert.Contains(t, string(fontsV1), "/fonts/v1.css")

	siteConfig.Fonts = []config.FontDefinition{{URL: "/fonts/v2.css", Instant: true}}
	ClearHTMLLinksCache()
	fontsV2, _ := ro.getCachedHTMLLinks(siteConfig)
	assert.Contains(t, string(fontsV2), "/fonts/v2.css", "ClearHTMLLinksCache must invalidate fast site-links slot")
}

func TestRenderAST_CSRFMetaElisionSecurity(t *testing.T) {
	t.Parallel()

	for _, isFragment := range []bool{false, true} {
		mode := "full_page"
		if isFragment {
			mode = "fragment"
		}

		t.Run(mode+"/default_emits_csrf_meta_on_static_page", func(t *testing.T) {
			t.Parallel()

			csrfMock := newTestCSRFMock()
			ro := NewTestOrchestratorBuilder().WithCSRFService(csrfMock).Build()
			template := directTemplate(func(emitContext *ast_domain.DirectEmitContext) {
				emitContext.Buf = append(emitContext.Buf, "<main>Static page</main>"...)
			})

			var output bytes.Buffer
			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/static", nil)
			err := ro.RenderAST(t.Context(), &output, recorder, request, RenderASTOptions{
				Template:   template,
				Metadata:   &templater_dto.InternalMetadata{Title: "Static"},
				PageID:     "pages/static.pk",
				IsFragment: isFragment,
			})
			require.NoError(t, err)

			html := output.String()
			assert.Contains(t, html, `<meta name="csrf-token" content="test-action-token">`)
			assert.Contains(t, html, `<meta name="csrf-ephemeral" content="test-ephemeral-token">`)
			assert.Equal(t, int64(1), csrfMock.GenerateCSRFPairCallCount.Load(), "default rendering must generate CSRF tokens for SPA navigation safety")
		})
	}
}

func TestGenerateCSRFOnce_NilServiceZeroAllocs(t *testing.T) {
	renderCtx := newRenderContext()
	allocs := testing.AllocsPerRun(100, func() {
		generateCSRFOnce(renderCtx, "unused")
	})
	assert.Equal(t, float64(0), allocs, "nil CSRF service fast path must not allocate")
	assert.ErrorIs(t, renderCtx.csrfError, errCSRFDependenciesMissing)
}

func TestRenderAST_OTelDurationGuard(t *testing.T) {
	assert.False(t, renderASTDurationEnabled(t.Context()), "default noop OTel meter provider should report disabled")
	assert.True(t, nowIfEnabled(false).IsZero(), "nowIfEnabled(false) must avoid time.Now and return zero Time")
	assert.False(t, nowIfEnabled(true).IsZero(), "nowIfEnabled(true) must capture current time")

	originalHistogram := RenderASTDuration
	t.Cleanup(func() {
		RenderASTDuration = originalHistogram
	})

	ro := NewTestOrchestratorBuilder().Build()
	renderOnce := func() {
		template := directTemplate(func(emitContext *ast_domain.DirectEmitContext) {
			emitContext.Buf = append(emitContext.Buf, "<p>hi</p>"...)
		})
		var output bytes.Buffer
		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/otel", nil)
		require.NoError(t, ro.RenderAST(t.Context(), &output, recorder, request, RenderASTOptions{
			Template: template,
			Metadata: &templater_dto.InternalMetadata{Title: "OTel"},
			PageID:   "pages/otel.pk",
		}))
	}

	disabledHist := &recordingFloat64Histogram{enabled: false}
	RenderASTDuration = disabledHist
	renderOnce()
	assert.Zero(t, disabledHist.records, "disabled histogram must not record duration")

	enabledHist := &recordingFloat64Histogram{enabled: true}
	RenderASTDuration = enabledHist
	renderOnce()
	assert.Equal(t, 1, enabledHist.records, "enabled histogram must record duration")
}

func TestRenderBodyAndRenderAST_CoalescedCarrierAllocations(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()
	siteConfig := richSiteConfig()
	meta := &templater_dto.InternalMetadata{
		Title:       "Bench",
		Description: "Coalesced carrier allocation test",
	}
	writer := &discardWholePageWriter{header: make(http.Header)}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/bench", nil)
	request = request.WithContext(daemon_dto.WithPikoRequestCtx(request.Context(), &daemon_dto.PikoRequestCtx{
		CSPToken: "dGVzdC1jc3AtdG9rZW4=",
	}))

	directBodyCallback := func(emitContext *ast_domain.DirectEmitContext) {
		emitContext.Buf = append(emitContext.Buf, "<main><h1>Hello</h1><p>Body content</p></main>"...)
	}

	var template ast_domain.TemplateAST
	var cycleErr error
	renderCycle := func() {
		template.DirectBody = directBodyCallback
		body, err := ro.RenderBody(t.Context(), writer, request, RenderASTOptions{
			Template:   &template,
			Metadata:   meta,
			SiteConfig: siteConfig,
			PageID:     "pages/bench.pk",
		})
		if err != nil {
			cycleErr = err
			return
		}
		if err := ro.RenderAST(t.Context(), writer, writer, request, RenderASTOptions{
			Template:   &template,
			Metadata:   meta,
			SiteConfig: siteConfig,
			Body:       body,
			PageID:     "pages/bench.pk",
		}); err != nil {
			cycleErr = err
		}
	}

	renderCycle()
	require.NoError(t, cycleErr)

	allocbudget.SkipIfUnmeasurable(t)
	allocs := testing.AllocsPerRun(100, renderCycle)
	require.NoError(t, cycleErr)
	t.Logf("steady-state RenderBody + RenderAST allocs/run: %.2f", allocs)
	assert.Zero(t, allocs,
		"coalesced RenderBody + RenderAST with pre-baked shell and CSP token must allocate 0 objects in steady state (got %.1f)", allocs)
}

func TestShellHeadMetadataAndJSONLD_HTMLEscapingXSS(t *testing.T) {
	t.Parallel()

	xssPayload := `"><script>alert(1)</script><a href="`
	jsonLDPayload := `{"@context":"https://schema.org","name":"</script><script>alert(1)</script>&<!--"}`

	meta := &templater_dto.InternalMetadata{
		Language:     `en` + xssPayload,
		Title:        `Title` + xssPayload,
		Description:  `Desc` + xssPayload,
		Keywords:     `kw` + xssPayload,
		RobotsRule:   `noindex` + xssPayload,
		CanonicalURL: `https://evil.com` + xssPayload,
		AlternateLinks: []map[string]string{
			{"hreflang": `en` + xssPayload, "href": `https://evil.com/en` + xssPayload},
		},
		MetaTags: []templater_dto.MetaTag{
			{Name: `author` + xssPayload, Content: `val` + xssPayload},
		},
		OGTags: []templater_dto.OGTag{
			{Property: `og:title` + xssPayload, Content: `og` + xssPayload},
		},
		TwitterCards: []templater_dto.MetaTag{
			{Name: `twitter:card` + xssPayload, Content: `tc` + xssPayload},
		},
		StructuredData: []string{jsonLDPayload},
	}

	ro := NewRenderOrchestrator(nil, nil, nil, newTestCSRFMock())
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/xss", nil)
	options := RenderASTOptions{
		Metadata: meta,
		PageID:   `pages/xss` + xssPayload,
	}

	t.Run("full page escapes all metadata and JSON-LD", func(t *testing.T) {
		t.Parallel()

		prebakeRenderCtx := ro.getRenderContext(t.Context(), options.PageID, httptest.NewRecorder(), request, nil)
		defer ro.putRenderContext(prebakeRenderCtx)
		prebake := ro.getShellPrebake()
		var got []byte
		got = ro.appendFullPageHeader(t.Context(), got, prebakeRenderCtx, options, pageShellAssets{prebake: prebake}, nil)
		got = append(got, "<main>safe</main>"...)
		got = ro.appendFullPageFooter(t.Context(), got, prebakeRenderCtx, options, prebake, "", nil)

		assertShellGolden(t, "full_page_xss", got)
		html := string(got)
		assert.NotContains(t, html, `<script>alert(1)</script>`)
		assert.NotContains(t, html, `</script><script>`)
		assert.Contains(t, html, `\u003c/script\u003e\u003cscript\u003ealert(1)\u003c/script\u003e\u0026\u003c!--`)
		assert.Contains(t, html, `&quot;&gt;&lt;script&gt;alert(1)&lt;/script&gt;&lt;a href=&quot;`)
	})

	t.Run("fragment escapes all metadata and JSON-LD", func(t *testing.T) {
		t.Parallel()

		fragmentOptions := options
		fragmentOptions.IsFragment = true

		prebakeRenderCtx := ro.getRenderContext(t.Context(), fragmentOptions.PageID, httptest.NewRecorder(), request, nil)
		defer ro.putRenderContext(prebakeRenderCtx)
		var got []byte
		got = ro.appendFragmentHeader(t.Context(), got, prebakeRenderCtx, fragmentOptions, "")
		got = append(got, "<main>safe</main>"...)
		got = ro.appendFragmentFooter(t.Context(), got, prebakeRenderCtx, fragmentOptions, "", nil)

		assertShellGolden(t, "fragment_xss", got)
		html := string(got)
		assert.NotContains(t, html, `<script>alert(1)</script>`)
		assert.NotContains(t, html, `</script><script>`)
		assert.Contains(t, html, `\u003c/script\u003e\u003cscript\u003ealert(1)\u003c/script\u003e\u0026\u003c!--`)
	})
}

func TestClearHTMLLinksCache_ConcurrentSafe(t *testing.T) {
	t.Cleanup(ClearHTMLLinksCache)

	ro := NewRenderOrchestrator(nil, nil, nil, nil)
	siteConfig := richSiteConfig()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			ClearHTMLLinksCache()
		}
	}()
	for range 50 {
		fonts, favicons := ro.getCachedHTMLLinks(siteConfig)
		assert.NotEmpty(t, fonts)
		assert.NotEmpty(t, favicons)
	}
	<-done
}

func TestGetShellPrebake_GenerationNeverRegressesUnderConcurrency(t *testing.T) {
	prevDevWidget := daemon_frontend.GetDevWidgetHTML()
	t.Cleanup(func() { daemon_frontend.SetDevWidgetHTML(prevDevWidget) })

	ro := NewRenderOrchestrator(nil, nil, nil, nil)

	const workers = 8
	const iterations = 40
	var waitGroup sync.WaitGroup
	waitGroup.Go(func() {
		for index := range iterations {
			if index%2 == 0 {
				daemon_frontend.SetDevWidgetHTML("<piko-dev-widget></piko-dev-widget>")
			} else {
				daemon_frontend.SetDevWidgetHTML("")
			}
		}
	})
	for range workers {
		waitGroup.Go(func() {
			var lastGen uint64
			for range iterations {
				prebake := ro.getShellPrebake()
				require.NotNil(t, prebake)
				assert.GreaterOrEqual(t, prebake.generation, lastGen)
				lastGen = prebake.generation
			}
		})
	}
	waitGroup.Wait()

	finalGen := getFrontendAssetsGeneration(daemon_frontend.Default())
	finalPrebake := ro.getShellPrebake()
	assert.Equal(t, finalGen, finalPrebake.generation)
}

func TestAppendWidgetScriptMetas_EscapesTheURL(t *testing.T) {
	t.Parallel()

	output := string(appendWidgetScriptMetas(nil, []string{`https://example.com/api.js?render=explicit&x="1"`}))

	assert.Equal(t, `<meta name="pk-widget-script" content="https://example.com/api.js?render=explicit&amp;x=&quot;1&quot;">`, output)
}
