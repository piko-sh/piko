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

The `piko` CLI scaffolds new projects, formats `.pk` and `.pwk` files, generates code, inspects binary files, profiles running servers and queries the monitoring endpoint.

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
| `piko generate` | Runs the project generator. Choose `all` (default), `manifest`, `assets`, `sql` or `schemas`. Only `all` and `schemas` accept [`--accept-breaking`](schemas.md#compatibility-modes). When the process has `PIKO_NATIVE_AOT=1` and the generator registers `aotgen.Option()`, it also writes `dist/aot/manifest.json`. |
| `piko build` | Generates and compiles a production binary. Set the path with `--output` or `-o` (default `bin/app`) and the generator mode with `--mode` (default `all`). Use `--no-embed` to serve `dist/` and `.piko/` from disk. See [`--accept-breaking`](schemas.md#compatibility-modes) for schema changes. With `--native-aot` (needs `--mode all`), the generator runs with `PIKO_NATIVE_AOT=1` and the build fails unless it wrote a fresh `dist/aot/manifest.json`. |
| `piko dev` | Generates assets, then runs the development server, like `go run ./cmd/generator all && go run ./cmd/main dev`. |
| `piko dev-i` | Generates assets, then runs the development server in interpreted mode, like `go run ./cmd/generator all && go run ./cmd/main dev-i`. It requires [interpreter registration](../how-to/interpreted-mode.md#register-the-interpreter). |
| `piko fmt` | Formats `.pk` and `.pwk` files in the specified files or directories. Use `-w` to write (default), `-r` to recurse, `-n` for a dry run, `-l` to list files needing changes or `--check` to exit with status 1 if changes are needed. |
| `piko explain [code...]` | Explains a diagnostic code from build output, such as the `T141` in `error [T141]`. It accepts a code in any case or its name (`ComparisonError`), and with no code, it lists every code. `--json` prints the same data as JSON. See [explaining a diagnostic](#explaining-a-diagnostic). |
| `piko extract <subcommand>` | Generates and checks native Go symbol tables for Pipit. See [symbol extraction](#symbol-extraction). |
| `piko inspect [type] <file>` | Prints JSON. Piko detects `manifest`, `i18n`, `search`, `collection` and `artefact` from the schema header, `bytecode` from its prefix and `wal` from the `.wal` extension. Use `--compact` for compact JSON. For WAL files, `--effective` shows the final state per key and `--parse-values` decodes JSON strings. |
| `piko inspect --schema <schema> <frame>` | Decodes a frame written by one of the project's own schemas and prints it as JSON. See [inspecting a schema frame](#inspecting-a-schema-frame). |
| `piko agents <install\|update\|uninstall>` | Installs, updates or removes Piko knowledge for AI coding tools such as Claude Code, Codex and Cursor. With no subcommand, it prints its usage. |
| `piko profile <url>` | Profiles a live server under load and captures CPU, memory, mutex and blocking profiles. Its flags are `--focus` (regular expression that limits the report to matching functions), `--duration` (seconds for each phase, default 30), `--concurrency` (concurrent connections, default 100), `--pprof-port` (port of the server's pprof endpoints, default 6060), `--output` (directory for profiles and the report, default `pprof`), `--cookie` (cookie header sent with load requests), `--header` (extra `Name: Value` header, repeatable), `--top` (entries per report section, default 60) and `--tui` (live dashboard). See [How to profile a Piko application](../how-to/profiling.md) for interpretation. |

## Explaining a diagnostic

Every coded diagnostic in build output ends with a pointer to its explanation:

```text
  = docs: https://piko.sh/diagnostics/T141 (or run: piko explain T141)
```

Run `piko explain` to list codes by family or `piko explain T141` for a specific explanation. Piko explains template, render and schema generation codes (`S001` to `S011`) directly. For SQL (`Q`) and Periwinkle (`P`) codes, the command points to the corresponding project's documentation. See the [diagnostics reference](diagnostics.md).

`piko explain` explains diagnostic codes. It is unrelated to `piko diagnostics`, which tests the connection to the monitoring server.

## Inspecting a schema frame

Piko parses the schema at run time and checks and prints the frame with Periwinkle's runtime inspection (`periwinkle.InspectJSON`). Nothing needs to be generated or compiled, and no Go toolchain runs.

```
piko inspect --schema <schema> [--root <Record>] [--salt <hex>] [--limit <key>=<value>]... [--import-root <dir>] [--timeout <duration>] [--compact] <frame>
```

The schema can be any of these:

- A `.pwk` file.
- A lineage directory of `v<N>.pwk` or `v<N>_<label>.pwk` revisions. Piko uses the revision whose fingerprint matches the frame header, or else the newest revision with the frame's compatibility ID.
- A directory with one `.pwk` file.
- A generated package directory with no `.pwk` file, such as `schemas/order/`. It maps back to the schema file of the same name beside it, `schemas/order.pwk`.

By default, `piko inspect` looks for imports in `schemas/` below the nearest `go.mod`. Set `PIKO_SCHEMAS_SOURCE_DIR` if your project uses a different schema directory. A schema outside that directory resolves imports relative to its own directory. Use `--import-root` to override the search directory. Imports through symbolic links are rejected.

| Flag | Default | Purpose |
|---|---|---|
| `--schema` | none | The schema file or directory. It is required for this form of the command. |
| `--root` | from the frame | The root record the frame must have. Piko always takes the root from the frame header. `--root` makes inspection fail with a clear error when the frame holds a different root or the schema has no such root. |
| `--salt` | none | The fingerprint salt used for encoding, in hex (up to 1,024 decoded bytes). Without the right salt the frame does not match the schema. |
| `--import-root` | the schemas directory | The directory that import paths are relative to. |
| `--limit` | see below | Raises or lowers one limit, as `key=value`. Repeat it for several limits. |
| `--timeout` | `2m` | The longest time reading, parsing and inspecting may take. The most it accepts is `1h`. |
| `--compact` | off | Prints compact JSON instead of indented JSON. |

The `--limit` keys are `bytes` (the largest frame, 256 MiB by default and at most 2 GiB) and `json-bytes` (the largest JSON output, 256 MiB by default). The other keys set the matching `wire.VerifyLimits` field and otherwise keep Periwinkle's default: `records`, `strings`, `blobs`, `depth`, `dag-nodes`, `dag-paths`, `record-stride`, `string-bytes`, `blob-bytes`, `slice-length` and `sections`.

The built-in types (`manifest`, `i18n`, `search`, `collection` and `artefact`) use the same runtime inspection with the schemas built into Piko and the limits of Piko's own readers. A collection prints a summary of each item instead of its encoded content.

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
piko fmt --check -r ./schemas
piko generate schemas
piko generate schemas --accept-breaking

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
piko inspect dist/manifest.bin  # detects the type
piko inspect search dist/collections/docs/search_fast.bin
piko inspect wal .piko/wal/data.wal
piko inspect bytecode .piko/bytecode/compiled/bytecode-abc.bin  # use an emitted filename
piko inspect --schema schemas/order.pwk order.bin
piko inspect --schema schemas/events --root Signup event.bin
piko inspect --schema schemas/order --limit slice-length=5000000 order.bin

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
- [Schemas reference](schemas.md) for `piko generate schemas`, `--accept-breaking` and `piko inspect --schema`.
- [Bootstrap options reference](bootstrap-options.md) for the server-side options that the monitoring commands read.
- [Monitoring API reference](monitoring-api.md) for the gRPC transport that the `piko get`, `piko watch`, `piko describe`, `piko tui` and `piko watchdog` commands use.
- [Watchdog API reference](watchdog-api.md) for the watchdog options and event types referenced by the `piko watchdog` subcommands.
- [Health API reference](health-api.md) for the endpoints `piko get health` and `piko describe health` query.
- [How to profile a Piko application](../how-to/profiling.md) for worked flows using `piko profile` and `piko profiling`.
- [How to build for production](../how-to/deployment/production-build.md) for `piko build` and `piko fmt` in a release pipeline.
- The source is [`cmd/piko/`](https://github.com/piko-sh/piko/tree/master/cmd/piko).
