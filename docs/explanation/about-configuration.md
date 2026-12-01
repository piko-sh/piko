---
title: About configuration
description: Why Piko configures the framework through Go code, the optional config.json that supplies the website configuration, and where deploy-time secrets fit in.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 40
---

# About configuration

Pass framework options to `piko.New`. Set themes, fonts and locales with `WithWebsiteConfig`, or put those settings in a project-root `config.json`. Without either source, Piko uses an empty website configuration.

## Configuration as options

The same options work in development and production. Supply deployment-specific values in `main`.

```go
ssr := piko.New(
    piko.WithPort(8080),
    piko.WithAutoNextPort(true),
    piko.WithCSRFSecret(secretKey),
    piko.WithLogLevel("info"),
    piko.WithRateLimit(piko.RateLimitConfig{
        Enabled:        new(true),
        HeadersEnabled: new(true),
    }),
    piko.WithCSSReset(piko.WithCSSResetComplete()),
    piko.WithDevWidget(),
)
```

Settings that only make sense together, such as security headers, rate limiting or the logger, take a single configuration struct (for example `WithRateLimit(piko.RateLimitConfig{...})` or `WithLogger(piko.LoggerConfig{...})`), while other settings have one option each. The [bootstrap options reference](../reference/bootstrap-options.md) lists every option.

## Why code rather than files

Piko is a framework that you compile into a binary, so routes, generators, asset pipelines, build modes and the rest of the framework's wiring are fixed at `go build` time. A settings file read alongside the options would give users a second way to configure the same settings, and the two would drift apart without warning. Piko therefore accepts framework settings only as Go options, which the type system checks.

This matches the convention among server-rendering frameworks, because Nuxt, Next.js, Astro, SvelteKit, Remix, Vite and Tailwind all configure themselves through executable TypeScript or JavaScript modules rather than YAML. Next.js went further and [deprecated and removed](https://nextjs.org/docs/app/guides/upgrading/version-16) its file-based runtime configuration in favour of reading environment variables from application code.

## The environment variable exceptions

Piko makes a small number of exceptions to the code-only rule, each for a setting that an operator may need to change without rebuilding the binary. `piko.New` reads `PIKO_LOG_LEVEL` once, before any options apply, so you can raise log verbosity in production, and an explicit `WithLogLevel(...)` option in your `main` overrides it:

```bash
PIKO_LOG_LEVEL=debug ./my-app prod
```

`piko.New` reads `PIKO_PORT` and `PIKO_DWARF_LINE_DIRECTIVES` in the same way. `PIKO_PORT` sets the default port, which `WithPort(...)` overrides, so a platform that assigns ports can start the same binary on any of them. Setting `PIKO_DWARF_LINE_DIRECTIVES` to `true` on the generator maps generated code back to `.pk` files for breakpoint debugging, as [How to debug your Piko app with breakpoints](../how-to/debug-with-breakpoints.md) describes. An explicit `WithExperimentalDwarfLineDirectives(...)` option overrides it, and a value that is not a boolean produces a warning and is ignored.

A few more variables describe the running process rather than configure it. `PIKO_SERVICE_NAME`, `PIKO_SERVICE_VERSION` and `PIKO_ENVIRONMENT` name the service in logs and telemetry, `PIKO_DISABLE_CONSOLE_LOG=true` turns off console logging, and `PIKO_ENV=production` enables Piko's production advisories at start-up. Piko reads no other environment variables, so anything secret, environment-specific or built from several sources belongs in your `func main`, which passes it to the matching option.

## Deploy-time values and your own loader

Read credentials and deployment settings in `main` and pass them to the options that use them.

```go
ssr := piko.New(
    piko.WithCSRFSecret([]byte(os.Getenv("CSRF_SECRET"))),
    piko.WithPostgresURL(os.Getenv("DATABASE_URL")),
    piko.WithStoragePresignSecret(os.Getenv("STORAGE_PRESIGN_SECRET")),
)
```

When your settings need more structure, a small loader such as [koanf](https://github.com/knadh/koanf), [viper](https://github.com/spf13/viper), [envconfig](https://github.com/kelseyhightower/envconfig) or one you write yourself can gather them. Piko also ships a general-purpose loader and secret resolvers in [`piko.sh/piko/wdk/config`](../reference/config-api.md), which you can use for your own settings or replace with another library.

## Secret resolvers

Secrets often live in a dedicated store rather than in the environment, so the `wdk/config` package can expand placeholder strings such as `"aws-secret:my/key"` in your own configuration. It provides resolvers for AWS Secrets Manager, GCP Secret Manager, Azure Key Vault, Kubernetes Secrets and HashiCorp Vault, all of which satisfy the generic `Resolver` interface, so you can register them with the global registry or compose them into a custom `Loader`. [How to expand secret placeholders at start-up](../how-to/deployment/secrets-resolvers.md) shows both approaches. Piko's `Secret[T]` type uses the same resolvers but fetches each value only when code asks for it, and [About secrets](about-secrets.md) compares the two.

## Website configuration

Website-level metadata (theme colours, favicons, fonts, supported locales and the i18n strategy) describes the site rather than the framework, so it has its own option, `WithWebsiteConfig`:

```go
ssr := piko.New(
    piko.WithWebsiteConfig(piko.WebsiteConfig{
        Name: "My Site",
        I18n: piko.I18nConfig{
            DefaultLocale: "en",
            Locales:       []string{"en", "fr", "de"},
        },
        // theme, fonts, favicons, ...
    }),
)
```

A `config.json` in the project root can supply the same settings instead, which suits teams that prefer to edit site metadata as data. Piko reads the file during generation and again at server start-up whenever `WithWebsiteConfig` is not set, and it treats a file it cannot read or parse as a fatal error rather than starting with a half-configured site. The [bootstrap options reference](../reference/bootstrap-options.md#seo-and-website) covers the file's size limit and the related options.
