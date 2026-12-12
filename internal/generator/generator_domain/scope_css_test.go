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

package generator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/testutil/allocbudget"
)

func TestShortenCSSScopes(t *testing.T) {
	t.Parallel()

	header := &annotator_dto.VirtualComponent{
		HashedName:             "partials_shared_header_17ba45ca",
		CanonicalGoPackagePath: "example.com/site/dist/partials/partials_shared_header_17ba45ca",
	}
	hero := &annotator_dto.VirtualComponent{
		HashedName:             "partials_shared_hero_b77b6d7f",
		CanonicalGoPackagePath: "example.com/site/dist/partials/partials_shared_hero_b77b6d7f",
	}
	scopeTable := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{header, hero})
	headerShort := scopeTable.TokenFor(header.HashedName)
	heroShort := scopeTable.TokenFor(hero.HashedName)
	require.NotEmpty(t, headerShort)
	require.NotEmpty(t, heroShort)

	components := map[string]*annotator_dto.VirtualComponent{
		"partials_fallback_only_1234": {
			HashedName:   "partials_fallback_only_1234",
			ShortScopeID: "s9z8y",
		},
	}

	t.Run("rewrites unquoted and quoted partial selectors across rules and media queries", func(t *testing.T) {
		t.Parallel()

		input := `.site-header[partial~=partials_shared_header_17ba45ca]{display:flex}` +
			`@media(max-width:768px){.hero[partial~="partials_shared_hero_b77b6d7f"] .inner[partial~='partials_fallback_only_1234']{padding:0}}` +
			`[ partial ~= partials_shared_hero_b77b6d7f ] .deep{color:red}`
		want := `.site-header[partial~=` + headerShort + `]{display:flex}` +
			`@media(max-width:768px){.hero[partial~="` + heroShort + `"] .inner[partial~='s9z8y']{padding:0}}` +
			`[ partial ~= ` + heroShort + ` ] .deep{color:red}`

		assert.Equal(t, want, shortenCSSScopes(input, scopeTable, components))
	})

	t.Run("ignores content strings, comments, unknown tokens, and other attribute operators", func(t *testing.T) {
		t.Parallel()

		input := `/* [partial~=partials_shared_header_17ba45ca] */` +
			`.badge[partial~=partials_shared_header_17ba45ca]::after{content:"[partial~=partials_shared_header_17ba45ca]"}` +
			`.other[partial=partials_shared_header_17ba45ca]{color:blue}` +
			`.unknown[partial~=unmapped_scope_0000]{color:green}`
		want := `/* [partial~=partials_shared_header_17ba45ca] */` +
			`.badge[partial~=` + headerShort + `]::after{content:"[partial~=partials_shared_header_17ba45ca]"}` +
			`.other[partial=partials_shared_header_17ba45ca]{color:blue}` +
			`.unknown[partial~=unmapped_scope_0000]{color:green}`

		assert.Equal(t, want, shortenCSSScopes(input, scopeTable, components))
	})

	t.Run("returns original string untouched when disabled or nothing matches", func(t *testing.T) {
		t.Parallel()

		plain := `body{margin:0}.card[data-id="1"]{color:red}`
		assert.Equal(t, plain, shortenCSSScopes(plain, scopeTable, components))

		result := &annotator_dto.AnnotationResult{
			StyleBlock: `.site-header[partial~=partials_shared_header_17ba45ca]{display:flex}`,
			VirtualModule: &annotator_dto.VirtualModule{
				ScopeTable:       scopeTable,
				ComponentsByHash: components,
			},
		}
		assert.Equal(t, result.StyleBlock, resolveComponentStyleBlock(result, false))
		assert.Equal(t, `.site-header[partial~=`+headerShort+`]{display:flex}`, resolveComponentStyleBlock(result, true))
	})
}

func TestShortenCSSScopes_ZeroAllocsWhenUnchanged(t *testing.T) {
	header := &annotator_dto.VirtualComponent{
		HashedName:             "partials_shared_header_17ba45ca",
		CanonicalGoPackagePath: "example.com/site/dist/partials/partials_shared_header_17ba45ca",
	}
	scopeTable := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{header})
	input := `body{margin:0}.card[data-id="1"]{color:red}`

	allocbudget.SkipIfUnmeasurable(t)
	allocs := testing.AllocsPerRun(100, func() {
		_ = shortenCSSScopes(input, scopeTable, nil)
	})
	assert.Zero(t, allocs)
}

func TestManifestBuilder_UsesShortenedStyleBlockFromEmittedComponent(t *testing.T) {
	t.Parallel()

	pageComp := &annotator_dto.VirtualComponent{
		HashedName:             "pages_home_11111111",
		CanonicalGoPackagePath: "example.com/site/dist/pages/pages_home_11111111",
		IsPage:                 true,
		Source: &annotator_dto.ParsedComponent{
			SourcePath:    "/app/pages/index.pk",
			ComponentType: "page",
			Script:        &annotator_dto.ParsedScript{},
		},
	}
	scopeTable := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp})
	shortToken := scopeTable.TokenFor(pageComp.HashedName)
	require.NotEmpty(t, shortToken)

	annotationResult := &annotator_dto.AnnotationResult{
		StyleBlock: `.hero[partial~=pages_home_11111111]{color:purple}`,
		VirtualModule: &annotator_dto.VirtualModule{
			ScopeTable: scopeTable,
		},
	}

	emitted := &EmittedComponent{
		Result:     annotationResult,
		Component:  pageComp,
		styleBlock: resolveComponentStyleBlock(annotationResult, true),
	}

	builder := NewManifestBuilder(GeneratorPathsConfig{PagesSourceDir: "pages"}, "en", "/app", config.WebsiteConfig{Name: "Site"})
	manifest, err := builder.Build([]*EmittedComponent{emitted})
	require.NoError(t, err)

	entry, ok := manifest.Pages["pages/index.pk"]
	require.True(t, ok)
	assert.Equal(t, `.hero[partial~=`+shortToken+`]{color:purple}`, entry.StyleBlock)
	assert.Equal(t, `.hero[partial~=pages_home_11111111]{color:purple}`, annotationResult.StyleBlock,
		"canonical annotationResult.StyleBlock must not be mutated")
}
