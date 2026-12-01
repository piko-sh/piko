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

package generator_adapters_test

import (
	"bytes"
	"context"
	"io"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/registry/registry_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func newCapturingRegistryMock(shouldFail bool) (
	mock *registry_domain.MockRegistryService,
	lastArtefactID *string,
	lastSourcePath *string,
	lastContent *string,
	lastStorageBackend *string,
	lastDesiredProfiles *[]registry_dto.NamedProfile,
) {
	var (
		aID      string
		sPath    string
		content  string
		backend  string
		profiles []registry_dto.NamedProfile
	)
	lastArtefactID = &aID
	lastSourcePath = &sPath
	lastContent = &content
	lastStorageBackend = &backend
	lastDesiredProfiles = &profiles

	mock = &registry_domain.MockRegistryService{
		UpsertArtefactFunc: func(
			_ context.Context,
			artefactID, sourcePath string,
			sourceData io.Reader,
			storageBackendID string,
			desiredProfiles []registry_dto.NamedProfile,
		) (*registry_dto.ArtefactMeta, error) {
			aID = artefactID
			sPath = sourcePath
			backend = storageBackendID
			profiles = desiredProfiles
			if sourceData != nil {
				buffer := new(bytes.Buffer)
				_, _ = buffer.ReadFrom(sourceData)
				content = buffer.String()
			}
			if shouldFail {
				return nil, io.ErrUnexpectedEOF
			}
			return &registry_dto.ArtefactMeta{
				ID:         artefactID,
				SourcePath: sourcePath,
			}, nil
		},
	}
	return
}

func TestPKJSEmitter_CompileAndStore(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	testCases := []struct {
		target             generator_dto.ClientScriptTarget
		name               string
		source             string
		pagePath           string
		expectedArtefactID string
		expectedSourcePath string
		checkContains      []string
		checkExcludes      []string
		expectEmpty        bool
	}{
		{
			name:               "empty source returns empty artefact ID",
			source:             "",
			pagePath:           "pages/test",
			target:             generator_dto.PageScriptTarget(),
			expectedArtefactID: "",
			expectEmpty:        true,
		},
		{
			name:               "simple typescript is transpiled and stored",
			source:             `const x: number = 42;`,
			pagePath:           "pages/checkout",
			target:             generator_dto.PageScriptTarget(),
			expectedArtefactID: "pk-js/pages/checkout.js",
			expectedSourcePath: "pk/checkout.js",
			checkContains:      []string{"const x", "42"},
			checkExcludes:      []string{": number"},
		},
		{
			name:               "pk extension is stripped from artefact ID",
			source:             `const x = 1;`,
			pagePath:           "pages/cart.pk",
			target:             generator_dto.PageScriptTarget(),
			expectedArtefactID: "pk-js/pages/cart.js",
			expectedSourcePath: "pk/cart.js",
			checkContains:      []string{"const x", "1"},
		},
		{
			name:               "nested path is preserved in artefact ID",
			source:             `const y = "test";`,
			pagePath:           "pages/admin/dashboard",
			target:             generator_dto.PageScriptTarget(),
			expectedArtefactID: "pk-js/pages/admin/dashboard.js",
			expectedSourcePath: "pk/dashboard.js",
		},
		{
			name: "typescript with interface is transpiled",
			source: `
interface User { name: string; }
const user: User = { name: "Alice" };
`,
			pagePath:           "pages/users",
			target:             generator_dto.PageScriptTarget(),
			expectedArtefactID: "pk-js/pages/users.js",
			expectedSourcePath: "pk/users.js",
			checkContains:      []string{"const user", "Alice"},
			checkExcludes:      []string{"interface User", ": User"},
		},
		{
			name:               "actions.gen keeps a js mime via the source path",
			source:             `const a = 1;`,
			pagePath:           "pk/actions.gen",
			target:             generator_dto.ModuleScriptTarget(),
			expectedArtefactID: "pk-js/pk/actions.gen.js",
			expectedSourcePath: "pk/actions.gen.js",
			checkContains:      []string{"const a", "1"},
		},
	}
	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mock, lastArtefactID, lastSourcePath, lastContent, _, lastDesiredProfiles := newCapturingRegistryMock(false)
			emitter := newTestPKJSEmitter(t, mock)
			artefactID, err := compileAndStore(emitter, ctx, tt.source, tt.pagePath, tt.target, "")
			require.NoError(t, err, "unexpected error")
			assert.Equal(t, tt.expectedArtefactID, artefactID,
				"expected artefact ID %q, got %q", tt.expectedArtefactID, artefactID)
			if tt.expectEmpty {
				assert.Equal(t, int64(0), mock.UpsertArtefactCallCount.Load(),
					"expected no registry call for empty source")
				return
			}
			assert.Equal(t, int64(1), mock.UpsertArtefactCallCount.Load(),
				"expected 1 registry call, got %d", mock.UpsertArtefactCallCount.Load())
			assert.Equal(t, tt.expectedArtefactID, *lastArtefactID,
				"expected stored artefact ID %q, got %q", tt.expectedArtefactID, *lastArtefactID)
			assert.Equal(t, tt.expectedSourcePath, *lastSourcePath,
				"expected stored source path %q, got %q", tt.expectedSourcePath, *lastSourcePath)
			for _, s := range tt.checkContains {
				assert.Contains(t, *lastContent, s,
					"expected content to contain %q, got:\n%s", s, *lastContent)
			}
			for _, s := range tt.checkExcludes {
				assert.NotContains(t, *lastContent, s,
					"expected content NOT to contain %q, got:\n%s", s, *lastContent)
			}
			if *lastDesiredProfiles == nil {
				assert.Fail(t, "expected desired profiles to be set")
			} else {
				assert.True(t, hasProfileNamed(*lastDesiredProfiles, "minified"), "expected 'minified' profile")
				assert.True(t, hasProfileNamed(*lastDesiredProfiles, "gzip"), "expected 'gzip' profile")
				assert.True(t, hasProfileNamed(*lastDesiredProfiles, "br"), "expected 'br' profile")
			}
		})
	}
}
func TestPKJSEmitter_CompileAndStore_SyntaxError(t *testing.T) {
	t.Parallel()

	mock, _, _, _, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)
	ctx := context.Background()
	_, err := compileAndStore(emitter, ctx, "const x = {{{", "pages/broken", generator_dto.PageScriptTarget(), "")
	assert.Error(t, err, "expected error for syntax error, got nil")
	assert.Equal(t, int64(0), mock.UpsertArtefactCallCount.Load(),
		"registry should not be called on transpile error")
}
func TestPKJSEmitter_CompileAndStore_RegistryError(t *testing.T) {
	t.Parallel()

	mock, _, _, _, _, _ := newCapturingRegistryMock(true)
	emitter := newTestPKJSEmitter(t, mock)
	ctx := context.Background()
	_, err := compileAndStore(emitter, ctx, "const x = 1;", "pages/test", generator_dto.PageScriptTarget(), "")
	assert.Error(t, err, "expected error when registry fails, got nil")
}
func TestPKJSEmitter_NilRegistryIsAConstructionError(t *testing.T) {
	t.Parallel()

	emitter, err := generator_adapters.NewPKJSEmitter(nil)

	require.Error(t, err)
	assert.Nil(t, emitter)
}

func newTestPKJSEmitter(t *testing.T, registryService registry_domain.RegistryService) *generator_adapters.PKJSEmitter {
	t.Helper()
	emitter, err := generator_adapters.NewPKJSEmitter(registryService)
	require.NoError(t, err)
	return emitter
}
func TestPKJSEmitter_ProfilesPriorityNeed(t *testing.T) {
	t.Parallel()

	mock, _, _, _, _, lastDesiredProfiles := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)
	ctx := context.Background()
	_, err := compileAndStore(emitter, ctx, "const x = 1;", "pages/checkout", generator_dto.PageScriptTarget(), "")
	require.NoError(t, err, "unexpected error")
	minifiedProfile, ok := getProfileByName(*lastDesiredProfiles, "minified")
	require.True(t, ok, "expected 'minified' profile")
	assert.Equal(t, registry_dto.PriorityNeed, minifiedProfile.Priority,
		"expected minified profile to have PriorityNeed, got %v", minifiedProfile.Priority)
}

func TestPKJSEmitter_CompileAndStore_ModuleAliasRewriting(t *testing.T) {
	t.Parallel()

	mock, _, _, lastContent, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)
	ctx := context.Background()

	source := `import { greet } from '@/lib/greeting';
const el = document.querySelector('.output');
if (el) { el.textContent = greet("World"); }`

	_, err := compileAndStore(emitter, ctx, source, "pages/test", generator_dto.PageScriptTarget(), "github.com/org/repo")
	require.NoError(t, err, "unexpected error")

	assert.Contains(t, *lastContent, `"/_piko/assets/github.com/org/repo/lib/greeting.js"`,
		"expected @/ import to be rewritten to served asset path, got:\n%s", *lastContent)
	assert.NotContains(t, *lastContent, `@/lib/greeting`,
		"expected @/ alias to be removed from output, got:\n%s", *lastContent)
}

func TestPKJSEmitter_CompileAndStore_TSExtensionRewriting(t *testing.T) {
	t.Parallel()

	mock, _, _, lastContent, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)
	ctx := context.Background()

	source := `import { helper } from './utils.ts';
console.log(helper());`

	_, err := compileAndStore(emitter, ctx, source, "pages/test", generator_dto.PageScriptTarget(), "")
	require.NoError(t, err, "unexpected error")

	assert.Contains(t, *lastContent, `"./utils.js"`,
		"expected .ts import to be rewritten to .js, got:\n%s", *lastContent)
	assert.NotContains(t, *lastContent, `"./utils.ts"`,
		"expected .ts extension to be removed from output, got:\n%s", *lastContent)
}

func TestPKJSEmitter_CompileAndStore_ShapesScriptByTarget(t *testing.T) {
	t.Parallel()

	source := `export function increment() { pk.refs.count.textContent = "1"; }`
	testCases := []struct {
		target         generator_dto.ClientScriptTarget
		name           string
		pagePath       string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:           "page script gets a page context keyed by the page visit",
			target:         generator_dto.PageScriptTarget(),
			pagePath:       "pages/counter",
			wantContains:   []string{"_createPagePKContext(__scope__, __visit__)", "_currentPageVisit()"},
			wantNotContain: []string{"_createPKContext(", "partial_name='"},
		},
		{
			name:           "partial outside the default partials directory is scoped to its own root",
			target:         generator_dto.PartialScriptTarget("counter"),
			pagePath:       "components/counter",
			wantContains:   []string{"_createPKContext(__scope__)", `document.querySelector("[partial_name='counter']")`},
			wantNotContain: []string{"_createPagePKContext", "_currentPageVisit"},
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mock, _, _, lastContent, _, _ := newCapturingRegistryMock(false)
			emitter := newTestPKJSEmitter(t, mock)

			_, err := compileAndStore(emitter, t.Context(), source, tt.pagePath, tt.target, "")

			require.NoError(t, err)
			for _, want := range tt.wantContains {
				assert.Contains(t, *lastContent, want)
			}
			for _, notWant := range tt.wantNotContain {
				assert.NotContains(t, *lastContent, notWant)
			}
		})
	}
}

func TestPKJSEmitter_CompileAndStore_ModuleWithFunctionsIsNotWrapped(t *testing.T) {
	t.Parallel()

	source := `import { ActionBuilder, createActionBuilder, registerActionFunction } from '/_piko/dist/ppframework.core.es.js';

export function pingCall(): ActionBuilder<string> {
  return createActionBuilder<string>('ping.Call', {});
}

export const action = {
  ping: {
    Call: pingCall
  }
} as const;

registerActionFunction('ping.Call', pingCall);
`
	mock, _, _, lastContent, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)

	artefactID, err := compileAndStore(emitter, t.Context(), source, "pk/actions.gen", generator_dto.ModuleScriptTarget(), "")

	require.NoError(t, err)
	assert.Equal(t, "pk-js/pk/actions.gen.js", artefactID)
	assert.Contains(t, *lastContent, "export function pingCall()")
	assert.NotContains(t, *lastContent, "__instances__")
	assert.NotContains(t, *lastContent, "__createInstance__")
}

func TestPKJSEmitter_CompileAndStore_InvalidTarget(t *testing.T) {
	t.Parallel()

	mock, _, _, _, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)

	_, err := compileAndStore(emitter, t.Context(), "const x = 1;", "partials/card", generator_dto.PartialScriptTarget(""), "")

	require.ErrorIs(t, err, generator_dto.ErrInvalidClientScriptTarget)
	assert.Equal(t, int64(0), mock.UpsertArtefactCallCount.Load())
}

func hasProfileNamed(profiles []registry_dto.NamedProfile, name string) bool {
	for i := range profiles {
		if profiles[i].Name == name {
			return true
		}
	}
	return false
}

func getProfileByName(profiles []registry_dto.NamedProfile, name string) (registry_dto.DesiredProfile, bool) {
	for i := range profiles {
		if profiles[i].Name == name {
			return profiles[i].Profile, true
		}
	}
	return registry_dto.DesiredProfile{}, false
}

func compileAndStore(
	emitter *generator_adapters.PKJSEmitter,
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

func TestPKJSEmitter_CompileJSStoresNothing(t *testing.T) {
	t.Parallel()

	mock, _, _, _, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)

	compiled, err := emitter.CompileJS(t.Context(), "const x = 1;", "pages/test", generator_dto.PageScriptTarget(), "")

	require.NoError(t, err)
	assert.Equal(t, "pk-js/pages/test.js", compiled.ID)
	assert.Contains(t, string(compiled.Code), "const x")
	assert.Zero(t, mock.UpsertArtefactCallCount.Load(), "compiling never publishes; the commit stores the script")
}

func TestPKJSEmitter_StoreScriptsNeverLetsAnOlderGenerationOverwriteANewerOne(t *testing.T) {
	t.Parallel()

	mock, _, _, lastContent, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)
	newer := generator_domain.CompiledScript{ID: "pk-js/pages/a.js", Code: []byte("newer")}
	older := generator_domain.CompiledScript{ID: "pk-js/pages/a.js", Code: []byte("older")}

	require.NoError(t, emitter.StoreScripts(t.Context(), 5, []generator_domain.CompiledScript{newer}))
	require.NoError(t, emitter.StoreScripts(t.Context(), 4, []generator_domain.CompiledScript{older}))

	assert.Equal(t, "newer", *lastContent)
	assert.Equal(t, int64(1), mock.UpsertArtefactCallCount.Load())
	require.Error(t, emitter.StoreScripts(t.Context(), 0, []generator_domain.CompiledScript{newer}))
	assert.Equal(t, int64(1), mock.UpsertArtefactCallCount.Load(), "an unnumbered generation stores nothing")
}

func TestPKJSEmitter_AnUnchangedScriptIsNotUpsertedAgain(t *testing.T) {
	t.Parallel()

	mock, _, _, _, _, _ := newCapturingRegistryMock(false)
	emitter := newTestPKJSEmitter(t, mock)
	compile := func() generator_domain.CompiledScript {
		compiled, err := emitter.CompileJS(t.Context(), "const x = 1;", "pages/test", generator_dto.PageScriptTarget(), "")
		require.NoError(t, err)
		return compiled
	}

	require.NoError(t, emitter.StoreScripts(t.Context(), 1, []generator_domain.CompiledScript{compile()}))
	require.NoError(t, emitter.StoreScripts(t.Context(), 2, []generator_domain.CompiledScript{compile()}))

	assert.Equal(t, int64(1), mock.UpsertArtefactCallCount.Load(), "a later generation with the same script code stores nothing")
}

type countingRegistry struct {
	registry_domain.RegistryService
	upserts atomic.Int64
	lookups atomic.Int64
}

func (r *countingRegistry) UpsertArtefact(
	ctx context.Context,
	artefactID, sourcePath string,
	sourceData io.Reader,
	storageBackendID string,
	desiredProfiles []registry_dto.NamedProfile,
	opts ...registry_domain.UpsertOption,
) (*registry_dto.ArtefactMeta, error) {
	r.upserts.Add(1)
	return r.RegistryService.UpsertArtefact(ctx, artefactID, sourcePath, sourceData, storageBackendID, desiredProfiles, opts...)
}

func (r *countingRegistry) GetMultipleArtefacts(ctx context.Context, artefactIDs []string) ([]*registry_dto.ArtefactMeta, error) {
	r.lookups.Add(1)
	return r.RegistryService.GetMultipleArtefacts(ctx, artefactIDs)
}

func TestPKJSEmitter_AFreshProcessUpsertsOnlyScriptsTheRegistryDoesNotHold(t *testing.T) {
	t.Parallel()

	stored := []generator_domain.CompiledScript{
		{ID: "pk-js/pages/a.js", Code: []byte("const a = 1;")},
		{ID: "pk-js/pages/b.js", Code: []byte("const b = 1;")},
	}
	testCases := []struct {
		name        string
		scripts     []generator_domain.CompiledScript
		wantUpserts int64
	}{
		{
			name:        "unchanged scripts are not upserted",
			scripts:     stored,
			wantUpserts: 0,
		},
		{
			name:        "a changed script is upserted",
			scripts:     []generator_domain.CompiledScript{{ID: "pk-js/pages/a.js", Code: []byte("const a = 2;")}, stored[1]},
			wantUpserts: 1,
		},
		{
			name:        "a script the registry does not hold is upserted",
			scripts:     append(slices.Clone(stored), generator_domain.CompiledScript{ID: "pk-js/pages/c.js", Code: []byte("const c = 1;")}),
			wantUpserts: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			registry := registry_domain.NewRegistryService(
				registry_adapters.NewMockMetadataStore(),
				map[string]registry_domain.BlobStore{"local_disk_cache": registry_adapters.NewMockBlobStore()},
				nil,
				nil,
			)
			require.NoError(t, newTestPKJSEmitter(t, registry).StoreScripts(t.Context(), 1, stored))

			counting := &countingRegistry{RegistryService: registry}
			freshProcess := newTestPKJSEmitter(t, counting)
			require.NoError(t, freshProcess.StoreScripts(t.Context(), 2, tc.scripts))

			assert.Equal(t, tc.wantUpserts, counting.upserts.Load())
			assert.Equal(t, int64(1), counting.lookups.Load(), "the registry is read once for the whole commit")

			require.NoError(t, freshProcess.StoreScripts(t.Context(), 3, tc.scripts))
			assert.Equal(t, tc.wantUpserts, counting.upserts.Load(), "a later commit of the same code stores nothing")
			assert.Equal(t, int64(1), counting.lookups.Load(), "code this process stored or confirmed needs no lookup")
		})
	}
}
