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

package seo_domain

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/seo/seo_dto"
)

type mockStoragePort struct {
	storeSitemapErr error
	storeRobotsErr  error
	storedSitemap   []byte
	storedRobotsTxt []byte
	callCount       int
}

func (m *mockStoragePort) StoreSitemap(ctx context.Context, artefactID string, content []byte, desiredProfiles []registry_dto.NamedProfile) error {
	m.callCount++
	if m.storeSitemapErr != nil {
		return m.storeSitemapErr
	}
	m.storedSitemap = content
	return nil
}

func (m *mockStoragePort) StoreRobotsTxt(ctx context.Context, content []byte) error {
	m.callCount++
	if m.storeRobotsErr != nil {
		return m.storeRobotsErr
	}
	m.storedRobotsTxt = content
	return nil
}

type mockDynamicURLSource struct {
	err  error
	urls []seo_dto.SitemapURLInput
}

func (m *mockDynamicURLSource) FetchURLs(ctx context.Context, sourceURL string) ([]seo_dto.SitemapURLInput, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.urls, nil
}

func TestSEOService_GenerateArtefacts_Success(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
		},
		Robots: config.RobotsConfig{},
	}

	service, err := NewSEOService(seoConfig, "en", storage, dynamicSource)
	if err != nil {
		t.Fatalf("NewSEOService() returned unexpected error: %v", err)
	}

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{
			{
				HashedName:         "abc123",
				OriginalSourcePath: "/test/pages/home.pk",
				RoutePattern:       "/",
				IsPage:             true,
				IsPublic:           true,
				SEO:                seo_dto.PageSEOMetadata{},
			},
		},
	}

	err = service.GenerateArtefacts(context.Background(), view)
	if err != nil {
		t.Fatalf("GenerateArtefacts() returned unexpected error: %v", err)
	}

	if storage.callCount != 2 {
		t.Errorf("Expected 2 storage calls (sitemap + robots), got %d", storage.callCount)
	}

	if storage.storedSitemap == nil {
		t.Fatal("Expected sitemap to be stored")
	}
	sitemapContent := string(storage.storedSitemap)
	if len(sitemapContent) == 0 {
		t.Error("Expected non-empty sitemap content")
	}
	if !strings.Contains(sitemapContent, "<?xml") {
		t.Error("Expected sitemap to contain XML header")
	}
	if !strings.Contains(sitemapContent, "https://example.com/") {
		t.Error("Expected sitemap to contain homepage URL")
	}

	if storage.storedRobotsTxt == nil {
		t.Fatal("Expected robots.txt to be stored")
	}
	if len(storage.storedRobotsTxt) == 0 {
		t.Error("Expected non-empty robots.txt content")
	}
	robotsContent := string(storage.storedRobotsTxt)
	if !strings.Contains(robotsContent, "Sitemap: https://example.com/sitemap.xml") {
		t.Error("Expected robots.txt to contain sitemap reference")
	}
}

func TestSEOService_NewSEOService_ValidationErrors(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{}

	tests := []struct {
		name      string
		expectErr string
		seoConfig config.SEOConfig
	}{
		{
			name:      "SEO disabled",
			seoConfig: config.SEOConfig{},
			expectErr: "SEO service is disabled",
		},
		{
			name: "Missing hostname",
			seoConfig: config.SEOConfig{
				Enabled: true,
				Sitemap: config.SitemapConfig{},
			},
			expectErr: "sitemap hostname is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewSEOService(tt.seoConfig, "en", storage, dynamicSource)
			if err == nil {
				t.Fatal("Expected NewSEOService() to return error")
			}
			if !strings.Contains(err.Error(), tt.expectErr) {
				t.Errorf("Expected error containing %q, got: %v", tt.expectErr, err)
			}
		})
	}
}

func TestSEOService_GenerateArtefacts_StorageSitemapError(t *testing.T) {
	storage := &mockStoragePort{
		storeSitemapErr: errors.New("storage failed"),
	}
	dynamicSource := &mockDynamicURLSource{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
		},
	}

	service, _ := NewSEOService(seoConfig, "en", storage, dynamicSource)

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{
			{
				HashedName:   "abc123",
				RoutePattern: "/",
				IsPage:       true,
				IsPublic:     true,
			},
		},
	}

	err := service.GenerateArtefacts(context.Background(), view)
	if err == nil {
		t.Fatal("Expected GenerateArtefacts() to return error when sitemap storage fails")
	}

	if !strings.Contains(err.Error(), "storing sitemap") {
		t.Errorf("Expected error to mention sitemap storage, got: %v", err)
	}

	if storage.callCount != 2 {
		t.Errorf("Expected 2 storage calls (failed sitemap, then robots.txt), got %d", storage.callCount)
	}

	if storage.storedRobotsTxt == nil {
		t.Error("Expected robots.txt to be stored even though the sitemap failed")
	}
}

func TestSEOService_GenerateArtefacts_StorageRobotsError(t *testing.T) {
	storage := &mockStoragePort{
		storeRobotsErr: errors.New("robots storage failed"),
	}
	dynamicSource := &mockDynamicURLSource{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
		},
	}

	service, _ := NewSEOService(seoConfig, "en", storage, dynamicSource)

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{
			{
				HashedName:   "abc123",
				RoutePattern: "/",
				IsPage:       true,
				IsPublic:     true,
			},
		},
	}

	err := service.GenerateArtefacts(context.Background(), view)
	if err == nil {
		t.Fatal("Expected GenerateArtefacts() to return error when robots storage fails")
	}

	if !strings.Contains(err.Error(), "storing robots.txt") {
		t.Errorf("Expected error to mention robots.txt storage, got: %v", err)
	}

	if storage.callCount != 2 {
		t.Errorf("Expected 2 storage calls, got %d", storage.callCount)
	}
}

func TestSEOService_GenerateArtefacts_EmptyResult(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
		},
	}

	service, _ := NewSEOService(seoConfig, "en", storage, dynamicSource)

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{},
	}

	err := service.GenerateArtefacts(context.Background(), view)
	if err != nil {
		t.Fatalf("GenerateArtefacts() should handle empty results gracefully, got error: %v", err)
	}

	if storage.callCount != 2 {
		t.Errorf("Expected 2 storage calls even for empty result, got %d", storage.callCount)
	}
}

func TestSEOService_GenerateArtefacts_NilView(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
		},
	}

	service, _ := NewSEOService(seoConfig, "en", storage, dynamicSource)

	err := service.GenerateArtefacts(context.Background(), nil)
	if err != nil {
		t.Fatalf("GenerateArtefacts() should handle nil view gracefully, got error: %v", err)
	}

	if storage.callCount != 2 {
		t.Errorf("Expected 2 storage calls even for nil view, got %d", storage.callCount)
	}
}

func TestSEOService_Integration_WithExclusions(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname:       "https://example.com",
			DiscoverImages: new(true),
			Exclude:        []string{"/admin/*"},
		},
		Robots: config.RobotsConfig{
			BlockAiBots:     true,
			BlockNonSeoBots: false,
		},
	}

	service, _ := NewSEOService(seoConfig, "en", storage, dynamicSource)

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{
			{
				HashedName:         "hash1",
				OriginalSourcePath: "/path/to/home.pk",
				RoutePattern:       "/",
				IsPage:             true,
				IsPublic:           true,
			},
			{
				HashedName:         "hash2",
				OriginalSourcePath: "/path/to/admin.pk",
				RoutePattern:       "/admin/dashboard",
				IsPage:             true,
				IsPublic:           true,
			},
		},
	}

	err := service.GenerateArtefacts(context.Background(), view)
	if err != nil {
		t.Fatalf("Integration test failed: %v", err)
	}

	if len(storage.storedSitemap) == 0 {
		t.Error("Expected sitemap to be generated")
	}
	if len(storage.storedRobotsTxt) == 0 {
		t.Error("Expected robots.txt to be generated")
	}

	sitemapContent := string(storage.storedSitemap)
	if strings.Contains(sitemapContent, "/admin/dashboard") {
		t.Error("Expected /admin/dashboard to be excluded from sitemap")
	}
	if !strings.Contains(sitemapContent, "https://example.com/") {
		t.Error("Expected homepage to be in sitemap")
	}

	robotsContent := string(storage.storedRobotsTxt)
	if !strings.Contains(robotsContent, "GPTBot") {
		t.Error("Expected GPTBot to be blocked in robots.txt")
	}
}

func TestSEOService_GenerateArtefacts_WithVideoNamespace(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{
		urls: []seo_dto.SitemapURLInput{
			{
				Location: "/videos/intro",
				Priority: 0.9,
				Videos: []seo_dto.VideoInputEntry{
					{
						ThumbnailLocation: "https://example.com/thumb.jpg",
						Title:             "Test Video",
						Description:       "A test video",
					},
				},
			},
		},
	}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
			Sources:  []string{"https://api.example.com/videos"},
		},
	}

	service, err := NewSEOService(seoConfig, "en", storage, dynamicSource)
	if err != nil {
		t.Fatalf("NewSEOService() returned unexpected error: %v", err)
	}

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{},
	}

	err = service.GenerateArtefacts(context.Background(), view)
	if err != nil {
		t.Fatalf("GenerateArtefacts() returned unexpected error: %v", err)
	}

	sitemapContent := string(storage.storedSitemap)
	if !strings.Contains(sitemapContent, "xmlns:video=") {
		t.Error("Expected sitemap XML to contain xmlns:video namespace")
	}
	if !strings.Contains(sitemapContent, "<video:title>Test Video</video:title>") {
		t.Error("Expected sitemap XML to contain video title element")
	}
	if !strings.Contains(sitemapContent, "<video:thumbnail_loc>") {
		t.Error("Expected sitemap XML to contain video thumbnail element")
	}
}

func TestSEOService_GenerateArtefacts_WithNewsNamespace(t *testing.T) {
	storage := &mockStoragePort{}
	dynamicSource := &mockDynamicURLSource{
		urls: []seo_dto.SitemapURLInput{
			{
				Location: "/news/story",
				Priority: 1.0,
				News: &seo_dto.NewsInputEntry{
					PublicationName:     "The Example Times",
					PublicationLanguage: "en",
					PublicationDate:     "2026-01-20",
					Title:               "Breaking News Story",
				},
			},
		},
	}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{
			Hostname: "https://example.com",
			Sources:  []string{"https://api.example.com/news"},
		},
	}

	service, err := NewSEOService(seoConfig, "en", storage, dynamicSource)
	if err != nil {
		t.Fatalf("NewSEOService() returned unexpected error: %v", err)
	}

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{},
	}

	err = service.GenerateArtefacts(context.Background(), view)
	if err != nil {
		t.Fatalf("GenerateArtefacts() returned unexpected error: %v", err)
	}

	sitemapContent := string(storage.storedSitemap)
	if !strings.Contains(sitemapContent, "xmlns:news=") {
		t.Error("Expected sitemap XML to contain xmlns:news namespace")
	}
	if !strings.Contains(sitemapContent, "<news:title>Breaking News Story</news:title>") {
		t.Error("Expected sitemap XML to contain news title element")
	}
	if !strings.Contains(sitemapContent, "<news:name>The Example Times</news:name>") {
		t.Error("Expected sitemap XML to contain publication name element")
	}
}

func generateAndStoreRobots(t *testing.T, seoConfig config.SEOConfig, opts ...SEOServiceOption) string {
	t.Helper()

	storage := &mockStoragePort{}
	service, err := NewSEOService(seoConfig, "en", storage, &mockDynamicURLSource{}, opts...)
	require.NoError(t, err)

	require.NoError(t, service.GenerateArtefacts(context.Background(), &seo_dto.ProjectView{}))
	require.NotNil(t, storage.storedRobotsTxt)
	return string(storage.storedRobotsTxt)
}

func TestSEOService_GenerateArtefacts_DefaultModeIsPermissive(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
	}

	content := generateAndStoreRobots(t, seoConfig)
	assert.Contains(t, content, "Allow: /", "default build must be permissive")
	assert.NotContains(t, content, "Disallow: /", "default build must not block all crawlers")
}

func TestSEOService_GenerateArtefacts_NonProductionBlocksAllCrawlers(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
	}

	content := generateAndStoreRobots(t, seoConfig, WithProductionMode(false))
	assert.Contains(t, content, "Disallow: /", "non-production build must block all crawlers")
	assert.NotContains(t, content, "Allow: /", "non-production build must not emit a permissive base rule")
}

func TestSEOService_GenerateArtefacts_NonProductionAlwaysBlocks(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
		Robots:  config.RobotsConfig{PreviewDeployment: true},
	}

	content := generateAndStoreRobots(t, seoConfig, WithProductionMode(false))
	assert.Contains(t, content, "Disallow: /", "a development build blocks all crawlers")
	assert.NotContains(t, content, "Allow: /", "a development build must not emit a permissive base rule")
}

func TestSEOService_GenerateArtefacts_ProductionModeIsPermissive(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
	}

	content := generateAndStoreRobots(t, seoConfig, WithProductionMode(true))
	assert.Contains(t, content, "Allow: /", "production build must be permissive")
	assert.NotContains(t, content, "Disallow: /", "production build must not block all crawlers")
}

func TestSEOService_GenerateArtefacts_NeverIndexBlocksCrawlers(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
		Robots:  config.RobotsConfig{NeverIndex: true},
	}

	content := generateAndStoreRobots(t, seoConfig)
	assert.Contains(t, content, "Disallow: /", "neverIndex must block all crawlers")
	assert.NotContains(t, content, "Allow: /", "neverIndex must not emit a permissive base rule")
}

func TestSEOService_GenerateArtefacts_NeverIndexOverridesProductionMode(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
		Robots:  config.RobotsConfig{NeverIndex: true},
	}

	content := generateAndStoreRobots(t, seoConfig, WithProductionMode(true))
	assert.Contains(t, content, "Disallow: /", "neverIndex must win over a production signal")
	assert.NotContains(t, content, "Allow: /", "neverIndex must not emit a permissive base rule")
}

func TestSEOService_GenerateArtefacts_NeverIndexBlocksInEveryBuild(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
		Robots:  config.RobotsConfig{NeverIndex: true},
	}

	content := generateAndStoreRobots(t, seoConfig, WithProductionMode(false))
	assert.Contains(t, content, "Disallow: /", "neverIndex blocks whatever the build mode says")
	assert.NotContains(t, content, "Allow: /", "an explicit block must not emit a permissive base rule")
}

func TestSEOService_GenerateArtefacts_PreviewDeploymentDoesNotReachTheArtefact(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
		Robots:  config.RobotsConfig{PreviewDeployment: true},
	}

	content := generateAndStoreRobots(t, seoConfig)
	assert.Contains(t, content, "Allow: /", "previewDeployment must not change the generated artefact")
	assert.NotContains(t, content, "Disallow: /", "previewDeployment must never be baked into a build")
}

func TestSEOService_GenerateArtefacts_RobotsAlwaysAdvertisesSitemap(t *testing.T) {
	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
		Robots:  config.RobotsConfig{NeverIndex: true},
	}

	content := generateAndStoreRobots(t, seoConfig)
	assert.Contains(t, content, "Sitemap: https://example.com/sitemap.xml",
		"robots.txt advertises the sitemap even when it blocks every crawler")
}

func TestSEOService_GenerateArtefacts_RouteSourceEmitsLocalisedURL(t *testing.T) {
	storage := &mockStoragePort{}

	seoConfig := config.SEOConfig{
		Enabled: true,
		Sitemap: config.SitemapConfig{Hostname: "https://example.com"},
	}

	source := RouteSourceFunc{
		SourceName: "locations",
		Fn: func(_ context.Context, _ RouteContext) ([]RouteURL, error) {
			return []RouteURL{{ParamValue: "-paris", Locales: []string{"fr"}}}, nil
		},
	}

	service, err := NewSEOService(seoConfig, "en", storage, &mockDynamicURLSource{},
		WithI18nStrategy("prefix_except_default"),
		WithI18nLocales([]string{"en", "fr"}),
		WithRouteSources([]RouteSource{source}),
	)
	require.NoError(t, err)

	view := &seo_dto.ProjectView{
		Components: []seo_dto.ComponentView{
			{
				HashedName:           "loc",
				RoutePattern:         "/services{locationslug}/kubernetes",
				IsPage:               true,
				IsPublic:             true,
				RouteSourceName:      "locations",
				RouteSourceParamName: "locationslug",
			},
		},
	}

	require.NoError(t, service.GenerateArtefacts(context.Background(), view))

	assert.Contains(t, string(storage.storedSitemap),
		"https://example.com/fr/services-paris/kubernetes")
}

func TestSEOService_GenerateArtefacts_LogsTheIndexingPostureOnceThroughTheContextLogger(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		wantMessage string
		robots      config.RobotsConfig
		options     []SEOServiceOption
	}{
		{name: "a production build allows crawlers", robots: config.RobotsConfig{}, options: []SEOServiceOption{WithProductionMode(true)}, wantMessage: "robots.txt allows all crawlers"},
		{name: "a development build blocks crawlers", robots: config.RobotsConfig{}, options: []SEOServiceOption{WithProductionMode(false)}, wantMessage: "development build - robots.txt will block all crawlers"},
		{name: "neverIndex blocks crawlers", robots: config.RobotsConfig{NeverIndex: true}, options: nil, wantMessage: "robots.neverIndex is set"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var buffer bytes.Buffer
			ctx := logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), "test"))
			seoConfig := config.SEOConfig{Enabled: true, Sitemap: config.SitemapConfig{Hostname: "https://example.com"}, Robots: tc.robots}
			service, err := NewSEOService(seoConfig, "en", &mockStoragePort{}, &mockDynamicURLSource{}, tc.options...)
			require.NoError(t, err)
			assert.Empty(t, buffer.String(), "creating the service logs nothing")

			require.NoError(t, service.GenerateArtefacts(ctx, &seo_dto.ProjectView{}))
			require.NoError(t, service.GenerateArtefacts(ctx, &seo_dto.ProjectView{}))

			assert.Equal(t, 1, strings.Count(buffer.String(), tc.wantMessage))
		})
	}
}
