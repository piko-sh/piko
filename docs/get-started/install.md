---
title: Install and run
description: Install the Piko CLI, scaffold a project, and start the dev server in under five minutes.
nav:
  sidebar:
    section: "get-started"
    subsection: "overview"
    order: 20
---

# Install and run

Install the CLI, create a project and start its development server.

## Prerequisites

Piko targets Go 1.27 or later, so check your version with `go version` before you start. If you do not have Go, install it from [go.dev/dl](https://go.dev/dl/).

## Install the CLI

Install the `piko` command with `go install`:

```bash
go install piko.sh/piko/cmd/piko@latest
```

Confirm the installation:

```bash
piko version
```

If your shell cannot find `piko`, add the directory printed by `go env GOBIN` to your `PATH`. If `GOBIN` is empty, the binary goes in the first `GOPATH` entry’s `bin` directory, usually `~/go/bin`.

If you install from a prebuilt archive on the [releases page](https://github.com/piko-sh/piko/releases) instead, check the download first, as [How to verify a release download](../how-to/verify-a-release.md) describes.

## Create a project

Run the project wizard from the folder where you keep your projects:

```bash
piko new
```

The interactive wizard asks for a project name, a location and a Go module path. Answer the prompts and then move into the new directory:

```bash
cd my-project
```

See [Project structure](project-structure.md) for the generated files and directories.

## Install Air for live reload (optional)

[Air](https://github.com/air-verse/air) rebuilds and restarts your server when source files change. Install it with the following command.

```bash
go install github.com/air-verse/air@latest
```

Piko scaffolds an `.air.toml` configuration so Air knows which files to watch and which command to run.

## Start the dev server

You can start the server with Air or with the `piko` command. With Air, run:

```bash
air
```

Without Air, run:

```bash
piko dev
```

`piko dev` runs the generator and starts the server. To run the same steps separately, use `go run ./cmd/generator/main.go all` and then `go run ./cmd/main/main.go dev`.

Open the address printed by the server. The scaffold uses `http://localhost:8080` unless that port is busy.

## Run modes

Pass the run mode as the first argument to the compiled project binary.

| Mode | Command | Purpose |
|---|---|---|
| `dev` | `go run ./cmd/main/main.go dev` | Development mode with compiled templates. The scaffolded bootstrap enables the dev widget and hot-reload. |
| `dev-i` | `go run ./cmd/main/main.go dev-i` | Development mode that runs generated Go through Pipit without rebuilding the server for template edits. Requires an interpreter provider. |
| `prod` | `go run ./cmd/main/main.go prod` | Production mode, with the dev widget turned off. |

Without a run-mode argument, the scaffolded `cmd/main/main.go` uses `dev`, and Air also uses `dev` by default. To set up the interpreted workflow instead, follow [how to run interpreted mode](../how-to/interpreted-mode.md).

## What to do next

With the server running, pick one of these next steps:

- Read [Concepts](concepts.md) for the Piko vocabulary, which covers PK files, PKC components, actions, partials, collections, the querier, services and i18n.
- Start [Your first page](../tutorials/01-your-first-page.md) to make your first edit with narrative guidance.

For every CLI subcommand, flag and usage pattern, see the [CLI reference](../reference/cli.md).
