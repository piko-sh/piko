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

package templater_adapters

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	lifetimePagePath = "pages/held.pk"
)

type lifetimeASTCache struct {
	*mockASTCache
}

func (lifetimeASTCache) Shutdown(context.Context) {}

type lifetimeProbe struct {
	releases int
}

func (p *lifetimeProbe) Release() { p.releases++ }

func lifetimeRunners(entry *PageEntry) map[string]templater_domain.ManifestRunnerPort {
	store := &templater_domain.MockManifestStoreView{
		GetPageEntryFunc: func(string) (templater_domain.PageEntryView, bool) { return entry, true },
	}
	return map[string]templater_domain.ManifestRunnerPort{
		"compiled":    NewCompiledManifestRunner(store, nil, "en"),
		"interpreted": NewInterpretedManifestRunner(nil, map[string]*PageEntry{lifetimePagePath: entry}, nil, "en"),
	}
}

func heldEntry(seen **templater_dto.RequestData, build func(*templater_dto.RequestData) (*ast_domain.TemplateAST, templater_dto.InternalMetadata)) *PageEntry {
	entry := &PageEntry{}
	entry.OriginalSourcePath = lifetimePagePath
	entry.SetASTFunc(func(r *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
		*seen = r
		tree, meta := build(r)
		return tree, meta, nil
	})
	return entry
}

func runBoth(t *testing.T, runner templater_domain.ManifestRunnerPort) map[string]func() (*ast_domain.TemplateAST, error) {
	t.Helper()
	pageDef := templater_dto.PageDefinition{OriginalPath: lifetimePagePath, NormalisedPath: "/held"}
	return map[string]func() (*ast_domain.TemplateAST, error){
		"RunPage": func() (*ast_domain.TemplateAST, error) {
			tree, _, _, err := runner.RunPage(t.Context(), pageDef, newRequestWithChiCtx(t, http.MethodGet, "/held"))
			return tree, err
		},
		"RunPartialWithProps": func() (*ast_domain.TemplateAST, error) {
			tree, _, _, err := runner.RunPartialWithProps(t.Context(), pageDef, newRequestWithChiCtx(t, http.MethodGet, "/held"), nil)
			return tree, err
		},
	}
}

func TestRunners_DirectBodyHoldsTheRequestDataUntilPutTree(t *testing.T) {
	var seen *templater_dto.RequestData
	entry := heldEntry(&seen, func(r *templater_dto.RequestData) (*ast_domain.TemplateAST, templater_dto.InternalMetadata) {
		return &ast_domain.TemplateAST{DirectBody: func(emitContext *ast_domain.DirectEmitContext) {
			emitContext.Buf = append(emitContext.Buf, r.Method()...)
		}}, templater_dto.InternalMetadata{}
	})

	for runnerName, runner := range lifetimeRunners(entry) {
		for entryName, run := range runBoth(t, runner) {
			tree, err := run()
			require.NoError(t, err, "%s %s", runnerName, entryName)
			require.NotNil(t, seen)

			assert.Equal(t, http.MethodGet, seen.Method(), "%s %s: the body can still read the request", runnerName, entryName)
			ast_domain.PutTree(tree)
			assert.Empty(t, seen.Method(), "%s %s: PutTree releases the request data", runnerName, entryName)
		}
	}
}

func TestRunners_TreeReleasesTheRequestDataAtOnce(t *testing.T) {
	var seen *templater_dto.RequestData
	entry := heldEntry(&seen, func(*templater_dto.RequestData) (*ast_domain.TemplateAST, templater_dto.InternalMetadata) {
		return &ast_domain.TemplateAST{}, templater_dto.InternalMetadata{}
	})

	for runnerName, runner := range lifetimeRunners(entry) {
		for entryName, run := range runBoth(t, runner) {
			_, err := run()
			require.NoError(t, err)
			assert.Empty(t, seen.Method(), "%s %s: a tree does not hold the request data", runnerName, entryName)
		}
	}
}

func TestRunners_DroppedDirectBodyReleasesTheRequestData(t *testing.T) {
	testCases := map[string]templater_dto.InternalMetadata{
		"render error":    {RenderError: errors.New("partial failed")},
		"server redirect": {ServerRedirect: "/held"},
	}
	pageDef := templater_dto.PageDefinition{OriginalPath: lifetimePagePath, NormalisedPath: "/held"}
	for caseName, meta := range testCases {
		var first *templater_dto.RequestData
		entry := &PageEntry{}
		entry.OriginalSourcePath = lifetimePagePath
		entry.SetASTFunc(func(r *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
			if first == nil {
				first = r
				return &ast_domain.TemplateAST{DirectBody: func(*ast_domain.DirectEmitContext) {}}, meta, nil
			}
			return &ast_domain.TemplateAST{}, templater_dto.InternalMetadata{}, nil
		})

		for runnerName, runner := range lifetimeRunners(entry) {
			first = nil
			tree, _, _, _ := runner.RunPage(t.Context(), pageDef, newRequestWithChiCtx(t, http.MethodGet, "/held"))
			ast_domain.PutTree(tree)

			require.NotNil(t, first)
			assert.Empty(t, first.Method(), "%s %s: the dropped template's request data is released", runnerName, caseName)
		}
	}
}

func TestCachingRunner_RefusesADirectBodyOnACacheMiss(t *testing.T) {
	entry := &PageEntry{}
	entry.OriginalSourcePath = "pages/cached.pk"
	entry.HasCachePolicy = true
	entry.SetCachePolicyFunc(func(*templater_dto.RequestData) templater_dto.CachePolicy {
		return templater_dto.CachePolicy{Enabled: true, MaxAgeSeconds: 60}
	})
	probe := &lifetimeProbe{}
	next := &mockManifestRunner{
		getPageEntryFunction: func(context.Context, string) (templater_domain.PageEntryView, error) { return entry, nil },
		runPageFunction: func(context.Context, templater_dto.PageDefinition, *http.Request) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, string, error) {
			tree := &ast_domain.TemplateAST{DirectBody: func(*ast_domain.DirectEmitContext) {}}
			require.NoError(t, tree.HoldUntilRelease(probe))
			return tree, templater_dto.InternalMetadata{}, "", nil
		},
	}
	cache := lifetimeASTCache{mockASTCache: newMockASTCache()}
	runner := NewCachingManifestRunner(next, cache)

	tree, _, _, err := runner.RunPage(t.Context(),
		templater_dto.PageDefinition{OriginalPath: "pages/cached.pk", NormalisedPath: "/cached"},
		newRequestWithChiCtx(t, http.MethodGet, "/cached"))

	require.ErrorIs(t, err, ast_domain.ErrDirectBodyNotSerialisable)
	assert.Nil(t, tree)
	assert.Equal(t, 1, probe.releases, "the refused template is released")
	assert.Empty(t, cache.store, "nothing is cached")
}

func TestRunners_DirectBodyThatCannotHoldTheRequestDataFailsTheRender(t *testing.T) {
	var seen *templater_dto.RequestData
	probes := make([]*lifetimeProbe, 0, 4)
	entry := heldEntry(&seen, func(*templater_dto.RequestData) (*ast_domain.TemplateAST, templater_dto.InternalMetadata) {
		tree := &ast_domain.TemplateAST{DirectBody: func(*ast_domain.DirectEmitContext) {}}
		probe := &lifetimeProbe{}
		probes = append(probes, probe)
		if err := tree.HoldUntilRelease(probe); err != nil {
			panic(err)
		}
		return tree, templater_dto.InternalMetadata{}
	})

	for runnerName, runner := range lifetimeRunners(entry) {
		for entryName, run := range runBoth(t, runner) {
			tree, err := run()
			require.ErrorIs(t, err, ast_domain.ErrRenderResourceAlreadyHeld, "%s %s", runnerName, entryName)
			assert.Nil(t, tree, "%s %s: the template is not rendered", runnerName, entryName)
			require.NotNil(t, seen)
			assert.Empty(t, seen.Method(), "%s %s: the request data is released", runnerName, entryName)
			assert.Equal(t, 1, probes[len(probes)-1].releases, "%s %s: the dropped template releases what it held", runnerName, entryName)
		}
	}
}
