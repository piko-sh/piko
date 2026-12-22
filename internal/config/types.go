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

package config

import (
	"time"
)

// PathsConfig holds all file system and URL path settings for the project.
// Framework-internal paths (PikoInternalPath, compiled target dirs, etc.) are defined as
// constants in internal_paths.go and are not user-configurable.
type PathsConfig struct {
	// BaseDir is the root directory of the website project.
	BaseDir *string `json:"baseDir" yaml:"baseDir" default:"." env:"PIKO_BASE_DIR" flag:"baseDir" usage:"Root directory of the website project." validate:"required"`

	// ComponentsSourceDir is the directory path for .pkc/.sfc component files.
	ComponentsSourceDir *string `json:"componentsSourceDir" yaml:"componentsSourceDir" default:"components" env:"PIKO_COMPONENTS_SOURCE_DIR" flag:"componentsDir" usage:"Directory for .pkc/.sfc components."`

	// PagesSourceDir is the path to page definition files relative to BaseDir.
	PagesSourceDir *string `json:"pagesSourceDir" yaml:"pagesSourceDir" default:"pages" env:"PIKO_PAGES_SOURCE_DIR" flag:"pagesDir" usage:"Directory for page definition files."`

	// PartialsSourceDir is the directory containing partial definition files.
	PartialsSourceDir *string `json:"partialsSourceDir" yaml:"partialsSourceDir" default:"partials" env:"PIKO_PARTIALS_SOURCE_DIR" flag:"partialsDir" usage:"Directory for partial definition files."`

	// EmailsSourceDir is the directory for email template source files.
	EmailsSourceDir *string `json:"emailsSourceDir" yaml:"emailsSourceDir" default:"emails" env:"PIKO_EMAILS_SOURCE_DIR" flag:"emailsDir" usage:"Directory for email definition files."`

	// PdfsSourceDir is the directory for PDF template source files.
	PdfsSourceDir *string `json:"pdfsSourceDir" yaml:"pdfsSourceDir" default:"pdfs" env:"PIKO_PDFS_SOURCE_DIR" flag:"pdfsDir" usage:"Directory for PDF definition files."`

	// E2ESourceDir is the directory for E2E test pages and partials, relative to BaseDir.
	// Only scanned when Build.E2EMode is enabled; these pages are never included in
	// production builds.
	E2ESourceDir *string `json:"e2eSourceDir" yaml:"e2eSourceDir" default:"e2e" env:"PIKO_E2E_SOURCE_DIR" flag:"e2eDir" usage:"Directory for E2E test pages and partials."`

	// AssetsSourceDir is the folder for asset files, relative to BaseDir.
	AssetsSourceDir *string `json:"assetsSourceDir" yaml:"assetsSourceDir" default:"lib" env:"PIKO_ASSETS_SOURCE_DIR" flag:"assetsDir" usage:"Directory for asset files."`

	// I18nSourceDir is the directory containing locale and translation JSON files.
	I18nSourceDir *string `json:"i18nSourceDir" yaml:"i18nSourceDir" default:"locales" env:"PIKO_I18N_SOURCE_DIR" flag:"i18nSourceDir" usage:"Directory containing locale/translation files."`

	// SchemasSourceDir locates Periwinkle schema files relative to BaseDir.
	SchemasSourceDir *string `json:"schemasSourceDir" yaml:"schemasSourceDir" default:"schemas" env:"PIKO_SCHEMAS_SOURCE_DIR" flag:"schemasDir" usage:"Directory for Periwinkle schema (.pwk) files."`

	// BaseServePath is the URL path prefix for serving pages.
	BaseServePath *string `json:"baseServePath" yaml:"baseServePath" default:"" env:"PIKO_BASE_SERVE_PATH" flag:"baseServePath" usage:"URL path prefix for serving pages."`

	// PartialServePath is the URL path prefix for serving partials.
	PartialServePath *string `json:"partialServePath" yaml:"partialServePath" default:"/_piko/partials" env:"PIKO_PARTIAL_SERVE_PATH" flag:"partialServePath" usage:"URL path prefix for serving partials."`

	// ActionServePath is the URL path prefix for server actions.
	ActionServePath *string `json:"actionServePath" yaml:"actionServePath" default:"/_piko/actions" env:"PIKO_ACTION_SERVE_PATH" flag:"actionServePath" usage:"URL path prefix for server actions."`

	// LibServePath is the URL path prefix for serving internal library files.
	LibServePath *string `json:"libServePath" yaml:"libServePath" default:"/_piko/lib" env:"PIKO_LIB_SERVE_PATH" flag:"libServePath" usage:"URL path prefix for internal library files."`

	// DistServePath is the URL path prefix for serving frontend files.
	DistServePath *string `json:"distServePath" yaml:"distServePath" default:"/_piko/dist" env:"PIKO_DIST_SERVE_PATH" flag:"distServePath" usage:"URL path prefix for frontend distribution files."`

	// ArtefactServePath is the URL path prefix for serving compiled assets.
	ArtefactServePath *string `json:"artefactServePath" yaml:"artefactServePath" default:"/_piko/assets" env:"PIKO_COMPILED_ASSETS_SERVE_PATH" flag:"assetsServePath" usage:"URL path prefix for compiled assets."`

	// SVGProjectRoots lists the directories under BaseDir scanned for dynamic piko:svg
	// sources.
	//
	// SVGs outside these directories are looked up at runtime. An empty list uses
	// AssetsSourceDir.
	SVGProjectRoots []string `json:"svgProjectRoots" yaml:"svgProjectRoots" env:"PIKO_SVG_PROJECT_ROOTS" flag:"svgProjectRoots" usage:"Directories scanned for SVGs named by a dynamic piko:svg src; defaults to the assets directory."`
}

// BuildModeConfig holds settings for the build and watch process.
type BuildModeConfig struct {
	// DefaultServeMode specifies whether to serve pages dynamically or as static files;
	// valid values are "preview" or "render"; defaults to "render".
	DefaultServeMode *string `json:"defaultServeMode" yaml:"defaultServeMode" default:"render" env:"PIKO_DEFAULT_SERVE_MODE" flag:"serveMode" usage:"Serve mode: 'preview' (dynamic) or 'render' (static)." validate:"oneof=preview render"`

	// WatchMode enables file system watching for hot-reloading, derived from the run mode
	// (dev = true, prod = false) and not loaded from YAML or environment variables, with
	// WithWatchMode() available to override.
	WatchMode *bool `json:"-" yaml:"-"`

	// CSSImportMaxDepth is the deepest chain of nested CSS @import rules a component may
	// have before the build fails.
	CSSImportMaxDepth *int `json:"cssImportMaxDepth" yaml:"cssImportMaxDepth" default:"64" env:"PIKO_CSS_IMPORT_MAX_DEPTH" flag:"cssImportMaxDepth" usage:"Maximum nesting depth for CSS @import rules."`

	// CSSImportMaxBytes is the largest total size of CSS a single component may pull in
	// through @import rules before the build fails.
	CSSImportMaxBytes *int `json:"cssImportMaxBytes" yaml:"cssImportMaxBytes" default:"33554432" env:"PIKO_CSS_IMPORT_MAX_BYTES" flag:"cssImportMaxBytes" usage:"Maximum total bytes of CSS inlined through @import rules for one component."`

	// E2EMode enables inclusion of E2E test pages and partials from Paths.E2ESourceDir.
	//
	// When false (default), E2E pages are excluded from code generation and cannot be
	// served. When true, E2E pages are included but protected by a runtime guard that
	// returns 404 if disabled at runtime. This provides defence in depth. WARNING: Never
	// enable in production builds. Set via WithE2EMode(); not loaded from YAML or
	// environment variables.
	E2EMode *bool `json:"-" yaml:"-"`

	// PageOutputMaxRecords limits how many page outputs can be reused on the next build.
	PageOutputMaxRecords *int `json:"pageOutputMaxRecords" yaml:"pageOutputMaxRecords" default:"65536" env:"PIKO_PAGE_OUTPUT_MAX_RECORDS" flag:"pageOutputMaxRecords" usage:"Maximum page outputs the page output ledger keeps for reuse."`

	// GenerationCommitMaxFiles limits the number of files a generation may replace before
	// any are written.
	GenerationCommitMaxFiles *int `json:"generationCommitMaxFiles" yaml:"generationCommitMaxFiles" default:"65536" env:"PIKO_GENERATION_COMMIT_MAX_FILES" flag:"generationCommitMaxFiles" usage:"Maximum files one generation commit may replace."`

	// GenerationCommitMaxJournalBytes limits the encoded size of one generation commit's
	// journal, which is also the most recovery reads back.
	GenerationCommitMaxJournalBytes *int64 `json:"generationCommitMaxJournalBytes" yaml:"generationCommitMaxJournalBytes" default:"33554432" env:"PIKO_GENERATION_COMMIT_MAX_JOURNAL_BYTES" flag:"generationCommitMaxJournalBytes" usage:"Maximum bytes of one generation commit's journal."`

	// GenerationMaxStagedBytes limits the total file and client script content one
	// generation may stage before it is committed.
	GenerationMaxStagedBytes *int64 `json:"generationMaxStagedBytes" yaml:"generationMaxStagedBytes" default:"4294967296" env:"PIKO_GENERATION_MAX_STAGED_BYTES" flag:"generationMaxStagedBytes" usage:"Maximum bytes of files and client scripts one generation may stage."`

	// PageOutputMaxFileBytes limits the size in bytes of a generated file the page output
	// ledger hashes for reuse.
	PageOutputMaxFileBytes *int64 `json:"pageOutputMaxFileBytes" yaml:"pageOutputMaxFileBytes" default:"67108864" env:"PIKO_PAGE_OUTPUT_MAX_FILE_BYTES" flag:"pageOutputMaxFileBytes" usage:"Maximum bytes of one generated file hashed for page output reuse."`

	// ClientScriptCompileMemoBytes limits the bytes of compiled client scripts kept between
	// builds.
	ClientScriptCompileMemoBytes *int `json:"clientScriptCompileMemoBytes" yaml:"clientScriptCompileMemoBytes" default:"67108864" env:"PIKO_CLIENT_SCRIPT_COMPILE_MEMO_BYTES" flag:"clientScriptCompileMemoBytes" usage:"Maximum bytes of compiled client scripts remembered between builds."`

	// CoordinatorShutdownTimeout limits the total seconds shutdown waits for builds and
	// pending annotation cache writes.
	CoordinatorShutdownTimeout *int `json:"coordinatorShutdownTimeout" yaml:"coordinatorShutdownTimeout" default:"30" env:"PIKO_COORDINATOR_SHUTDOWN_TIMEOUT" flag:"coordinatorShutdownTimeout" usage:"Seconds shutdown waits for the build coordinator's builds and cache writes."`

	// ManifestMaxBytes limits the size in bytes of a component manifest the server will
	// load.
	ManifestMaxBytes *int `json:"manifestMaxBytes" yaml:"manifestMaxBytes" default:"268435456" env:"PIKO_MANIFEST_MAX_BYTES" flag:"manifestMaxBytes" usage:"Maximum size in bytes of the component manifest file the server reads."`

	// TypeCacheMaxBytes limits the persisted Go type cache in bytes, evicting the least
	// recently used entries first.
	TypeCacheMaxBytes *int `json:"typeCacheMaxBytes" yaml:"typeCacheMaxBytes" default:"1073741824" env:"PIKO_TYPE_CACHE_MAX_BYTES" flag:"typeCacheMaxBytes" usage:"Maximum total bytes of the persisted Go type cache."`

	// TypeCacheMaxEntriesPerModule limits how many of the newest type cache entries each
	// module retains.
	TypeCacheMaxEntriesPerModule *int `json:"typeCacheMaxEntriesPerModule" yaml:"typeCacheMaxEntriesPerModule" default:"16" env:"PIKO_TYPE_CACHE_MAX_ENTRIES_PER_MODULE" flag:"typeCacheMaxEntriesPerModule" usage:"Maximum persisted Go type cache entries kept per module root."`

	// TypeCacheMaxFileBytes limits the size in bytes of one persisted Go type cache file
	// read back. Larger files are treated as cache misses.
	TypeCacheMaxFileBytes *int64 `json:"typeCacheMaxFileBytes" yaml:"typeCacheMaxFileBytes" default:"268435456" env:"PIKO_TYPE_CACHE_MAX_FILE_BYTES" flag:"typeCacheMaxFileBytes" usage:"Maximum bytes of one persisted Go type cache file read back."`

	// TypeCacheCompression compresses the type data in persisted Go type cache files.
	// Compressed and plain files are read either way.
	TypeCacheCompression *bool `json:"typeCacheCompression" yaml:"typeCacheCompression" default:"true" env:"PIKO_TYPE_CACHE_COMPRESSION" flag:"typeCacheCompression" usage:"Compress persisted Go type cache files."`

	// ASTCacheMaxFrameBytes limits the size in bytes of one persisted template AST cache
	// frame, both when writing and when reading.
	ASTCacheMaxFrameBytes *int64 `json:"astCacheMaxFrameBytes" yaml:"astCacheMaxFrameBytes" default:"268435456" env:"PIKO_AST_CACHE_MAX_FRAME_BYTES" flag:"astCacheMaxFrameBytes" usage:"Maximum bytes of one persisted template AST cache frame."`

	// ASTCacheMaxPruneEntries limits startup checks for stale temporary files.
	// Directories and current cache files do not count towards the limit.
	ASTCacheMaxPruneEntries *int `json:"astCacheMaxPruneEntries" yaml:"astCacheMaxPruneEntries" default:"100000" env:"PIKO_AST_CACHE_MAX_PRUNE_ENTRIES" flag:"astCacheMaxPruneEntries" usage:"Maximum stale entries visited by the template AST cache startup prune."`

	// ASTCacheCompression compresses persisted template AST cache frames.
	ASTCacheCompression *bool `json:"astCacheCompression" yaml:"astCacheCompression" default:"true" env:"PIKO_AST_CACHE_COMPRESSION" flag:"astCacheCompression" usage:"Compress persisted template AST cache frames."`

	// SearchIndexMaxBytes limits the size in bytes of one search index the server reads.
	SearchIndexMaxBytes *int64 `json:"searchIndexMaxBytes" yaml:"searchIndexMaxBytes" default:"536870912" env:"PIKO_SEARCH_INDEX_MAX_BYTES" flag:"searchIndexMaxBytes" usage:"Maximum bytes of one search index."`

	// SearchIndexMaxRecords limits the combined count of records and posting entries in one
	// search index.
	SearchIndexMaxRecords *int64 `json:"searchIndexMaxRecords" yaml:"searchIndexMaxRecords" default:"64000000" env:"PIKO_SEARCH_INDEX_MAX_RECORDS" flag:"searchIndexMaxRecords" usage:"Maximum records and posting entries in one search index."`

	// SearchIndexMaxStrings limits the number of strings in one search index.
	SearchIndexMaxStrings *int `json:"searchIndexMaxStrings" yaml:"searchIndexMaxStrings" default:"16000000" env:"PIKO_SEARCH_INDEX_MAX_STRINGS" flag:"searchIndexMaxStrings" usage:"Maximum strings in one search index."`

	// SearchMaxPrefixTerms limits how many terms one prefix lookup returns.
	SearchMaxPrefixTerms *int `json:"searchMaxPrefixTerms" yaml:"searchMaxPrefixTerms" default:"1000" env:"PIKO_SEARCH_MAX_PREFIX_TERMS" flag:"searchMaxPrefixTerms" usage:"Maximum terms returned by one search prefix lookup."`

	// SearchMaxQueryBytes limits the length in bytes of one search query.
	SearchMaxQueryBytes *int `json:"searchMaxQueryBytes" yaml:"searchMaxQueryBytes" default:"4096" env:"PIKO_SEARCH_MAX_QUERY_BYTES" flag:"searchMaxQueryBytes" usage:"Maximum bytes of one search query."`

	// SearchMaxQueryTerms limits how many analysed terms one search query may contain.
	SearchMaxQueryTerms *int `json:"searchMaxQueryTerms" yaml:"searchMaxQueryTerms" default:"64" env:"PIKO_SEARCH_MAX_QUERY_TERMS" flag:"searchMaxQueryTerms" usage:"Maximum analysed terms in one search query."`

	// CollectionMaxBytes limits the size in bytes of one static collection blob.
	CollectionMaxBytes *int64 `json:"collectionMaxBytes" yaml:"collectionMaxBytes" default:"1073741824" env:"PIKO_COLLECTION_MAX_BYTES" flag:"collectionMaxBytes" usage:"Maximum bytes of one static collection blob."`

	// CollectionMaxItems limits the number of items in one static collection.
	CollectionMaxItems *int `json:"collectionMaxItems" yaml:"collectionMaxItems" default:"100000" env:"PIKO_COLLECTION_MAX_ITEMS" flag:"collectionMaxItems" usage:"Maximum items in one static collection."`

	// TaskDataMaxBytes limits the encoded size in bytes of one stored task payload or
	// result.
	TaskDataMaxBytes *int64 `json:"taskDataMaxBytes" yaml:"taskDataMaxBytes" default:"67108864" env:"PIKO_TASK_DATA_MAX_BYTES" flag:"taskDataMaxBytes" usage:"Maximum bytes of one stored task payload or result."`

	// TaskConfigMaxBytes limits the encoded size in bytes of one stored task config.
	TaskConfigMaxBytes *int64 `json:"taskConfigMaxBytes" yaml:"taskConfigMaxBytes" default:"4096" env:"PIKO_TASK_CONFIG_MAX_BYTES" flag:"taskConfigMaxBytes" usage:"Maximum bytes of one stored task config."`

	// TaskDataMaxDepth limits how deeply a stored task payload or result may nest.
	TaskDataMaxDepth *int `json:"taskDataMaxDepth" yaml:"taskDataMaxDepth" default:"128" env:"PIKO_TASK_DATA_MAX_DEPTH" flag:"taskDataMaxDepth" usage:"Maximum nesting depth of a stored task payload or result."`

	// TaskDataMaxValues limits the number of values in a stored task payload or result.
	TaskDataMaxValues *int `json:"taskDataMaxValues" yaml:"taskDataMaxValues" default:"1048576" env:"PIKO_TASK_DATA_MAX_VALUES" flag:"taskDataMaxValues" usage:"Maximum values in a stored task payload or result."`

	// PersistenceMaxRecordBytes limits one artefact or task record in the embedded
	// persistence log.
	PersistenceMaxRecordBytes *int64 `json:"persistenceMaxRecordBytes" yaml:"persistenceMaxRecordBytes" default:"67108864" env:"PIKO_PERSISTENCE_MAX_RECORD_BYTES" flag:"persistenceMaxRecordBytes" usage:"Maximum bytes of one record in the embedded persistence log."`

	// RegistryMetadataMaxBytes limits one stored artefact metadata or profile settings frame
	// in the registry.
	RegistryMetadataMaxBytes *int64 `json:"registryMetadataMaxBytes" yaml:"registryMetadataMaxBytes" default:"67108864" env:"PIKO_REGISTRY_METADATA_MAX_BYTES" flag:"registryMetadataMaxBytes" usage:"Maximum bytes of one stored registry artefact metadata or profile settings frame."`

	// StorageObjectMetadataMaxBytes limits the metadata sidecar kept beside one stored
	// object.
	StorageObjectMetadataMaxBytes *int64 `json:"storageObjectMetadataMaxBytes" yaml:"storageObjectMetadataMaxBytes" default:"1048576" env:"PIKO_STORAGE_OBJECT_METADATA_MAX_BYTES" flag:"storageObjectMetadataMaxBytes" usage:"Maximum bytes of the metadata sidecar of one stored object."`

	// StorageTransformerChainMaxBytes limits the encoded list of transformers recorded in
	// the metadata of one stored object.
	StorageTransformerChainMaxBytes *int64 `json:"storageTransformerChainMaxBytes" yaml:"storageTransformerChainMaxBytes" default:"16384" env:"PIKO_STORAGE_TRANSFORMER_CHAIN_MAX_BYTES" flag:"storageTransformerChainMaxBytes" usage:"Maximum bytes of the transformer list recorded for one stored object."`

	// AnnotationCacheCompression compresses persisted annotation cache entries.
	AnnotationCacheCompression *bool `json:"annotationCacheCompression" yaml:"annotationCacheCompression" default:"true" env:"PIKO_ANNOTATION_CACHE_COMPRESSION" flag:"annotationCacheCompression" usage:"Compress persisted annotation cache entries."`

	// AnnotationCacheMaxStringBytes limits one string inside a persisted annotation cache
	// entry. Zero keeps the default, which places no limit below the entry size.
	AnnotationCacheMaxStringBytes *int `json:"annotationCacheMaxStringBytes" yaml:"annotationCacheMaxStringBytes" default:"0" env:"PIKO_ANNOTATION_CACHE_MAX_STRING_BYTES" flag:"annotationCacheMaxStringBytes" usage:"Maximum bytes of one string in a persisted annotation cache entry; zero keeps the default."`

	// AnnotationCacheMaxDepth limits how deeply a persisted annotation cache entry may nest.
	// Zero keeps the default.
	AnnotationCacheMaxDepth *int `json:"annotationCacheMaxDepth" yaml:"annotationCacheMaxDepth" default:"0" env:"PIKO_ANNOTATION_CACHE_MAX_DEPTH" flag:"annotationCacheMaxDepth" usage:"Maximum nesting depth of a persisted annotation cache entry; zero keeps the default."`

	// I18nManifestMaxBytes limits the size in bytes of the binary i18n manifest the server
	// reads.
	I18nManifestMaxBytes *int64 `json:"i18nManifestMaxBytes" yaml:"i18nManifestMaxBytes" default:"67108864" env:"PIKO_I18N_MANIFEST_MAX_BYTES" flag:"i18nManifestMaxBytes" usage:"Maximum bytes of the binary i18n manifest."`

	// I18nJSONFileMaxBytes limits the size in bytes of one JSON translation file.
	I18nJSONFileMaxBytes *int64 `json:"i18nJSONFileMaxBytes" yaml:"i18nJSONFileMaxBytes" default:"16777216" env:"PIKO_I18N_JSON_FILE_MAX_BYTES" flag:"i18nJSONFileMaxBytes" usage:"Maximum bytes of one JSON translation file."`

	// TypeExportCacheDirectory is the directory the Go package loader keeps dependency
	// export data in, reused across builds and processes. Empty selects piko/exportdata
	// under the user cache directory.
	TypeExportCacheDirectory *string `json:"typeExportCacheDirectory" yaml:"typeExportCacheDirectory" env:"PIKO_TYPE_EXPORT_CACHE_DIRECTORY" flag:"typeExportCacheDirectory" usage:"Directory for cached Go dependency export data; empty uses the user cache directory."`

	// TypeExportCacheMaxBytes limits the dependency export data cache on disk, trimming the
	// least recently used entries once it grows past the limit.
	TypeExportCacheMaxBytes *int64 `json:"typeExportCacheMaxBytes" yaml:"typeExportCacheMaxBytes" default:"2147483648" env:"PIKO_TYPE_EXPORT_CACHE_MAX_BYTES" flag:"typeExportCacheMaxBytes" usage:"Maximum total bytes of cached Go dependency export data."`

	// TypeLoadGoListTimeout limits the seconds one go list run may take while loading Go
	// packages for type inspection.
	TypeLoadGoListTimeout *int `json:"typeLoadGoListTimeout" yaml:"typeLoadGoListTimeout" default:"1800" env:"PIKO_TYPE_LOAD_GO_LIST_TIMEOUT" flag:"typeLoadGoListTimeout" usage:"Seconds one go list run may take while loading Go packages."`

	// TypeLoadMaxGoListOutputBytes limits the JSON one go list run may write while loading
	// Go packages. A larger listing fails the load.
	TypeLoadMaxGoListOutputBytes *int `json:"typeLoadMaxGoListOutputBytes" yaml:"typeLoadMaxGoListOutputBytes" default:"1073741824" env:"PIKO_TYPE_LOAD_MAX_GO_LIST_OUTPUT_BYTES" flag:"typeLoadMaxGoListOutputBytes" usage:"Maximum bytes of JSON one go list run may write."`

	// TypeLoadMaxExportEntryBytes limits the export data of one cached dependency package. A
	// larger entry is not cached, and the package is checked from source instead.
	TypeLoadMaxExportEntryBytes *int64 `json:"typeLoadMaxExportEntryBytes" yaml:"typeLoadMaxExportEntryBytes" default:"268435456" env:"PIKO_TYPE_LOAD_MAX_EXPORT_ENTRY_BYTES" flag:"typeLoadMaxExportEntryBytes" usage:"Maximum bytes of cached export data for one Go dependency package."`

	// TypeLoadWorkers limits the goroutines that load Go packages concurrently for type
	// inspection.
	TypeLoadWorkers *int `json:"typeLoadWorkers" yaml:"typeLoadWorkers" default:"64" env:"PIKO_TYPE_LOAD_WORKERS" flag:"typeLoadWorkers" usage:"Maximum Go packages loaded concurrently for type inspection."`

	// TypeLoadDisableListingCache makes every type load run go list instead of reusing a
	// listing saved by an earlier load.
	TypeLoadDisableListingCache *bool `json:"typeLoadDisableListingCache" yaml:"typeLoadDisableListingCache" default:"false" env:"PIKO_TYPE_LOAD_DISABLE_LISTING_CACHE" flag:"typeLoadDisableListingCache" usage:"Run go list on every type load instead of reusing a saved listing."`

	// CollectionContentMaxFileBytes limits the size in bytes of each collection file read
	// for versioning. Larger files fail the build.
	CollectionContentMaxFileBytes *int `json:"collectionContentMaxFileBytes" yaml:"collectionContentMaxFileBytes" default:"1073741824" env:"PIKO_COLLECTION_CONTENT_MAX_FILE_BYTES" flag:"collectionContentMaxFileBytes" usage:"Maximum bytes of one collection content file read to version the content."`

	// VerifyFileHashesOnHit rehashes source files even when their cached size and
	// modification time match.
	VerifyFileHashesOnHit *bool `json:"verifyFileHashesOnHit" yaml:"verifyFileHashesOnHit" default:"false" env:"PIKO_VERIFY_FILE_HASHES" flag:"verifyFileHashesOnHit" usage:"Re-hash every source each build instead of trusting cached file hashes (debugging)."`
}

// NetworkConfig holds server network-related configurations.
type NetworkConfig struct {
	// Port specifies the TCP port number for the HTTP server; default is "8080".
	Port *string `json:"port" yaml:"port" default:"8080" env:"PIKO_PORT" flag:"port" usage:"HTTP server port."`

	// PublicDomain is the public domain used for CORS allowed origins and absolute URLs;
	// empty allows all origins.
	PublicDomain *string `json:"publicDomain" yaml:"publicDomain" default:"localhost:8080" env:"PIKO_PUBLIC_DOMAIN" flag:"publicDomain" usage:"Public domain for CORS and absolute URLs."`

	// ActionMaxBodyBytes is the maximum size in bytes for action request bodies.
	ActionMaxBodyBytes *int64 `json:"actionMaxBodyBytes" yaml:"actionMaxBodyBytes" default:"1048576" env:"PIKO_ACTION_MAX_BODY_BYTES" flag:"actionMaxBodyBytes" usage:"Maximum size in bytes for action request bodies."`

	// ActionCompression compresses action responses when the client accepts gzip or brotli.
	// Streaming responses are always served through uncompressed.
	ActionCompression *bool `json:"actionCompression" yaml:"actionCompression" default:"true" env:"PIKO_ACTION_COMPRESSION" flag:"actionCompression" usage:"Compress action responses when the client accepts gzip or brotli."`

	// MaxParallelBatchWorkers bounds how many entries of one parallel batch run at once.
	MaxParallelBatchWorkers *int `json:"maxParallelBatchWorkers" yaml:"maxParallelBatchWorkers" default:"8" env:"PIKO_MAX_PARALLEL_BATCH_WORKERS" flag:"maxParallelBatchWorkers" usage:"Maximum entries of one parallel action batch that run at once."`

	// MaxActionQueryArguments bounds how many name=value pairs the query string of a GET or
	// HEAD action may carry. A request with more is refused with 400 Bad Request.
	MaxActionQueryArguments *int `json:"maxActionQueryArguments" yaml:"maxActionQueryArguments" default:"1000" env:"PIKO_MAX_ACTION_QUERY_ARGUMENTS" flag:"maxActionQueryArguments" usage:"Maximum name=value pairs in the query string of a GET or HEAD action."`

	// AutoNextPort enables automatic port selection when the default port is in use.
	AutoNextPort *bool `json:"autoNextPort" yaml:"autoNextPort" default:"false" env:"PIKO_AUTO_PORT" flag:"autoNextPort" usage:"Automatically find the next port if the default is in use."`

	// BindAddress selects the HTTP listening address; empty binds all interfaces, while
	// 127.0.0.1 restricts access to localhost.
	BindAddress *string `json:"bindAddress" yaml:"bindAddress" env:"PIKO_BIND_ADDRESS" flag:"bindAddress" usage:"Address the HTTP server binds to; empty binds every interface."`

	// ForceHTTPS redirects HTTP to HTTPS and enables HSTS, HTTPS-only CORS origins and
	// Secure CSRF cookies. TLS.Enabled also enables these settings.
	ForceHTTPS *bool `json:"forceHttps" yaml:"forceHttps" default:"false" env:"PIKO_FORCE_HTTPS" flag:"forceHttps" usage:"Redirect all HTTP requests to HTTPS."`

	// RequestTimeoutSeconds sets the maximum duration in seconds for dynamic HTTP requests
	// (pages, partials, actions), where 0 disables the timeout middleware entirely (default:
	// 60).
	RequestTimeoutSeconds *int `json:"requestTimeoutSeconds" yaml:"requestTimeoutSeconds" default:"60" env:"PIKO_REQUEST_TIMEOUT_SECONDS" flag:"requestTimeoutSeconds" usage:"Timeout in seconds for dynamic HTTP requests (0 to disable)."`

	// DefaultMaxSSEDurationSeconds is the maximum lifetime in seconds for SSE connections
	// that do not specify their own limit (default: 1800 / 30 min). Set to 0 for unlimited;
	// individual actions can override via ResourceLimits.MaxSSEDuration.
	DefaultMaxSSEDurationSeconds *int `json:"defaultMaxSseDurationSeconds" yaml:"defaultMaxSseDurationSeconds" default:"1800" env:"PIKO_DEFAULT_MAX_SSE_DURATION_SECONDS" flag:"defaultMaxSseDurationSeconds" usage:"Default max SSE connection duration in seconds (0 for unlimited)."`

	// MaxCacheablePageBytes is the largest rendered page, in bytes, that the static page
	// cache buffers and stores. Larger pages are served uncached (default: 16777216 / 16
	// MB).
	MaxCacheablePageBytes *int64 `json:"maxCacheablePageBytes" yaml:"maxCacheablePageBytes" default:"16777216" env:"PIKO_MAX_CACHEABLE_PAGE_BYTES" flag:"maxCacheablePageBytes" usage:"Largest rendered page in bytes that the static page cache stores; larger pages are served uncached."`

	// MaxPageBodyBytes caps the size of a rendered page body at 256 MiB by default.
	//
	// A body that exceeds the cap fails the request.
	MaxPageBodyBytes *int `json:"maxPageBodyBytes" yaml:"maxPageBodyBytes" default:"268435456" env:"PIKO_MAX_PAGE_BODY_BYTES" flag:"maxPageBodyBytes" usage:"Largest rendered page body in bytes; a larger body fails the request."`

	// MaxMultipartFormBytes is the maximum in-memory size for multipart form data, where
	// files exceeding this limit are stored in temporary files on disk (default: 33554432 /
	// 32 MB).
	MaxMultipartFormBytes *int64 `json:"maxMultipartFormBytes" yaml:"maxMultipartFormBytes" default:"33554432" env:"PIKO_MAX_MULTIPART_FORM_BYTES" flag:"maxMultipartFormBytes" usage:"Maximum in-memory size for multipart form data in bytes."`

	// MaxConcurrentRequests is the maximum number of in-flight requests the server will
	// process simultaneously (default: 10000). Set to 0 to disable the concurrency limit
	// entirely.
	MaxConcurrentRequests *int `json:"maxConcurrentRequests" yaml:"maxConcurrentRequests" default:"10000" env:"PIKO_MAX_CONCURRENT_REQUESTS" flag:"maxConcurrentRequests" usage:"Maximum concurrent in-flight requests (0 for unlimited)."`

	// TLS holds server-side TLS/HTTPS configuration. When enabled, the server terminates TLS
	// directly using user-provided certificates.
	TLS TLSConfig `json:"tls" yaml:"tls"`
}

// TLSConfig holds server-side TLS settings for HTTPS termination, including certificate
// paths and mTLS client verification.
type TLSConfig struct {
	// Enabled controls whether TLS is active (default: false).
	Enabled *bool `json:"enabled" yaml:"enabled" default:"false" env:"PIKO_TLS_ENABLED" flag:"tlsEnabled" usage:"Enable TLS/HTTPS for the server."`

	// CertFile is the path to the PEM-encoded TLS certificate file.
	CertFile *string `json:"certFile" yaml:"certFile" env:"PIKO_TLS_CERT_FILE" flag:"tlsCertFile" usage:"Path to TLS certificate PEM file."`

	// KeyFile is the path to the PEM-encoded TLS private key file.
	KeyFile *string `json:"keyFile" yaml:"keyFile" env:"PIKO_TLS_KEY_FILE" flag:"tlsKeyFile" usage:"Path to TLS private key PEM file."`

	// ClientCAFile is the path to a PEM-encoded CA bundle for mTLS client certificate
	// verification. When set, the server requires valid client certificates signed by one of
	// these CAs.
	ClientCAFile *string `json:"clientCaFile" yaml:"clientCaFile" env:"PIKO_TLS_CLIENT_CA_FILE" flag:"tlsClientCaFile" usage:"Path to client CA PEM bundle for mTLS."`

	// ClientAuthType controls the client certificate verification mode. Valid values: "none"
	// (default), "request", "require", "verify", "require_and_verify".
	ClientAuthType *string `json:"clientAuthType" yaml:"clientAuthType" default:"none" env:"PIKO_TLS_CLIENT_AUTH_TYPE" flag:"tlsClientAuthType" usage:"Client certificate auth mode (none, request, require, verify, require_and_verify)." validate:"oneof=none request require verify require_and_verify"`

	// MinVersion is the minimum TLS version. Valid values: "1.2" (default), "1.3".
	MinVersion *string `json:"minVersion" yaml:"minVersion" default:"1.2" env:"PIKO_TLS_MIN_VERSION" flag:"tlsMinVersion" usage:"Minimum TLS version (1.2 or 1.3)." validate:"oneof=1.2 1.3"`

	// HotReload enables automatic reload of certificate and key files when they change on
	// disk, without requiring a server restart. Default: false.
	HotReload *bool `json:"hotReload" yaml:"hotReload" default:"false" env:"PIKO_TLS_HOT_RELOAD" flag:"tlsHotReload" usage:"Enable certificate hot-reload on file change."`

	// RedirectHTTPPort, when set, starts a plain HTTP listener on this port that
	// 301-redirects all requests to the HTTPS server. Disabled by default.
	RedirectHTTPPort *string `json:"redirectHttpPort" yaml:"redirectHttpPort" env:"PIKO_TLS_REDIRECT_HTTP_PORT" flag:"tlsRedirectHttpPort" usage:"Start a plain HTTP listener on this port that redirects to HTTPS."`
}

// HealthTLSConfig holds simplified TLS settings for the health probe server. When not
// configured, the health server remains plain HTTP regardless of the main server's TLS
// settings.
type HealthTLSConfig struct {
	// Enabled controls whether TLS is active for the health probe server. Default: false.
	Enabled *bool `json:"enabled" yaml:"enabled" default:"false" env:"PIKO_HEALTH_TLS_ENABLED" flag:"healthTlsEnabled" usage:"Enable TLS for the health probe server."`

	// CertFile is the path to the PEM-encoded TLS certificate file.
	CertFile *string `json:"certFile" yaml:"certFile" env:"PIKO_HEALTH_TLS_CERT_FILE" flag:"healthTlsCertFile" usage:"Path to health server TLS certificate PEM file."`

	// KeyFile is the path to the PEM-encoded TLS private key file.
	KeyFile *string `json:"keyFile" yaml:"keyFile" env:"PIKO_HEALTH_TLS_KEY_FILE" flag:"healthTlsKeyFile" usage:"Path to health server TLS private key PEM file."`

	// MinVersion is the minimum TLS version. Valid values: "1.2" (default), "1.3".
	MinVersion *string `json:"minVersion" yaml:"minVersion" default:"1.2" env:"PIKO_HEALTH_TLS_MIN_VERSION" flag:"healthTlsMinVersion" usage:"Minimum TLS version for health server (1.2 or 1.3)." validate:"oneof=1.2 1.3"`
}

// OtlpConfig holds configuration for OpenTelemetry Protocol exporting.
type OtlpConfig struct {
	// Headers contains key-value pairs sent as HTTP headers with OTLP requests.
	Headers map[string]string `json:"headers" yaml:"headers" env:"PIKO_OTLP_HEADERS" flag:"otlpHeaders" usage:"Key-value pairs for OTLP headers (e.g., 'key1:val1,key2:val2')." summary:"hide"`

	// Protocol specifies the transport protocol: "grpc", "http", or "https".
	Protocol *string `json:"protocol" yaml:"protocol" default:"http" env:"PIKO_OTLP_PROTOCOL" flag:"otlpProtocol" usage:"Protocol for OTLP exporter ('grpc', 'http' or 'https')."`

	// Endpoint is the target address for the OTLP collector, for example "localhost:4317".
	//
	// An "http://" scheme selects a plaintext connection and "https://" selects TLS. A bare
	// host:port uses TLS for gRPC and "https", and plaintext for "http".
	Endpoint *string `json:"endpoint" yaml:"endpoint" default:"localhost:4317" env:"PIKO_OTLP_ENDPOINT" flag:"otlpEndpoint" usage:"Target endpoint for OTLP traces (e.g., 'localhost:4317')."`

	// TraceSampleRate specifies the fraction of traces to sample (0.0 to 1.0). Applies to
	// all tracing regardless of whether OTLP export is enabled.
	TraceSampleRate *float64 `json:"traceSampleRate" yaml:"traceSampleRate" default:"0.05" env:"PIKO_TRACE_SAMPLE_RATE" flag:"traceSampleRate" usage:"Fraction of traces to sample (0.0-1.0, e.g., 0.05 for 5%)."`

	// Enabled controls whether OTLP exporting is active.
	Enabled *bool `json:"enabled" yaml:"enabled" default:"false" env:"PIKO_OTLP_ENABLED" flag:"otlpEnabled" usage:"Enable OpenTelemetry protocol exporting."`

	// TLS holds the TLS settings for the OTLP connection.
	TLS OtlpTLSConfig `json:"tls" yaml:"tls"`
}

// OtlpTLSConfig holds TLS settings for the OTLP exporter connection.
type OtlpTLSConfig struct {
	// Insecure disables TLS certificate verification when true, and defaults to false.
	//
	// The connection still uses TLS. Use an "http://" endpoint for a plaintext connection.
	Insecure *bool `json:"insecure" yaml:"insecure" default:"false" env:"PIKO_OTLP_TLS_INSECURE" flag:"otlpTlsInsecure" usage:"Skip TLS certificate verification for the OTLP endpoint (TLS is still used)."`
}

// SecurityConfig holds security-related settings, including cryptographic encryption,
// HTTP security headers, rate limiting, and cookie security defaults.
type SecurityConfig struct {
	// Headers configures HTTP security headers such as X-Frame-Options, CSP, and HSTS.
	// Enabled by default for secure-by-default behaviour.
	Headers SecurityHeadersConfig `json:"headers" yaml:"headers"`

	// GCPKMS holds Google Cloud KMS settings. Only used when CryptoProvider is set to
	// "gcp_kms".
	GCPKMS GCPKMSConfig `json:"gcpKms" yaml:"gcpKms"`

	// AWSKMS holds AWS KMS settings; only used when CryptoProvider is "aws_kms".
	AWSKMS AWSKMSConfig `json:"awsKms" yaml:"awsKms"`

	// Cookies configures secure defaults for HTTP cookies, including HttpOnly, Secure, and
	// SameSite attributes. Enabled by default for secure-by-default behaviour.
	Cookies CookieSecurityConfig `json:"cookies" yaml:"cookies"`

	// SpamDetectEnabled enables the built-in spam detection rules engine. When true and no
	// providers are registered via options, the built-in rules engine is automatically
	// configured.
	SpamDetectEnabled *bool `json:"spamDetectEnabled" yaml:"spamDetectEnabled" default:"false" env:"PIKO_SPAM_DETECT_ENABLED" flag:"spamDetectEnabled" usage:"Enable built-in spam detection."`

	// CryptoProvider specifies which encryption provider to use. Options: "local_aes_gcm"
	// (default, always available), "aws_kms", "gcp_kms" (require explicit adapter
	// registration).
	CryptoProvider *string `json:"cryptoProvider" yaml:"cryptoProvider" default:"local_aes_gcm" env:"PIKO_CRYPTO_PROVIDER" flag:"cryptoProvider" usage:"Encryption provider to use (local_aes_gcm, aws_kms, gcp_kms)."`

	// DataKeyCacheTTL specifies how long to cache decrypted data keys for KMS providers,
	// improving performance by reducing API calls, where 0 disables caching and the default
	// is 5 minutes.
	DataKeyCacheTTL *time.Duration `json:"dataKeyCacheTtl" yaml:"dataKeyCacheTtl" default:"5m" env:"PIKO_DATA_KEY_CACHE_TTL" flag:"dataKeyCacheTtl" usage:"TTL for cached data keys (e.g., 5m, 10m)."`

	// DataKeyCacheMaxSize is the maximum number of data keys to cache. Each key is typically
	// 32 bytes for AES-256; default is 100 keys.
	DataKeyCacheMaxSize *int `json:"dataKeyCacheMaxSize" yaml:"dataKeyCacheMaxSize" default:"100" env:"PIKO_DATA_KEY_CACHE_MAX_SIZE" flag:"dataKeyCacheMaxSize" usage:"Maximum number of data keys to cache."`

	// CaptchaProvider specifies which captcha provider to use. Options: "hmac_challenge"
	// (built-in test provider), "turnstile", "recaptcha_v3", "hcaptcha" (require explicit
	// adapter registration).
	CaptchaProvider *string `json:"captchaProvider" yaml:"captchaProvider" default:"" env:"PIKO_CAPTCHA_PROVIDER" flag:"captchaProvider" usage:"Captcha provider to use (hmac_challenge, turnstile, recaptcha_v3, hcaptcha)." validate:"omitempty,oneof=hmac_challenge turnstile recaptcha_v3 hcaptcha"`

	// EncryptionKey is the base64-encoded 32-byte (256-bit) encryption key for the default
	// local AES-GCM provider, preferably loaded from the PIKO_ENCRYPTION_KEY environment
	// variable in production.
	EncryptionKey *string `json:"encryptionKey" yaml:"encryptionKey" default:"" env:"PIKO_ENCRYPTION_KEY" flag:"encryptionKey" usage:"Base64-encoded encryption key for local AES-GCM provider." summary:"hide"`

	// CaptchaSecretKey is the HMAC secret of the built-in hmac_challenge provider. Cloud
	// providers take their secret key from the Config passed to their NewProvider.
	CaptchaSecretKey *string `json:"captchaSecretKey" yaml:"captchaSecretKey" default:"" env:"PIKO_CAPTCHA_SECRET_KEY" flag:"captchaSecretKey" usage:"Secret key for captcha verification." summary:"hide"`

	// CaptchaScoreThreshold is the minimum score (0.0-1.0) for score-based providers like
	// reCAPTCHA v3. Default 0.5.
	CaptchaScoreThreshold *float64 `json:"captchaScoreThreshold" yaml:"captchaScoreThreshold" default:"0.5" env:"PIKO_CAPTCHA_SCORE_THRESHOLD" flag:"captchaScoreThreshold" usage:"Minimum captcha score threshold (0.0-1.0)." validate:"omitempty,gte=0,lte=1"`

	// CSRF configures CSRF token enforcement. Defaults provide defence-in-depth by requiring
	// tokens on browser requests.
	CSRF CSRFConfig `json:"csrf" yaml:"csrf"`

	// SpamDetectScoreThreshold is the composite score above which submissions are rejected.
	// Default 0.7.
	SpamDetectScoreThreshold *float64 `json:"spamDetectScoreThreshold" yaml:"spamDetectScoreThreshold" default:"0.7" env:"PIKO_SPAM_DETECT_SCORE_THRESHOLD" flag:"spamDetectScoreThreshold" usage:"Spam detection score threshold (0.0-1.0)." validate:"omitempty,gte=0,lte=1"`

	// ActiveKeyID names the key that a crypto provider registered through options uses for
	// new encryptions. When unset, the provider uses the key from its own configuration,
	// such as the KMS key ID it was created with.
	ActiveKeyID *string `json:"activeKeyId" yaml:"activeKeyId" usage:"Key ID used for new encryptions by an option-registered crypto provider."`

	// RateLimit sets up request rate limiting with trusted proxy support. Disabled by
	// default to stop users from rate-limiting their own reverse proxy.
	RateLimit RateLimitConfig `json:"rateLimit" yaml:"rateLimit"`

	// Sandbox configures filesystem sandboxing for Piko internals using Go 1.24's os.Root.
	// Disabled by default; when enabled, restricts file access to configured directories.
	Sandbox SandboxConfig `json:"sandbox" yaml:"sandbox"`

	// Reporting configures the Reporting-Endpoints HTTP header used by CSP report-to
	// directive and other reporting APIs. Disabled by default; when enabled, allows
	// configuring violation report destinations.
	Reporting ReportingConfig `json:"reporting" yaml:"reporting"`

	// DeprecatedKeyIDs lists key IDs that are still valid for decryption but should not be
	// used for new encryption. This supports gradual key rotation.
	DeprecatedKeyIDs []string `json:"deprecatedKeyIds" yaml:"deprecatedKeyIds" env:"PIKO_DEPRECATED_KEY_IDS"`

	// SpamDetectBlocklistPatterns is a list of regex patterns for the built-in blocklist
	// rule.
	SpamDetectBlocklistPatterns []string `json:"spamDetectBlocklistPatterns" yaml:"spamDetectBlocklistPatterns" env:"PIKO_SPAM_DETECT_BLOCKLIST"`
}

// AWSKMSConfig holds settings for AWS Key Management Service.
type AWSKMSConfig struct {
	// KeyID is the AWS KMS key identifier. Accepts a key ID, key ARN, alias name
	// (alias/my-key), or alias ARN.
	KeyID *string `json:"keyId" yaml:"keyId" env:"PIKO_AWS_KMS_KEY_ID" flag:"awsKmsKeyId" usage:"AWS KMS key ID or ARN."`

	// Region is the AWS region where the KMS key is located (e.g. "us-east-1").
	Region *string `json:"region" yaml:"region" env:"PIKO_AWS_KMS_REGION" flag:"awsKmsRegion" usage:"AWS region for KMS key."`

	// MaxRetries is the maximum number of retry attempts for KMS operations. Default: 3.
	MaxRetries *int `json:"maxRetries" yaml:"maxRetries" default:"3" env:"PIKO_AWS_KMS_MAX_RETRIES" flag:"awsKmsMaxRetries" usage:"Maximum retry attempts for KMS operations."`

	// EnableMetrics enables CloudWatch metrics for KMS operations. Default: false.
	EnableMetrics *bool `json:"enableMetrics" yaml:"enableMetrics" default:"false" env:"PIKO_AWS_KMS_ENABLE_METRICS" flag:"awsKmsEnableMetrics" usage:"Enable CloudWatch metrics for KMS."`
}

// GCPKMSConfig holds settings for Google Cloud Key Management Service.
type GCPKMSConfig struct {
	// ProjectID is the Google Cloud project ID.
	ProjectID *string `json:"projectId" yaml:"projectId" env:"PIKO_GCP_KMS_PROJECT_ID" flag:"gcpKmsProjectId" usage:"Google Cloud project ID."`

	// Location is the key ring location (e.g., "global", "us-central1", "europe-west1").
	Location *string `json:"location" yaml:"location" env:"PIKO_GCP_KMS_LOCATION" flag:"gcpKmsLocation" usage:"GCP KMS key ring location."`

	// KeyRing is the name of the key ring containing the key.
	KeyRing *string `json:"keyRing" yaml:"keyRing" env:"PIKO_GCP_KMS_KEY_RING" flag:"gcpKmsKeyRing" usage:"GCP KMS key ring name."`

	// KeyName is the name of the cryptographic key in GCP KMS.
	KeyName *string `json:"keyName" yaml:"keyName" env:"PIKO_GCP_KMS_KEY_NAME" flag:"gcpKmsKeyName" usage:"GCP KMS cryptographic key name."`

	// MaxRetries is the maximum number of retry attempts for KMS operations. Default: 3.
	MaxRetries *int `json:"maxRetries" yaml:"maxRetries" default:"3" env:"PIKO_GCP_KMS_MAX_RETRIES" flag:"gcpKmsMaxRetries" usage:"Maximum retry attempts for KMS operations."`
}

// SecurityHeadersConfig configures HTTP security headers following OWASP best practices,
// protecting against clickjacking, XSS, and MIME sniffing. Enabled by default for
// secure-by-default behaviour.
type SecurityHeadersConfig struct {
	// XFrameOptions controls the X-Frame-Options header to prevent clickjacking. Valid
	// options are "DENY" or "SAMEORIGIN"; defaults to "DENY".
	XFrameOptions *string `json:"xFrameOptions" yaml:"xFrameOptions" default:"DENY" env:"PIKO_SECURITY_X_FRAME_OPTIONS" flag:"xFrameOptions" usage:"X-Frame-Options header value (DENY or SAMEORIGIN)." validate:"oneof=DENY SAMEORIGIN"`

	// XContentTypeOptions sets the X-Content-Type-Options header value to stop browsers from
	// guessing the content type. Default: "nosniff".
	XContentTypeOptions *string `json:"xContentTypeOptions" yaml:"xContentTypeOptions" default:"nosniff" env:"PIKO_SECURITY_X_CONTENT_TYPE_OPTIONS" flag:"xContentTypeOptions" usage:"X-Content-Type-Options header value."`

	// ReferrerPolicy sets the Referrer-Policy header value. Default:
	// "strict-origin-when-cross-origin".
	ReferrerPolicy *string `json:"referrerPolicy" yaml:"referrerPolicy" default:"strict-origin-when-cross-origin" env:"PIKO_SECURITY_REFERRER_POLICY" flag:"referrerPolicy" usage:"Referrer-Policy header value."`

	// ContentSecurityPolicy sets the Content-Security-Policy header value.
	//
	// When empty, Piko applies sensible defaults via the CSP builder that are compatible
	// with built-in features like font loading and inline styles. Use piko.WithCSP() for
	// type-safe customisation, or set the value for a raw string override. To disable CSP
	// entirely, use piko.WithCSPString("").
	ContentSecurityPolicy *string `json:"contentSecurityPolicy" yaml:"contentSecurityPolicy" env:"PIKO_SECURITY_CSP" flag:"contentSecurityPolicy" usage:"Content-Security-Policy header value. Leave empty for Piko defaults."`

	// StrictTransportSecurity sets the Strict-Transport-Security (HSTS) header, only applied
	// when ForceHTTPS is enabled in NetworkConfig.
	//
	// Default: "max-age=31536000; includeSubDomains".
	StrictTransportSecurity *string `json:"strictTransportSecurity" yaml:"strictTransportSecurity" default:"max-age=31536000; includeSubDomains" env:"PIKO_SECURITY_HSTS" flag:"hsts" usage:"Strict-Transport-Security header value (HSTS)."`

	// CrossOriginOpenerPolicy sets the Cross-Origin-Opener-Policy header value. Default:
	// "same-origin".
	CrossOriginOpenerPolicy *string `json:"crossOriginOpenerPolicy" yaml:"crossOriginOpenerPolicy" default:"same-origin" env:"PIKO_SECURITY_COOP" flag:"crossOriginOpenerPolicy" usage:"Cross-Origin-Opener-Policy header value."`

	// CrossOriginResourcePolicy sets the Cross-Origin-Resource-Policy header. Default is
	// "same-origin".
	CrossOriginResourcePolicy *string `json:"crossOriginResourcePolicy" yaml:"crossOriginResourcePolicy" default:"same-origin" env:"PIKO_SECURITY_CORP" flag:"crossOriginResourcePolicy" usage:"Cross-Origin-Resource-Policy header value."`

	// CrossOriginEmbedderPolicy sets the Cross-Origin-Embedder-Policy header. Valid values
	// are "require-corp" or "credentialless". Default: "" (not set).
	//
	// Together with the default Cross-Origin-Opener-Policy of "same-origin" this makes a
	// page cross-origin isolated, which browsers require before they expose
	// SharedArrayBuffer and shared WebAssembly memory (threaded Wasm components). Every
	// subresource the page loads must then opt in through CORP or CORS, so the header is
	// opt-in and can be limited to the routes that need it with
	// CrossOriginEmbedderPolicyPaths.
	CrossOriginEmbedderPolicy *string `json:"crossOriginEmbedderPolicy" yaml:"crossOriginEmbedderPolicy" default:"" env:"PIKO_SECURITY_COEP" flag:"crossOriginEmbedderPolicy" usage:"Cross-Origin-Embedder-Policy header value (require-corp or credentialless); empty disables it." validate:"omitempty,oneof=require-corp credentialless"`

	// CrossOriginEmbedderPolicyPaths lists the URL path prefixes that receive the
	// Cross-Origin-Embedder-Policy header. When empty, every route receives it once
	// CrossOriginEmbedderPolicy is set.
	CrossOriginEmbedderPolicyPaths []string `json:"crossOriginEmbedderPolicyPaths" yaml:"crossOriginEmbedderPolicyPaths" env:"PIKO_SECURITY_COEP_PATHS" usage:"URL path prefixes that receive the Cross-Origin-Embedder-Policy header; empty means every route."`

	// PermissionsPolicy sets the Permissions-Policy header (formerly Feature-Policy) which
	// controls which browser features can be used. Default: "" (not set).
	PermissionsPolicy *string `json:"permissionsPolicy" yaml:"permissionsPolicy" default:"" env:"PIKO_SECURITY_PERMISSIONS_POLICY" flag:"permissionsPolicy" usage:"Permissions-Policy header value."`

	// Enabled controls whether security headers are added to HTTP responses, defaulting to
	// true.
	Enabled *bool `json:"enabled" yaml:"enabled" default:"true" env:"PIKO_SECURITY_HEADERS_ENABLED" flag:"securityHeadersEnabled" usage:"Enable HTTP security headers."`

	// StripServerHeader removes the Server header from responses to prevent information
	// disclosure. Default: true.
	StripServerHeader *bool `json:"stripServerHeader" yaml:"stripServerHeader" default:"true" env:"PIKO_SECURITY_STRIP_SERVER" flag:"stripServerHeader" usage:"Remove Server header from responses."`

	// StripPoweredByHeader removes the X-Powered-By header from responses. Default: true.
	StripPoweredByHeader *bool `json:"stripPoweredByHeader" yaml:"stripPoweredByHeader" default:"true" env:"PIKO_SECURITY_STRIP_POWERED_BY" flag:"stripPoweredByHeader" usage:"Remove X-Powered-By header from responses."`
}

// RateLimitConfig configures request rate limiting with trusted proxy support. Rate
// limiting is disabled by default to prevent users from accidentally rate-limiting their
// own reverse proxy when deployed behind one.
type RateLimitConfig struct {
	// Global sets the rate limit that applies to all requests across the service.
	Global RateLimitTierConfig `json:"global" yaml:"global"`

	// Actions sets rate limits for server action endpoints.
	Actions RateLimitTierConfig `json:"actions" yaml:"actions"`

	// Storage specifies the backend for rate limit counters; "memory" for single instance or
	// "redis" for distributed. Default is "memory".
	Storage *string `json:"storage" yaml:"storage" default:"memory" env:"PIKO_RATE_LIMIT_STORAGE" flag:"rateLimitStorage" usage:"Rate limit storage backend (memory or redis)." validate:"oneof=memory redis"`

	// CloudflareEnabled enables trust of the CF-Connecting-IP header from trusted proxies;
	// requires Cloudflare IP ranges in TrustedProxies. Default: false.
	CloudflareEnabled *bool `json:"cloudflareEnabled" yaml:"cloudflareEnabled" default:"false" env:"PIKO_RATE_LIMIT_CLOUDFLARE_ENABLED" flag:"rateLimitCloudflareEnabled" usage:"Trust CF-Connecting-IP header from trusted proxies (enable only with Cloudflare)."`

	// Enabled controls whether rate limiting is active, disabled by default.
	//
	// Requires TrustedProxies configuration before enabling when behind a reverse proxy.
	Enabled *bool `json:"enabled" yaml:"enabled" default:"false" env:"PIKO_RATE_LIMIT_ENABLED" flag:"rateLimitEnabled" usage:"Enable request rate limiting."`

	// HeadersEnabled controls whether rate limit headers (X-RateLimit-Limit,
	// X-RateLimit-Remaining, X-RateLimit-Reset) are included in responses, defaulting to
	// true.
	HeadersEnabled *bool `json:"headersEnabled" yaml:"headersEnabled" default:"true" env:"PIKO_RATE_LIMIT_HEADERS_ENABLED" flag:"rateLimitHeaders" usage:"Include rate limit headers in responses."`

	// IPv6PrefixBits sets how many leading IPv6 address bits identify one caller.
	//
	// A subscriber usually holds a whole /64, so using the full address could spread one
	// caller's requests over many keys. Values must be from 1 to 128. The default is 64.
	IPv6PrefixBits *int `json:"ipv6PrefixBits" yaml:"ipv6PrefixBits" default:"64" env:"PIKO_RATE_LIMIT_IPV6_PREFIX_BITS" flag:"rateLimitIPv6PrefixBits" usage:"Leading IPv6 address bits that identify one rate limited caller (1-128)." validate:"omitempty,gte=1,lte=128"`

	// TrustedProxies is a list of CIDR ranges trusted to set X-Forwarded-For headers. When a
	// request comes from these CIDRs, forwarding headers are used to extract the real client
	// IP address.
	//
	// Common values include RFC 1918 private ranges: "10.0.0.0/8", "172.16.0.0/12",
	// "192.168.0.0/16". For Cloudflare, add their IP ranges from
	// https://www.cloudflare.com/ips/.
	TrustedProxies []string `json:"trustedProxies" yaml:"trustedProxies" env:"PIKO_RATE_LIMIT_TRUSTED_PROXIES" usage:"CIDR ranges of trusted proxies for X-Forwarded-For."`

	// ExemptPaths lists URL path prefixes that bypass rate limiting, such as health checks
	// and metrics endpoints. Default: ["/ping", "/_piko/health"].
	ExemptPaths []string `json:"exemptPaths" yaml:"exemptPaths" default:"/ping,/_piko/health" env:"PIKO_RATE_LIMIT_EXEMPT_PATHS" usage:"URL path prefixes exempt from rate limiting."`
}

// RateLimitTierConfig configures rate limits for a tier (global or actions).
type RateLimitTierConfig struct {
	// RequestsPerMinute is the maximum number of requests allowed per minute per client IP.
	// Default: 1000 for global, 100 for actions.
	RequestsPerMinute *int `json:"requestsPerMinute" yaml:"requestsPerMinute" default:"1000" env:"" flag:"" usage:"Maximum requests per minute per client."`

	// BurstSize is the maximum number of requests allowed in a single burst, permitting
	// short traffic spikes while still enforcing the overall rate. Defaults to 50.
	BurstSize *int `json:"burstSize" yaml:"burstSize" default:"50" env:"" flag:"" usage:"Maximum burst size for rate limiting."`
}

// CookieSecurityConfig holds secure defaults for HTTP cookies. These settings help
// protect against session hijacking and CSRF attacks.
type CookieSecurityConfig struct {
	// DefaultSameSite specifies the default SameSite attribute for cookies. Options:
	// "Strict" (first-party only), "Lax" (default, top-level navigations), or "None" (all
	// contexts, requires Secure flag).
	DefaultSameSite *string `json:"defaultSameSite" yaml:"defaultSameSite" default:"Lax" env:"PIKO_COOKIE_SAMESITE" flag:"cookieSameSite" usage:"Default SameSite attribute for cookies." validate:"oneof=Strict Lax None"`

	// ForceHTTPOnly forces the HttpOnly flag on all cookies, which prevents client-side
	// JavaScript from accessing them. Default: true.
	ForceHTTPOnly *bool `json:"forceHttpOnly" yaml:"forceHttpOnly" default:"true" env:"PIKO_COOKIE_FORCE_HTTPONLY" flag:"cookieForceHttpOnly" usage:"Force HttpOnly flag on all cookies."`

	// ForceSecureOnHTTPS forces the Secure flag on cookies when served over HTTPS,
	// preventing them from being sent over unencrypted connections. Default: true.
	ForceSecureOnHTTPS *bool `json:"forceSecureOnHttps" yaml:"forceSecureOnHttps" default:"true" env:"PIKO_COOKIE_FORCE_SECURE" flag:"cookieForceSecure" usage:"Force Secure flag on cookies when using HTTPS."`
}

// CSRFConfig holds CSRF token enforcement settings.
type CSRFConfig struct {
	// SecFetchSiteEnforcement controls whether browser requests identified by the
	// Sec-Fetch-Site header must include CSRF tokens (default: true). Server-to-server calls
	// without this header are unaffected.
	SecFetchSiteEnforcement *bool `json:"secFetchSiteEnforcement" yaml:"secFetchSiteEnforcement" default:"true" env:"PIKO_CSRF_SEC_FETCH_SITE_ENFORCEMENT" flag:"csrfSecFetchSiteEnforcement" usage:"Require CSRF tokens on browser requests identified by Sec-Fetch-Site header."`
}

// SandboxConfig configures filesystem sandboxing for Piko internals. It uses os.Root to
// confine file access to configured directories, refusing paths that would leave them,
// including through symbolic links.
type SandboxConfig struct {
	// Enabled controls whether filesystem sandboxing is active, requiring Go 1.24 or later
	// and defaulting to true.
	Enabled *bool `json:"enabled" yaml:"enabled" default:"true" env:"PIKO_SANDBOX_ENABLED" flag:"sandboxEnabled" usage:"Enable filesystem sandboxing (requires Go 1.24+)."`

	// AllowSymlinks controls whether sandboxes follow and create symbolic links that stay
	// inside them (default: true); links that leave a sandbox are always refused.
	//
	// Setting it to false also refuses links within a sandbox, which breaks pnpm
	// node_modules, symlinked project directories and Kubernetes secret mounts. The check is
	// not atomic, so it narrows but does not close the window for a racing process.
	AllowSymlinks *bool `json:"allowSymlinks" yaml:"allowSymlinks" default:"true" env:"PIKO_SANDBOX_ALLOW_SYMLINKS" flag:"sandboxAllowSymlinks" usage:"Allow following symbolic links that stay inside sandboxed directories."`

	// AllowedPaths is a list of additional absolute or relative paths accessible to
	// sandboxes, where CWD is always implicitly allowed and an empty list restricts access
	// to CWD and its subdirectories.
	AllowedPaths []string `json:"allowedPaths" yaml:"allowedPaths" env:"PIKO_SANDBOX_ALLOWED_PATHS" usage:"Additional paths accessible to sandboxed operations."`
}

// DatabaseConfig holds database connection configuration. Piko supports SQLite (default),
// PostgreSQL, and Cloudflare D1 backends.
type DatabaseConfig struct {
	// D1 holds the Cloudflare D1 database settings. Only used when Driver is "d1".
	D1 D1DatabaseConfig `json:"d1" yaml:"d1"`

	// Driver specifies which database backend to use. Options: "sqlite" (default),
	// "postgres", "d1".
	Driver *string `json:"driver" yaml:"driver" default:"sqlite" env:"PIKO_DATABASE_DRIVER" flag:"databaseDriver" usage:"Database backend driver (sqlite, postgres, or d1)." validate:"oneof=sqlite postgres d1"`

	// Postgres holds PostgreSQL settings. Only used when Driver is "postgres".
	Postgres PostgresDatabaseConfig `json:"postgres" yaml:"postgres"`
}

// PostgresDatabaseConfig holds PostgreSQL connection settings.
type PostgresDatabaseConfig struct {
	// URL is the PostgreSQL connection string.
	URL *string `json:"url" yaml:"url" default:"" env:"PIKO_DATABASE_POSTGRES_URL" flag:"databasePostgresUrl" usage:"PostgreSQL connection URL." summary:"hide"`

	// MaxConns is the maximum number of connections in the pool. Default is 10.
	MaxConns *int32 `json:"maxConns" yaml:"maxConns" default:"10" env:"PIKO_DATABASE_POSTGRES_MAX_CONNS" flag:"databasePostgresMaxConns" usage:"Maximum connections in PostgreSQL pool."`

	// MinConns is the minimum number of connections to keep in the pool. Default is 2.
	MinConns *int32 `json:"minConns" yaml:"minConns" default:"2" env:"PIKO_DATABASE_POSTGRES_MIN_CONNS" flag:"databasePostgresMinConns" usage:"Minimum connections in PostgreSQL pool."`
}

// D1DatabaseConfig holds Cloudflare D1-specific settings. D1 is a serverless
// SQLite-compatible database for Cloudflare Workers.
type D1DatabaseConfig struct {
	// APIToken is the Cloudflare API token with D1 read and write permissions. Create a
	// token at https://dash.cloudflare.com/profile/api-tokens with the required scopes:
	// Account.D1:Read, Account.D1:Write.
	APIToken *string `json:"apiToken" yaml:"apiToken" default:"" env:"PIKO_DATABASE_D1_API_TOKEN" flag:"databaseD1ApiToken" usage:"Cloudflare API token for D1 access." summary:"hide"`

	// AccountID is the Cloudflare account identifier. Find this in the Cloudflare dashboard
	// under Account Home.
	AccountID *string `json:"accountId" yaml:"accountId" default:"" env:"PIKO_DATABASE_D1_ACCOUNT_ID" flag:"databaseD1AccountId" usage:"Cloudflare account ID."`

	// DatabaseID is the D1 database UUID. Find this in the Cloudflare dashboard under
	// Workers & Pages > D1.
	DatabaseID *string `json:"databaseId" yaml:"databaseId" default:"" env:"PIKO_DATABASE_D1_DATABASE_ID" flag:"databaseD1DatabaseId" usage:"D1 database UUID."`
}

// HealthProbeConfig holds configuration for the health check server and endpoints.
type HealthProbeConfig struct {
	// Port is the port number for the health check server. Default: "9090".
	Port *string `json:"port" yaml:"port" default:"9090" env:"PIKO_HEALTH_PROBE_PORT" flag:"healthProbePort" usage:"Port for the health check server."`

	// BindAddress is the network address to bind the health server to, defaulting to
	// "127.0.0.1" (localhost only) for security and settable to "0.0.0.0" for external
	// access such as Docker health checks.
	BindAddress *string `json:"bindAddress" yaml:"bindAddress" default:"127.0.0.1" env:"PIKO_HEALTH_PROBE_BIND_ADDRESS" flag:"healthProbeBindAddress" usage:"Bind address for health check server."`

	// LivePath is the URL path for the liveness probe endpoint. Default: "/live".
	LivePath *string `json:"livePath" yaml:"livePath" default:"/live" env:"PIKO_HEALTH_PROBE_LIVE_PATH" flag:"healthProbeLivePath" usage:"URL path for liveness probe."`

	// ReadyPath is the URL path for the readiness probe endpoint. Default: "/ready".
	ReadyPath *string `json:"readyPath" yaml:"readyPath" default:"/ready" env:"PIKO_HEALTH_PROBE_READY_PATH" flag:"healthProbeReadyPath" usage:"URL path for readiness probe."`

	// MetricsPath is the URL path for the Prometheus metrics endpoint. Default: "/metrics".
	MetricsPath *string `json:"metricsPath" yaml:"metricsPath" default:"/metrics" env:"PIKO_HEALTH_PROBE_METRICS_PATH" flag:"healthProbeMetricsPath" usage:"URL path for Prometheus metrics."`

	// CheckTimeoutSeconds is the maximum time in seconds for each individual health check.
	// Default: 5.
	CheckTimeoutSeconds *int `json:"checkTimeoutSeconds" yaml:"checkTimeoutSeconds" default:"5" env:"PIKO_HEALTH_PROBE_CHECK_TIMEOUT" flag:"healthProbeCheckTimeout" usage:"Timeout in seconds for each health check."`

	// MetricsEnabled controls whether the Prometheus metrics endpoint is enabled.
	//
	// When true, OTEL metrics are exposed in Prometheus format at MetricsPath. Defaults to
	// true.
	MetricsEnabled *bool `json:"metricsEnabled" yaml:"metricsEnabled" default:"true" env:"PIKO_HEALTH_PROBE_METRICS_ENABLED" flag:"healthProbeMetricsEnabled" usage:"Enable Prometheus metrics endpoint."`

	// Enabled controls whether the health probe server starts. Default: true.
	Enabled *bool `json:"enabled" yaml:"enabled" default:"true" env:"PIKO_HEALTH_PROBE_ENABLED" flag:"healthProbeEnabled" usage:"Enable the health check server."`

	// AutoNextPort enables automatic port selection if the configured port is already in
	// use, trying subsequent ports up to 100 attempts (default: false).
	AutoNextPort *bool `json:"autoNextPort" yaml:"autoNextPort" default:"false" env:"PIKO_HEALTH_PROBE_AUTO_PORT" flag:"healthProbeAutoNextPort" usage:"Automatically find the next port if the default is in use."`

	// ShutdownDrainDelay is the seconds to wait after marking the instance as not ready
	// before shutting down (default: 0, no delay).
	ShutdownDrainDelay *int `json:"shutdownDrainDelay" yaml:"shutdownDrainDelay" default:"0" env:"PIKO_SHUTDOWN_DRAIN_DELAY" flag:"shutdownDrainDelay" usage:"Seconds to wait after marking not-ready before shutting down (e.g. 3, 5)."`

	// TLS configures TLS for the health probe server. When not configured, the health server
	// remains plain HTTP regardless of the main server.
	TLS HealthTLSConfig `json:"tls" yaml:"tls"`
}

// StorageConfig holds settings for the storage service, including presigned URL support.
type StorageConfig struct {
	// PublicBaseURL is the base URL for generating public storage URLs, where an empty value
	// produces relative paths and a non-empty value produces absolute URLs, required when
	// the website and CMS/API run on different ports or hosts (e.g.,
	// "http://localhost:8080").
	PublicBaseURL *string `json:"publicBaseUrl" yaml:"publicBaseUrl" env:"PIKO_STORAGE_PUBLIC_BASE_URL" flag:"storagePublicBaseUrl" usage:"Base URL for public storage URLs."`

	// Presign sets up presigned URL creation at service level for storage providers that do
	// not support native presigned URLs (e.g. disk provider).
	Presign StoragePresignConfig `json:"presign" yaml:"presign"`
}

// StoragePresignConfig configures presigned URL support for storage operations. It
// generates HMAC-signed tokens for storage providers that lack native presigned URL
// support, which the HTTP upload handler then validates.
type StoragePresignConfig struct {
	// Secret is the HMAC secret for signing presign tokens.
	//
	// Must be at least 32 bytes. If empty, a random secret is generated for the process
	// lifetime. For multi-instance deployments, set this to ensure all instances share the
	// same secret. Accepts hex, base64, or raw string format.
	Secret *string `json:"secret" yaml:"secret" env:"PIKO_STORAGE_PRESIGN_SECRET" flag:"storagePresignSecret" usage:"HMAC secret for signing presign tokens (min 32 bytes)." summary:"hide"`

	// BaseURL is the base URL for generating presigned upload URLs, defaulting to relative
	// paths when empty and useful for CDN or proxy setups where the upload endpoint is on a
	// different domain (e.g., "https://upload.example.com").
	BaseURL *string `json:"baseUrl" yaml:"baseUrl" env:"PIKO_STORAGE_PRESIGN_BASE_URL" flag:"storagePresignBaseUrl" usage:"Base URL for presigned upload URLs."`

	// DefaultExpiry specifies how long presigned URLs remain valid by default. Requests can
	// specify shorter durations but not longer than MaxExpiry.
	DefaultExpiry *time.Duration `json:"defaultExpiry" yaml:"defaultExpiry" default:"15m" env:"PIKO_STORAGE_PRESIGN_DEFAULT_EXPIRY" flag:"storagePresignDefaultExpiry" usage:"Default validity duration for presigned URLs."`

	// MaxExpiry is the maximum validity duration for presigned URLs; longer requests are
	// capped to this value. Format: Go duration (e.g., "1h", "24h"); default: 1h.
	MaxExpiry *time.Duration `json:"maxExpiry" yaml:"maxExpiry" default:"1h" env:"PIKO_STORAGE_PRESIGN_MAX_EXPIRY" flag:"storagePresignMaxExpiry" usage:"Maximum validity duration for presigned URLs."`

	// DefaultMaxSize is the default maximum upload size in bytes (default: 100 MB).
	// Individual presign requests can specify smaller limits.
	DefaultMaxSize *int64 `json:"defaultMaxSize" yaml:"defaultMaxSize" default:"104857600" env:"PIKO_STORAGE_PRESIGN_DEFAULT_MAX_SIZE" flag:"storagePresignDefaultMaxSize" usage:"Default maximum upload size in bytes."`

	// MaxMaxSize is the absolute maximum upload size in bytes; requests for larger limits
	// are capped to this value. Defaults to 1073741824 (1 GB).
	MaxMaxSize *int64 `json:"maxMaxSize" yaml:"maxMaxSize" default:"1073741824" env:"PIKO_STORAGE_PRESIGN_MAX_MAX_SIZE" flag:"storagePresignMaxMaxSize" usage:"Absolute maximum upload size in bytes."`

	// RateLimitPerMinute is the per-IP rate limit for presigned upload requests. Set to 0 to
	// disable rate limiting; default is 50.
	RateLimitPerMinute *int `json:"rateLimitPerMinute" yaml:"rateLimitPerMinute" default:"50" env:"PIKO_STORAGE_PRESIGN_RATE_LIMIT" flag:"storagePresignRateLimit" usage:"Per-IP rate limit for presigned uploads per minute."`
}
