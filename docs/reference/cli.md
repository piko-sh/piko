---
title: CLI reference
description: Every piko subcommand, flag, and usage pattern.
nav:
  sidebar:
    section: "reference"
    subsection: "tooling"
    order: 10
---

# CLI reference

The `piko` CLI scaffolds new projects, formats and inspects `.pk` files, profiles running servers and queries the monitoring endpoint.

## Usage

Every command follows this pattern:

```
piko [subcommand] [flags]
```

`piko help` prints a condensed list, and every subcommand accepts `--help` for its own usage.

## Project commands

| Command | Description |
|---|---|
| `piko new` | Creates a new Piko project through the interactive wizard. |
| `piko generate` | Generates assets and the manifest, like `go run ./cmd/generator all`. It accepts an optional mode argument, which is `all` (the default), `manifest`, `assets` or `sql`. |
| `piko build` | Generates, then compiles a self-contained production binary. Its flags are `--output`/`-o` (binary path, default `bin/app`), `--mode` (generate mode, default `all`) and `--no-embed` (builds a binary that serves `dist/` and `.piko/` from disk instead of embedding them). |
| `piko dev` | Generates assets, then runs the development server, like `go run ./cmd/generator all && go run ./cmd/main dev`. |
| `piko dev-i` | Generates assets, then runs the development server in interpreted mode, like `go run ./cmd/generator all && go run ./cmd/main dev-i`. It requires [interpreter registration](../how-to/interpreted-mode.md#register-the-interpreter). |
| `piko fmt` | Formats `.pk` template files. Its flags are `-w` (write, default `true`), `-r` (recurse), `-n` (dry run), `--check` (exit with status 1 if any file needs formatting) and `-l` (list files that need formatting). It accepts file or directory arguments. |
| `piko explain [code...]` | Explains a diagnostic code from build output, such as the `T141` in `error [T141]`. It accepts a code in any case or its name (`ComparisonError`), and with no code, it lists every code. `--json` prints the same data as JSON. See [explaining a diagnostic](#explaining-a-diagnostic). |
| `piko extract <subcommand>` | Generates and checks native Go symbol tables for Pipit. See [symbol extraction](#symbol-extraction). |
| `piko inspect <type> <file>` | Inspects FlatBuffers binary files. The type is one of `manifest`, `i18n`, `collection`, `search`, `bytecode` or `wal`. The `wal` type also accepts `--effective` (final state per key after replay) and `--parse-values` (parses JSON string values into native objects), and every type accepts `--compact` for compact JSON. |
| `piko agents <install\|update\|uninstall>` | Installs, updates or removes Piko knowledge for AI coding tools such as Claude Code, Codex and Cursor. With no subcommand, it prints its usage. |
| `piko profile <url>` | Profiles a live server under load and captures CPU, memory, mutex and blocking profiles. Its flags are `--focus` (regular expression that limits the report to matching functions), `--duration` (seconds for each phase, default 30), `--concurrency` (concurrent connections, default 100), `--pprof-port` (port of the server's pprof endpoints, default 6060), `--output` (directory for profiles and the report, default `pprof`), `--cookie` (cookie header sent with load requests), `--header` (extra `Name: Value` header, repeatable), `--top` (entries per report section, default 60) and `--tui` (live dashboard). See [How to profile a Piko application](../how-to/profiling.md) for interpretation. |

## Explaining a diagnostic

Every coded diagnostic in build output ends with a pointer to its explanation:

```text
  = docs: https://piko.sh/diagnostics/T141 (or run: piko explain T141)
```

`piko explain T141` prints the same explanation in the terminal, covering what the code means, when it is reported, how to fix it and an example. `piko explain` with no code lists every code by family. Codes starting with `Q` come from the SQL generator, so `piko explain` points to their explanation at seagull.sh. The [diagnostics reference](diagnostics.md) lists every code.

`piko explain` explains diagnostic codes. It is unrelated to `piko diagnostics`, which tests the connection to the monitoring server.

## Symbol extraction

`piko extract` uses `pipit.sh/pipit/sdk/extract` with Piko's `.pk` scanner, package exclusions and manifest defaults. It has these subcommands:

| Subcommand | Behaviour |
|---|---|
| `init` | Scans project imports and writes `piko-symbols.yaml`. The package list can be empty. Refuses to overwrite an existing file without `--force`. |
| `discover` | Reports packages that need symbol tables without writing a manifest. Imports it cannot load are printed as warnings. |
| `generate` | Generates symbol tables from a non-empty manifest. The default output is `internal/piko_symbols`. |
| `check` | Checks the manifest against project imports. |

`init`, `discover` and `check` leave out the project's own packages, which dev-i compiles from source, and follow their imports instead. They choose those packages' files as the interpreter does, with the `interp` build tag set and cgo off. Packages the server already provides, and packages named with `--ignore`, are not followed. Action packages are reached through the `.pk` files that import them. `--include-project` lists the project packages that your `.pk` files import without following them, for example so that you can register one as native code.

Each subcommand accepts `--help` for its flags. The [interpreted-mode guide](../how-to/interpreted-mode.md#add-native-package-symbols) covers the extraction workflow.

For bytecode inspection, `WithBytecodeEmission(dir)` writes diagnostic files under `<dir>/compiled/`. See the [interpreter API](interpreter-api.md#bytecode-emission) for their contents.

## Monitoring commands

Monitoring commands connect to the gRPC monitoring server (default `127.0.0.1:9091`) that a running Piko server exposes when started with [`WithMonitoring`](bootstrap-options.md#monitoring).

| Command | Description |
|---|---|
| `piko get <resource>` | Displays a resource, which is one of `health`, `tasks`, `workflows`, `artefacts`, `variants`, `metrics`, `traces`, `resources`, `dlq` or `ratelimiter`. |
| `piko describe <resource> [id]` | Shows detailed information for one resource entry. The resource is one of `health`, `task`, `trace`, `workflow`, `artefact`, `dlq`, `resources`, `ratelimiter`, `provider` or `providers`. `describe` uses singular resource names (`task`, `trace`, `workflow`, `artefact`), whereas `get` uses plurals. |
| `piko info [area]` | Displays system information for one area, which is one of `system`, `build`, `runtime`, `memory`, `gc` or `process`. |
| `piko watch <resource>` | Streams resource updates in real time. `--interval` sets the refresh interval (default `2s`). |
| `piko profiling enable <duration>` | Turns on on-demand profiling for a period. |
| `piko profiling status` | Reports whether profiling is active. |
| `piko profiling capture <kind> [duration]` | Captures one profile, which is one of `heap`, `cpu`, `goroutine`, `mutex`, `block`, `allocs` or `trace`. |
| `piko profiling disable` | Turns off on-demand profiling. |
| `piko diagnostics` | Tests the connection to the monitoring server. It is separate from `piko explain`, which explains diagnostic codes. |
| `piko tui` | Opens the interactive terminal UI. |
| `piko watchdog status` | Prints the watchdog's lifecycle, thresholds and continuous-profiling configuration. |
| `piko watchdog list [--type <t>]` | Lists stored watchdog profiles. |
| `piko watchdog download [<file> \| --latest --type <t>] [--dir <dir>]` | Downloads a stored profile, and its sidecar JSON, to the directory named by `--dir` (`-d`), which defaults to the current directory. |
| `piko watchdog prune [--type <t>]` | Removes stored watchdog profiles. |
| `piko watchdog history` | Prints the start-up history ring, where an unclean stop indicates a crash. |
| `piko watchdog events [--since <d>] [--type <t>] [--tail]` | Lists or streams watchdog events from the in-memory ring. |
| `piko watchdog contention-diagnostic` | Runs a one-off block and mutex contention diagnostic. |

## Other commands

| Command | Description |
|---|---|
| `piko version` | Shows the CLI version, like `piko --version`. |
| `piko help` | Shows the usage message. |

## Global flags (monitoring commands)

The monitoring commands accept these flags anywhere on the command line:

| Flag | Default | Purpose |
|---|---|---|
| `-e`, `--endpoint` | `127.0.0.1:9091` | gRPC monitoring server address. |
| `-o`, `--output` | `table` | Output format, which is `table`, `wide` or `json`. |
| `-n`, `--limit` | none | Maximum number of items to return. |
| `-t`, `--timeout` | `5s` | Connection and request timeout. |
| `--no-colour` | off | Turns off coloured output. |
| `--raw` | off | Alias for `--no-colour`. |
| `--no-headers` | off | Leaves table headers out of the output. |
| `--certs` | none | Path to the certificate directory for TLS connections to the monitoring server. |

## Examples

```bash
# Project bootstrap
piko new
piko fmt -w -r ./components

# Monitoring
piko get health
piko get health Liveness
piko get tasks -n 10
piko get health -o wide
piko get health -o json
piko get tasks --no-headers
piko describe health
piko describe task <id>
piko info memory
piko watch health --interval 2s

# Dispatcher dead-letter queue
piko get dlq
piko get dlq email -n 10

# Diagnostics and TUI
piko diagnostics
piko tui

# AI tooling integration
piko agents install

# Binary inspection
piko inspect manifest dist/manifest.bin
piko inspect wal .piko/wal/data.wal
piko inspect bytecode .piko/bytecode/compiled/bytecode-abc.bin  # use an emitted filename

# Extract dispatcher
piko extract init
piko extract discover
piko extract generate
piko extract check

# Live-server profiling
piko profile http://localhost:8080/
piko profile http://localhost:8080/ --focus "render"

# On-demand runtime profiling
piko profiling enable 30m
piko profiling status
piko profiling capture heap
piko profiling capture cpu 30s
piko profiling disable

# Watchdog
piko watchdog status
piko watchdog events --since 1h
piko watchdog events --tail
piko watchdog list --type heap
piko watchdog download --latest --type heap --dir ./pprof
piko watchdog history
piko watchdog contention-diagnostic
```

## See also

- [Diagnostics reference](diagnostics.md) for every code `piko explain` covers.
- [Bootstrap options reference](bootstrap-options.md) for the server-side options that the monitoring commands read.
- [Monitoring API reference](monitoring-api.md) for the gRPC transport that the `piko get`, `piko watch`, `piko describe`, `piko tui` and `piko watchdog` commands use.
- [Watchdog API reference](watchdog-api.md) for the watchdog options and event types referenced by the `piko watchdog` subcommands.
- [Health API reference](health-api.md) for the endpoints `piko get health` and `piko describe health` query.
- [How to profile a Piko application](../how-to/profiling.md) for worked flows using `piko profile` and `piko profiling`.
- [How to build for production](../how-to/deployment/production-build.md) for `piko build` and `piko fmt` in a release pipeline.
- The source is [`cmd/piko/`](https://github.com/piko-sh/piko/tree/master/cmd/piko).
