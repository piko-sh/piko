---
title: Bootstrap options
description: Every With* option that customises a Piko server at construction time.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 10
---

# Bootstrap options

`piko.New` accepts a variadic list of `piko.Option` values, and each option configures one aspect of the server. Examples include the choice of provider for storage or caching, frontend module registration, TLS handling and the metrics transport.

<p align="center">
  <img src="../diagrams/bootstrap-wiring.svg"
       alt="The piko-New constructor at the centre with eight With-options radiating out for cache, storage, email, LLM, image, notification, crypto, and captcha providers. Each option registers a named adapter, and a matching WithDefault option marks one provider as the default for unqualified calls."
       width="600"/>
</p>

Register a backend with the corresponding provider option. See [About swappable providers](../explanation/about-the-hexagonal-architecture.md).

## Configuration sources

Pass server settings as options to `piko.New`. If you omit [`WithWebsiteConfig`](#seo-and-website), Piko looks for `config.json` in the project root. See [About configuration](../explanation/about-configuration.md).

The following environment variables affect server configuration and generated code.

| Variable | Effect |
|---|---|
| `PIKO_LOG_LEVEL` | Sets the log level before any option applies. An explicit `WithLogLevel` wins. |
| `PIKO_PORT` | Sets the HTTP listen port. An explicit `WithPort` wins. |
| `PIKO_HEALTH_PROBE_PORT` | Sets the health probe listen port. An explicit `WithHealthProbePort` wins. |
| `PIKO_DWARF_LINE_DIRECTIVES` | Turns DWARF line directives in generated code on or off. An explicit `WithExperimentalDwarfLineDirectives` wins. |
| `PIKO_SCHEMAS_COMPATIBILITY` | Sets the [compatibility mode](schemas.md#compatibility-modes) for generation and builds. Choose `enforce` (default), `warn` or `accept-breaking`. Piko logs a warning and ignores an unknown mode. An explicit `WithSchemaCompatibilityMode` wins. |
| `PIKO_SCHEMAS_COMPATIBILITY_OVERRIDE` | Set by `piko generate --accept-breaking` and `piko build --accept-breaking` for one run. Piko applies it after every explicit option, so the flag wins over `WithSchemaCompatibilityMode`. You do not normally set it yourself. |
| `PIKO_TYPE_CACHE_COMPRESSION` | Compresses the persisted Go type cache and the package export cache (`true` by default). An explicit `WithTypeCacheCompression` wins. |
| `PIKO_ANNOTATION_CACHE_COMPRESSION`, `PIKO_ANNOTATION_CACHE_MAX_STRING_BYTES`, `PIKO_ANNOTATION_CACHE_MAX_DEPTH` | Set the persisted annotation cache compression and limits. The matching `WithAnnotationCache*` options win. |
| `PIKO_SERVICE_NAME`, `PIKO_SERVICE_VERSION` | Name and version that logs and telemetry report for the service. |
| `PIKO_ENVIRONMENT`, `AWS_REGION`, `NODE_NAME` | Deployment identity (environment, region and node) that logs and telemetry report. |
| `PIKO_DISABLE_CONSOLE_LOG` | Turns off console logging when set to `true`. |
| `PIKO_ENV` | When set to `production`, Piko checks the Linux host's kernel settings and file-descriptor limit at start-up and warns about values below its recommendations. |

## Server

| Option | Purpose |
|---|---|
| `WithPort(port int)` | HTTP listen port. Defaults to `8080`. |
| `WithAutoNextPort(enabled bool)` | Picks the next available port if another process already holds the configured one. |
| `WithBindAddress(address string)` | Address the HTTP server binds to. Empty, the default, binds every interface, and `127.0.0.1` keeps a development server off the network. |
| `WithPublicDomain(domain string)` | Public hostname used to build absolute URLs. |
| `WithForceHTTPS(enabled bool)` | Redirects plain HTTP requests to HTTPS, sends HSTS and marks the CSRF cookie Secure. Behind a TLS-terminating proxy, the proxy must send `X-Forwarded-Proto: https`. When `WithTrustedProxies` is set, Piko honours that header only from those proxies, and otherwise it honours the header from any connection. Enabling server TLS has the same effect. |
| `WithRequestTimeout(d time.Duration)` | Per-request timeout. |
| `WithMaxConcurrentRequests(n int)` | Cap on in-flight HTTP requests. |
| `WithActionMaxBodyBytes(n int64)` | Maximum body size for server actions. |
| `WithMaxActionQueryArguments(n int)` | Maximum name=value pairs in the query string of a GET or HEAD action. The default is 1000, and a request with more receives 400 with the `TOO_MANY_QUERY_ARGUMENTS` code. |
| `WithMaxMultipartFormBytes(n int64)` | Maximum multipart-form body size. |
| `WithMaxPageBodyBytes(limit int)` | Caps rendered page bodies in bytes. A larger body fails the request. A nonpositive limit uses the default of 256 MiB. |
| `WithActionCompression(enabled bool)` | Compresses action responses with gzip or Brotli when the client accepts them. Enabled by default. Streaming responses are never compressed. |
| `WithActionResponseCacheMaxBytes(maxBytes uint64)` | Size cap on the action-response cache. The default is 256 MiB, and zero keeps it. |
| `WithMaxParallelBatchWorkers(workers int)` | Maximum number of entries from one parallel action batch that run at once. The default is 8, and zero restores it. |
| `WithDefaultMaxSSEDuration(d time.Duration)` | Default lifetime of a server-sent events (SSE) stream. |
| `WithTLS(opts ...TLSOption)` | Enables HTTPS. See [TLS options](#tls-options). |
| `WithWatchMode(enabled bool)` | Enables the development file watcher. `piko dev` normally sets it. |
| `WithE2EMode(enabled bool)` | Enables test hooks and fixed timestamps for end-to-end tests. |
| `WithDefaultServeMode(mode string)` | Default page-serving mode, either `"preview"` (pages rendered on each request) or `"render"` (pages served as static files). The default is `"render"`. |
| `WithStartupBanner(enabled bool)` | Turns the ASCII banner printed at start-up on or off. |
| `WithShutdownDrainDelay(delay time.Duration)` | Adds a grace period before the server stops draining connections. |
| `WithIAmACatPerson()` | Swaps the large pixel-art mascot in the start-up banner for the small ASCII version. |

### Logger

| Option | Purpose |
|---|---|
| `WithLogLevel(level string)` | Sets the log level (`trace`, `debug`, `info`, `warn` or `error`). |
| `WithLogger(cfg piko.LoggerConfig)` | Replaces the whole default logger configuration. |

`PIKO_LOG_LEVEL` sets the level of the bootstrap logger before any option applies, so you can raise verbosity without rebuilding the binary. After that, an explicit `WithLogLevel(...)` wins.

### TLS options

These options are passed inside `WithTLS(...)`:

| Option | Purpose |
|---|---|
| `WithTLSCertFile(path)` | Path to the PEM-encoded certificate chain. |
| `WithTLSKeyFile(path)` | Path to the PEM-encoded private key. |
| `WithTLSClientCA(path)` | Path to the CA used to validate client certificates, which enables mutual TLS (mTLS). |
| `WithTLSClientAuth(mode)` | Client-certificate policy, one of `"none"`, `"request"`, `"require"`, `"verify"` or `"require_and_verify"` (with an underscore, not a hyphen). |
| `WithTLSMinVersion(version)` | Minimum TLS version, `"1.2"` or `"1.3"`. |
| `WithTLSHotReload(enabled bool)` | Watches the certificate files and reloads them when they change. |
| `WithTLSRedirectHTTP(port int)` | Redirects HTTP requests on the given port to HTTPS. |

## Dependency injection

### Cache

| Option | Purpose |
|---|---|
| `WithCacheProvider(name, provider)` | Registers a named cache backend. |
| `WithDefaultCacheProvider(name)` | Selects the default backend by name. |
| `WithCacheService(service)` | Replaces the entire cache service. |
| `WithRateLimiterCacheProvider(name)` | Selects the provider for rate limiter state. By default, state stays in each process. |
| `WithMemoryRegistryCache()` | Keeps the registry's metadata cache in memory. |
| `WithHybridCacheMaxBytes(maxBytes uint64)` | Size cap on the hybrid-collections cache. The default is 1 GiB, and zero keeps it. |
| `WithHybridCacheWriteExpiration(expiration time.Duration)` | How long an entry stays in the hybrid-collections cache after it is written. The default is one hour, and zero or a negative value keeps it. |

### Crypto

| Option | Purpose |
|---|---|
| `WithCryptoProvider(name, provider)` | Registers a named encryption provider. |
| `WithDefaultCryptoProvider(name)` | Selects the default crypto backend. |
| `WithCryptoService(service)` | Replaces the entire crypto service. |
| `WithEncryptionKey(key string)` | Base64-encoded 32-byte key for the default local AES-GCM provider. |
| `WithDataKeyCacheTTL(d time.Duration)` | How long decrypted KMS data keys stay cached. Zero turns the cache off. |
| `WithDataKeyCacheMaxSize(n int)` | Maximum number of cached KMS data keys. |
| `WithAWSKMS(k AWSKMSConfig)` | AWS Key Management Service configuration. |
| `WithGCPKMS(k GCPKMSConfig)` | Google Cloud KMS configuration. |
| `WithDeprecatedKeyIDs(ids ...string)` | Key IDs that remain valid for decryption but are no longer used to encrypt. |
| `WithActiveKeyID(keyID string)` | Key that a provider registered with `WithCryptoProvider` uses for new encryptions. Without it, the provider uses the key from its own `Config`. |

### Email

| Option | Purpose |
|---|---|
| `WithEmailProvider(name, provider)` | Registers a named email transport, such as SES, SendGrid or SMTP. |
| `WithDefaultEmailProvider(name)` | Selects the default transport. |
| `WithEmailService(service)` | Replaces the entire email service. |
| `WithEmailDispatcher(config)` | Configures the queue-backed dispatcher. |
| `WithEmailDeadLetterQueue(dlq)` | Routes failed emails to a dead-letter queue. |

### Storage

These options configure file storage. The [Storage URLs and presigning](#storage-urls-and-presigning) section covers presigned uploads.

| Option | Purpose |
|---|---|
| `WithStorageProvider(name, provider)` | Registers a named storage provider, such as S3, R2 or GCS. |
| `WithDefaultStorageProvider(name)` | Selects the default provider. |
| `WithSystemStorageProvider(provider)` | Registers the storage backend that Piko uses for its own system files. |
| `WithStorageService(service)` | Replaces the entire storage service. |
| `WithStorageDispatcher(config)` | Configures the storage dispatcher. |

Piko also stores its own files, such as the compiled framework assets. It keeps them in the `WithSystemStorageProvider` backend when one is set, and otherwise in the provider chosen with `WithDefaultStorageProvider` or a provider named `"default"`. When none of these exists, Piko keeps them in the binary or on local disk. A provider registered under any other name, such as `"s3"` for uploads, therefore serves only your application.

### LLM and embedding

| Option | Purpose |
|---|---|
| `WithLLMProvider(name, provider)` | Registers a named LLM provider, such as OpenAI, Anthropic or a local model. |
| `WithDefaultLLMProvider(name)` | Selects the default LLM. |
| `WithLLMService(service)` | Replaces the entire LLM service. |
| `WithLLMCacheProvider(name)` | Selects the provider for LLM responses and budget data. By default, both stay in each process. |
| `WithEmbeddingProvider(name, provider)` | Registers a named embedding backend. |
| `WithDefaultEmbeddingProvider(name)` | Selects the default embedding backend. |
| `WithLLMCacheMaxBytes(maxBytes)` | Approximate memory cap on the in-memory LLM response cache. The default is 256 MiB, and zero keeps it. Responses over 8 MiB are not cached. |

### Captcha

| Option | Purpose |
|---|---|
| `WithCaptchaProvider(name, provider)` | Registers a named captcha provider, such as Turnstile or hCaptcha. |
| `WithDefaultCaptchaProvider(name)` | Selects the default provider. |

### Spam detection

| Option | Purpose |
|---|---|
| `WithSpamDetection(opts SpamDetectionOptions)` | Configures the built-in spam checks for actions that implement `SpamProtected`. Set `Enabled` to `true` to turn the checks on, because the option always applies `Enabled` and a value of `false` switches detection off. `ScoreThreshold` sets the score at which Piko rejects a submission (default `0.7`), and `BlocklistPatterns` adds regular expressions to block. |
| `WithSpamDetector(name, detector)` | Registers a named spam detector. Registering one replaces the built-in checks, while the `WithSpamDetection` threshold still applies. |
| `WithSpamFeedbackStore(store)` | Sets the backend that stores spam feedback. |

### Image and video

| Option | Purpose |
|---|---|
| `WithImageProvider(name, provider)` | Registers a named image transformer, such as vips or imaginary. |
| `WithDefaultImageProvider(name)` | Selects the default image backend. |
| `WithImageService(service)` | Replaces the entire image service. |
| `WithImage(config)` | Registers additional image profiles. |
| `WithVideoProvider(name, provider)` | Registers a named video transcoder, such as ffmpeg. |
| `WithDefaultVideoProvider(name)` | Selects the default video backend. |
| `WithVideoServiceConfig(config)` | Sets the video service limits, such as resolution, bitrate, input size and timeout. |
| `WithVideoService(service)` | Replaces the entire video service. |

### Notifications and events

| Option | Purpose |
|---|---|
| `WithNotificationProvider(name, provider)` | Registers a named notification provider. |
| `WithDefaultNotificationProvider(name)` | Selects the default notification backend. Without it, the first registered provider is the default. |
| `WithEventsProvider(provider)` | Provider for the internal event bus. |
| `WithEventBus(bus)` | Replaces the event bus implementation. |

### Other services

| Option | Purpose |
|---|---|
| `WithRegistryService(service)` | Replaces the route registry. |
| `WithCapabilityService(service)` | Replaces the capability service. |
| `WithOrchestratorService(service)` | Replaces the background-task orchestrator. |
| `WithI18nService(service)` | Replaces the i18n service. |
| `WithHighlighter(h)` | Syntax highlighter for code blocks in Markdown. |
| `WithMarkdownParser(parser)` | Markdown parser implementation. See [Markdown parser options](#markdown-parser-options). |
| `WithPMLTransformer(t)` | Transformer for PML, the Piko Markup Language used in emails. |
| `WithPMLBreakpoint(width string)` | Sets the screen width below which PML email layouts stack, for example `"600px"`. The default is `480px`. |

### Markdown parser options

`markdown_provider_goldmark.NewParser(opts...)` constructs the Goldmark provider that `WithMarkdownParser` accepts, and takes these options:

| Option | Default | Purpose |
|---|---|---|
| `WithExtensions(extensions...)` | No additional extensions | Adds Goldmark extensions to the provider's built-in set. |
| `WithMaxInputSize(bytes)` | 16 MiB | Maximum document size. Larger documents return `ErrInputTooLarge`. |
| `WithMaxNestingDepth(depth)` | 1,000 | Maximum number of blockquote or list markers opening on one line. Deeper input returns `ErrNestingTooDeep`. |

Values below one keep the default input-size or nesting limit. These options belong to `piko.sh/piko/wdk/markdown/markdown_provider_goldmark`.

## Security

| Option | Purpose |
|---|---|
| `WithCSRFSecret(key []byte)` | 32-byte key used to sign CSRF tokens. |
| `WithCSRFTokenMaxAge(d)` | How long a CSRF token stays valid. |
| `WithCSRFSecFetchSiteEnforcement(enabled)` | Enforces the `Sec-Fetch-Site` header alongside the token. |
| `WithConfigResolvers(resolvers...)` | Registers resolvers for `Secret[T]` values and for placeholders such as `vault:secret/app#key` in other `With*` values. The `env:`, `file:` and `base64:` resolvers are built in, and a registered resolver with one of those prefixes replaces the built-in one. |
| `WithAuthProvider(provider)` | Authentication provider. |
| `WithAuthGuard(config)` | Route-level authorisation rules. |
| `WithTrustedProxies(cidrs...)` | CIDRs of reverse proxies whose `X-Forwarded-*` headers Piko should honour. These cover the client IP and, with `WithForceHTTPS`, the forwarded scheme. |
| `WithCloudflareEnabled(enabled)` | Trusts Cloudflare's `CF-Connecting-IP` header. |
| `WithSecurityHeaders(headers SecurityHeadersConfig)` | HTTP security header policy, such as HSTS, `X-Frame-Options` and `Permissions-Policy`. |
| `WithCookieSecurity(cookies CookieSecurityConfig)` | Default `Secure`, `HttpOnly` and `SameSite` flags for cookies the framework writes. |
| `WithRateLimit(rl RateLimitConfig)` | Full rate-limiter configuration, including window, burst, per-IP or per-user limits and exclusions. |
| `WithRateLimitEnabled(enabled)` | Turns the rate limiter on or off without a full configuration. |
| `WithRateLimitIPv6PrefixBits(bits)` | IPv6 prefix used for rate limits on actions, presigned uploads and captcha. The default is 64 bits. Values outside 1 to 128 log a warning and use the default. |
| `WithSandbox(s SandboxConfig)` | Filesystem sandbox for Piko internals, with allowed roots and deny lists. |
| `WithReporting(r ReportingConfig)` | Configures the `Reporting-Endpoints` HTTP header. |
| `WithCaptcha(opts CaptchaOptions)` | Sets the default score threshold for score-based captcha providers and the secret of the built-in `hmac_challenge` provider. Turnstile, reCAPTCHA v3 and hCaptcha take their keys from the `Config` passed to their own `NewProvider`. |

### Content Security Policy

| Option | Purpose |
|---|---|
| `WithCSP(configure)` | Builds a CSP in code. |
| `WithCSPString(policy)` | Supplies a raw CSP string. |
| `WithPikoDefaultCSP()` | Uses Piko's recommended default policy. |
| `WithStrictCSP()` | Strict policy, with no inline scripts and no `eval`. |
| `WithRelaxedCSP()` | Permissive policy for legacy content. |
| `WithAPICSP()` | Minimal policy for API-only endpoints. |
| `WithReportingEndpoints(endpoints...)` | Targets for CSP violation reports. |
| `WithCrossOriginResourcePolicy(policy)` | Value of the `Cross-Origin-Resource-Policy` header. |

## Frontend

| Option | Purpose |
|---|---|
| `WithFrontendModule(module, config...)` | Enables a built-in frontend module, such as `ModuleAnalytics`, `ModuleToasts` or `ModuleModals`. |
| `WithCustomFrontendModule(name, content, config...)` | Ships a custom JavaScript bundle as a first-class module. |
| `WithComponents(defs...)` | Registers external `.pkc` components. |
| `WithDevWidget()` | Shows the development-mode overlay. |
| `WithDevHotreload()` | Turns on hot reload in development mode. |
| `WithoutViewTransitions()` | Swaps the page at once on client-side navigation, with no View Transition. |

By default, client-side navigation runs each page swap in a [View Transition](https://developer.mozilla.org/docs/Web/API/View_Transition_API) where the browser supports one, and the `::view-transition` pseudo-elements style it. A click during a transition reaches the element under the pointer on the new page. See [About routing](../explanation/about-routing.md) for how this works.

## Performance and caching

| Option | Purpose |
|---|---|
| `WithCSSTreeShaking()` | Removes unused CSS at build time. |
| `WithCSSTreeShakingSafelist(classes...)` | Classes that tree-shaking keeps. |
| `WithCSSReset(opts...)` | Adds a CSS reset to pages, partials and emails. Without options, it uses a simple reset that zeroes margins and padding and sets border-box sizing. |
| `WithAutoMemoryLimit(provider)` | Sets `GOMEMLIMIT` from a function that reports the memory available in the environment. |
| `WithRegistryMetadataCacheConfig(config)` | Tunes the expiry and size of the registry metadata cache. |
| `WithRegistryBlobGCHoldGrace(grace time.Duration)` | How long registry blob garbage collection pauses after a registry migration that removes data, so running releases can republish first. Zero or less keeps the default of 24 hours. |
| `WithASTCacheMaxFrameBytes(n int64)` | Largest persisted template AST cache frame that the build writes or reads back. The default is 256 MiB. |
| `WithASTCacheMaxPruneEntries(n int)` | Maximum number of entries checked for removal when the template AST cache starts. The default is 100,000. |
| `WithASTCacheCompression(enabled bool)` | Compresses persisted template AST cache frames. On by default. |
| `WithTypeCacheCompression(enabled bool)` | Compresses the persisted Go type cache and the package export cache. On by default. `PIKO_TYPE_CACHE_COMPRESSION` sets the same value. |
| `WithAnnotationCacheCompression(enabled bool)` | Compresses persisted annotation cache entries. On by default. `PIKO_ANNOTATION_CACHE_COMPRESSION` sets the same value. |
| `WithAnnotationCacheMaxStringBytes(n int)` | Longest string a persisted annotation cache entry may hold. Zero keeps the default, which sets no limit below the entry size. `PIKO_ANNOTATION_CACHE_MAX_STRING_BYTES` sets the same value. |
| `WithAnnotationCacheMaxDepth(n int)` | Maximum nesting depth of a persisted annotation cache entry. Zero keeps the default of 65. `PIKO_ANNOTATION_CACHE_MAX_DEPTH` sets the same value. |
| `WithSearchIndexMaxBytes(n int64)` | Largest search index the server reads. The default is 512 MiB. |
| `WithSearchIndexMaxRecords(n int64)` | Combined limit on records and posting entries in one search index. The default is 64,000,000. |
| `WithSearchIndexMaxStrings(n int)` | Strings one search index may hold. The default is 16,000,000. |
| `WithSearchMaxPrefixTerms(n int)` | Terms one prefix lookup returns. The default is 1,000. |
| `WithSearchMaxQueryBytes(n int)` | Longest search query accepted, in bytes. The default is 4,096. |
| `WithSearchMaxQueryTerms(n int)` | Analysed terms one search query may contain. The default is 64. |
| `WithCollectionMaxBytes(n int64)` | Largest static collection blob accepted. The default is 1 GiB. |
| `WithCollectionMaxItems(n int)` | Items one static collection may hold. The default is 100,000. |
| `WithTaskDataLimits(limits TaskDataLimits)` | Sets storage limits for orchestrator tasks. The database applies `MaxDataBytes` to each payload and result separately (default 64 MiB), `MaxConfigBytes` per config (default 4 KiB), `MaxDataDepth` (default 128) and `MaxDataValues` (default 1,048,576). Zero or less keeps a default. The embedded persistence log stores the payload and result inside the task record, so `WithPersistenceMaxRecordBytes` bounds their combined size there instead of `MaxDataBytes`. |
| `WithPersistenceMaxRecordBytes(n int64)` | Largest artefact or task record the embedded persistence log writes or reads back. This includes the payload, result and rerun payload of a task. The default is 64 MiB. |
| `WithRegistryMetadataMaxBytes(n int64)` | Largest artefact metadata or profile settings frame the registry stores or reads back. The default is 64 MiB. Zero or less keeps the default. |
| `WithStorageObjectMetadataMaxBytes(n int64)` | Largest metadata sidecar kept beside one stored object. The default is 1 MiB. Zero or less keeps the default. |
| `WithStorageTransformerChainMaxBytes(n int64)` | Largest list of transformers recorded for one stored object. The default is 16 KiB. Zero or less keeps the default. |
| `WithTypeLoadMaxExportEntryBytes(n int64)` | Largest cached export data entry for one Go dependency package. The default is 256 MiB. Zero or less keeps the default. |

These options are passed inside `WithCSSReset(...)`:

| Option | Purpose |
|---|---|
| `WithCSSResetComplete()` | Uses the comprehensive reset, which adds element-level resets, typography defaults, heading sizes from theme variables and focus-ring styles. |
| `WithCSSResetPKOverride(css)` | Replaces the reset with project-specific CSS. |

## Build and code generation

| Option | Purpose |
|---|---|
| `WithExperimentalPrerendering(enabled bool)` | Renders eligible pages to HTML at build time instead of on each request. Email templates are never prerendered. |
| `WithExperimentalCommentStripping(enabled bool)` | Leaves HTML comments out of rendered output. |
| `WithExperimentalDwarfLineDirectives(enabled bool)` | Emits `//line` directives that the Go compiler records in its debug information, so that debuggers such as Delve can map breakpoints back to `.pk` files. Off by default. |
| `WithFormattedGeneratedCode(enabled bool)` | Formats the generated Go code with `gofmt`. |
| `WithVerifiedGeneratedCode(enabled bool)` | Parses the generated Go code again to check that it is valid. |
| `WithStandardLoader(enabled bool)` | Uses the standard `go/packages` loader for type inspection instead of the faster default. It is slower, but more stable with unusual dependency set-ups such as complex cgo builds. |
| `WithTypeExportCacheDirectory(directory string)` | Directory where the package loader keeps the export data of dependency packages for reuse across builds. Empty keeps the default, `piko/exportdata` under the user cache directory. |
| `WithCSSImportMaxBytes(n int)` | Total size of CSS that one component may pull in through `@import` rules before the build fails. The default is 32 MiB. |
| `WithCSSImportMaxDepth(n int)` | How deep a chain of CSS `@import` rules may nest before the build fails. The default is 64. |
| `WithEntryResultCacheBytes(limit int64)` | Memory bound on the annotation results the build keeps for reuse. Zero or less keeps the default of 1 GiB, or 256 MiB in the language server. |
| `WithScriptFactsMemoLimit(limit int)` | Number of parsed component scripts the build keeps for its cache keys. Zero or less keeps the default of 4096. |
| `WithSourceDiscoveryMaxEntries(limit int)` | Number of directory entries source discovery may walk before it fails, which guards against runaway trees. Zero or less keeps the default of 1,000,000. |
| `WithSchemaGeneration(options *SchemaGenerationOptions)` | Selects the [generated schema APIs and limits](schemas.md#generation-options). A nil pointer leaves the current settings unchanged. A non-nil field overrides the schema's `emit` block for every package. A nil field leaves the choice to the block, or to the Periwinkle default. Nonpositive limits, including the parse limits, the import limits (`MaxImportDepth`, `MaxImportedFiles`, `MaxSchemaBytesWithImports`) and `LockTimeout` (default 10 minutes), keep their defaults. |
| `WithSchemaCompatibilityMode(mode SchemaCompatibilityMode)` | Sets how generation handles a [breaking schema change](schemas.md#compatibility-modes). Choose `piko.SchemaCompatibilityEnforce` (default), `piko.SchemaCompatibilityWarn` or `piko.SchemaCompatibilityAcceptBreaking`. It wins over `PIKO_SCHEMAS_COMPATIBILITY`. The `--accept-breaking` flag of `piko generate` and `piko build` still wins over this option for that run. |
| `WithDevSchemaLimits(limits DevSchemaLimits)` | Bounds schema regeneration on save and the schema diagnostics that the development server sends to the browser. Zero or less keeps each default. See the table below. |
| `WithTypeUniverseMaxReplaceTargetEntries(limit int)` | Number of entries the build may walk in local `go.mod` `replace` targets before it fails. Zero or less keeps the default of 250,000. |

These `DevSchemaLimits` fields bound schema work in the development server.

| Field | Default | Purpose |
|---|---|---|
| `RegenerationTimeout` | 2 minutes | Longest time one regeneration after a save may run. |
| `GeneratedEchoWindow` | 3 seconds | How long file events for just-generated files are ignored. |
| `MaxGeneratedEchoes` | 4,096 | Number of generated files remembered for that window. |
| `MaxPendingChanges` | 256 | Schema changes queued behind a running regeneration. |
| `MaxBrowserDiagnostics` | 100 | Diagnostics in one browser event. |
| `MaxBrowserScopes` | 256 | Schema packages whose diagnostics are kept for newly opened tabs. |
| `MaxBrowserTextRunes` | 2,000 | Length of one diagnostic message, code or path. |

## Monitoring

| Option | Purpose |
|---|---|
| `WithMonitoring(opts...)` | Enables the gRPC monitoring endpoint. See [Monitoring sub-options](#monitoring-sub-options). |
| `WithProfiling(opts...)` | Enables the pprof HTTP server, which is separate from monitoring. See [Profiling options](#profiling-options). |
| `WithGeneratorProfiling(opts...)` | Profiles the project generator during `go run ./cmd/generator/main.go all`. See [Generator profiling options](#generator-profiling-options). |
| `WithMetricsExporter(exporter)` | Custom metrics exporter. |
| `WithSpanProcessor(p)` | Adds an OpenTelemetry span processor to Piko's tracer provider, so that every finished span also reaches the processor. |
| `WithQueryObserver(o)` | Registers an observer that receives a `QueryObservation` after every instrumented database statement. The observer must not block. |

### Monitoring sub-options

These options are passed inside `WithMonitoring(...)`:

| Option | Purpose |
|---|---|
| `WithMonitoringAddress(addr)` | Full address, as `host:port`. |
| `WithMonitoringBindAddress(addr)` | Overrides the bind address. |
| `WithMonitoringAutoNextPort(enabled)` | Picks the next available port if another process already holds the configured one. |
| `WithMonitoringTLS(opts...)` | TLS for the monitoring endpoint. See [Monitoring TLS options](#monitoring-tls-options). |
| `WithMonitoringTransport(factory)` | Transport factory, such as OTLP or Prometheus. |
| `WithMonitoringOtelFactories(factories)` | OpenTelemetry service factories. |
| `WithMonitoringProfiling()` | Attaches profiling handlers to the monitoring endpoint. |
| `WithMonitoringWatchdog(opts...)` | Enables the runtime watchdog, which monitors heap, goroutines, RSS, file descriptors and scheduler latency. See [Watchdog options](#watchdog-options). |
| `WithWatchdogNotifier(notifier)` | Sets how watchdog events are delivered. |
| `WithWatchdogProfileUploader(uploader)` | Sets the remote storage backend for watchdog profile uploads. |

### Monitoring TLS options

These options are passed inside `WithMonitoringTLS(...)`:

| Option | Purpose |
|---|---|
| `WithMonitoringTLSCertFile(path string)` | Certificate file for the monitoring server. |
| `WithMonitoringTLSKeyFile(path string)` | Private key file for the monitoring server. |
| `WithMonitoringTLSClientCA(path string)` | Client CA file, which enables mTLS. |
| `WithMonitoringTLSClientAuth(authType string)` | Client certificate verification mode, for example `"require_and_verify"`. |
| `WithMonitoringTLSMinVersion(version string)` | Minimum TLS version, `"1.2"` or `"1.3"`. |
| `WithMonitoringTLSHotReload(enabled bool)` | Reloads the certificates automatically when they change. |

### Profiling options

These options are passed inside `WithProfiling(...)`:

| Option | Purpose |
|---|---|
| `WithProfilingPort(port int)` | Port for the pprof HTTP server. |
| `WithProfilingBindAddress(addr string)` | Bind address. |
| `WithProfilingAutoNextPort(enabled bool)` | Picks the next available port if the configured one is in use. Development mode turns it on by itself. |
| `WithProfilingBlockRate(rate int)` | pprof block profiler rate. |
| `WithProfilingMutexFraction(fraction int)` | Mutex profiler fraction. |
| `WithProfilingMemProfileRate(rate int)` | Memory profile sampling rate. |
| `WithProfilingRollingTrace()` | Turns on rolling execution traces. |
| `WithProfilingRollingTraceMinAge(d time.Duration)` | Minimum age before Piko keeps a trace. |
| `WithProfilingRollingTraceMaxBytes(n uint64)` | Maximum size of the rolling trace buffer. |

### Watchdog options

These options are passed inside `WithMonitoringWatchdog(...)`:

| Option | Purpose |
|---|---|
| `WithWatchdogHeapThresholdPercent(percent float64)` | Heap threshold as a fraction of `GOMEMLIMIT`. |
| `WithWatchdogHeapThresholdBytes(bytes uint64)` | Absolute heap threshold in bytes. |
| `WithWatchdogGoroutineThreshold(threshold int)` | Goroutine count that triggers a profile capture. |
| `WithWatchdogIncludeGoroutineStacks(enabled bool)` | Writes a readable `.stacks.txt` file with the full stack of every goroutine alongside each goroutine profile. Off by default, because the file can reach tens of megabytes. |
| `WithWatchdogCheckInterval(interval time.Duration)` | How often the watchdog checks runtime state. |
| `WithWatchdogCooldown(duration time.Duration)` | Minimum time between consecutive captures. |
| `WithWatchdogMaxProfilesPerType(count int)` | Maximum number of stored profiles per type. |
| `WithWatchdogProfileDirectory(directory string)` | Local directory for profile storage. |
| `WithWatchdogDeltaProfiling()` | Stores a baseline heap profile alongside each capture for delta analysis. |
| `WithWatchdogRSSThresholdPercent(percent float64)` | Fraction of the cgroup memory limit that triggers a capture. |
| `WithWatchdogFDPressureThresholdPercent(percent float64)` | Fraction of the soft file-descriptor limit that triggers a capture. |
| `WithWatchdogSchedulerLatencyP99Threshold(threshold time.Duration)` | p99 scheduler latency threshold. |
| `WithWatchdogMaxWarningsPerWindow(count int)` | Maximum number of warning-only events per window. |
| `WithWatchdogContinuousProfiling()` | Turns on the continuous-profiling loop. |
| `WithWatchdogContinuousProfilingInterval(interval time.Duration)` | Interval between routine continuous-profiling captures. |
| `WithWatchdogContinuousProfilingTypes(types ...string)` | Profile types captured on each cycle. |
| `WithWatchdogContinuousProfilingRetention(count int)` | Maximum number of continuous-profiling artefacts kept. |
| `WithWatchdogContinuousProfilingNotify()` | Sends a notification on each continuous-profiling capture. |
| `WithWatchdogContinuousProfilingUpload()` | Sends each routine capture to the profile uploader as well as storing it locally. By default, routine captures stay local. |
| `WithWatchdogContentionDiagnosticWindow(window time.Duration)` | Diagnostic window for contention events. |
| `WithWatchdogContentionDiagnosticAutoFire()` | Runs contention diagnostics automatically when a threshold is breached. |
| `WithWatchdogContentionDiagnosticBlockProfileRate(rate int)` | Block profile rate during contention diagnostics. |
| `WithWatchdogContentionDiagnosticMutexProfileFraction(fraction int)` | Mutex profile fraction during contention diagnostics. |

### Generator profiling options

These options are passed inside `WithGeneratorProfiling(...)`:

| Option | Purpose |
|---|---|
| `WithGeneratorProfilingOutputDir(directory string)` | Directory for captured generator profiles. |
| `WithGeneratorProfilingBlockRate(rate int)` | Block profiling rate during generator runs. |
| `WithGeneratorProfilingMutexFraction(fraction int)` | Mutex profiling fraction during generator runs. |
| `WithGeneratorProfilingMemProfileRate(rate int)` | Memory profiling sample rate during generator runs. |

### Diagnostics

| Option | Purpose |
|---|---|
| `WithDiagnosticDirectory(directory string)` | Single root directory for all runtime diagnostic artefacts, such as profiles, traces and crash dumps. |
| `WithCrashOutput(path string)` | Mirrors Go's crash output (`runtime/debug.SetCrashOutput`) to the given path. |
| `WithCrashTraceback(level string)` | Sets the `GOTRACEBACK` level. |

## Health

These options configure the health probe HTTP server, which serves the liveness, readiness and metrics endpoints on its own port, and the checks it runs.

| Option | Purpose |
|---|---|
| `WithCustomHealthProbe(probe)` | Registers a custom health probe. |
| `WithHealthTLS(opts...)` | TLS for the health endpoint. See [Health TLS options](#health-tls-options). |
| `WithReadinessInfoKeyFilter(fn)` | Replaces the rule that decides which provider information keys are too sensitive to send off the machine in readiness telemetry. A `nil` filter keeps the default. |
| `WithHealthEnabled(enabled bool)` | Turns the health probe HTTP server on or off. |
| `WithHealthProbePort(port int)` | Health server port. |
| `WithHealthBindAddress(addr string)` | Overrides the bind address. |
| `WithHealthMetricsEnabled(enabled bool)` | Exposes Prometheus metrics on the health server. |
| `WithHealthMetricsPath(path string)` | Path of the metrics endpoint. |
| `WithHealthLivePath(path string)` | Path of the liveness probe. |
| `WithHealthReadyPath(path string)` | Path of the readiness probe. |
| `WithHealthCheckTimeout(d time.Duration)` | Timeout for each probe. |
| `WithHealthAutoNextPort(enabled bool)` | Picks the next available port if another process already holds the configured one. |

### Health TLS options

These options are passed inside `WithHealthTLS(...)`:

| Option | Purpose |
|---|---|
| `WithHealthTLSCertFile(path)` | Path to the certificate file. |
| `WithHealthTLSKeyFile(path)` | Path to the private key file. |
| `WithHealthTLSMinVersion(version)` | Minimum TLS version, `"1.2"` or `"1.3"`. |

## SEO and website

| Option | Purpose |
|---|---|
| `WithSEO(config)` | Generates `sitemap.xml` and `robots.txt`. |
| `WithSitemapURLProvider(provider)` | Registers a build-time function that returns extra sitemap URLs for dynamic routes whose slugs come from application data. Content collections are expanded automatically. Requires `WithSEO`. |
| `WithRouteSource(source)` | Registers a build-time route source that lists the concrete URLs of a page bound to it with the `p-route-source` directive, so that localised paths and `hreflang` links are correct. Requires `WithSEO`. |
| `WithAssets(config)` | Image profiles, breakpoints and densities. |
| `WithWebsiteConfig(config piko.WebsiteConfig)` | Theme colours, fonts, favicons, supported locales, i18n strategy and site name. When it is set, Piko does not read `config.json`. |
| `WithWebsiteConfigMaxBytes(maxBytes int64)` | Maximum size of `config.json` during generation and start-up. Zero or less uses 1 MiB. |
| `WithSRI(enabled)` | Adds Subresource Integrity hashes to script and link tags. Enabled by default. |
| `WithFrameworkURLs(mode)` | Select `piko.ContentAddressed` (default) for immutable framework bundles and an import map on full pages, or `piko.Stable` for hosts that load stable specifiers directly. The run mode picks the bytes behind every framework URL: production serves the minified builds (`ppframework.<name>.min.es.js`, without the development checks and warnings), and `dev` and `dev-i` serve the readable ones. |

## Analytics

| Option | Purpose |
|---|---|
| `WithBackendAnalytics(collectors...)` | Registers backend analytics collectors. See the [Analytics API reference](analytics-api.md). |

## Database

| Option | Purpose |
|---|---|
| `WithDatabase(name, registration)` | Registers a database connection by name. |
| `WithDatabaseDriver(driver string)` | Default driver name, such as `postgres` or `d1`. |
| `WithPostgresURL(url string)` | Postgres connection string. |
| `WithPostgresMaxConns(n int32)` | Maximum pool size. |
| `WithPostgresMinConns(n int32)` | Minimum pool size. |
| `WithD1APIToken(token string)` | Cloudflare D1 API token. |
| `WithD1AccountID(id string)` | Cloudflare account ID. |
| `WithD1DatabaseID(id string)` | Cloudflare D1 database ID. |

## Storage URLs and presigning

| Option | Purpose |
|---|---|
| `WithStoragePublicBaseURL(url)` | Base URL for public download links. |
| `WithStoragePresignBaseURL(url)` | Base URL for generated presigned URLs. |
| `WithStoragePresign(cfg piko.StoragePresignConfig)` | Sets the presign secret, expiry, maximum body size and rate limits in one option. |
| `WithStoragePresignSecret(secret string)` | HMAC secret used to sign presigned URLs. |
| `WithStoragePresignDefaultExpiry(d time.Duration)` | Default expiry for presigned URLs. |
| `WithStoragePresignMaxExpiry(d time.Duration)` | Maximum allowed expiry. |
| `WithStoragePresignDefaultMaxSize(bytes int64)` | Default upload size cap. |
| `WithStoragePresignMaxMaxSize(bytes int64)` | Hard ceiling for upload size. |
| `WithStoragePresignRateLimit(n int)` | Requests per minute that one IP address may make for presigned URLs. |

## OpenTelemetry (OTLP)

OpenTelemetry Protocol (OTLP) export is configured in code. Pass a single `WithOTLP(piko.OtlpConfig{...})`, or use the per-field options in this table:

| Option | Purpose |
|---|---|
| `WithOTLP(cfg piko.OtlpConfig)` | Sets every OTLP field in one option. |
| `WithOTLPEnabled(enabled bool)` | Turns OTLP export on or off. |
| `WithOTLPEndpoint(url string)` | Collector endpoint. An `http://` scheme means plaintext and `https://` means TLS. A bare `host:port` uses TLS for `grpc` and `https`, and plaintext for `http`. |
| `WithOTLPProtocol(protocol string)` | `grpc`, `http` or `https`. |
| `WithOTLPTraceSampleRate(rate float64)` | Trace sampling rate, from 0.0 to 1.0. |
| `WithOTLPHeaders(headers map[string]string)` | Additional gRPC or HTTP headers. |
| `WithOTLPInsecureTLS(enabled bool)` | Skips server certificate verification while still using TLS. Use it only in test environments. Defaults to `false`. For plaintext, use an `http://` endpoint. |

## Source paths

| Option | Purpose |
|---|---|
| `WithBaseDir(path string)` | Project root directory. |
| `WithPagesSourceDir(path string)` | Pages directory (default `pages/`). |
| `WithPartialsSourceDir(path string)` | Partials directory. |
| `WithComponentsSourceDir(path string)` | Components directory. |
| `WithEmailsSourceDir(path string)` | Email templates directory. |
| `WithPdfsSourceDir(path string)` | PDF templates directory. |
| `WithE2ESourceDir(path string)` | End-to-end tests directory. |
| `WithAssetsSourceDir(path string)` | Static assets directory. |
| `WithSVGProjectRoots(roots ...string)` | Sets the directories to scan for dynamic `piko:svg` sources at build time. Paths are relative to the project base directory. Each call replaces the previous list. An empty list scans the asset source directory. Other SVGs use runtime lookup, which in production searches only the asset and component source directories. |
| `WithI18nSourceDir(path string)` | Locale files directory. |
| `WithSchemasSourceDir(path string)` | Periwinkle schema (`.pwk`) directory (default `schemas/`). Piko generates a Go package next to each schema. See [schemas](schemas.md). |
| `WithBaseServePath(path string)` | URL prefix for routed pages. |
| `WithPartialServePath(path string)` | URL prefix for partial responses. |
| `WithActionServePath(path string)` | URL prefix for server actions. |
| `WithLibServePath(path string)` | URL prefix for the runtime library. |
| `WithDistServePath(path string)` | URL prefix for the build output. |
| `WithArtefactServePath(path string)` | URL prefix for build artefacts. |

## PDF rendering

| Option | Purpose |
|---|---|
| `WithPdfLayoutLimits(limits PdfLayoutLimits)` | Sets service-wide [PDF layout limits](pdf-api.md#limits). Fields that are zero or negative keep their defaults, and per-render limits take precedence. |
| `WithPdfMaxImagePixels(pixels int)` | Caps the pixel area (width times height) of any image a PDF embeds. Defaults to 100,000,000 pixels, and zero or a negative value keeps the default. |
| `WithPdfFont(family string, weight int, italic bool, data []byte)` | Registers a static font face, so that a document whose `font-family` names it uses it instead of the bundled Noto Sans. Register one face per weight and style. A weight with no face of its own uses the family's 400 face. |
| `WithPdfVariableFont(family string, weightMin, weightMax int, italic bool, data []byte)` | Registers an OpenType variable font that covers every weight on its weight axis between `weightMin` and `weightMax`. |

## I18n

| Option | Purpose |
|---|---|
| `WithI18nDefaultLocale(locale string)` | Overrides the default locale, which `WithWebsiteConfig` can also set. |
| `WithI18nManifestMaxBytes(n int64)` | Largest compiled i18n file (`dist/i18n.bin`) the server reads. The default is 64 MiB. |
| `WithI18nJSONFileMaxBytes(n int64)` | Largest JSON translation file the server reads. The default is 16 MiB. |

## Single-binary deployment

| Option | Purpose |
|---|---|
| `WithEmbeddedPikoFolder(fsys fs.FS)` | Serves runtime data (registry snapshot, blobs and storage) from an embedded filesystem. Scaffolded projects get this automatically from a `piko build` binary in prod mode, and the option remains for hand-written embeds. |
| `WithEmbeddedManifest(data []byte)` | Serves the compiled manifest from embedded bytes. Piko registers it automatically alongside the embedded folder. |
| `WithEmbedScope(scope EmbedScope)` | Selects how much generation copies into the embed payload. `EmbedAll`, the default, embeds everything. `EmbedSourceOnly` is reserved and currently fails generation with an error. |
| `WithoutEmbeddedRuntime()` | Runs a `piko_embed`-tagged binary against `dist/` and `.piko/` on disk, ignoring the embedded payload. |
| `WithInMemoryRuntimeStore(maxBytes int64)` | Keeps assets that are rendered or derived after release in a bounded in-memory store, layered over the embedded read-only files. It suits a single binary with no object store. The store loses its contents on restart and evicts blobs once it is full, so use a disk or object-store provider when the files must last. Zero or less uses the default of 128 MiB. |
| `WithReleaseID(id string)` | Tags this build's release identity for canary and rolling deploys on a shared backend. Defaults to the VCS revision. |
| `WithModuleName(name string)` | Go module name for runtime `@/` alias resolution, such as favicon `Src` paths. It takes precedence over every other source. Without it, a `piko_embed`-tagged binary uses the module it was built from, whatever its working directory, and any other run uses the `go.mod` found above the working directory. |

## Miscellaneous

| Option | Purpose |
|---|---|
| `WithValidator(v)` | Overrides the struct validator used for action parameters. |
| `WithJSONProvider(provider)` | Overrides the JSON implementation. |

## Server-instance methods (not options)

Call these methods on the server returned by `piko.New(...)` before calling `Run`.

| Method | Purpose |
|---|---|
| `(*SSRServer).WithSymbols(symbols ...piko.SymbolExports)` | Optional. Registers custom Go symbols for interpreted mode. See the [runtime symbols reference](runtime-symbols.md#register-custom-symbols). |
| `(*SSRServer).WithInterpreterProvider(provider)` | Registers the provider that `dev-i` requires, typically `interp_provider_pipit.NewProvider()`. See the [interpreter API](interpreter-api.md) and the [set-up guide](../how-to/interpreted-mode.md). |
| `(*SSRServer).RegisterLifecycle(component LifecycleComponent)` | Registers a component for managed start-up and shutdown. See the [lifecycle API reference](lifecycle-api.md). |
| `(*SSRServer).RetireRelease(ctx context.Context, release string) error` | Removes a retired release's records, references and lease from the shared registry. Deploy tooling calls it once the release has scaled to zero. See [how to run canary and rolling deploys](../how-to/deployment/canary-and-rolling-deploys.md). |

## See also

- [About configuration](../explanation/about-configuration.md) for the reasoning behind code-only configuration.
- [How to load secrets lazily with Secret[T]](../how-to/secrets.md) for `WithConfigResolvers`.
- [How to add a custom health probe](../how-to/health-checks.md) for `WithCustomHealthProbe`.
- [How to wire backend analytics](../how-to/analytics.md) for `WithBackendAnalytics`.
- [Secrets API reference](secrets-api.md).
- [Lifecycle API reference](lifecycle-api.md).
- [Analytics API reference](analytics-api.md).
- [Schemas reference](schemas.md) for `WithSchemasSourceDir` and `WithSchemaGeneration`.
