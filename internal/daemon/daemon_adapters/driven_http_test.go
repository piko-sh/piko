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

package daemon_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/go-chi/chi/v5"
	"github.com/klauspost/compress/gzip"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/security/security_dto"
	"piko.sh/piko/internal/testutil/variantlayers"
)

type hotEditChains struct {
	build   [5]registry_dto.Variant
	runtime [5]registry_dto.Variant
}

const (
	generatedEncodingCases = 300
	generatedEncodingBytes = 96
)

var (
	acceptEncodings = []string{"", "gzip", "br", "gzip, deflate, br", "identity"}
)

func TestBuildAllowedOrigins(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		config      daemon_domain.RouterConfig
		want        []string
		wantWarning bool
	}{
		{name: "no public domain rejects cross-origin requests and warns", config: daemon_domain.RouterConfig{}, want: nil, wantWarning: true},
		{name: "forced HTTPS allows only the HTTPS origin", config: daemon_domain.RouterConfig{PublicDomain: "example.com", ForceHTTPS: true}, want: []string{"https://example.com"}},
		{name: "without forced HTTPS both schemes are allowed", config: daemon_domain.RouterConfig{PublicDomain: "example.com"}, want: []string{"https://example.com", "http://example.com"}},
		{name: "a subdomain is kept whole", config: daemon_domain.RouterConfig{PublicDomain: "app.example.com", ForceHTTPS: true}, want: []string{"https://app.example.com"}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var buffer bytes.Buffer
			ctx := logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), "test"))

			assert.Equal(t, tc.want, buildAllowedOrigins(ctx, &tc.config))
			if tc.wantWarning {
				assert.Contains(t, buffer.String(), "PublicDomain is not configured")
				return
			}
			assert.Empty(t, buffer.String())
		})
	}
}

func TestFindChunkByID_Found(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "chunk-001", MimeType: "video/mp2t", SizeBytes: 1024},
			{ChunkID: "chunk-002", MimeType: "video/mp2t", SizeBytes: 2048},
			{ChunkID: "chunk-003", MimeType: "video/mp2t", SizeBytes: 512},
		},
	}

	result := findChunkByID(variant, "chunk-002")
	require.NotNil(t, result)
	assert.Equal(t, "chunk-002", result.ChunkID)
	assert.Equal(t, int64(2048), result.SizeBytes)
}

func TestFindChunkByID_NotFound(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "chunk-001"},
		},
	}

	result := findChunkByID(variant, "nonexistent")
	assert.Nil(t, result)
}

func TestFindChunkByID_EmptyChunks(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{},
	}

	result := findChunkByID(variant, "chunk-001")
	assert.Nil(t, result)
}

func TestFindChunkByID_FirstChunk(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "first-chunk"},
			{ChunkID: "second-chunk"},
		},
	}

	result := findChunkByID(variant, "first-chunk")
	require.NotNil(t, result)
	assert.Equal(t, "first-chunk", result.ChunkID)
}

func TestFindChunkByID_LastChunk(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "first-chunk"},
			{ChunkID: "last-chunk"},
		},
	}

	result := findChunkByID(variant, "last-chunk")
	require.NotNil(t, result)
	assert.Equal(t, "last-chunk", result.ChunkID)
}

func TestBuildMasterPlaylist_NoQualityProfiles(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: "thumbnail"},
			{Name: "non_hls_profile"},
		},
	}

	result := buildMasterPlaylist(artefact)
	assert.Equal(t, "#EXTM3U\n", result)
}

func TestBuildMasterPlaylist_SingleQuality(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: "hls_720p"},
		},
	}

	result := buildMasterPlaylist(artefact)

	assert.Contains(t, result, "#EXTM3U\n")
	assert.Contains(t, result, "#EXT-X-STREAM-INF:BANDWIDTH=2500000,RESOLUTION=1280x720")
	assert.Contains(t, result, "720p/manifest.m3u8")
}

func TestBuildMasterPlaylist_MultipleQualities(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: "hls_1080p"},
			{Name: "hls_720p"},
			{Name: "hls_480p"},
		},
	}

	result := buildMasterPlaylist(artefact)

	assert.Contains(t, result, "#EXTM3U\n")
	assert.Contains(t, result, "BANDWIDTH=5000000,RESOLUTION=1920x1080")
	assert.Contains(t, result, "1080p/manifest.m3u8")
	assert.Contains(t, result, "BANDWIDTH=2500000,RESOLUTION=1280x720")
	assert.Contains(t, result, "720p/manifest.m3u8")
	assert.Contains(t, result, "BANDWIDTH=1000000,RESOLUTION=854x480")
	assert.Contains(t, result, "480p/manifest.m3u8")
}

func TestBuildMasterPlaylist_UnknownQuality_Skipped(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: "hls_unknownp"},
			{Name: "hls_720p"},
		},
	}

	result := buildMasterPlaylist(artefact)

	assert.NotContains(t, result, "unknownp")
	assert.Contains(t, result, "720p/manifest.m3u8")
}

func TestBuildMasterPlaylist_EmptyProfiles(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{}

	result := buildMasterPlaylist(artefact)
	assert.Equal(t, "#EXTM3U\n", result)
}

func TestBuildMasterPlaylist_AllSupportedQualities(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: "hls_2160p"},
			{Name: "hls_1440p"},
			{Name: "hls_1080p"},
			{Name: "hls_720p"},
			{Name: "hls_480p"},
			{Name: "hls_360p"},
		},
	}

	result := buildMasterPlaylist(artefact)

	assert.Contains(t, result, "BANDWIDTH=15000000,RESOLUTION=3840x2160")
	assert.Contains(t, result, "BANDWIDTH=8000000,RESOLUTION=2560x1440")
	assert.Contains(t, result, "BANDWIDTH=5000000,RESOLUTION=1920x1080")
	assert.Contains(t, result, "BANDWIDTH=2500000,RESOLUTION=1280x720")
	assert.Contains(t, result, "BANDWIDTH=1000000,RESOLUTION=854x480")
	assert.Contains(t, result, "BANDWIDTH=500000,RESOLUTION=640x360")
}

func TestBuildVariantPlaylist_NoChunks(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{},
	}

	result := buildVariantPlaylist(variant)

	assert.Contains(t, result, "#EXTM3U\n")
	assert.Contains(t, result, "#EXT-X-VERSION:3\n")
	assert.Contains(t, result, "#EXT-X-ENDLIST\n")
	assert.Contains(t, result, "#EXT-X-TARGETDURATION:10")
}

func TestBuildVariantPlaylist_SingleVideoChunk(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "seg-001.ts", MimeType: "video/mp2t", DurationSeconds: new(6.5)},
		},
	}

	result := buildVariantPlaylist(variant)

	assert.Contains(t, result, "#EXTM3U\n")
	assert.Contains(t, result, "#EXT-X-VERSION:3\n")
	assert.Contains(t, result, "#EXT-X-TARGETDURATION:7\n")
	assert.Contains(t, result, "#EXTINF:6.500000,\n")
	assert.Contains(t, result, "seg-001.ts\n")
	assert.Contains(t, result, "#EXT-X-ENDLIST\n")
}

func TestBuildVariantPlaylist_MultipleChunks(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "seg-001.ts", MimeType: "video/mp2t", DurationSeconds: new(10.0)},
			{ChunkID: "seg-002.ts", MimeType: "video/mp2t", DurationSeconds: new(8.5)},
			{ChunkID: "seg-003.ts", MimeType: "video/mp2t", DurationSeconds: new(5.0)},
		},
	}

	result := buildVariantPlaylist(variant)

	assert.Contains(t, result, "#EXT-X-TARGETDURATION:10\n")
	assert.Contains(t, result, "#EXTINF:10.000000,\nseg-001.ts")
	assert.Contains(t, result, "#EXTINF:8.500000,\nseg-002.ts")
	assert.Contains(t, result, "#EXTINF:5.000000,\nseg-003.ts")
}

func TestBuildVariantPlaylist_NilDuration_UsesDefault(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "seg-001.ts", MimeType: "video/mp2t", DurationSeconds: nil},
		},
	}

	result := buildVariantPlaylist(variant)

	assert.Contains(t, result, "#EXTINF:10.000000,\nseg-001.ts")
}

func TestBuildVariantPlaylist_SkipsNonVideoChunks(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "thumbnail.jpg", MimeType: "image/jpeg", DurationSeconds: nil},
			{ChunkID: "seg-001.ts", MimeType: "video/mp2t", DurationSeconds: new(5.0)},
		},
	}

	result := buildVariantPlaylist(variant)

	assert.NotContains(t, result, "thumbnail.jpg")
	assert.Contains(t, result, "seg-001.ts")
}

func TestBuildVariantPlaylist_AcceptsMP2TUppercase(t *testing.T) {
	t.Parallel()

	variant := &registry_dto.Variant{
		Chunks: []registry_dto.VariantChunk{
			{ChunkID: "seg-001.ts", MimeType: "video/MP2T", DurationSeconds: new(7.0)},
		},
	}

	result := buildVariantPlaylist(variant)
	assert.Contains(t, result, "seg-001.ts")
}

func TestStreamChunkToResponse_WritesHeaders(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	chunk := &registry_dto.VariantChunk{
		MimeType:  "video/mp2t",
		SizeBytes: 1234,
	}
	data := io.NopCloser(strings.NewReader("chunk-data"))

	streamChunkToResponse(t.Context(), recorder, data, chunk)

	assert.Equal(t, "video/mp2t", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=31536000, immutable", recorder.Header().Get("Cache-Control"))
	assert.Equal(t, "1234", recorder.Header().Get("Content-Length"))
	assert.Equal(t, "chunk-data", recorder.Body.String())
}

func TestStreamChunkToResponse_ClosesReader(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	chunk := &registry_dto.VariantChunk{
		MimeType: "video/mp2t",
	}
	closed := false
	data := &testReadCloser{
		Reader: strings.NewReader("test"),
		closeFunc: func() error {
			closed = true
			return nil
		},
	}
	streamChunkToResponse(t.Context(), recorder, data, chunk)

	assert.True(t, closed, "Reader should be closed after streaming")
}

type testReadCloser struct {
	io.Reader
	closeFunc func() error
}

func (r *testReadCloser) Close() error {
	if r.closeFunc != nil {
		return r.closeFunc()
	}
	return nil
}

func TestLookupArtefactByStorageKey_Found(t *testing.T) {
	t.Parallel()

	expectedArtefact := &registry_dto.ArtefactMeta{ID: "found-artefact"}
	registryService := &registry_domain.MockRegistryService{
		FindArtefactByVariantStorageKeyFunc: func(_ context.Context, key string) (*registry_dto.ArtefactMeta, error) {
			if key == "my-storage-key" {
				return expectedArtefact, nil
			}
			return nil, registry_domain.ErrArtefactNotFound
		},
	}
	span := newNoopSpan()

	result := lookupArtefactByStorageKey(t.Context(), span, registryService, "my-storage-key")

	assert.Nil(t, result.err)
	assert.Equal(t, 0, result.httpStatus)
	assert.True(t, result.foundByStorageKey)
	assert.Equal(t, "found-artefact", result.artefact.ID)
}

func TestLookupArtefactByStorageKey_NotFound(t *testing.T) {
	t.Parallel()

	registryService := &registry_domain.MockRegistryService{
		FindArtefactByVariantStorageKeyFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return nil, registry_domain.ErrArtefactNotFound
		},
	}
	span := newNoopSpan()

	result := lookupArtefactByStorageKey(t.Context(), span, registryService, "missing-key")

	assert.NotNil(t, result.err)
	assert.Equal(t, http.StatusNotFound, result.httpStatus)
	assert.False(t, result.foundByStorageKey)
	assert.Nil(t, result.artefact)
}

func TestLookupArtefactByStorageKey_OtherError(t *testing.T) {
	t.Parallel()

	registryService := &registry_domain.MockRegistryService{
		FindArtefactByVariantStorageKeyFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return nil, errors.New("database error")
		},
	}
	span := newNoopSpan()

	result := lookupArtefactByStorageKey(t.Context(), span, registryService, "key")

	assert.NotNil(t, result.err)
	assert.Equal(t, http.StatusInternalServerError, result.httpStatus)
	assert.False(t, result.foundByStorageKey)
	assert.Nil(t, result.artefact)
}

func TestNewHTTPRouterBuilder_ReturnsNonNil(t *testing.T) {
	t.Parallel()

	builder := NewHTTPRouterBuilder(nil, "")
	require.NotNil(t, builder)
}

func TestNewHTTPRouterBuilder_ImplementsInterface(t *testing.T) {
	t.Parallel()

	builder := NewHTTPRouterBuilder(nil, "")
	_, ok := builder.(*HTTPRouterBuilder)
	assert.True(t, ok)
}

type closeCountingArtefactCache struct {
	cache_domain.Cache[string, *registry_dto.ArtefactMeta]
	closes int
}

func (c *closeCountingArtefactCache) Close(context.Context) error {
	c.closes++
	return nil
}

func TestHTTPRouterBuilder_Close_LeavesTheInjectedCacheOpen(t *testing.T) {
	t.Parallel()

	shared := &closeCountingArtefactCache{}
	builder := &HTTPRouterBuilder{artefactCache: shared}
	builder.metadataCache = newArtefactMetadataCache(shared, &registry_domain.MockRegistryService{})

	builder.Close()

	assert.Zero(t, shared.closes, "the router manager closes every replaced builder; the cache they share belongs to its caller")
}

func TestHTTPRouterBuilder_Close_NilCache_DoesNotPanic(t *testing.T) {
	t.Parallel()

	builder := &HTTPRouterBuilder{}
	assert.NotPanics(t, func() {
		builder.Close()
	})
}

func TestSelectStaticVariant_PreferMinified(t *testing.T) {
	t.Parallel()

	var minifiedTags registry_dto.Tags
	minifiedTags.SetByName("type", "minified")

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source"},
			{VariantID: "minified-variant", MetadataTags: minifiedTags},
		},
	}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	config := staticArtefactConfig{
		preferredType:  "minified",
		useCompression: false,
	}

	result := selectStaticVariant(request, artefact, config)
	require.NotNil(t, result)
	assert.Equal(t, "minified-variant", result.VariantID)
}

func TestSelectStaticVariant_FallsBackToSourceExtra(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source"},
		},
	}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	config := staticArtefactConfig{}

	result := selectStaticVariant(request, artefact, config)
	require.NotNil(t, result)
	assert.Equal(t, "source", result.VariantID)
}

func TestSelectStaticVariant_CompressedVariantPreferred(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source"},
			{VariantID: "source_br", MetadataTags: func() registry_dto.Tags {
				var tags registry_dto.Tags
				tags.SetByName("contentEncoding", "br")
				return tags
			}()},
		},
	}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.Header.Set("Accept-Encoding", "br, gzip")
	config := staticArtefactConfig{
		preferredType:  "",
		useCompression: true,
	}

	result := selectStaticVariant(request, artefact, config)
	require.NotNil(t, result)
	assert.Equal(t, "source_br", result.VariantID)
}

func TestStaticArtefactConfig_Fields(t *testing.T) {
	t.Parallel()

	config := staticArtefactConfig{
		artefactID:      "test.css",
		defaultMimeType: "text/css",
		cacheMaxAge:     "public, no-cache",
		preferredType:   "minified",
		useCompression:  true,
	}

	assert.Equal(t, "test.css", config.artefactID)
	assert.Equal(t, "text/css", config.defaultMimeType)
	assert.Equal(t, "public, no-cache", config.cacheMaxAge)
	assert.Equal(t, "minified", config.preferredType)
	assert.True(t, config.useCompression)
}

func TestArtefactLookupResult_SuccessFields(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{ID: "test"}
	result := artefactLookupResult{
		err:               nil,
		artefact:          artefact,
		httpStatus:        0,
		foundByStorageKey: true,
	}

	assert.Nil(t, result.err)
	assert.Equal(t, "test", result.artefact.ID)
	assert.Equal(t, 0, result.httpStatus)
	assert.True(t, result.foundByStorageKey)
}

func TestArtefactLookupResult_ErrorFields(t *testing.T) {
	t.Parallel()

	result := artefactLookupResult{
		err:               errors.New("lookup failed"),
		artefact:          nil,
		httpStatus:        http.StatusNotFound,
		foundByStorageKey: false,
	}

	assert.NotNil(t, result.err)
	assert.Nil(t, result.artefact)
	assert.Equal(t, http.StatusNotFound, result.httpStatus)
	assert.False(t, result.foundByStorageKey)
}

func mountProdAssetHandler(t *testing.T, registry registry_domain.RegistryService) http.Handler {
	t.Helper()
	builder := &HTTPRouterBuilder{}
	t.Cleanup(builder.Close)
	router := chi.NewRouter()
	router.Get("/_piko/assets/*", builder.serveArtefact(registry, daemon_domain.OnDemandVariantGenerator(nil), false))
	return router
}

func staticByIDRegistry(artefactID, mimeType, etag, body string) *registry_domain.MockRegistryService {
	tags := registry_dto.Tags{}
	tags.Set(registry_dto.TagEtag, etag)
	artefact := &registry_dto.ArtefactMeta{
		ID:     artefactID,
		Status: registry_dto.VariantStatusReady,
		ActualVariants: []registry_dto.Variant{
			{
				VariantID:    variantSource,
				MimeType:     mimeType,
				StorageKey:   "store/" + artefactID,
				SizeBytes:    int64(len(body)),
				Status:       registry_dto.VariantStatusReady,
				MetadataTags: tags,
			},
		},
	}
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			if id != artefactID {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return artefact, nil
		},
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(body)), nil
		},
	}
}

func contentAddressedRegistry(storageKey, mimeType, body string) *registry_domain.MockRegistryService {
	tags := registry_dto.Tags{}
	tags.Set(registry_dto.TagEtag, `"content-addressed"`)
	artefact := &registry_dto.ArtefactMeta{
		ID:     "logical-id",
		Status: registry_dto.VariantStatusReady,
		ActualVariants: []registry_dto.Variant{
			{
				VariantID:    variantSource,
				MimeType:     mimeType,
				StorageKey:   storageKey,
				SizeBytes:    int64(len(body)),
				Status:       registry_dto.VariantStatusReady,
				MetadataTags: tags,
			},
		},
	}
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
			return nil, registry_domain.ErrArtefactNotFound
		},
		FindArtefactByVariantStorageKeyFunc: func(_ context.Context, key string) (*registry_dto.ArtefactMeta, error) {
			if key != storageKey {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return artefact, nil
		},
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(body)), nil
		},
	}
}

func TestServeArtefact_ContentAddressedURLIsImmutableInProduction(t *testing.T) {
	t.Parallel()

	const storageKey = "generated/app_a1b2c3d4e5f60718.js"
	const body = "export const value = 1;"

	registry := contentAddressedRegistry(storageKey, "application/javascript", body)

	builder := &HTTPRouterBuilder{}
	t.Cleanup(builder.Close)
	router := chi.NewRouter()
	router.Get("/_piko/assets/*", builder.serveArtefact(registry, daemon_domain.OnDemandVariantGenerator(nil), false))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+storageKey, nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, cacheControlImmutable, recorder.Header().Get(headerCacheControl),
		"a URL that names its own bytes can never need revalidating")
	assert.Equal(t, headerAcceptEncoding, recorder.Header().Get("Vary"),
		"a compressed sibling may be served for the same URL, so Vary is required")

	etag := recorder.Header().Get(headerETag)
	require.NotEmpty(t, etag)

	conditional := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+storageKey, nil)
	conditional.Header.Set(headerIfNoneMatch, etag)
	conditionalRecorder := httptest.NewRecorder()
	router.ServeHTTP(conditionalRecorder, conditional)

	require.Equal(t, http.StatusNotModified, conditionalRecorder.Code)
	assert.Equal(t, cacheControlImmutable, conditionalRecorder.Header().Get(headerCacheControl),
		"the 304 must carry the same policy as the 200")
}

func TestServeArtefact_ContentAddressedURLRevalidatesInDevelopment(t *testing.T) {
	t.Parallel()

	const storageKey = "generated/app_a1b2c3d4e5f60718.js"
	registry := contentAddressedRegistry(storageKey, "application/javascript", "export const value = 1;")

	builder := &HTTPRouterBuilder{}
	t.Cleanup(builder.Close)
	router := chi.NewRouter()
	router.Get("/_piko/assets/*", builder.serveArtefact(registry, daemon_domain.OnDemandVariantGenerator(nil), true))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+storageKey, nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, cacheControlNoCache, recorder.Header().Get(headerCacheControl),
		"dev mode must not pin an asset for a year")
}

func TestServeArtefact_CacheControlAndVaryHeaders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		artefactID       string
		mimeType         string
		wantCacheControl string
	}{
		{
			name:             "stable-URL pk-js bundle revalidates",
			artefactID:       "pk-js/pk/actions.gen.js",
			mimeType:         "application/javascript",
			wantCacheControl: jitCacheControl,
		},
		{
			name:             "stable-URL @/-aliased module JS revalidates",
			artefactID:       "module/lib/utils.js",
			mimeType:         "application/javascript",
			wantCacheControl: jitCacheControl,
		},
		{
			name:             "image served by ID uses bounded media tier",
			artefactID:       "module/lib/logo.png",
			mimeType:         "image/png",
			wantCacheControl: cacheControlMutableAsset,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			registry := staticByIDRegistry(tc.artefactID, tc.mimeType, `"etag-1"`, "body-"+tc.artefactID)
			handler := mountProdAssetHandler(t, registry)

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+tc.artefactID, nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, tc.wantCacheControl, recorder.Header().Get("Cache-Control"))
			assert.Equal(t, "Accept-Encoding", recorder.Header().Get("Vary"))
			assert.Equal(t, `"etag-1"`, recorder.Header().Get("Etag"))
		})
	}
}

func TestServeArtefact_NotModifiedCarriesCacheHeaders(t *testing.T) {
	t.Parallel()

	const artefactID = "pk-js/pk/actions.gen.js"
	registry := staticByIDRegistry(artefactID, "application/javascript", `"etag-1"`, "actions-body")
	handler := mountProdAssetHandler(t, registry)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+artefactID, nil)
	request.Header.Set("If-None-Match", `"etag-1"`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusNotModified, recorder.Code)
	assert.Empty(t, recorder.Body.String(), "304 must not carry a body")
	assert.Equal(t, jitCacheControl, recorder.Header().Get("Cache-Control"),
		"304 must refresh the client's stored Cache-Control so it never goes stale")
	assert.Equal(t, `"etag-1"`, recorder.Header().Get("Etag"))
	assert.Equal(t, "Accept-Encoding", recorder.Header().Get("Vary"))
}

func TestHlsQualityConfigs_AllQualities(t *testing.T) {
	t.Parallel()

	expected := map[string]videoQualityInfo{
		"2160p": {resolution: "3840x2160", bandwidth: 15000000},
		"1440p": {resolution: "2560x1440", bandwidth: 8000000},
		"1080p": {resolution: "1920x1080", bandwidth: 5000000},
		"720p":  {resolution: "1280x720", bandwidth: 2500000},
		"480p":  {resolution: "854x480", bandwidth: 1000000},
		"360p":  {resolution: "640x360", bandwidth: 500000},
	}

	assert.Equal(t, len(expected), len(hlsQualityConfigs))
	for quality, info := range expected {
		got, ok := hlsQualityConfigs[quality]
		assert.True(t, ok, "Quality %s should exist", quality)
		assert.Equal(t, info.resolution, got.resolution, "Resolution mismatch for %s", quality)
		assert.Equal(t, info.bandwidth, got.bandwidth, "Bandwidth mismatch for %s", quality)
	}
}

func TestServeJITResult_WritesContent(t *testing.T) {
	t.Parallel()

	m := &CacheMiddleware{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	result := &jitResult{
		Content:    []byte("<html>test</html>"),
		Encoding:   "br",
		ETag:       `"jit-abc123"`,
		StatusCode: http.StatusOK,
	}

	m.serveJITResult(recorder, request, result, 600)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "text/html; charset=utf-8", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "br", recorder.Header().Get("Content-Encoding"))
	assert.Equal(t, `"jit-abc123"`, recorder.Header().Get("ETag"))
	assert.Equal(t, "public, max-age=0, s-maxage=600, must-revalidate", recorder.Header().Get("Cache-Control"))
	assert.Equal(t, "<html>test</html>", recorder.Body.String())
}

func TestServeJITResult_ETagMatch_Returns304(t *testing.T) {
	t.Parallel()

	m := &CacheMiddleware{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.Header.Set("If-None-Match", `"jit-abc123"`)

	result := &jitResult{
		Content:    []byte("<html>test</html>"),
		Encoding:   "br",
		ETag:       `"jit-abc123"`,
		StatusCode: http.StatusOK,
	}

	m.serveJITResult(recorder, request, result, 600)

	assert.Equal(t, http.StatusNotModified, recorder.Code)
	assert.Empty(t, recorder.Body.String())
}

func TestServeJITResult_NoETagMatch_Returns200(t *testing.T) {
	t.Parallel()

	m := &CacheMiddleware{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.Header.Set("If-None-Match", `"different-etag"`)

	result := &jitResult{
		Content:    []byte("content"),
		ETag:       `"jit-abc123"`,
		StatusCode: http.StatusOK,
	}

	m.serveJITResult(recorder, request, result, 600)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "content", recorder.Body.String())
}

func TestServeJITResult_NoIfNoneMatch_Returns200(t *testing.T) {
	t.Parallel()

	m := &CacheMiddleware{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	result := &jitResult{
		Content:    []byte("fresh content"),
		ETag:       `"jit-abc123"`,
		StatusCode: http.StatusOK,
	}

	m.serveJITResult(recorder, request, result, 600)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "fresh content", recorder.Body.String())
}

func TestVariantETag(t *testing.T) {
	t.Parallel()

	var stored registry_dto.Tags
	stored.Set(registry_dto.TagEtag, `"stored"`)

	testCases := []struct {
		name    string
		variant *registry_dto.Variant
		want    string
	}{
		{
			name:    "prefers stored etag tag",
			variant: &registry_dto.Variant{MetadataTags: stored, ContentHash: "deadbeef"},
			want:    `"stored"`,
		},
		{
			name:    "falls back to content hash",
			variant: &registry_dto.Variant{ContentHash: "deadbeef"},
			want:    `"deadbeef"`,
		},
		{
			name:    "empty when neither present",
			variant: &registry_dto.Variant{},
			want:    "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, variantETag(tc.variant))
		})
	}
}

func TestServeFromCache_EmptyETagNoConditional_Returns200(t *testing.T) {
	t.Parallel()

	registryService := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("CACHED BODY")), nil
		},
	}
	m := &CacheMiddleware{registryService: registryService}

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: variantSource, MimeType: "text/html", ContentHash: "abc123"},
		},
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	m.serveFromCache(recorder, request, artefact, 0)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "CACHED BODY", recorder.Body.String())
	assert.Equal(t, `"abc123"`, recorder.Header().Get("Etag"))
}

func TestServeFromCache_ContentHashConditional_Returns304(t *testing.T) {
	t.Parallel()

	registryService := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(_ context.Context, _ *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("CACHED BODY")), nil
		},
	}
	m := &CacheMiddleware{registryService: registryService}

	artefact := &registry_dto.ArtefactMeta{
		ActualVariants: []registry_dto.Variant{
			{VariantID: variantSource, MimeType: "text/html", ContentHash: "abc123"},
		},
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.Header.Set("If-None-Match", `"abc123"`)

	m.serveFromCache(recorder, request, artefact, 0)

	assert.Equal(t, http.StatusNotModified, recorder.Code)
	assert.Empty(t, recorder.Body.String())
}

func TestHandleNonCacheableStream_NoCompression_PassesThrough(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("plain text"))
	})

	handleNonCacheableStream(recorder, request, next)

	assert.True(t, nextCalled)
	assert.Equal(t, "plain text", recorder.Body.String())
}

func TestHandleNonCacheableStream_BrotliCompression(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.Header.Set("Accept-Encoding", "br")

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("compressed content"))
	})

	handleNonCacheableStream(recorder, request, next)

	assert.Equal(t, "br", recorder.Header().Get("Content-Encoding"))

	assert.Greater(t, recorder.Body.Len(), 0)
}

func TestHandleNonCacheableStream_GzipCompression(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	request.Header.Set("Accept-Encoding", "gzip")

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("compressed content"))
	})

	handleNonCacheableStream(recorder, request, next)

	assert.Equal(t, "gzip", recorder.Header().Get("Content-Encoding"))
	assert.Greater(t, recorder.Body.Len(), 0)
}

func TestGetCompressedResponseWriter_SetsFields(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	compressor := nopWriteCloser{&bytes.Buffer{}}

	crw := getCompressedResponseWriter(recorder, compressor)
	defer releaseCompressedResponseWriter(crw)

	assert.NotNil(t, crw)
	assert.NotNil(t, crw.ResponseWriter)
	assert.NotNil(t, crw.compressor)
}

func TestReleaseCompressedResponseWriter_ClearsFields(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	compressor := nopWriteCloser{&bytes.Buffer{}}

	crw := getCompressedResponseWriter(recorder, compressor)

	assert.NotNil(t, crw.ResponseWriter)
	assert.NotNil(t, crw.compressor)

	releaseCompressedResponseWriter(crw)
}

func TestGetPipeResponseWriter_SetsDefaults(t *testing.T) {
	t.Parallel()

	_, pw := io.Pipe()
	defer func() { _ = pw.Close() }()

	prw := getPipeResponseWriter(pw, nil)
	defer releasePipeResponseWriter(prw)

	assert.NotNil(t, prw)
	assert.Equal(t, http.StatusOK, prw.statusCode)
	assert.NotNil(t, prw.header)
}

func TestReleasePipeResponseWriter_ClearsWriter(t *testing.T) {
	t.Parallel()

	_, pw := io.Pipe()
	defer func() { _ = pw.Close() }()

	prw := getPipeResponseWriter(pw, nil)

	assert.NotNil(t, prw.Writer)

	releasePipeResponseWriter(prw)
}

func TestNewPipeResponseWriter_SetStatusOK(t *testing.T) {
	t.Parallel()

	_, pw := io.Pipe()
	defer func() { _ = pw.Close() }()

	prw := newPipeResponseWriter(pw)

	assert.Equal(t, http.StatusOK, prw.statusCode)
	assert.NotNil(t, prw.header)
}

type generatedVariant struct {
	cause   error
	carrier *daemon_dto.PikoRequestCtx
	profile string
}

func TestQueueRemainingVariants_GeneratesMissingProfilesAfterTheRequest(t *testing.T) {
	generated := make(chan generatedVariant, 4)
	requestFinished := make(chan struct{})
	generator := &daemon_domain.MockOnDemandVariantGenerator{
		GenerateVariantFunc: func(ctx context.Context, _ *registry_dto.ArtefactMeta, profileName string) (*registry_dto.Variant, error) {
			<-requestFinished
			generated <- generatedVariant{
				cause:   context.Cause(ctx),
				carrier: daemon_dto.PikoRequestCtxFromContext(ctx),
				profile: profileName,
			}
			return nil, errors.New("generation failed")
		},
	}
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{ActualVariants: []registry_dto.Variant{
				{VariantID: "existing", Status: registry_dto.VariantStatusReady},
			}}, nil
		},
	}
	artefact := &registry_dto.ArtefactMeta{
		ID: "images/photo.jpg",
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: "thumb"}, {Name: "existing"}, {Name: "webp"}, {Name: variantSource},
		},
	}
	builder, ok := NewHTTPRouterBuilder(nil, "").(*HTTPRouterBuilder)
	require.True(t, ok)

	pctx := daemon_dto.AcquirePikoRequestCtx()
	pctx.ClientIP = "10.0.0.1"
	requestCtx, cancelRequest := context.WithCancelCause(daemon_dto.WithPikoRequestCtx(t.Context(), pctx))

	builder.queueRemainingVariants(requestCtx, registry, generator, artefact, "webp")
	cancelRequest(errors.New("request finished"))
	daemon_dto.ReleasePikoRequestCtx(pctx)
	close(requestFinished)

	got := <-generated
	assert.Equal(t, "thumb", got.profile, "existing and already generated profiles are skipped")
	require.NoError(t, got.cause, "generation must outlive the request")
	require.NotNil(t, got.carrier)
	assert.NotSame(t, pctx, got.carrier, "generation must not read the pooled carrier")
	assert.Equal(t, "10.0.0.1", got.carrier.ClientIP)
	require.Eventually(t, func() bool { return generator.GenerateVariantCallCount.Load() == 1 },
		time.Second, time.Millisecond)
}

func TestQueueRemainingVariants_DoesNothingWithoutMissingProfiles(t *testing.T) {
	generator := &daemon_domain.MockOnDemandVariantGenerator{}
	builder, ok := NewHTTPRouterBuilder(nil, "").(*HTTPRouterBuilder)
	require.True(t, ok)
	artefact := &registry_dto.ArtefactMeta{DesiredProfiles: []registry_dto.NamedProfile{{Name: "webp"}}}

	builder.queueRemainingVariants(t.Context(), &registry_domain.MockRegistryService{}, generator, artefact, "webp")

	assert.Zero(t, generator.GenerateVariantCallCount.Load())
}

func videoRegistry(chunkBody string) *registry_domain.MockRegistryService {
	artefact := &registry_dto.ArtefactMeta{
		ID: "videos/intro.mp4",
		DesiredProfiles: []registry_dto.NamedProfile{
			{Name: hlsVariantPrefix + "720p"},
		},
		ActualVariants: []registry_dto.Variant{
			{
				VariantID: hlsVariantPrefix + "720p",
				Chunks: []registry_dto.VariantChunk{
					{ChunkID: "seg-001.ts", MimeType: "video/mp2t", DurationSeconds: new(6.0), SizeBytes: int64(len(chunkBody))},
				},
			},
		},
	}
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			if id != "intro" {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return artefact, nil
		},
		GetVariantChunkFunc: func(_ context.Context, _ *registry_dto.Variant, chunkID string) (io.ReadCloser, error) {
			if chunkID == "broken.ts" {
				return nil, errors.New("storage unavailable")
			}
			return io.NopCloser(strings.NewReader(chunkBody)), nil
		},
	}
}

func mountStaticRoutes(t *testing.T, routerConfig *daemon_domain.RouterConfig, registry registry_domain.RegistryService) http.Handler {
	t.Helper()

	builder := &HTTPRouterBuilder{}
	t.Cleanup(builder.Close)
	router := chi.NewRouter()
	require.NoError(t, builder.setupBaseMiddleware(router, routerConfig, security_dto.CSPRuntimeConfig{}))
	builder.setupStaticRoutes(router, routerConfig, registry, nil, nil)
	return router
}

func serveRoute(t *testing.T, handler http.Handler, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	maps.Copy(request.Header, header)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestStaticRoutes_ServeVideo(t *testing.T) {
	t.Parallel()

	const chunkBody = "video-bytes"
	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		DistServePath:     "/_piko/dist",
		ArtefactServePath: "/_piko/assets",
	}, videoRegistry(chunkBody))

	testCases := []struct {
		name       string
		target     string
		wantBody   string
		wantType   string
		wantStatus int
	}{
		{name: "master playlist", target: "/_piko/video/intro/master.m3u8", wantStatus: http.StatusOK, wantBody: "#EXTM3U", wantType: contentTypeMPEGURL},
		{name: "master playlist for a missing video", target: "/_piko/video/missing/master.m3u8", wantStatus: http.StatusNotFound},
		{name: "variant playlist", target: "/_piko/video/intro/720p/manifest.m3u8", wantStatus: http.StatusOK, wantBody: "seg-001.ts", wantType: contentTypeMPEGURL},
		{name: "variant playlist for a missing video", target: "/_piko/video/missing/720p/manifest.m3u8", wantStatus: http.StatusNotFound},
		{name: "variant playlist for a missing quality", target: "/_piko/video/intro/1080p/manifest.m3u8", wantStatus: http.StatusNotFound},
		{name: "chunk", target: "/_piko/video/intro/720p/seg-001.ts", wantStatus: http.StatusOK, wantBody: chunkBody, wantType: "video/mp2t"},
		{name: "chunk for a missing video", target: "/_piko/video/missing/720p/seg-001.ts", wantStatus: http.StatusNotFound},
		{name: "chunk for a missing quality", target: "/_piko/video/intro/1080p/seg-001.ts", wantStatus: http.StatusNotFound},
		{name: "chunk that does not exist", target: "/_piko/video/intro/720p/seg-999.ts", wantStatus: http.StatusNotFound},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			recorder := serveRoute(t, handler, testCase.target, nil)

			assert.Equal(t, testCase.wantStatus, recorder.Code)
			if testCase.wantBody != "" {
				assert.Contains(t, recorder.Body.String(), testCase.wantBody)
			}
			if testCase.wantType != "" {
				assert.Equal(t, testCase.wantType, recorder.Header().Get(headerContentType))
			}
		})
	}
}

func TestServeVideoChunk_StorageFailureAnswersInternalServerError(t *testing.T) {
	t.Parallel()

	registry := videoRegistry("video-bytes")
	artefact, err := registry.GetArtefact(t.Context(), "intro")
	require.NoError(t, err)
	artefact.ActualVariants[0].Chunks = append(artefact.ActualVariants[0].Chunks,
		registry_dto.VariantChunk{ChunkID: "broken.ts", MimeType: "video/mp2t"})

	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{ArtefactServePath: "/_piko/assets"}, registry)
	recorder := serveRoute(t, handler, "/_piko/video/intro/720p/broken.ts", nil)

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
}

func TestServeVideoHandlers_RejectMissingParameters(t *testing.T) {
	t.Parallel()

	builder := &HTTPRouterBuilder{}
	registry := videoRegistry("video-bytes")

	handlers := map[string]http.HandlerFunc{
		"master playlist":  builder.serveVideoMasterPlaylist(registry, false),
		"variant playlist": builder.serveVideoVariantPlaylist(registry, false),
		"chunk":            builder.serveVideoChunk(registry),
	}

	for name, handler := range handlers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			recorder := serveRoute(t, handler, "/video", nil)

			assert.Equal(t, http.StatusNotFound, recorder.Code)
			assert.Zero(t, registry.GetArtefactCallCount.Load())
		})
	}
}

func TestStaticRoutes_ServeSitemapAndRobots(t *testing.T) {
	t.Parallel()

	sitemapRegistry := staticByIDRegistry("sitemap-2.xml", "application/xml", `"sitemap-etag"`, "<urlset/>")
	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{ArtefactServePath: "/_piko/assets"}, sitemapRegistry)

	recorder := serveRoute(t, handler, "/sitemap-2.xml", nil)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "<urlset/>", recorder.Body.String())
	assert.Equal(t, contentTypeXML, recorder.Header().Get(headerContentType))
	assert.Equal(t, `"sitemap-etag"`, recorder.Header().Get(headerETag))

	notModified := serveRoute(t, handler, "/sitemap-2.xml", http.Header{headerIfNoneMatch: {`"sitemap-etag"`}})
	assert.Equal(t, http.StatusNotModified, notModified.Code)

	missing := serveRoute(t, handler, "/sitemap-9.xml", nil)
	assert.Equal(t, http.StatusNotFound, missing.Code)

	missingRobots := serveRoute(t, handler, "/robots.txt", nil)
	assert.Equal(t, http.StatusNotFound, missingRobots.Code)
	assert.Empty(t, missingRobots.Header().Get("X-Robots-Tag"))
}

func TestStaticRoutes_RobotsBlockWithholdsTheSite(t *testing.T) {
	t.Parallel()

	block := []byte("User-agent: *\nDisallow: /\n")
	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		ArtefactServePath: "/_piko/assets",
		RobotsTxtBlock:    block,
	}, &registry_domain.MockRegistryService{})

	recorder := serveRoute(t, handler, "/robots.txt", nil)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, string(block), recorder.Body.String())
	assert.Equal(t, "text/plain; charset=utf-8", recorder.Header().Get(headerContentType))
	assert.NotEmpty(t, recorder.Header().Get("X-Robots-Tag"), "every response is marked as not for indexing")

	etag := recorder.Header().Get(headerETag)
	require.NotEmpty(t, etag)
	notModified := serveRoute(t, handler, "/robots.txt", http.Header{headerIfNoneMatch: {etag}})
	assert.Equal(t, http.StatusNotModified, notModified.Code)

	ping := serveRoute(t, handler, "/ping", nil)
	assert.Equal(t, http.StatusOK, ping.Code)
	assert.NotEmpty(t, ping.Header().Get("X-Robots-Tag"))
}

func TestStaticRoutes_FrameworkBundles(t *testing.T) {
	t.Parallel()

	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		DistServePath:     "/_piko/dist",
		ArtefactServePath: "/_piko/assets",
	}, &registry_domain.MockRegistryService{})

	testCases := []struct {
		name           string
		file           string
		acceptEncoding string
		storedSuffix   string
	}{
		{name: "core runtime", file: "ppframework.core.es.js"},
		{name: "core runtime as brotli", file: "ppframework.core.es.js", acceptEncoding: "br, gzip", storedSuffix: ".br"},
		{name: "core runtime as gzip", file: "ppframework.core.es.js", acceptEncoding: "gzip", storedSuffix: ".gz"},
		{name: "minified core runtime", file: "ppframework.core.min.es.js"},
		{name: "component runtime", file: "ppframework.components.es.js"},
		{name: "minified component runtime", file: "ppframework.components.min.es.js"},
		{name: "modals module", file: "ppframework.modals.min.es.js"},
		{name: "toasts module", file: "ppframework.toasts.min.es.js"},
		{name: "analytics module", file: "ppframework.analytics.min.es.js"},
		{name: "dev module", file: "ppframework.dev.min.es.js"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			asset, found := daemon_frontend.GetAsset(t.Context(), "built/"+testCase.file+testCase.storedSuffix)
			require.True(t, found, "the embedded build must contain the bundle")

			request := http.Header{}
			if testCase.acceptEncoding != "" {
				request.Set(headerAcceptEncoding, testCase.acceptEncoding)
			}

			assertCachedForGood(t, handler, versionedBundleURL(testCase.file), request, asset.ETag, asset.Content)
			assertReexportsVersionedModule(t, handler, testCase.file, request)
		})
	}
}

func TestStaticRoutes_UnversionedClassicBundleAlwaysRevalidates(t *testing.T) {
	t.Parallel()

	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		DistServePath:     "/_piko/dist",
		ArtefactServePath: "/_piko/assets",
	}, &registry_domain.MockRegistryService{})

	asset, found := daemon_frontend.GetAsset(t.Context(), "built/ppframework.core.min.umd.js")
	require.True(t, found)

	assertAlwaysRevalidated(t, handler, "/_piko/dist/ppframework.core.min.umd.js", http.Header{}, asset.ETag, asset.Content)
}

func TestStaticRoutes_DevModeKeepsVersionedURLsButRevalidates(t *testing.T) {
	t.Parallel()

	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		DistServePath:     "/_piko/dist",
		ArtefactServePath: "/_piko/assets",
		DisableHTTPCache:  true,
	}, &registry_domain.MockRegistryService{})

	asset, found := daemon_frontend.GetAsset(t.Context(), "built/ppframework.core.es.js")
	require.True(t, found)

	assertAlwaysRevalidated(t, handler, daemon_frontend.CoreRuntimeBuildDevelopment.CoreModuleURL(), http.Header{}, asset.ETag, asset.Content)
}

func TestStaticRoutes_RuntimeRecoveryScriptAlwaysRevalidates(t *testing.T) {
	t.Parallel()

	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		DistServePath:     "/_piko/dist",
		ArtefactServePath: "/_piko/assets",
	}, &registry_domain.MockRegistryService{})

	asset, found := daemon_frontend.GetAsset(t.Context(), daemon_frontend.RuntimeRecoveryAssetPath)
	require.True(t, found, "the embedded build must contain the runtime recovery script")

	assertAlwaysRevalidated(t, handler, daemon_frontend.RuntimeRecoveryURL, http.Header{}, asset.ETag, asset.Content)
}

func assertCachedForGood(
	t *testing.T,
	handler http.Handler,
	target string,
	request http.Header,
	wantETag string,
	wantBody []byte,
) {
	t.Helper()

	fresh := serveRoute(t, handler, target, request)
	require.Equal(t, http.StatusOK, fresh.Code)
	assert.Equal(t, cacheControlImmutable, fresh.Header().Get(headerCacheControl))
	assert.Equal(t, wantETag, fresh.Header().Get(headerETag))
	assert.Contains(t, fresh.Header().Values(headerVary), headerAcceptEncoding)
	assert.Equal(t, wantBody, fresh.Body.Bytes())

	conditional := request.Clone()
	conditional.Set(headerIfNoneMatch, wantETag)
	notModified := serveRoute(t, handler, target, conditional)
	require.Equal(t, http.StatusNotModified, notModified.Code)
	assert.Empty(t, notModified.Body.Bytes(), "a 304 must not carry a body")
}

func assertReexportsVersionedModule(t *testing.T, handler http.Handler, fileName string, request http.Header) {
	t.Helper()

	version := versionSegmentFor(fileName)
	wantETag := `"reexport-` + version + `"`

	fresh := serveRoute(t, handler, "/_piko/dist/"+fileName, request)
	require.Equal(t, http.StatusOK, fresh.Code)
	assert.Equal(t, cacheControlNoCache, fresh.Header().Get(headerCacheControl))
	assert.Equal(t, wantETag, fresh.Header().Get(headerETag))
	assert.Empty(t, fresh.Header().Get(headerContentEncoding), "the re-export module is never sent compressed")
	assert.Equal(t, "export * from \"./"+version+"/"+fileName+"\";\n", fresh.Body.String())

	stale := request.Clone()
	stale.Set(headerIfNoneMatch, `"etag-from-an-earlier-release"`)
	replaced := serveRoute(t, handler, "/_piko/dist/"+fileName, stale)
	require.Equal(t, http.StatusOK, replaced.Code, "a copy from an earlier release must be replaced in full")

	conditional := request.Clone()
	conditional.Set(headerIfNoneMatch, wantETag)
	notModified := serveRoute(t, handler, "/_piko/dist/"+fileName, conditional)
	assert.Equal(t, http.StatusNotModified, notModified.Code)
}

func TestStaticRoutes_ThemeStylesheetAlwaysRevalidates(t *testing.T) {
	t.Parallel()

	const (
		themeBody       = "body{color:red}"
		themeETag       = `"theme-minified"`
		themeBrotliBody = "brotli-theme-bytes"
		themeBrotliETag = `"theme-minified-br"`
	)

	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{
		DistServePath:     "/_piko/dist",
		ArtefactServePath: "/_piko/assets",
	}, themeRegistry(
		themeFixture{variantID: "minified", etag: themeETag, body: themeBody},
		themeFixture{variantID: "minified_br", etag: themeBrotliETag, encoding: encodingBrotli, body: themeBrotliBody},
	))

	testCases := []struct {
		name           string
		acceptEncoding string
		wantETag       string
		wantBody       string
	}{
		{name: "uncompressed stylesheet", wantETag: themeETag, wantBody: themeBody},
		{name: "brotli stylesheet", acceptEncoding: "br, gzip", wantETag: themeBrotliETag, wantBody: themeBrotliBody},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request := http.Header{}
			if testCase.acceptEncoding != "" {
				request.Set(headerAcceptEncoding, testCase.acceptEncoding)
			}

			assertAlwaysRevalidated(t, handler, "/theme.css", request, testCase.wantETag, []byte(testCase.wantBody))
		})
	}
}

func assertAlwaysRevalidated(
	t *testing.T,
	handler http.Handler,
	target string,
	request http.Header,
	wantETag string,
	wantBody []byte,
) {
	t.Helper()

	fresh := serveRoute(t, handler, target, request)
	require.Equal(t, http.StatusOK, fresh.Code)
	assertRevalidatingCacheHeaders(t, fresh, wantETag)
	assert.Equal(t, wantBody, fresh.Body.Bytes())

	for _, ifNoneMatch := range []string{wantETag, "W/" + wantETag, `"another-tag", ` + wantETag} {
		conditional := request.Clone()
		conditional.Set(headerIfNoneMatch, ifNoneMatch)

		notModified := serveRoute(t, handler, target, conditional)
		require.Equal(t, http.StatusNotModified, notModified.Code, "If-None-Match %s must match", ifNoneMatch)
		assert.Empty(t, notModified.Body.Bytes(), "a 304 must not carry a body")
		assertRevalidatingCacheHeaders(t, notModified, wantETag)
	}

	stale := request.Clone()
	stale.Set(headerIfNoneMatch, `"etag-from-an-earlier-release"`)
	replaced := serveRoute(t, handler, target, stale)
	require.Equal(t, http.StatusOK, replaced.Code)
	assertRevalidatingCacheHeaders(t, replaced, wantETag)
	assert.Equal(t, wantBody, replaced.Body.Bytes(), "an outdated copy must be replaced in full")
}

func assertRevalidatingCacheHeaders(t *testing.T, recorder *httptest.ResponseRecorder, wantETag string) {
	t.Helper()

	assert.Equal(t, cacheControlNoCache, recorder.Header().Get(headerCacheControl))
	assert.Equal(t, wantETag, recorder.Header().Get(headerETag))
	assert.Contains(t, recorder.Header().Values(headerVary), headerAcceptEncoding)
}

type themeFixture struct {
	variantID string
	etag      string
	encoding  string
	body      string
}

func themeRegistry(fixtures ...themeFixture) *registry_domain.MockRegistryService {
	bodies := make(map[string]string, len(fixtures))
	variants := make([]registry_dto.Variant, 0, len(fixtures))
	for _, fixture := range fixtures {
		tags := registry_dto.Tags{}
		tags.Set(registry_dto.TagType, "minified")
		tags.Set(registry_dto.TagEtag, fixture.etag)
		if fixture.encoding != "" {
			tags.Set(registry_dto.TagContentEncoding, fixture.encoding)
		}
		variants = append(variants, registry_dto.Variant{
			VariantID:    fixture.variantID,
			MimeType:     contentTypeCSS,
			StorageKey:   "store/theme/" + fixture.variantID,
			SizeBytes:    int64(len(fixture.body)),
			Status:       registry_dto.VariantStatusReady,
			MetadataTags: tags,
		})
		bodies[fixture.variantID] = fixture.body
	}
	artefact := &registry_dto.ArtefactMeta{
		ID:             "theme.css",
		Status:         registry_dto.VariantStatusReady,
		ActualVariants: variants,
	}
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			if id != artefact.ID {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return artefact, nil
		},
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(bodies[variant.VariantID])), nil
		},
	}
}

func TestServeStaticArtefactHandler_Failures(t *testing.T) {
	t.Parallel()

	config := staticArtefactConfig{
		artefactID:      "theme.css",
		defaultMimeType: contentTypeCSS,
		cacheMaxAge:     cacheControlMutableAsset,
		preferredType:   variantSource,
		useCompression:  false,
	}

	testCases := []struct {
		registry   *registry_domain.MockRegistryService
		name       string
		wantStatus int
	}{
		{
			name: "registry failure",
			registry: &registry_domain.MockRegistryService{
				GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
					return nil, errors.New("registry unavailable")
				},
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "artefact without a source variant",
			registry: &registry_domain.MockRegistryService{
				GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
					return &registry_dto.ArtefactMeta{ID: "theme.css"}, nil
				},
			},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "variant blob is missing",
			registry: &registry_domain.MockRegistryService{
				GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
					return &registry_dto.ArtefactMeta{
						ID:             "theme.css",
						ActualVariants: []registry_dto.Variant{{VariantID: variantSource}},
					}, nil
				},
				GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
					return nil, registry_domain.ErrBlobNotFound
				},
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "variant data cannot be read",
			registry: &registry_domain.MockRegistryService{
				GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
					return &registry_dto.ArtefactMeta{
						ID:             "theme.css",
						ActualVariants: []registry_dto.Variant{{VariantID: variantSource}},
					}, nil
				},
				GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
					return nil, errors.New("blob missing")
				},
			},
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			handler := serveStaticArtefactHandler(testCase.registry, config, "serveTest")
			recorder := serveRoute(t, handler, "/theme.css", nil)

			assert.Equal(t, testCase.wantStatus, recorder.Code)
		})
	}
}

func TestServeStaticArtefactHandler_WritesVariantHeaders(t *testing.T) {
	t.Parallel()

	tags := registry_dto.Tags{}
	tags.Set(registry_dto.TagEtag, `"theme-etag"`)
	tags.Set(registry_dto.TagMimeType, "text/css; charset=utf-8")
	tags.Set(registry_dto.TagContentEncoding, "br")
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return &registry_dto.ArtefactMeta{
				ID:             "theme.css",
				ActualVariants: []registry_dto.Variant{{VariantID: variantSource, SizeBytes: 4, MetadataTags: tags}},
			}, nil
		},
		GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("body")), nil
		},
	}

	handler := serveStaticArtefactHandler(registry, staticArtefactConfig{
		artefactID:      "theme.css",
		defaultMimeType: contentTypeCSS,
		cacheMaxAge:     cacheControlMutableAsset,
		preferredType:   variantSource,
		useCompression:  false,
	}, "serveTest")
	recorder := serveRoute(t, handler, "/theme.css", nil)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "body", recorder.Body.String())
	assert.Equal(t, "text/css; charset=utf-8", recorder.Header().Get(headerContentType))
	assert.Equal(t, "br", recorder.Header().Get(headerContentEncoding))
	assert.Equal(t, "4", recorder.Header().Get(headerContentLength))
	assert.Equal(t, cacheControlMutableAsset, recorder.Header().Get(headerCacheControl))
}

func pendingArtefactRegistry() *registry_domain.MockRegistryService {
	artefact := &registry_dto.ArtefactMeta{
		ID:     "images/photo.jpg",
		Status: registry_dto.VariantStatusPending,
	}
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			if id != artefact.ID {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return artefact, nil
		},
		GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("image-bytes")), nil
		},
	}
}

func mountArtefactRoute(t *testing.T, registry registry_domain.RegistryService, generator daemon_domain.OnDemandVariantGenerator) http.Handler {
	t.Helper()

	builder := &HTTPRouterBuilder{}
	t.Cleanup(builder.Close)
	router := chi.NewRouter()
	router.Get("/_piko/assets/*", builder.serveArtefact(registry, generator, false))
	return router
}

func TestServeArtefact_PendingArtefactGeneratesItsFirstVariant(t *testing.T) {
	t.Parallel()

	generator := &daemon_domain.MockOnDemandVariantGenerator{
		ParseProfileNameFunc: func(string) *daemon_domain.ParsedImageProfile {
			return &daemon_domain.ParsedImageProfile{}
		},
		GenerateVariantFunc: func(_ context.Context, _ *registry_dto.ArtefactMeta, profileName string) (*registry_dto.Variant, error) {
			return &registry_dto.Variant{VariantID: profileName, MimeType: "image/webp", StorageKey: "store/photo.webp"}, nil
		},
	}

	handler := mountArtefactRoute(t, pendingArtefactRegistry(), generator)
	recorder := serveRoute(t, handler, "/_piko/assets/images/photo.jpg?v=webp", nil)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, int64(1), generator.GenerateVariantCallCount.Load())
}

func TestServeArtefact_PendingArtefactAnswersUnavailableWhenGenerationFails(t *testing.T) {
	t.Parallel()

	generator := &daemon_domain.MockOnDemandVariantGenerator{
		ParseProfileNameFunc: func(string) *daemon_domain.ParsedImageProfile {
			return &daemon_domain.ParsedImageProfile{}
		},
		GenerateVariantFunc: func(context.Context, *registry_dto.ArtefactMeta, string) (*registry_dto.Variant, error) {
			return nil, errors.New("encoder crashed")
		},
	}

	handler := mountArtefactRoute(t, pendingArtefactRegistry(), generator)
	recorder := serveRoute(t, handler, "/_piko/assets/images/photo.jpg", nil)

	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

func TestServeArtefact_PendingArtefactWithoutAGeneratorAnswersUnavailable(t *testing.T) {
	t.Parallel()

	handler := mountArtefactRoute(t, pendingArtefactRegistry(), nil)
	recorder := serveRoute(t, handler, "/_piko/assets/images/photo.jpg", nil)

	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

func TestServeArtefact_ResolvesVariantsByArtefactID(t *testing.T) {
	t.Parallel()

	readyArtefact := &registry_dto.ArtefactMeta{
		ID:     "images/logo.png",
		Status: registry_dto.VariantStatusReady,
		ActualVariants: []registry_dto.Variant{
			{VariantID: variantSource, MimeType: "image/png", StorageKey: "store/logo.png", Status: registry_dto.VariantStatusReady},
		},
	}
	noSourceArtefact := &registry_dto.ArtefactMeta{
		ID:             "images/empty.png",
		Status:         registry_dto.VariantStatusReady,
		ActualVariants: []registry_dto.Variant{{VariantID: "thumb", StorageKey: "store/empty-thumb.png", Status: registry_dto.VariantStatusReady}},
	}
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			switch id {
			case readyArtefact.ID:
				return readyArtefact, nil
			case noSourceArtefact.ID:
				return noSourceArtefact, nil
			default:
				return nil, registry_domain.ErrArtefactNotFound
			}
		},
		FindArtefactByVariantStorageKeyFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return nil, registry_domain.ErrArtefactNotFound
		},
		GetVariantDataFunc: func(context.Context, *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("image-bytes")), nil
		},
	}
	generator := &daemon_domain.MockOnDemandVariantGenerator{
		ParseProfileNameFunc: func(string) *daemon_domain.ParsedImageProfile { return nil },
	}
	handler := mountArtefactRoute(t, registry, generator)

	testCases := []struct {
		name       string
		target     string
		wantStatus int
	}{
		{name: "an unknown variant falls back to the source", target: "/_piko/assets/images/logo.png?v=huge", wantStatus: http.StatusOK},
		{name: "an artefact without a source variant is not found", target: "/_piko/assets/images/empty.png", wantStatus: http.StatusNotFound},
		{name: "an unknown artefact is not found", target: "/_piko/assets/images/missing.png", wantStatus: http.StatusNotFound},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			recorder := serveRoute(t, handler, testCase.target, nil)

			assert.Equal(t, testCase.wantStatus, recorder.Code)
		})
	}
}

func TestServeArtefact_TypeScriptAssetServesItsJavaScriptOutput(t *testing.T) {
	t.Parallel()

	tsArtefact := &registry_dto.ArtefactMeta{
		ID:     "lib/util.js",
		Status: registry_dto.VariantStatusReady,
		ActualVariants: []registry_dto.Variant{
			{VariantID: variantSource, MimeType: "video/mp2t", StorageKey: "store/util.ts", Status: registry_dto.VariantStatusReady},
			{VariantID: variantTranspiledJS, MimeType: "application/javascript", StorageKey: "store/util.js", Status: registry_dto.VariantStatusReady},
		},
	}
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			if id == tsArtefact.ID {
				return tsArtefact, nil
			}
			return nil, registry_domain.ErrArtefactNotFound
		},
		FindArtefactByVariantStorageKeyFunc: func(context.Context, string) (*registry_dto.ArtefactMeta, error) {
			return nil, registry_domain.ErrArtefactNotFound
		},
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(variant.VariantID)), nil
		},
	}
	generator := &daemon_domain.MockOnDemandVariantGenerator{
		ParseProfileNameFunc: func(string) *daemon_domain.ParsedImageProfile { return nil },
	}
	handler := mountArtefactRoute(t, registry, generator)

	recorder := serveRoute(t, handler, "/_piko/assets/lib/util.js", nil)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "application/javascript", recorder.Header().Get("Content-Type"))
	assert.Equal(t, variantTranspiledJS, recorder.Body.String(), "a module import gets the JavaScript, not the TypeScript source")

	recorder = serveRoute(t, handler, "/_piko/assets/lib/util.js?v=source", nil)
	assert.Equal(t, variantSource, recorder.Body.String(), "the source stays reachable by name")
}

func versionedBundleURL(fileName string) string {
	return "/_piko/dist/" + versionSegmentFor(fileName) + "/" + fileName
}

func versionSegmentFor(fileName string) string {
	if daemon_frontend.HasBuildVariants(fileName) {
		return daemon_frontend.CoreRuntimeBuildDevelopment.RuntimeVersion()
	}
	return daemon_frontend.RuntimeVersion()
}

func TestSetupBaseMiddleware_ForceHTTPSRedirectsToPublicDomain(t *testing.T) {
	t.Parallel()

	router := chi.NewRouter()
	builder := &HTTPRouterBuilder{}
	require.NoError(t, builder.setupBaseMiddleware(router, &daemon_domain.RouterConfig{
		ForceHTTPS:      true,
		PublicDomain:    "example.com",
		RobotsTxtBlock:  []byte("User-agent: *\nDisallow: /\n"),
		SecurityHeaders: security_dto.SecurityHeadersValues{Enabled: true},
	}, security_dto.CSPRuntimeConfig{}))
	router.Get("/page", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://evil.test/page", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusMovedPermanently, recorder.Code)
	assert.Equal(t, "https://example.com/page", recorder.Header().Get("Location"))
}

func TestSetupBaseMiddleware_RejectsInvalidRedirectSettings(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		config daemon_domain.RouterConfig
	}{
		{
			name: "invalid trusted proxy",
			config: daemon_domain.RouterConfig{
				ForceHTTPS: true,
				RateLimit:  security_dto.RateLimitValues{TrustedProxies: []string{"not-a-cidr"}},
			},
		},
		{
			name:   "invalid public domain",
			config: daemon_domain.RouterConfig{ForceHTTPS: true, PublicDomain: "https://example.com"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			builder := &HTTPRouterBuilder{}
			err := builder.setupBaseMiddleware(chi.NewRouter(), &tc.config, security_dto.CSPRuntimeConfig{})
			assert.Error(t, err)
		})
	}
}

func TestSetupBaseMiddleware_InvalidPublicDomainIgnoredWithoutForceHTTPS(t *testing.T) {
	t.Parallel()

	builder := &HTTPRouterBuilder{}
	err := builder.setupBaseMiddleware(chi.NewRouter(), &daemon_domain.RouterConfig{PublicDomain: "https://example.com"}, security_dto.CSPRuntimeConfig{})
	assert.NoError(t, err)
}

func TestEncodedVariantReaders_ServeTheBasesOwnLineageOverGeneratedLayers(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(20261210, 11))
	for range generatedEncodingCases {
		data := make([]byte, generatedEncodingBytes)
		for position := range data {
			data[position] = byte(random.UintN(256))
		}
		assertEncodedReadersServeTheBasesLineage(t, data)
	}
}

func FuzzEncodedVariantReaders_ServeTheBasesOwnLineage(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 0, 0, 2, 0, 0, 0, 1, 2, 3, 0, 0, 0, 1, 0, 2, 0, 1})
	f.Add([]byte{2, 1, 2, 1, 0, 0, 1, 0, 0, 0, 0, 0, 2, 0, 0, 0, 1, 1, 0, 4, 1, 0, 0})
	f.Add([]byte{3, 0, 3, 0, 1, 2, 0, 0, 3, 1, 1, 2, 0, 0, 0, 0, 2, 5, 9, 1, 0, 2, 7, 4, 1, 0, 0, 6})
	f.Add([]byte("a cached page rendered twice with a compressed body from the first render"))

	f.Fuzz(func(t *testing.T, data []byte) {
		assertEncodedReadersServeTheBasesLineage(t, data)
	})
}

func assertEncodedReadersServeTheBasesLineage(t *testing.T, data []byte) {
	t.Helper()
	artefact := variantlayers.Generate(data)
	for _, acceptEncoding := range acceptEncodings {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/asset", nil)
		request.Header.Set(headerAcceptEncoding, acceptEncoding)
		for _, id := range variantlayers.VariantIDs(artefact) {
			base := artefact.ServableVariantByID(id, "")
			served := findBestCompressedVariant(request, artefact, base)
			if base == nil {
				assert.Nil(t, served, "nothing is served for a missing %q (input %v)", id, data)
				continue
			}
			assertServesBaseOrItsEncoding(t, data, artefact, base, served, "asset "+id+" with "+acceptEncoding)
		}

		source := artefact.ServableVariantByID(variantSource, "")
		page := selectBestVariantForRequest(artefact, acceptEncoding)
		if source == nil || page.variant == nil {
			continue
		}
		if page.variantName == variantSource {
			assert.Same(t, source, page.variant, "the page cache serves the registry's servable source (input %v)", data)
			continue
		}
		assertServesBaseOrItsEncoding(t, data, artefact, source, page.variant, "cached page with "+acceptEncoding)
	}
}

func assertServesBaseOrItsEncoding(
	t *testing.T,
	data []byte,
	artefact *registry_dto.ArtefactMeta,
	base *registry_dto.Variant,
	served *registry_dto.Variant,
	label string,
) {
	t.Helper()
	require.NotNil(t, served, "%s serves something (input %v)", label, data)
	if served == base {
		return
	}
	encoding := served.MetadataTags.Get(registry_dto.TagContentEncoding)
	legacy := served.VariantID == base.VariantID+"_"+variantlayers.EncodingBrotli || served.VariantID == base.VariantID+"_"+variantlayers.EncodingGzip
	assert.True(t, encoding != "" || legacy, "%s served %s, which is not an encoding (input %v)", label, served.StorageKey, data)
	if served.Transform.ParentVariantID == "" {
		return
	}
	assert.Equal(t, registry_dto.VariantStatusReady, served.Status, "%s served a %s encoding (input %v)", label, served.Status, data)
	assert.True(t, variantlayers.DescendsFrom(artefact, served, base),
		"%s served %s, which compresses another chain than the base %s (input %v)", label, served.StorageKey, base.StorageKey, data)
}

func TestHotEditServesTheEditInEveryEncoding(t *testing.T) {
	t.Parallel()

	artefact, chains := hotEditedComponentArtefact()
	cases := []struct {
		acceptEncoding string
		wantStorageKey string
		requested      registry_dto.Variant
	}{
		{requested: chains.runtime[1], acceptEncoding: "identity", wantStorageKey: chains.runtime[1].StorageKey},
		{requested: chains.runtime[1], acceptEncoding: "gzip", wantStorageKey: chains.runtime[3].StorageKey},
		{requested: chains.runtime[1], acceptEncoding: "br", wantStorageKey: chains.runtime[4].StorageKey},
		{requested: chains.build[1], acceptEncoding: "identity", wantStorageKey: chains.build[1].StorageKey},
		{requested: chains.build[1], acceptEncoding: "gzip", wantStorageKey: chains.build[3].StorageKey},
		{requested: chains.build[1], acceptEncoding: "br", wantStorageKey: chains.build[4].StorageKey},
	}

	for _, testCase := range cases {
		served := serveForTest(t, artefact, &testCase.requested, testCase.acceptEncoding)
		assert.Equal(t, testCase.wantStorageKey, served,
			"%s requested with Accept-Encoding %q", testCase.requested.StorageKey, testCase.acceptEncoding)
	}
}

func TestServeVariantResponse_FallsBackWhenACompressedBlobIsMissing(t *testing.T) {
	t.Parallel()

	artefact, chains := hotEditedComponentArtefact()
	requested := chains.runtime[1]
	compressed := chains.runtime[4].StorageKey
	status, body := serveWithMissingBlobs(t, artefact, &requested, "br", map[string]bool{compressed: true})

	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, requested.StorageKey, body, "the uncompressed variant answers when the brotli blob was collected")
}

func TestServeVariantResponse_AnswersNotFoundWhenEveryBlobIsMissing(t *testing.T) {
	t.Parallel()

	artefact, chains := hotEditedComponentArtefact()
	requested := chains.runtime[1]
	missing := map[string]bool{chains.runtime[4].StorageKey: true, requested.StorageKey: true}
	status, _ := serveWithMissingBlobs(t, artefact, &requested, "br", missing)

	assert.Equal(t, http.StatusNotFound, status, "a missing blob is a 404 a reload recovers from, never a 500")
}

func serveWithMissingBlobs(
	t *testing.T,
	artefact *registry_dto.ArtefactMeta,
	requested *registry_dto.Variant,
	acceptEncoding string,
	missing map[string]bool,
) (int, string) {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+requested.StorageKey, nil)
	request.Header.Set("Accept-Encoding", acceptEncoding)
	recorder := httptest.NewRecorder()
	registryService := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			if missing[variant.StorageKey] {
				return nil, fmt.Errorf("retrieving variant %q data: %w", variant.VariantID, registry_domain.ErrBlobNotFound)
			}
			return io.NopCloser(strings.NewReader(variant.StorageKey)), nil
		},
	}
	_, span := noop.NewTracerProvider().Tracer("test").Start(t.Context(), "serve")
	serveVariantResponse(t.Context(), variantResolutionContext{
		span: span, w: recorder, r: request, registryService: registryService, foundByStorageKey: true,
	}, artefact, requested)
	return recorder.Code, recorder.Body.String()
}

func serveForTest(t *testing.T, artefact *registry_dto.ArtefactMeta, requested *registry_dto.Variant, acceptEncoding string) string {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/_piko/assets/"+requested.StorageKey, nil)
	request.Header.Set("Accept-Encoding", acceptEncoding)
	recorder := httptest.NewRecorder()
	registryService := &registry_domain.MockRegistryService{
		GetVariantDataFunc: func(_ context.Context, variant *registry_dto.Variant) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(variant.StorageKey)), nil
		},
	}
	_, span := noop.NewTracerProvider().Tracer("test").Start(t.Context(), "serve")
	serveVariantResponse(t.Context(), variantResolutionContext{
		span:              span,
		w:                 recorder,
		r:                 request,
		registryService:   registryService,
		foundByStorageKey: true,
	}, artefact, requested)
	return recorder.Body.String()
}

func hotEditedComponentArtefact() (*registry_dto.ArtefactMeta, hotEditChains) {
	generatedAt := time.Date(2026, 12, 10, 6, 8, 1, 0, time.UTC)
	editedAt := generatedAt.Add(10 * time.Second)
	build := hotEditChain("one", registry_dto.ProducerBuild, "unversioned", generatedAt)
	runtime := hotEditChain("hot", registry_dto.ProducerRuntime, "", editedAt)
	artefact := &registry_dto.ArtefactMeta{
		ID: "app/components/pp-button.pkc",
		ActualVariants: []registry_dto.Variant{
			runtime[0], build[0], build[1], build[2], build[3], build[4],
			runtime[1], runtime[2], runtime[3], runtime[4],
		},
	}
	return artefact, hotEditChains{build: build, runtime: runtime}
}

func hotEditChain(label string, producer registry_dto.VariantProducer, release string, createdAt time.Time) [5]registry_dto.Variant {
	variant := func(id, parentID, parentHash string, kind registry_dto.VariantKind, tags map[string]string) registry_dto.Variant {
		return registry_dto.Variant{
			CreatedAt:        createdAt,
			MetadataTags:     registry_dto.TagsFromMap(tags),
			VariantID:        id,
			StorageKey:       "generated/pp-button_" + label + "_" + id,
			StorageBackendID: "local_disk_cache",
			ContentHash:      label + "-" + id,
			Status:           registry_dto.VariantStatusReady,
			BuildRelease:     release,
			Kind:             kind,
			Producer:         producer,
			Transform:        registry_dto.VariantTransform{ParentVariantID: parentID, ParentContentHash: parentHash},
		}
	}
	source := variant("source", "", "", registry_dto.KindSource, map[string]string{"type": "source"})
	compiled := variant("compiled_js", "source", source.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "component-js", "role": "entrypoint", "tagName": "pp-button"})
	minified := variant("minified", "compiled_js", compiled.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "minified-js"})
	gzip := variant("gzip", "minified", minified.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "compressed-js", "contentEncoding": "gzip"})
	brotli := variant("br", "minified", minified.ContentHash, registry_dto.KindDerived,
		map[string]string{"type": "compressed-js", "contentEncoding": "br"})
	return [5]registry_dto.Variant{source, compiled, minified, gzip, brotli}
}

func TestVideoRoutesServeTheRenditionOfTheServedSource(t *testing.T) {
	t.Parallel()

	registry := layeredVideoRegistry()
	handler := mountStaticRoutes(t, &daemon_domain.RouterConfig{ArtefactServePath: "/_piko/assets"}, registry)

	playlist := serveRoute(t, handler, "/_piko/video/intro/720p/manifest.m3u8", nil)
	require.Equal(t, http.StatusOK, playlist.Code)
	assert.Contains(t, playlist.Body.String(), "seg-runtime.ts")
	assert.NotContains(t, playlist.Body.String(), "seg-build.ts")

	segment := serveRoute(t, handler, "/_piko/video/intro/720p/seg-runtime.ts", nil)
	assert.Equal(t, http.StatusOK, segment.Code, "the served playlist's segment must be found")
	assert.Equal(t, "runtime/hls_720p:seg-runtime.ts", segment.Body.String())
}

func layeredVideoRegistry() *registry_domain.MockRegistryService {
	uploadedAt := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	rendition := func(label, parentHash string, producer registry_dto.VariantProducer, createdAt time.Time) registry_dto.Variant {
		return registry_dto.Variant{
			CreatedAt:   createdAt,
			VariantID:   hlsVariantPrefix + "720p",
			StorageKey:  label + "/" + hlsVariantPrefix + "720p",
			ContentHash: label + "-720p",
			Status:      registry_dto.VariantStatusReady,
			Kind:        registry_dto.KindDerived,
			Producer:    producer,
			Transform:   registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: parentHash},
			Chunks: []registry_dto.VariantChunk{
				{ChunkID: "seg-" + label + ".ts", MimeType: "video/mp2t", DurationSeconds: new(6.0), SizeBytes: 1},
			},
		}
	}
	artefact := &registry_dto.ArtefactMeta{
		ID:              "videos/intro.mp4",
		DesiredProfiles: []registry_dto.NamedProfile{{Name: hlsVariantPrefix + "720p"}},
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source", StorageKey: "runtime/source", ContentHash: "runtime-source", Kind: registry_dto.KindSource,
				Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerRuntime, CreatedAt: uploadedAt},
			{VariantID: "source", StorageKey: "build/source", ContentHash: "build-source", Kind: registry_dto.KindSource,
				Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerBuild, BuildRelease: "rel-2", CreatedAt: uploadedAt},
			rendition("runtime", "runtime-source", registry_dto.ProducerRuntime, uploadedAt.Add(time.Minute)),
			rendition("build", "build-source", registry_dto.ProducerBuild, uploadedAt.Add(time.Hour)),
		},
	}
	return &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, id string) (*registry_dto.ArtefactMeta, error) {
			if id != "intro" {
				return nil, registry_domain.ErrArtefactNotFound
			}
			return artefact, nil
		},
		GetVariantChunkFunc: func(_ context.Context, variant *registry_dto.Variant, chunkID string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(variant.StorageKey + ":" + chunkID)), nil
		},
	}
}

func TestBackgroundGenerationRebuildsAnOutdatedVariant(t *testing.T) {
	t.Parallel()

	generatedAt := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	artefact := &registry_dto.ArtefactMeta{
		ID: "images/hero.png",
		ActualVariants: []registry_dto.Variant{
			{VariantID: "source", StorageKey: "runtime/source.png", ContentHash: "runtime-source", Kind: registry_dto.KindSource,
				Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerRuntime, CreatedAt: generatedAt.Add(time.Hour)},
			{VariantID: "image_w480_webp", StorageKey: "old/w480.webp", ContentHash: "old-w480", Kind: registry_dto.KindDerived,
				Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerRuntime, CreatedAt: generatedAt,
				Transform: registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "replaced-source"}},
			{VariantID: "image_w960_webp", StorageKey: "new/w960.webp", ContentHash: "new-w960", Kind: registry_dto.KindDerived,
				Status: registry_dto.VariantStatusReady, Producer: registry_dto.ProducerRuntime, CreatedAt: generatedAt.Add(time.Hour),
				Transform: registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "runtime-source"}},
		},
	}
	registry := &registry_domain.MockRegistryService{
		GetArtefactFunc: func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) { return artefact, nil },
	}
	var generated []string
	generator := &daemon_domain.MockOnDemandVariantGenerator{
		GenerateVariantFunc: func(_ context.Context, _ *registry_dto.ArtefactMeta, profileName string) (*registry_dto.Variant, error) {
			generated = append(generated, profileName)
			return &registry_dto.Variant{VariantID: profileName}, nil
		},
	}

	generateMissingVariants(t.Context(), registry, generator, artefact, []string{"image_w480_webp", "image_w960_webp"})

	assert.Equal(t, []string{"image_w480_webp"}, generated,
		"only the variant made from the replaced source is regenerated")
}

const (
	// coreURLPath is the URL the framework core is served at.
	coreURLPath = daemon_frontend.CoreServeURL
)

// coreResponse holds the parts of a response for the core's URL that the tests check.
type coreResponse struct {
	// encoding is the Content-Encoding header.
	encoding string

	// cacheControl is the Cache-Control header.
	cacheControl string

	// vary is the Vary header.
	vary string

	// etag is the ETag header.
	etag string

	// contentType is the Content-Type header.
	contentType string

	// body holds the response body as sent, without decompression.
	body []byte

	// status is the HTTP status code.
	status int
}

func variantAssets(t *testing.T, minified bool) *daemon_frontend.FrameworkAssets {
	t.Helper()
	assets := daemon_frontend.NewFrameworkAssets(minified, daemon_frontend.ContentAddressed)
	require.NoError(t, assets.InitAssetStore(t.Context()))
	assets.SetSRIEnabled(true)
	return assets
}

// fetchCore requests the core's URL with the given Accept-Encoding and returns the
// response as sent, without transparent decompression.
func fetchCore(t *testing.T, serverURL, acceptEncoding string) coreResponse {
	t.Helper()

	return fetchFrontend(t, serverURL, http.MethodGet, coreURLPath, map[string]string{"Accept-Encoding": acceptEncoding})
}

// fetchFrontend sends a request to urlPath with the given headers and returns the
// response as sent, without transparent decompression.
func fetchFrontend(t *testing.T, serverURL, method, urlPath string, headers map[string]string) coreResponse {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), method, serverURL+urlPath, nil)
	require.NoError(t, err)
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	t.Cleanup(client.CloseIdleConnections)

	response, err := client.Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	return coreResponse{
		encoding:     response.Header.Get("Content-Encoding"),
		cacheControl: response.Header.Get("Cache-Control"),
		vary:         response.Header.Get("Vary"),
		etag:         response.Header.Get("ETag"),
		contentType:  response.Header.Get("Content-Type"),
		body:         body,
		status:       response.StatusCode,
	}
}

// mustGetAsset returns the embedded asset at assetPath, failing the test when it is
// missing.
func mustGetAsset(t *testing.T, assetPath string) *daemon_frontend.EmbeddedAsset {
	t.Helper()

	asset, found := testFrontendAssets.GetAsset(t.Context(), assetPath)
	require.True(t, found, "missing embedded asset %s", assetPath)
	return asset
}

// decodeBrotli decompresses a Brotli-encoded body.
func decodeBrotli(t *testing.T, body []byte) []byte {
	t.Helper()

	decoded, err := io.ReadAll(brotli.NewReader(bytes.NewReader(body)))
	require.NoError(t, err)
	return decoded
}

// decodeGzip decompresses a gzip-encoded body.
func decodeGzip(t *testing.T, body []byte) []byte {
	t.Helper()

	reader, err := gzip.NewReader(bytes.NewReader(body))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	return decoded
}

func TestServeArtefact_RetainedStorageKeyKeepsExactBytes(t *testing.T) {
	t.Parallel()
	const old = "generated/bundle_old.js"
	registry := contentAddressedRegistry(old, "application/javascript", "")
	artifact, err := registry.FindArtefactByVariantStorageKeyFunc(t.Context(), old)
	require.NoError(t, err)
	artifact.ActualVariants[0].ContentHash = "old"
	newer := artifact.ActualVariants[0]
	newer.ContentHash = "new"
	newer.StorageKey = "generated/bundle_new.js"
	artifact.ActualVariants = append([]registry_dto.Variant{newer}, artifact.ActualVariants...)
	encoded := registry_dto.Variant{VariantID: "source_br", StorageKey: "new.br",
		Transform: registry_dto.VariantTransform{ParentVariantID: "source", ParentContentHash: "new"}}
	encoded.MetadataTags.Set(registry_dto.TagContentEncoding, "br")
	artifact.ActualVariants = append(artifact.ActualVariants, encoded)
	registry.GetVariantDataFunc = func(_ context.Context, v *registry_dto.Variant) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(v.StorageKey)), nil
	}
	handler := mountProdAssetHandler(t, registry)
	for _, encoding := range []string{"identity", "br"} {
		req := httptest.NewRequest(http.MethodGet, "/_piko/assets/"+old, nil)
		req.Header.Set(headerAcceptEncoding, encoding)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, old, rec.Body.String())
		assert.Empty(t, rec.Header().Get(headerContentEncoding))
	}
}

// newFrontendServerWithAssets serves the framework routes for assets with the core runtime
// build that matches their selection, as the container wires them, without a runtime
// version, so only content-addressed and unversioned URLs answer.
func newFrontendServerWithAssets(t *testing.T, assets *daemon_frontend.FrameworkAssets, build daemon_frontend.CoreRuntimeBuild) *httptest.Server {
	t.Helper()

	router := chi.NewRouter()
	mountFrameworkRoutes(router, daemon_frontend.DefaultDistPath,
		newEmbeddedFrontendHandler("", cacheControlImmutable, build, assets))
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server
}

// buildFor returns the core runtime build whose selection variantAssets(minified) makes.
func buildFor(minified bool) daemon_frontend.CoreRuntimeBuild {
	if minified {
		return daemon_frontend.CoreRuntimeBuildProduction
	}
	return daemon_frontend.CoreRuntimeBuildDevelopment
}

func TestConfiguredFrameworkMountServesCompiledSpecifiers(t *testing.T) {
	assets := daemon_frontend.NewFrameworkAssetsAt(true, daemon_frontend.ContentAddressed, "/static/scripts")
	require.NoError(t, assets.InitAssetStore(t.Context()))
	router := chi.NewRouter()
	mountFrameworkRoutes(router, "/static/scripts/",
		newEmbeddedFrontendHandler("", cacheControlImmutable, daemon_frontend.CoreRuntimeBuildProduction, assets))
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	const stable = daemon_frontend.CoreServeURL
	target := assets.PageURL(stable)
	require.True(t, strings.HasPrefix(target, "/static/scripts/"), "the immutable URL is under the configured mount: %s", target)
	alias := fetchFrontend(t, server.URL, http.MethodGet, stable, map[string]string{"Accept-Encoding": "identity"})
	immutable := fetchFrontend(t, server.URL, http.MethodGet, target, map[string]string{"Accept-Encoding": "identity"})
	require.Equal(t, http.StatusOK, alias.status)
	require.Equal(t, http.StatusOK, immutable.status)
	require.Equal(t, alias.body, immutable.body, "the compiled specifier and the page's immutable URL send the same bytes")
	require.Equal(t, cacheControlNoCache, alias.cacheControl)
	require.Equal(t, cacheControlImmutable, immutable.cacheControl)
}

// Every immutable URL keeps its bytes and ETag whichever build the server selects.
func TestImmutableFrameworkVariants(t *testing.T) {
	for _, minified := range []bool{false, true} {
		server := newFrontendServerWithAssets(t, variantAssets(t, minified), buildFor(minified))
		for _, bundle := range daemon_frontend.FrameworkVariants() {
			response := fetchFrontend(t, server.URL, http.MethodGet, bundle.ImmutableURL, map[string]string{"Accept-Encoding": "identity"})
			require.Equal(t, http.StatusOK, response.status, bundle.ImmutableURL)
			require.Equal(t, bundle.Integrity, daemon_frontend.ComputeSRIHash(response.body), bundle.ImmutableURL)
			require.Equal(t, cacheControlImmutable, response.cacheControl)
			cached := fetchFrontend(t, server.URL, http.MethodGet, bundle.ImmutableURL, map[string]string{"Accept-Encoding": "identity", "If-None-Match": response.etag})
			require.Equal(t, http.StatusNotModified, cached.status)
			require.Equal(t, cacheControlImmutable, cached.cacheControl)
		}
		missing := fetchFrontend(t, server.URL, http.MethodGet, "/_piko/dist/ppframework.core.0000000000000000.es.js", nil)
		require.Equal(t, http.StatusNotFound, missing.status)
	}
}

// TestServeEmbeddedFrontendRequests checks the handler's answers for HEAD requests,
// module bundles, unknown files and paths that try to leave the embedded directory.
func TestServeEmbeddedFrontendRequests(t *testing.T) {
	server := newFrontendServerWithAssets(t, variantAssets(t, false), daemon_frontend.CoreRuntimeBuildDevelopment)

	testCases := []struct {
		name             string
		method           string
		urlPath          string
		wantCacheControl string
		wantStatus       int
		wantBody         bool
	}{
		{name: "HEAD on the core sends headers only", method: http.MethodHead, urlPath: coreURLPath,
			wantStatus: http.StatusOK, wantCacheControl: cacheControlNoCache, wantBody: false},
		{name: "module bundle revalidates", method: http.MethodGet, urlPath: "/_piko/dist/ppframework.components.es.js",
			wantStatus: http.StatusOK, wantCacheControl: cacheControlNoCache, wantBody: true},
		{name: "unknown file is not found", method: http.MethodGet, urlPath: "/_piko/dist/ppframework.core.unknown.es.js",
			wantStatus: http.StatusNotFound, wantBody: true},
		{name: "encoded parent path is not found", method: http.MethodGet, urlPath: "/_piko/dist/..%2F..%2Fgo.mod",
			wantStatus: http.StatusNotFound, wantBody: true},
		{name: "parent path inside the directory is not found", method: http.MethodGet,
			urlPath: "/_piko/dist/x/../../built/ppframework.core.es.js.sri", wantStatus: http.StatusNotFound, wantBody: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			response := fetchFrontend(t, server.URL, testCase.method, testCase.urlPath, map[string]string{"Accept-Encoding": "identity"})

			assert.Equal(t, testCase.wantStatus, response.status)
			if testCase.wantCacheControl != "" {
				assert.Equal(t, testCase.wantCacheControl, response.cacheControl)
			}
			if !testCase.wantBody {
				assert.Empty(t, response.body)
			}
		})
	}
}

// TestServeEmbeddedFrontendRevalidatesAfterVariantSwitch checks that a browser holding
// the other build's ETag gets the new bytes rather than a 304, so it never runs a cached
// core whose integrity hash no longer matches the page.
func TestServeEmbeddedFrontendRevalidatesAfterVariantSwitch(t *testing.T) {
	server := newFrontendServerWithAssets(t, variantAssets(t, false), daemon_frontend.CoreRuntimeBuildDevelopment)
	previous := fetchFrontend(t, server.URL, http.MethodGet, coreURLPath, map[string]string{"Accept-Encoding": "identity"})
	require.Equal(t, http.StatusOK, previous.status)

	notModified := fetchFrontend(t, server.URL, http.MethodGet, coreURLPath, map[string]string{
		"Accept-Encoding": "identity",
		"If-None-Match":   previous.etag,
	})
	assert.Equal(t, http.StatusNotModified, notModified.status, "an unchanged build revalidates to a 304")
	assert.Contains(t, notModified.vary, "Accept-Encoding", "a 304 must carry the same Vary header as the full response")

	server = newFrontendServerWithAssets(t, variantAssets(t, true), daemon_frontend.CoreRuntimeBuildProduction)
	switched := fetchFrontend(t, server.URL, http.MethodGet, coreURLPath, map[string]string{
		"Accept-Encoding": "identity",
		"If-None-Match":   previous.etag,
	})
	assert.Equal(t, http.StatusOK, switched.status, "the old build's ETag must not match the new build")
	assert.NotEqual(t, previous.etag, switched.etag)
	assert.True(t, bytes.Equal(mustGetAsset(t, "built/ppframework.core.min.es.js").Content, switched.body))
}

// TestServeEmbeddedFrontendServesSelectedCore checks that the core's URL serves the build
// the run mode selects, in every encoding, with that build's ETag, and that the integrity
// hash rendered pages use is the hash of the bytes served.
func TestServeEmbeddedFrontendServesSelectedCore(t *testing.T) {
	testCases := []struct {
		name          string
		expectedAsset string
		minified      bool
	}{
		{name: "unminified core in development", minified: false, expectedAsset: daemon_frontend.CoreAssetPath},
		{name: "production core in production", minified: true, expectedAsset: "built/ppframework.core.min.es.js"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assets := variantAssets(t, testCase.minified)
			server := newFrontendServerWithAssets(t, assets, buildFor(testCase.minified))

			expected := mustGetAsset(t, testCase.expectedAsset)

			identity := fetchCore(t, server.URL, "identity")
			assert.Equal(t, http.StatusOK, identity.status)
			assert.Empty(t, identity.encoding)
			assert.Equal(t, expected.ETag, identity.etag)
			assert.Equal(t, expected.MimeType, identity.contentType)
			assert.Equal(t, cacheControlNoCache, identity.cacheControl)
			assert.True(t, bytes.Equal(expected.Content, identity.body), "identity body is not %s", testCase.expectedAsset)

			brotliResponse := fetchCore(t, server.URL, "br, gzip")
			assert.Equal(t, "br", brotliResponse.encoding)
			assert.Equal(t, mustGetAsset(t, testCase.expectedAsset+".br").ETag, brotliResponse.etag)
			assert.True(t, bytes.Equal(expected.Content, decodeBrotli(t, brotliResponse.body)), "brotli body does not decode to %s", testCase.expectedAsset)

			gzipResponse := fetchCore(t, server.URL, "gzip")
			assert.Equal(t, "gzip", gzipResponse.encoding)
			assert.Equal(t, mustGetAsset(t, testCase.expectedAsset+".gz").ETag, gzipResponse.etag)
			assert.True(t, bytes.Equal(expected.Content, decodeGzip(t, gzipResponse.body)), "gzip body does not decode to %s", testCase.expectedAsset)

			assert.Equal(t, daemon_frontend.ComputeSRIHash(identity.body), assets.GetSRIHash(daemon_frontend.CoreAssetPath),
				"the core's SRI hash must be the hash of the bytes served at its URL")
		})
	}
}
