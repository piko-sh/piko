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

package bootstrap

import (
	"context"
	"errors"
	"testing"

	"testing/fstest"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

func TestResolveFaviconSrcPaths_EmptySrc(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Href: "/favicon.ico", Type: "image/x-icon"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "/favicon.ico", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_BasicSrc(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "assets/favicon.png"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "/_piko/assets/assets/favicon.png", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_ModuleAlias(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "@/assets/favicon.ico"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "/_piko/assets/mymodule/assets/favicon.ico", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_AbsoluteURL(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "https://cdn.example.com/icon.png"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "https://cdn.example.com/icon.png", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_HttpURL(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "http://example.com/icon.png"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "http://example.com/icon.png", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_DataURI(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "data:image/png;base64,iVBOR"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "data:image/png;base64,iVBOR", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_AbsolutePath(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "/already/absolute.ico"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "/already/absolute.ico", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_SrcTakesPrecedenceOverHref(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Href: "/old-href.ico", Src: "@/assets/favicon.ico"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Equal(t, "/_piko/assets/mymodule/assets/favicon.ico", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_SrcClearedAfterResolution(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "@/assets/favicon.ico"},
		{Rel: "apple-touch-icon", Src: "https://example.com/apple.png"},
		{Rel: "icon", Src: "/absolute.ico"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mod")

	for i := range favicons {
		assert.Empty(t, favicons[i].Src, "Src should be cleared for favicon index %d", i)
	}
}

func TestResolveFaviconSrcPaths_PathCleaning(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "@/static/../icons/./fav.png"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymod")

	assert.Equal(t, "/_piko/assets/mymod/icons/fav.png", favicons[0].Href)
}

func TestResolveFaviconSrcPaths_EmptyModuleName(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "@/assets/favicon.ico"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "")

	assert.Equal(t, "/_piko/assets/@/assets/favicon.ico", favicons[0].Href)
	assert.Empty(t, favicons[0].Src)
}

func TestResolveFaviconSrcPaths_MultipleFavicons(t *testing.T) {
	t.Parallel()
	favicons := []config.FaviconDefinition{
		{Rel: "icon", Src: "@/assets/favicon.ico", Type: "image/x-icon"},
		{Rel: "apple-touch-icon", Src: "@/assets/apple-touch-icon.png", Sizes: "180x180"},
		{Rel: "icon", Href: "/external.svg"},
	}

	resolveFaviconSrcPaths(context.Background(), favicons, "mymod")

	assert.Equal(t, "/_piko/assets/mymod/assets/favicon.ico", favicons[0].Href)
	assert.Equal(t, "image/x-icon", favicons[0].Type)
	assert.Equal(t, "/_piko/assets/mymod/assets/apple-touch-icon.png", favicons[1].Href)
	assert.Equal(t, "180x180", favicons[1].Sizes)
	assert.Equal(t, "/external.svg", favicons[2].Href, "Href-only favicon should be untouched")
}

func TestResolveFaviconSrcPaths_EmptySlice(t *testing.T) {
	t.Parallel()
	var favicons []config.FaviconDefinition

	resolveFaviconSrcPaths(context.Background(), favicons, "mymodule")

	assert.Empty(t, favicons)
}

func TestWithWebsiteConfig_SetsOverride(t *testing.T) {
	t.Parallel()
	c := NewContainer()

	websiteConfig := config.WebsiteConfig{
		Name:        "Test Site",
		Description: "A test site",
		Favicons: []config.FaviconDefinition{
			{Rel: "icon", Href: "/favicon.ico"},
		},
	}

	opt := WithWebsiteConfig(websiteConfig)
	opt(c)

	assert.NotNil(t, c.websiteConfigOverride)
	assert.Equal(t, "Test Site", c.websiteConfigOverride.Name)
	assert.Len(t, c.websiteConfigOverride.Favicons, 1)
}

func TestWithWebsiteConfig_DefaultIsNil(t *testing.T) {
	t.Parallel()
	c := NewContainer()

	assert.Nil(t, c.websiteConfigOverride)
}

func TestApplyCanonicalBaseURL(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		initialBase string
		seoOverride *config.SEOConfig
		wantBase    string
	}{
		{
			name:        "already set is left untouched",
			initialBase: "https://existing.example",
			seoOverride: &config.SEOConfig{Sitemap: config.SitemapConfig{Hostname: "https://sitemap.example"}},
			wantBase:    "https://existing.example",
		},
		{
			name:        "nil seo override leaves it empty",
			initialBase: "",
			seoOverride: nil,
			wantBase:    "",
		},
		{
			name:        "empty sitemap hostname leaves it empty",
			initialBase: "",
			seoOverride: &config.SEOConfig{},
			wantBase:    "",
		},
		{
			name:        "non-empty sitemap hostname is copied across",
			initialBase: "",
			seoOverride: &config.SEOConfig{Sitemap: config.SitemapConfig{Hostname: "https://sitemap.example"}},
			wantBase:    "https://sitemap.example",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			container := &Container{
				websiteConfig:     config.WebsiteConfig{CanonicalBaseURL: testCase.initialBase},
				seoConfigOverride: testCase.seoOverride,
			}
			applyCanonicalBaseURL(container)
			assert.Equal(t, testCase.wantBase, container.websiteConfig.CanonicalBaseURL)
		})
	}
}

func TestResolveFaviconSources_ModuleNamePrecedence(t *testing.T) {
	t.Parallel()

	const (
		workingDirModule = "example.com/unrelated"
		builtModule      = "example.com/site"
		explicitModule   = "example.com/explicit"
	)

	testCases := []struct {
		name     string
		wantHref string
		options  []Option
	}{
		{
			name: "embedded build ignores an unrelated go.mod above the working directory",
			options: []Option{
				WithEmbeddedPikoFolder(fstest.MapFS{}),
				WithEmbeddedModuleName(builtModule),
			},
			wantHref: "/_piko/assets/" + builtModule + "/lib/favicon.png",
		},
		{
			name: "explicit WithModuleName wins over the embedded build",
			options: []Option{
				WithEmbeddedPikoFolder(fstest.MapFS{}),
				WithEmbeddedModuleName(builtModule),
				WithModuleName(explicitModule),
			},
			wantHref: "/_piko/assets/" + explicitModule + "/lib/favicon.png",
		},
		{
			name: "explicit WithModuleName wins over the resolver",
			options: []Option{
				WithModuleName(explicitModule),
			},
			wantHref: "/_piko/assets/" + explicitModule + "/lib/favicon.png",
		},
		{
			name: "embedded module name is ignored outside embedded mode",
			options: []Option{
				WithEmbeddedModuleName(builtModule),
			},
			wantHref: "/_piko/assets/" + workingDirModule + "/lib/favicon.png",
		},
		{
			name: "embedded build without a recorded module name falls back to the resolver",
			options: []Option{
				WithEmbeddedPikoFolder(fstest.MapFS{}),
			},
			wantHref: "/_piko/assets/" + workingDirModule + "/lib/favicon.png",
		},
		{
			name: "WithoutEmbeddedRuntime clears the embedded module name",
			options: []Option{
				WithEmbeddedPikoFolder(fstest.MapFS{}),
				WithEmbeddedModuleName(builtModule),
				WithoutEmbeddedRuntime(),
			},
			wantHref: "/_piko/assets/" + workingDirModule + "/lib/favicon.png",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			resolver := &resolver_domain.MockResolver{
				GetModuleNameFunc: func() string { return workingDirModule },
			}
			container := NewContainer(append([]Option{WithResolver(resolver)}, testCase.options...)...)
			container.websiteConfig.Favicons = []config.FaviconDefinition{
				{Rel: "icon", Src: "@/lib/favicon.png"},
			}

			resolveFaviconSources(container)

			assert.Equal(t, testCase.wantHref, container.websiteConfig.Favicons[0].Href)
		})
	}
}

func TestRuntimeModuleName_ReportsAResolverFailure(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.resolverOnce.Do(func() { c.resolverErr = errors.New("no go.mod") })

	name, ok := runtimeModuleName(c)

	assert.False(t, ok)
	assert.Empty(t, name)
}

type stubModuleNameResolver struct {
	resolver_domain.ResolverPort
	moduleName string
}

func (r *stubModuleNameResolver) GetModuleName() string { return r.moduleName }

func TestResolveFaviconSources(t *testing.T) {
	testCases := []struct {
		setup        func(c *Container)
		name         string
		expectedHref string
		expectedSrc  string
		favicons     []config.FaviconDefinition
	}{
		{
			name: "no favicons",
		},
		{
			name:         "favicons without src are left alone",
			favicons:     []config.FaviconDefinition{{Href: "/favicon.ico"}},
			expectedHref: "/favicon.ico",
		},
		{
			name:     "resolver failure leaves src unresolved",
			favicons: []config.FaviconDefinition{{Src: "@/assets/icon.png"}},
			setup: func(c *Container) {
				c.resolverOnce.Do(func() {})
				c.resolverErr = errors.New("no module")
			},
			expectedSrc: "@/assets/icon.png",
		},
		{
			name:     "resolver module name is used",
			favicons: []config.FaviconDefinition{{Src: "@/assets/icon.png"}},
			setup: func(c *Container) {
				c.SetResolverOverride(&stubModuleNameResolver{moduleName: "example.com/site"})
			},
			expectedHref: "/_piko/assets/example.com/site/assets/icon.png",
		},
		{
			name:     "module name override is the fallback",
			favicons: []config.FaviconDefinition{{Src: "@/assets/icon.png"}},
			setup: func(c *Container) {
				c.SetResolverOverride(&stubModuleNameResolver{})
				c.moduleNameOverride = "example.com/fallback"
			},
			expectedHref: "/_piko/assets/example.com/fallback/assets/icon.png",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewContainer()
			c.websiteConfig.Favicons = tc.favicons
			if tc.setup != nil {
				tc.setup(c)
			}

			resolveFaviconSources(c)

			if len(tc.favicons) == 0 {
				assert.Empty(t, c.websiteConfig.Favicons)
				return
			}
			assert.Equal(t, tc.expectedHref, c.websiteConfig.Favicons[0].Href)
			assert.Equal(t, tc.expectedSrc, c.websiteConfig.Favicons[0].Src)
		})
	}
}
