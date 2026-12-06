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

package wasm_adapters

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestInMemoryPKJSEmitter_CompileAndStore_StripsTypeAnnotations(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "const greet = (name: string): string => `hello ${name}`;\n"

	artefactID, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/index", generator_dto.PageScriptTarget(), "example.com/site")
	require.NoError(t, err)
	assert.Equal(t, "pk-js/pages/index.js", artefactID)

	out := emitter.GetArtefacts()[artefactID]
	require.NotEmpty(t, out)
	assert.NotContains(t, out, ": string", "type annotations stripped by esbuild")
	assert.Contains(t, out, "greet")
}

func TestInMemoryPKJSEmitter_CompileAndStore_PartialUsesItsPartialName(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "export function increment() { return 1; }\n"

	artefactID, err := compileAndStoreInMemory(emitter, t.Context(), source, "partials/cart", generator_dto.PartialScriptTarget("cart"), "example.com/site")
	require.NoError(t, err)
	assert.Equal(t, "pk-js/partials/cart.js", artefactID)

	out := emitter.GetArtefacts()[artefactID]
	require.NotEmpty(t, out)
	assert.Contains(t, out, "_createPKContext", "partial sources must get the factory wrapper")
	assert.Contains(t, out, `document.querySelector("[partial_name='cart']")`)
}

func TestInMemoryPKJSEmitter_CompileAndStore_InvalidTargetIsRejected(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()

	_, err := compileAndStoreInMemory(emitter, t.Context(), "const x = 1;\n", "pages/index", generator_dto.ClientScriptTarget{}, "m")

	require.ErrorIs(t, err, generator_dto.ErrInvalidClientScriptTarget)
	assert.Empty(t, emitter.GetArtefacts())
}

func TestInMemoryPKJSEmitter_CompileAndStore_BareSourceWithNoFunctionsPassesThrough(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "console.log('boot');\n"

	artefactID, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/about", generator_dto.PageScriptTarget(), "example.com/site")
	require.NoError(t, err)

	out := emitter.GetArtefacts()[artefactID]
	require.NotEmpty(t, out)
	assert.NotContains(t, out, "_createPKContext", "bare source should not get factory wrapper")
	assert.Contains(t, out, "console.log")
}

func TestInMemoryPKJSEmitter_CompileAndStore_EmptySourceReturnsEmpty(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()

	artefactID, err := compileAndStoreInMemory(emitter, t.Context(), "", "pages/index", generator_dto.PageScriptTarget(), "example.com/site")
	require.NoError(t, err)
	assert.Empty(t, artefactID)
	assert.Empty(t, emitter.GetArtefacts())

	artefactID, err = compileAndStoreInMemory(emitter, t.Context(), "  \n\t  ", "pages/index", generator_dto.PageScriptTarget(), "example.com/site")
	require.NoError(t, err)
	assert.Empty(t, artefactID)
	assert.Empty(t, emitter.GetArtefacts())
}

func TestInMemoryPKJSEmitter_CompileAndStore_ParseErrorPropagates(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "const x: number = ;"

	artefactID, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/index", generator_dto.PageScriptTarget(), "example.com/site")
	require.Error(t, err)
	assert.Empty(t, artefactID)
	assert.Empty(t, emitter.GetArtefacts(), "no artefact stored on parse failure")
	assert.Contains(t, err.Error(), "pages/index", "error wraps the page path")
}

func TestInMemoryPKJSEmitter_CompileAndStore_StripsPkSuffix(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "const x = 1;\n"

	artefactID1, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/index.pk", generator_dto.PageScriptTarget(), "m")
	require.NoError(t, err)
	assert.Equal(t, "pk-js/pages/index.js", artefactID1)

	artefactID2, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/index", generator_dto.PageScriptTarget(), "m")
	require.NoError(t, err)
	assert.Equal(t, "pk-js/pages/index.js", artefactID2)
}

func TestInMemoryPKJSEmitter_CompileAndStore_RewritesAtAliasImports(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "import { helper } from '@/lib/utils';\nhelper();\n"

	artefactID, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/index", generator_dto.PageScriptTarget(), "example.com/site")
	require.NoError(t, err)

	out := emitter.GetArtefacts()[artefactID]
	require.NotEmpty(t, out)
	assert.True(t,
		strings.Contains(out, "/_piko/assets/example.com/site/lib/utils.js"),
		"expected @/ alias rewritten to served path; got: %s", out)
}

func TestInMemoryPKJSEmitter_CompileAndStore_RejectsTraversalPaths(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "const x = 1;\n"

	for _, badPath := range []string{
		"../etc/passwd",
		"../../etc/passwd.pk",
		"/etc/passwd",
		"./",
		"",
	} {
		_, err := compileAndStoreInMemory(emitter, t.Context(), source, badPath, generator_dto.PageScriptTarget(), "m")
		require.Error(t, err, "path %q must be rejected", badPath)
		assert.Empty(t, emitter.GetArtefacts(), "rejected path must not store anything")
	}
}

func TestInMemoryPKJSEmitter_Put_BypassesTranspile(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	rawJS := "class PPCounter extends PPElement {}\ncustomElements.define('pp-counter', PPCounter);\n"

	require.NoError(t, emitter.Put("pk-js/components/pp-counter.js", rawJS))

	got := emitter.GetArtefacts()["pk-js/components/pp-counter.js"]
	assert.Equal(t, rawJS, got, "Put stores content verbatim, no transform")
}

func TestInMemoryPKJSEmitter_Put_RejectsInvalidArtefactID(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()

	for _, bad := range []string{"", "/abs/path.js", "../escape.js", "./", "."} {
		err := emitter.Put(bad, "content")
		require.Error(t, err, "Put(%q) must error", bad)
		require.True(t, errors.Is(err, errPKJSPathInvalid), "wrong error class for %q: %v", bad, err)
	}
	assert.Empty(t, emitter.GetArtefacts())
}

func TestInMemoryPKJSEmitter_Put_EmptyContentIsNoOp(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	require.NoError(t, emitter.Put("pk-js/components/empty.js", ""))
	assert.Empty(t, emitter.GetArtefacts())
}

func TestInMemoryPKJSEmitter_GetArtefacts_ReturnsCopy(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	_, err := compileAndStoreInMemory(emitter, t.Context(), "const x = 1;", "pages/index", generator_dto.PageScriptTarget(), "m")
	require.NoError(t, err)

	artefacts := emitter.GetArtefacts()
	artefacts["injected"] = "injected"

	again := emitter.GetArtefacts()
	assert.Len(t, again, 1, "internal map must not reflect mutations to the returned copy")
}

func TestInMemoryPKJSEmitter_ConcurrentCompileAndStoreIsSafe(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "const x = 1;\n"

	const goroutines = 8
	const perGoroutine = 16

	var wg sync.WaitGroup
	for goroutineIndex := range goroutines {
		wg.Go(func() {
			for iteration := range perGoroutine {
				_, err := compileAndStoreInMemory(emitter, t.Context(), source,
					"pages/p"+stringFromInt(goroutineIndex)+"_"+stringFromInt(iteration),
					generator_dto.PageScriptTarget(), "m")
				require.NoError(t, err)
			}
		})
	}
	wg.Wait()

	assert.Len(t, emitter.GetArtefacts(), goroutines*perGoroutine)
}

func stringFromInt(value int) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	const decBase = 10
	var digits [20]byte
	pos := len(digits)
	for value > 0 {
		pos--
		digits[pos] = byte('0' + value%decBase)
		value /= decBase
	}
	if negative {
		pos--
		digits[pos] = '-'
	}
	return string(digits[pos:])
}

func TestInMemoryPKJSEmitter_CacheHitStoresTheSameScript(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	source := "export function go() { return 1; }\n"

	_, err := compileAndStoreInMemory(emitter, t.Context(), source, "pages/index", generator_dto.PageScriptTarget(), "m")
	require.NoError(t, err)
	compiled := emitter.Scripts()
	emitter.Reset()

	_, err = compileAndStoreInMemory(emitter, t.Context(), source, "pages/index", generator_dto.PageScriptTarget(), "m")
	require.NoError(t, err)

	assert.Equal(t, compiled, emitter.Scripts())
	assert.Equal(t, "pk-js/pages/index.js", emitter.Scripts()["pk-js/pages/index.js"].ID)
}

func compileAndStoreInMemory(
	emitter *InMemoryPKJSEmitter,
	ctx context.Context,
	source, pagePath string,
	target generator_dto.ClientScriptTarget,
	moduleName string,
) (string, error) {
	compiled, err := emitter.CompileJS(ctx, source, pagePath, target, moduleName)
	if err != nil || compiled.ID == "" {
		return "", err
	}
	if err := emitter.StoreScripts(ctx, 1, []generator_domain.CompiledScript{compiled}); err != nil {
		return "", err
	}
	return compiled.ID, nil
}

func TestInMemoryPKJSEmitter_CompileJSStoresNothing(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()

	compiled, err := emitter.CompileJS(t.Context(), "const x = 1;\n", "pages/index", generator_dto.PageScriptTarget(), "m")

	require.NoError(t, err)
	assert.Equal(t, "pk-js/pages/index.js", compiled.ID)
	assert.Empty(t, emitter.Scripts(), "only a successful generation stores its scripts")
}

func TestInMemoryPKJSEmitter_StoreScriptsKeepsTheNewestGenerationOfARun(t *testing.T) {
	t.Parallel()

	emitter := NewInMemoryPKJSEmitter()
	newer := generator_domain.CompiledScript{ID: "pk-js/pages/index.js", Code: []byte("newer")}
	older := generator_domain.CompiledScript{ID: "pk-js/pages/index.js", Code: []byte("older")}

	require.NoError(t, emitter.StoreScripts(t.Context(), 2, []generator_domain.CompiledScript{newer}))
	require.NoError(t, emitter.StoreScripts(t.Context(), 1, []generator_domain.CompiledScript{older}))
	assert.Equal(t, "newer", emitter.GetArtefacts()["pk-js/pages/index.js"])

	emitter.Reset()
	require.NoError(t, emitter.StoreScripts(t.Context(), 1, []generator_domain.CompiledScript{older}))
	assert.Equal(t, "older", emitter.GetArtefacts()["pk-js/pages/index.js"], "a new run numbers its generations afresh")
}

type pkJSArtefactIDSink struct {
	emitter generator_domain.PKJSEmitterPort
	name    string
}

func newPKJSArtefactIDSinks(t *testing.T) []pkJSArtefactIDSink {
	t.Helper()
	registry := &registry_domain.MockRegistryService{
		UpsertArtefactFunc: func(
			_ context.Context,
			artefactID, sourcePath string,
			_ io.Reader,
			_ string,
			_ []registry_dto.NamedProfile,
		) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{ID: artefactID, SourcePath: sourcePath}, nil
		},
	}
	registryEmitter, err := generator_adapters.NewPKJSEmitter(registry)
	require.NoError(t, err)
	return []pkJSArtefactIDSink{
		{name: "registry", emitter: registryEmitter},
		{name: "wasm", emitter: NewInMemoryPKJSEmitter()},
	}
}

func TestPKJSArtefactIDIsOneRuleAcrossSinks(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		pagePath string
		wantID   string
		wantErr  bool
	}{
		{name: "page with suffix", pagePath: "pages/checkout.pk", wantID: "pk-js/pages/checkout.js"},
		{name: "page without suffix", pagePath: "pages/checkout", wantID: "pk-js/pages/checkout.js"},
		{name: "partial", pagePath: "partials/cart", wantID: "pk-js/partials/cart.js"},
		{name: "actions module", pagePath: "pk/actions.gen", wantID: "pk-js/pk/actions.gen.js"},
		{name: "leading dot segment", pagePath: "./pages/checkout.pk", wantErr: true},
		{name: "inner dot segment", pagePath: "pages/./checkout.pk", wantErr: true},
		{name: "doubled separator", pagePath: "pages//checkout.pk", wantErr: true},
		{name: "folded parent segment", pagePath: "pages/x/../checkout.pk", wantErr: true},
		{name: "parent traversal", pagePath: "../outside.pk", wantErr: true},
		{name: "absolute path", pagePath: "/abs/page.pk", wantErr: true},
		{name: "empty path", pagePath: "", wantErr: true},
		{name: "suffix only", pagePath: ".pk", wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			for _, sink := range newPKJSArtefactIDSinks(t) {
				compiled, err := sink.emitter.CompileJS(t.Context(), "const x = 1;\n", testCase.pagePath, generator_dto.PageScriptTarget(), "example.com/site")
				artefactID := compiled.ID
				if testCase.wantErr {
					assert.Error(t, err, "%s sink must reject %q, returned ID %q", sink.name, testCase.pagePath, artefactID)
					continue
				}
				require.NoError(t, err, "%s sink", sink.name)
				assert.Equal(t, testCase.wantID, artefactID, "%s sink", sink.name)
			}
		})
	}
}
