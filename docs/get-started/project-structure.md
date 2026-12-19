---
title: Project structure
description: The folder layout that piko new creates, with a one-line purpose and a deep-link for each directory.
nav:
  sidebar:
    section: "get-started"
    subsection: "overview"
    order: 40
---

# Project structure

A new Piko project keeps routable pages in `pages/`, reusable templates in `partials/` and client components in `components/`.

<p align="center">
  <img src="../diagrams/project-structure-map.svg"
       alt="The generator reads the source directories and writes compiled assets and Go files. The server starts from cmd/main/main.go and uses the generated dist package."
       width="760"/>
</p>

For the reasoning behind the folder conventions and the generator pipeline that relies on them, see [about project structure](../explanation/about-project-structure.md).

## The scaffolded tree

The wizard writes the following layout:

```text
my-app/
├── dist/                 # Generated Go (action registry, page handlers) plus compiled assets. Committed, because the binary blank-imports it.
├── actions/              # Server actions (Go), with one subdirectory per package (for example actions/greeting)
├── components/           # Client components (.pkc)
├── pages/                # Page routes (.pk), plus index_test.go for the scaffolded home page
├── partials/             # Reusable template fragments (.pk)
├── styles/               # Shared CSS (theme.css is imported by the scaffolded pages)
├── pkg/                  # Public Go packages (optional)
├── schemas/              # Periwinkle schemas and generated Go packages.
├── lib/icons/            # SVG icons used by the scaffolded layout
├── e2e/                  # End-to-end tests
├── internal/
│   └── piko.go           # Shared piko configuration: NewServer(mode) for runtime, NewGenerator() for build-time. Both binaries call it.
├── cmd/
│   ├── generator/main.go # Build-time generator. Calls internal.NewGenerator() and ssr.Generate(...).
│   └── main/main.go      # Runtime server. Calls internal.NewServer(command) and ssr.Run(command).
├── .air.toml             # Air live-reload configuration
├── .dockerignore
├── .gitignore
├── Dockerfile
├── go.mod
└── go.work
```

The wizard creates only the folders shown above, together with `internal/piko.go` and a `README.md` in most folders that describes what belongs there. Other directories appear as a project grows. Add `emails/` for mail templates, `pdfs/` for PDF templates, `content/` for Markdown collections, `locales/` for translation files, `assets/` for static files and `db/` for SQL queries and migrations as you need them. The generator writes runtime artefacts under `.piko/`, which is gitignored, and writes generated Go and compiled assets into `dist/`. The wizard also scaffolds `dist/generated.go`, so a fresh checkout builds without first running the generator. Because the `cmd/main` binary blank-imports `dist/` to register actions, you commit `dist/` to version control.

## Folder-by-folder

| Folder | Contains | Where to read next |
|---|---|---|
| `pages/` | `.pk` files. One file per route. The filename (`pages/about.pk`) maps to the URL (`/about`). | [routing rules reference](../reference/routing-rules.md), [tutorial 01: your first page](../tutorials/01-your-first-page.md) |
| `partials/` | Reusable PK fragments composed into pages with `<piko:partial is="layout">`. Not routable. | [how to use a layout partial](../how-to/partials/layout.md) |
| `components/` | PKC files. Each becomes a Web Component on the client. By convention, project components use the `pp-` prefix. | [client components reference](../reference/client-components.md), [tutorial 02: adding interactivity](../tutorials/02-adding-interactivity.md) |
| `actions/` | Go structs embedding `piko.ActionMetadata`. Each becomes a typed RPC endpoint. One subdirectory per package. | [server actions reference](../reference/server-actions.md), [tutorial 03: server actions and forms](../tutorials/03-server-actions-and-forms.md) |
| `emails/` | PK templates rendered to PML for email delivery. Create when needed. | [how to write email templates](../how-to/email-templates.md), [about email rendering](../explanation/about-email-rendering.md) |
| `pdfs/` | PK templates rendered to PDF. Create when needed. | [how to generate PDFs](../how-to/pdf-generation.md) |
| `content/` | Markdown files (or other collection sources). Create when a page declares `p-collection`. | [collections API reference](../reference/collections-api.md), [tutorial 04: shipping a real site](../tutorials/04-shipping-a-real-site.md) |
| `locales/` | One JSON file per locale. Global translations accessed through `r.T("key")`. Create when adding i18n. | [i18n API reference](../reference/i18n-api.md), [tutorial 07: going multilingual](../tutorials/07-going-multilingual.md) |
| `assets/` | Static files (images, fonts, icons). Create when needed. | [how to serve assets](../how-to/assets.md) |
| `styles/` | Shared CSS imported by pages and partials. The wizard creates it with `theme.css`, which holds the project's design tokens. | [how to scope and bridge component CSS](../how-to/templates/scoped-css.md) |
| `db/` | SQL query files (`db/queries/*.sql`) and migrations (`db/migrations/*.sql`). Create when adding a database. | [tutorial 05: data-backed pages](../tutorials/05-data-backed-pages.md), [querier reference](../reference/querier.md) |
| `schemas/` | Define binary formats in `.pwk` files and import the generated packages in pages and actions. Commit the packages, snapshots and options files. | [Schemas reference](../reference/schemas.md), [schema guide](../how-to/schemas.md) |
| `pkg/` | Public Go packages exported for reuse. | (standard Go layout) |
| `lib/icons/` | SVG icons referenced by the scaffolded layout. | (project-local) |
| `e2e/` | End-to-end tests for the scaffolded site. | (project-local) |
| `internal/piko.go` | Shared `With*` option set used by every binary. Exposes `NewServer(mode, extras...)` for the runtime server and `NewGenerator(extras...)` for build-time tools. | [bootstrap options reference](../reference/bootstrap-options.md) |
| `cmd/generator/` | Build-time generator. Calls `internal.NewGenerator(...)` and `ssr.Generate(ctx, mode)`. Invoke with `piko generate`, or `go run ./cmd/generator/main.go all` directly. | [CLI reference](../reference/cli.md) |
| `cmd/main/` | Runtime server. Calls `internal.NewServer(command, ...)` and `ssr.Run(command)`. The mode comes from `os.Args[1]` (`dev`, `dev-i`, or `prod`). | [bootstrap options reference](../reference/bootstrap-options.md), [about swappable providers](../explanation/about-the-hexagonal-architecture.md) |

## Configuration

You configure Piko by passing `With*` options to `piko.New` in your project's Go code. A few settings also read a default from an environment variable, such as `PIKO_PORT` and `PIKO_LOG_LEVEL`, and a `With*` option overrides that default when you set one. For website settings, `WithWebsiteConfig` takes precedence over `config.json` in the project root. See [About configuration](../explanation/about-configuration.md).

The wizard scaffolds a small `internal/piko.go` package that collects the project's shared option set in one place, so `cmd/main/main.go`, `cmd/generator/main.go` and any other binary you add all draw from the same source:

```go
// internal/piko.go (excerpt)
func baseOptions() []Option {
    return []Option{
        piko.WithModuleName("myapp"), // pins the module path for @/ imports
        piko.WithCSSReset(piko.WithCSSResetComplete()),
        piko.WithAutoMemoryLimit(automemlimit.Provider()),
        piko.WithImageProvider("imaging", imaging.NewProvider(imaging.Config{})),
        piko.WithAutoNextPort(true),
        piko.WithWebsiteConfig(piko.WebsiteConfig{ /* theme, fonts, ... */ }),
        // optional, depending on wizard choices:
        // piko.WithJSONProvider(sonicjson.New()),
        // piko.WithValidator(playground.NewValidator()),
    }
}

func NewServer(mode string, extras ...Option) *Server {
    opts := baseOptions()
    if mode == RunModeDev || mode == RunModeDevInterpreted {
        opts = append(opts, piko.WithDevWidget(), piko.WithDevHotreload())
    }
    return piko.New(append(opts, extras...)...)
}

func NewGenerator(extras ...Option) *Server {
    return piko.New(append(baseOptions(), extras...)...)
}
```

The exact set in your project depends on the wizard's optional toggles (Sonic JSON, validator, interpreted mode and agents). Add new shared options to `baseOptions()`, and pass binary-specific options, such as databases, providers and custom routes, as `extras` from each `cmd/*/main.go`. See [configuration philosophy](../explanation/about-configuration.md) and [bootstrap options reference](../reference/bootstrap-options.md).

The wizard scaffolds these supporting files:

| File | Purpose | Where to read next |
|---|---|---|
| `.air.toml` | Air live-reload configuration. It watches Go files and templates and restarts the server when they change. | [Air on GitHub](https://github.com/air-verse/air) |
| `Dockerfile` | Production container build, scaffolded with sensible defaults. | [how to build for production](../how-to/deployment/production-build.md) |
| `.dockerignore`, `.gitignore` | Ignore files for Docker and git. | (standard) |

## What stays out of version control

The generator produces output under `.piko/` and `dist/`, and it manages both directories itself, so do not edit them by hand. The scaffolded `.gitignore` excludes `.piko/` along with `tmp/`, `bin/`, `.out/`, `air.log` and the usual IDE and OS files (`.idea/`, `.vscode/`, `.DS_Store`). Most of `dist/` is committed, because `cmd/main/main.go` blank-imports it (`_ "<module>/dist"`) so that action `init()` registration runs at startup. The `.gitignore` excludes the embedded payload, `dist/embed/` and `dist/embed_gen.go`, together with the generator's build state files `dist/.piko-generation`, `dist/.piko-generation.lock` and `dist/.piko-commit.journal`. The generator uses these files to number each build and to finish or roll back a build that was interrupted, and the running site never reads them. The wizard also scaffolds `dist/generated.go`, so a fresh checkout builds without first running the generator.

## What to do next

Pick one of these next steps:

- [Your first page](../tutorials/01-your-first-page.md) makes the first real edit in `pages/`.
- [Concepts](concepts.md) names every piece so the folders and their contents make sense in context.
- [About project structure](../explanation/about-project-structure.md) explains why the layout is what it is and how the generator reads it.
