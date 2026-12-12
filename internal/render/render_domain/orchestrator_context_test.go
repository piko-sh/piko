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
	"runtime"
	"strconv"
	"testing"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/render/render_dto"
)

func TestPutRenderContext_ClearsReferencesAndDropsOversizedFrozenBuffers(t *testing.T) {
	orchestrator := &RenderOrchestrator{}

	renderCtx := &renderContext{
		registry:                &MockRegistryPort{},
		pageID:                  "pages/home",
		linkHeaderSet:           map[linkHeaderKey]struct{}{{URL: "/a.css"}: {}},
		mergedAttrsCache:        map[svgCacheKey]string{{artefactID: "icon"}: "class=\"a\""},
		registeredDynamicAssets: map[string]*registry_dto.ArtefactMeta{},
		srcsetCache:             map[srcsetCacheKey]string{{artefactID: "img"}: "1x"},
		collectedCaptchaScripts: map[string]*captchaScriptInfo{"turnstile": {InitScriptArtefactID: "init"}},
		collectedLinkHeaders:    []render_dto.LinkHeader{{URL: "/a.css", Rel: "preload"}},
		requiredSvgSymbols:      []svgSymbolEntry{{id: "icon"}},
	}
	renderCtx.diagnostics.AddWarning("test", "warn", map[string]string{"k": "v"})
	renderCtx.diagnostics.AddError("test", assert.AnError, "err", map[string]string{"k": "v"})

	oversized := make([]byte, byteBufferMaxRetainedCapacity+1024)
	oversizedPtr := &oversized
	weakOversized := weak.Make(oversizedPtr)
	renderCtx.frozenBuffers = append(renderCtx.frozenBuffers, oversizedPtr)

	orchestrator.putRenderContext(renderCtx)

	assert.Nil(t, renderCtx.registry, "putRenderContext must nil registry reference")
	assert.Nil(t, renderCtx.csrfService, "putRenderContext must nil csrfService reference")
	assert.Empty(t, renderCtx.pageID)
	assert.Empty(t, renderCtx.linkHeaderSet)
	assert.Empty(t, renderCtx.mergedAttrsCache)
	assert.Empty(t, renderCtx.collectedCaptchaScripts)
	assert.Empty(t, renderCtx.collectedLinkHeaders)
	assert.Empty(t, renderCtx.requiredSvgSymbols)
	assert.Empty(t, renderCtx.diagnostics.Warnings)
	assert.Empty(t, renderCtx.diagnostics.Errors)

	backing := renderCtx.frozenBuffers[:cap(renderCtx.frozenBuffers)]
	assert.Nil(t, backing[0], "frozenBuffers backing array must not retain oversized buffer pointers")

	oversized = nil
	oversizedPtr = nil
	runtime.KeepAlive(renderCtx)

	collected := false
	for range 10 {
		runtime.GC()
		if weakOversized.Value() == nil {
			collected = true
			break
		}
	}
	require.True(t, collected, "oversized frozen buffer must be reclaimed by GC while renderCtx stays alive")
}

func TestRequestRenderCarrier_LazyMapsAndBoundedRetention(t *testing.T) {
	carrier := newRequestRenderCarrier()

	assert.Nil(t, carrier.renderCtx.linkHeaderSet, "fresh carrier must leave linkHeaderSet nil")
	assert.Nil(t, carrier.renderCtx.mergedAttrsCache, "fresh carrier must leave mergedAttrsCache nil")
	assert.Nil(t, carrier.renderCtx.registeredDynamicAssets, "fresh carrier must leave registeredDynamicAssets nil")
	assert.Nil(t, carrier.renderCtx.srcsetCache, "fresh carrier must leave srcsetCache nil")
	assert.Nil(t, carrier.renderCtx.collectedCaptchaScripts, "fresh carrier must leave collectedCaptchaScripts nil")
	assert.Nil(t, carrier.renderCtx.requiredSvgSymbols, "fresh carrier must leave requiredSvgSymbols nil")
	assert.Nil(t, carrier.renderCtx.svgSymbolSeen, "fresh carrier must leave svgSymbolSeen nil")
	assert.Nil(t, carrier.renderCtx.collectedLinkHeaders, "fresh carrier must leave collectedLinkHeaders nil")
	assert.Nil(t, carrier.renderCtx.frozenBuffers, "fresh carrier must leave frozenBuffers nil")
	assert.Same(t, carrier, carrier.renderCtx.carrier)

	carrier.renderCtx.mergedAttrsCache = make(map[svgCacheKey]string, renderContextMapMaxRetainedEntries+10)
	carrier.renderCtx.svgSymbolSeen = make(map[string]struct{}, renderContextMapMaxRetainedEntries+10)
	for index := range renderContextMapMaxRetainedEntries + 5 {
		carrier.renderCtx.mergedAttrsCache[svgCacheKey{artefactID: "icon", userAttrsHash: uint64(index)}] = "x"
		carrier.renderCtx.svgSymbolSeen["icon-"+strconv.Itoa(index)] = struct{}{}
	}
	carrier.renderCtx.srcsetCache = map[srcsetCacheKey]string{{artefactID: "small"}: "1x"}
	carrier.renderCtx.requiredSvgSymbols = make([]svgSymbolEntry, renderContextDiagSliceCap+2)
	carrier.bodyBuffer = make([]byte, 0, bodyBufferMaxRetainedCapacity+1024)
	carrier.shellBuffer = make([]byte, 0, shellBufferMaxRetainedCapacity+1024)

	carrier.inUseByRenderAST = true
	carrier.ReleaseBody()
	assert.False(t, carrier.released, "ReleaseBody must defer pool return while RenderAST owns the carrier")

	carrier.release()
	assert.True(t, carrier.released)
	assert.Nil(t, carrier.renderCtx.mergedAttrsCache, "oversized map must be dropped to nil on release")
	assert.Nil(t, carrier.renderCtx.svgSymbolSeen, "oversized svgSymbolSeen map must be dropped to nil on release")
	assert.NotNil(t, carrier.renderCtx.srcsetCache, "small map should be cleared and retained")
	assert.Empty(t, carrier.renderCtx.srcsetCache)
	assert.Nil(t, carrier.renderCtx.requiredSvgSymbols, "oversized slice must be dropped to nil on release")
	assert.Nil(t, carrier.bodyBuffer, "oversized bodyBuffer must be dropped to nil on release")
	assert.Nil(t, carrier.shellBuffer, "oversized shellBuffer must be dropped to nil on release")

	assert.NotNil(t, carrier.ensureBodyBuffer(), "ensureBodyBuffer must reallocate after drop")
	assert.NotNil(t, carrier.ensureShellBuffer(), "ensureShellBuffer must reallocate after drop")

	carrier.release()
}
