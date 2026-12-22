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

//go:build !js

package daemon_frontend

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// EmbeddedFrontendTemplates contains the built frontend assets.
	//
	// Source maps are embedded only in their gzip form and expanded on first identity access.
	//go:embed built/*.js built/*.br built/*.gz built/*.etag built/*.sri
	EmbeddedFrontendTemplates embed.FS
)

// EmbeddedAsset represents a cached frontend asset with its metadata.
type EmbeddedAsset struct {
	// ETag is the entity tag used for cache validation with If-None-Match headers.
	ETag string

	// MimeType is the MIME type used for the Content-Type header.
	MimeType string

	// Encoding is the content encoding (e.g. "br", "gzip") or empty if uncompressed.
	Encoding string

	// Content holds the raw bytes of the embedded asset.
	Content []byte

	// Embedded is true when the asset is one of the framework bundles built into the binary,
	// whose bytes the runtime version fingerprints.
	//
	// Only these may be served under a versioned URL. Custom modules registered at startup
	// change with each app release, so they are false.
	Embedded bool
}

// InitAssetStore sets up the in-memory asset cache by walking the embedded filesystem and
// loading all assets with their ETags and MIME types.
//
// Returns error when the embedded filesystem cannot be walked.
func (assets *FrameworkAssets) InitAssetStore(ctx context.Context) error {
	ctx, span, l := logger().Span(ctx, "InitEmbeddedAssetCache",
		logger_domain.String(logger_domain.FieldStrComponent, "EmbeddedAssetCache"),
	)
	defer span.End()

	metrics().assetCacheInitCount.Add(ctx, 1)
	l.Internal(ctx, "Initialising embedded asset cache via init()...")

	store := make(map[string]*EmbeddedAsset)

	err := l.RunInSpan(ctx, "WalkEmbeddedFS", func(ctx context.Context) error {
		return fs.WalkDir(EmbeddedFrontendTemplates, "built", func(assetPath string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("walking embedded asset path %q: %w", assetPath, err)
			}
			if d.IsDir() || strings.HasSuffix(assetPath, ".etag") || strings.HasSuffix(assetPath, ".sri") || strings.HasSuffix(assetPath, ".map.gz") {
				return nil
			}

			asset, loadErr := loadEmbeddedAsset(ctx, assetPath)
			if loadErr != nil {
				return nil
			}
			store[assetPath] = asset
			return nil
		})
	})

	if err != nil {
		metrics().assetCacheInitErrorCount.Add(ctx, 1)
		l.ReportError(ctx, span, err, "Failed to walk embedded filesystem to build asset cache")
		return fmt.Errorf("walking embedded filesystem to build asset cache: %w", err)
	}

	previousSize := assets.replaceEmbeddedAssets(store)

	assets.populateSRIHashes(ctx, store)

	if versionErr := runtimeVersionError(); versionErr != nil {
		l.Warn(ctx, "Cannot compute the framework runtime version, so pages will use unversioned bundle URLs",
			logger_domain.Error(versionErr),
		)
	}

	metrics().assetCacheSize.Add(ctx, int64(len(store)-previousSize))
	l.Internal(ctx, "Embedded asset cache initialised successfully",
		logger_domain.Int("itemCount", len(store)),
	)

	return nil
}

// replaceEmbeddedAssets swaps in a freshly loaded set of embedded assets. Assets that
// are not embedded, such as modules added by RegisterCustomModule, are carried over so a
// second InitAssetStore call does not drop them.
//
// Takes store (map[string]*EmbeddedAsset) which holds the embedded assets; the carried
// over assets are added to it.
//
// Returns int which is the number of assets in the store before the swap.
func (assets *FrameworkAssets) replaceEmbeddedAssets(store map[string]*EmbeddedAsset) int {
	assets.assetStoreWriteMu.Lock()
	defer assets.assetStoreWriteMu.Unlock()

	previousSize := 0
	if current := assets.assetStore.Load(); current != nil {
		previousSize = len(*current)
		for assetPath, asset := range *current {
			if _, embedded := store[assetPath]; !embedded {
				store[assetPath] = asset
			}
		}
	}
	assets.assetStore.Store(&store)
	return previousSize
}

// populateSRIHashes computes and stores SRI hashes for uncompressed, non-source-map
// assets.
//
// Takes store (map[string]*EmbeddedAsset) which provides the assets to compute hashes
// for.
func (assets *FrameworkAssets) populateSRIHashes(ctx context.Context, store map[string]*EmbeddedAsset) {
	for assetPath, asset := range store {
		if asset.Encoding == "" && !strings.HasSuffix(assetPath, ".map") {
			assets.SetSRIHash(assetPath, loadAssetSRI(ctx, assetPath, asset.Content))
		}
	}
}

// GetAsset retrieves an asset from the cache by its path.
//
// Takes assetPath (string) which is the path to look up in the cache.
//
// Returns *EmbeddedAsset which is the cached asset, or nil if not found.
// Returns bool which is true if the asset exists, false otherwise.
func (assets *FrameworkAssets) GetAsset(ctx context.Context, assetPath string) (*EmbeddedAsset, bool) {
	ctx, span, l := logger().Span(ctx, "GetAsset",
		logger_domain.String(logger_domain.FieldStrPath, assetPath),
	)
	defer span.End()

	metrics().assetCacheReadCount.Add(ctx, 1)

	asset, found := assets.lookupAsset(assetPath)
	if !found && strings.HasSuffix(assetPath, ".map") && assets.assetStore.Load() != nil {
		asset, found = assets.expandSourceMap(ctx, assetPath)
	}
	if !found {
		metrics().assetCacheMissCount.Add(ctx, 1)
		l.Trace(ctx, "Asset cache miss", logger_domain.String(logger_domain.FieldStrPath, assetPath))
	}

	return asset, found
}

// hasAsset reports whether the asset store holds an asset at the given path, without the
// tracing and metrics of GetAsset.
//
// Takes assetPath (string) which is the path to look up in the cache.
//
// Returns bool which is true if the asset exists.
func (assets *FrameworkAssets) hasAsset(assetPath string) bool {
	_, found := assets.lookupAsset(assetPath)
	return found
}

// lookupAsset reads an asset from the current asset store.
//
// Takes assetPath (string) which is the path to look up.
//
// Returns *EmbeddedAsset which is the cached asset, or nil if not found.
// Returns bool which is false when the store is not initialised or holds no asset at the
// path.
func (assets *FrameworkAssets) lookupAsset(assetPath string) (*EmbeddedAsset, bool) {
	store := assets.assetStore.Load()
	if store == nil {
		return nil, false
	}
	asset, found := (*store)[assetPath]
	return asset, found
}

// DetermineBestAssetPath selects the optimal compressed variant of an asset based on the
// client's Accept-Encoding header. Prefers Brotli, then Gzip, then falls back to the
// uncompressed version.
//
// Takes basePath (string) which is the path to the uncompressed asset.
// Takes acceptEncoding (string) which is the client's Accept-Encoding header.
//
// Returns string which is the path to the best available asset variant.
func (assets *FrameworkAssets) DetermineBestAssetPath(ctx context.Context, basePath, acceptEncoding string) string {
	ctx, span, l := logger().Span(ctx, "DetermineBestAssetPath",
		logger_domain.String(logger_domain.FieldStrPath, basePath),
		logger_domain.String("acceptEncoding", acceptEncoding),
	)
	defer span.End()

	if strings.Contains(acceptEncoding, "br") {
		brPath := basePath + ".br"
		if assets.hasAsset(brPath) {
			l.Trace(ctx, "Using Brotli compressed asset",
				logger_domain.String(logger_domain.FieldStrPath, brPath),
			)
			return brPath
		}
	}

	if strings.Contains(acceptEncoding, "gzip") || strings.Contains(acceptEncoding, "gz") {
		gzPath := basePath + ".gz"
		if assets.hasAsset(gzPath) {
			l.Trace(ctx, "Using Gzip compressed asset",
				logger_domain.String(logger_domain.FieldStrPath, gzPath),
			)
			return gzPath
		}
	}

	l.Trace(ctx, "Using uncompressed asset",
		logger_domain.String(logger_domain.FieldStrPath, basePath),
	)
	return basePath
}

// RegisterCustomModule adds a custom frontend module to the asset store.
//
// Call this during setup, after InitAssetStore. The module will be served at
// /_piko/dist/ppframework.{name}.min.js
//
// Takes name (string) which identifies the module in the URL path.
// Takes content ([]byte) which provides the JavaScript source code.
// Takes etag (string) which sets the ETag header for cache checking.
//
// Returns error when the asset store has not been initialised.
func (assets *FrameworkAssets) RegisterCustomModule(ctx context.Context, name string, content []byte, etag string) error {
	ctx, span, l := logger().Span(ctx, "RegisterCustomModule",
		logger_domain.String("module_name", name),
	)
	defer span.End()

	assetPath := fmt.Sprintf("built/ppframework.%s.min.js", name)
	asset := &EmbeddedAsset{
		Content:  content,
		ETag:     etag,
		MimeType: "application/javascript; charset=utf-8",
		Encoding: "",
		Embedded: false,
	}

	if !assets.storeAsset(assetPath, asset) {
		err := errors.New("asset store not initialised; call InitAssetStore first")
		l.ReportError(ctx, span, err, "Cannot register custom module")
		return fmt.Errorf("registering custom module %q: %w", name, err)
	}

	assets.SetSRIHash(assetPath, ComputeSRIHash(content))

	l.Internal(ctx, "Custom frontend module registered",
		logger_domain.String("asset_path", assetPath),
		logger_domain.Int("content_size", len(content)),
	)

	return nil
}

// storeAsset adds or replaces one asset by copying the current store, changing the copy
// and swapping it in, so readers never see a map that is being written.
//
// Takes assetPath (string) which is the path to store the asset under.
// Takes asset (*EmbeddedAsset) which is the asset to store.
//
// Returns bool which is false when the asset store has not been initialised.
func (assets *FrameworkAssets) storeAsset(assetPath string, asset *EmbeddedAsset) bool {
	assets.assetStoreWriteMu.Lock()
	defer assets.assetStoreWriteMu.Unlock()

	return assets.storeAssetLocked(assetPath, asset)
}

// storeAssetLocked publishes an updated cache while holding the writer lock.
func (assets *FrameworkAssets) storeAssetLocked(assetPath string, asset *EmbeddedAsset) bool {
	current := assets.assetStore.Load()
	if current == nil {
		return false
	}
	next := maps.Clone(*current)
	next[assetPath] = asset
	assets.assetStore.Store(&next)
	return true
}

// expandSourceMap caches the identity representation on its first read. Serialise
// cold inflations so concurrent browser requests expand each map only once.
func (assets *FrameworkAssets) expandSourceMap(ctx context.Context, assetPath string) (*EmbeddedAsset, bool) {
	if _, err := fs.Stat(EmbeddedFrontendTemplates, assetPath+".gz"); err != nil {
		return nil, false
	}
	assets.assetStoreWriteMu.Lock()
	defer assets.assetStoreWriteMu.Unlock()
	if cached, found := assets.lookupAsset(assetPath); found {
		return cached, true
	}
	asset, err := loadEmbeddedAsset(ctx, assetPath)
	if err != nil {
		return nil, false
	}
	return asset, assets.storeAssetLocked(assetPath, asset)
}

// loadEmbeddedAsset reads and parses a single asset from the embedded file system.
//
// Takes assetPath (string) which specifies the path to the embedded asset.
//
// Returns *EmbeddedAsset which contains the asset content, ETag, MIME type, and encoding.
// Returns error when the asset cannot be read from the embedded file system.
func loadEmbeddedAsset(ctx context.Context, assetPath string) (*EmbeddedAsset, error) {
	ctx, l := logger_domain.From(ctx, logger())

	contentBytes, readErr := ReadFrameworkFile(assetPath)
	if readErr != nil {
		l.Warn(ctx, "Failed to read embedded asset, skipping cache",
			logger_domain.String(logger_domain.FieldStrPath, assetPath),
			logger_domain.String(logger_domain.FieldStrError, readErr.Error()),
		)
		metrics().assetCacheReadErrorCount.Add(ctx, 1)
		return nil, readErr
	}

	etag := loadAssetETag(ctx, EmbeddedFrontendTemplates, assetPath, contentBytes)
	uncompressedPath := strings.TrimSuffix(strings.TrimSuffix(assetPath, ".br"), ".gz")
	mimeType := getMimeType(filepath.Ext(uncompressedPath))
	encoding := getEncodingFromPath(assetPath)

	return &EmbeddedAsset{
		Content:  contentBytes,
		ETag:     etag,
		MimeType: mimeType,
		Encoding: encoding,
		Embedded: true,
	}, nil
}

// loadAssetETag reads the ETag for an asset from its matching .etag file.
//
// When the file is missing or empty, the ETag is derived from the asset's bytes instead.
// Browsers revalidate these assets on every use, so the tag must change whenever the
// bytes do. A tag built from the file name would answer 304 to a copy from an earlier
// release.
//
// Takes assetFS (fs.ReadFileFS) which holds the asset and its sidecar files.
// Takes assetPath (string) which is the path to the asset.
// Takes content ([]byte) which is the asset's bytes, used when no sidecar can be read.
//
// Returns string which is the ETag from the sidecar or one derived from the content.
func loadAssetETag(ctx context.Context, assetFS fs.ReadFileFS, assetPath string, content []byte) string {
	_, l := logger_domain.From(ctx, logger())

	etagBytes, err := assetFS.ReadFile(assetPath + ".etag")
	if err != nil {
		l.Warn(ctx, "Missing .etag file for embedded asset, deriving it from the content",
			logger_domain.String(logger_domain.FieldStrPath, assetPath),
			logger_domain.Error(err),
		)
		return computeETag(content)
	}

	etag := strings.TrimSpace(string(etagBytes))
	if etag == "" {
		l.Warn(ctx, "Empty .etag file for embedded asset, deriving it from the content",
			logger_domain.String(logger_domain.FieldStrPath, assetPath),
		)
		return computeETag(content)
	}
	return etag
}

// loadAssetSRI reads the SRI hash for an asset from its matching .sri sidecar file. Falls
// back to computing the hash at runtime if the .sri file is missing.
//
// Takes assetPath (string) which is the path to the embedded asset.
// Takes content ([]byte) which is the uncompressed asset content used as fallback when no
// .sri file exists.
//
// Returns string which is the SRI hash from the file or a computed one.
func loadAssetSRI(ctx context.Context, assetPath string, content []byte) string {
	ctx, l := logger_domain.From(ctx, logger())

	sriPath := assetPath + ".sri"
	sriBytes, sriErr := EmbeddedFrontendTemplates.ReadFile(sriPath)
	if sriErr == nil {
		return string(sriBytes)
	}

	l.Warn(ctx, "Missing .sri file for embedded asset, computing at runtime",
		logger_domain.String(logger_domain.FieldStrPath, assetPath),
	)
	return ComputeSRIHash(content)
}

// getMimeType returns the MIME type for a file extension.
//
// Takes fileExt (string) which is the file extension including the leading dot (e.g.
// ".js", ".css").
//
// Returns string which is the MIME type with charset where needed, or
// "application/octet-stream" for unknown extensions.
func getMimeType(fileExt string) string {
	switch strings.ToLower(fileExt) {
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

// getEncodingFromPath returns the content encoding based on the file extension.
//
// Takes p (string) which is the file path to check.
//
// Returns string which is "br" for Brotli files, "gzip" for gzip files, or empty for
// files without compression.
func getEncodingFromPath(p string) string {
	if strings.HasSuffix(p, ".br") {
		return "br"
	}
	if strings.HasSuffix(p, ".gz") {
		return "gzip"
	}
	return ""
}
