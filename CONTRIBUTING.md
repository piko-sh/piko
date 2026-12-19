# Contributing to Piko

## Requirements

Go 1.27+. Node.js 22+ if you are touching frontend or plugins. `make help` lists all the targets.

`make check` and `make test-all` need CGO tooling and the libvips and FFmpeg
development libraries. The full test suite also needs Java 21 for the IntelliJ plugin.

---

## Quick start

```bash
git clone https://piko.sh/piko.git
cd piko
go mod download
make test
```

For changes to Periwinkle schemas, Protocol Buffers or quicktemplate files, run `make tools-download` and `make generate-all`. The generator uses the `piko.sh/periwinkle` version that `go.mod` requires. To try a local Periwinkle checkout instead, set `PERIWINKLE_DIR` to its path.

---

## Code organisation

Piko often splits packages under `internal/` into three directories, called hexagons:

```text
internal/cache/
├── cache_domain/      # Business logic, port interfaces
├── cache_adapters/    # Concrete implementations (Redis, Otter, etc.)
└── cache_dto/         # Data transfer objects
```

Most public-facing packages follow this pattern because it allows extensibility. Domain defines the ports, adapters implement them, DTOs cross boundaries. Packages that could support extensibility should follow this pattern.

The `wdk/` directory is the public API surface. It re-exports internal types via aliases so users get a stable interface without importing `internal/` directly.

Dependency injection happens in `internal/bootstrap/`, using functional options (`WithEventBus(...)`, `WithCacheService(...)`, etc.). The options system exposes these at the root, or through a facade in wdk.

Entry points are in `cmd/piko` (CLI), `cmd/pikopls` (language server), and `cmd/wasm` (WebAssembly).

---

## Things to know

### Safe/unsafe build tags

Performance-sensitive code can use paired files. The default `*_unsafe.go`
implementation uses `unsafe`. The `*_safe.go` implementation is selected by `-tags safe`.

For string/bytes conversions, use the `internal/mem` package (`mem.String()`, `mem.Bytes()`).
Its zero-allocation implementation uses `//go:build !safe && !(js && wasm)`. Its
allocating implementation uses `//go:build safe || (js && wasm)`.

Tests must pass in both modes.

### Code generation

Run `make generate-all` after pulling schema changes. Periwinkle generates Go packages in `*_pwk/` beside the `.pwk` files in `*_schema/`.

### Adding or changing a Periwinkle schema

Piko stores and sends its own binary data as [Periwinkle](https://github.com/piko-sh/periwinkle/tree/v0.4.1) frames. Follow these steps for every schema, so each one is generated, checked, bounded and inspectable in the same way.

#### Name the schema and its roots

Put the schema in a `<package>_schema` package, such as `internal/storage/storage_schema`. Name the schema after its domain, such as `schema storage_meta`. Name each `@root` record after the record it holds, such as `ObjectMetadata` and `TransformerChain`. The schema name must differ from every root name, because the lineage functions of a schema with several roots take the schema name, such as `DetectTelemetryRevision`. If the names clash, generation fails with `P065`.

#### Choose a cache schema or a persisted lineage

Decide first whether old frames must stay readable.

- **Cache and build output.** Piko can rebuild these frames, so the schema is a single `.pwk` file and its readers require the exact fingerprint (`pwkframe.CacheLimits`, `pwkframe.BuildOutputLimits` or `pwkframe.ASTLimits`). A frame from another build reads as a miss. List the path in `PIKO_PERIWINKLE_CACHE_SCHEMAS` in `hack/lib/periwinkle_schemas.sh`. Examples are `template_ast`, `type_data` and `manifest`.
- **Persisted or network data.** These frames outlive the build that wrote them, such as database rows, write-ahead log records, storage sidecars and telemetry batches. The schema is a lineage: a directory of numbered revisions, starting with `v1_init.pwk`, such as `internal/storage/storage_schema/storage_meta/v1_init.pwk`. Do not list it in `PIKO_PERIWINKLE_CACHE_SCHEMAS`.

Add every schema to `PIKO_PERIWINKLE_SCHEMAS` in the same file, with its output directory and package name.

Put all generator settings in the schema's `emit` block. Use the keys in Periwinkle's [generation settings](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/generation.md#schema-emit-block), such as `partial false`, `decode none` and `accessors pinned, bytes`.

- A lineage keeps its `emit` block in its latest revision.
- A lineage needs the generated decoder, so use `decode root` instead of `decode none`.
- The `emit` block has no digest setting. List a schema that needs digest helpers in `PIKO_PERIWINKLE_DIGEST_SCHEMAS` instead.

`hack/verify/schema-compat.sh` checks the layout: a cache schema must be a single file, and every other schema must be a lineage directory. It also fails on a breaking change to any schema that is not a cache schema.

#### Share declarations between cache schemas

When several cache schemas need the same record, such as `AssetReference` or `Location`, put it in one file under `internal/pwkschema/_shared/` and import it with its path from the repository root, such as `import "internal/pwkschema/_shared/asset_ref.pwk"`. A shared file has its own `package` and `schema` lines but no `@root` and no `emit` block (`P074`). Each importing package still generates its own Go types.

Persisted lineages never import. A published revision must never change through an edit to a shared file, so copy the declarations into the revision instead. `hack/verify/schema-compat.sh` and `internal/archtest` fail when a lineage revision imports.

`hack/generate/periwinkle.sh` passes the repository root as `--root`, so import paths resolve. `schema-compat.sh` compares a schema file through `internal/pwkschema/schemacompat`, which reads the old schema and its shared files from the base revision and the new ones from the working tree.

#### Make additive changes

To add a field to a lineage, append it to the latest revision with a new `@since(N)` epoch. The compatibility ID stays the same. A new reader sees the zero value or the default in older frames, and an older reader opens newer frames and ignores the fields it does not know.

This only works when readers verify in compatible mode. Readers of persisted and network schemas use `pwkframe.PersistedLimits` or `pwkframe.NetworkLimits`, which require a checksum but not an exact fingerprint. Never add `wire.WithRequireFingerprint()` to these readers, and use the full `Open<Root>Latest` opener, not partial views.

#### Make breaking changes

Never change a published revision in a breaking way. Add the next revision instead, such as `v2_<change>.pwk`, and implement the generated `<Root>Upcaster` so older frames still read. Then switch readers from `Open<Root>Latest` to `Open<Root>WithUpcaster`, or to `Decode<Root>WithUpcaster` when they need the decoded record. Do not reset stored data.

A cache schema can change freely, because its readers rebuild stale frames. `schema-compat.sh` only warns about it.

#### Set the limits

Every root needs verification limits that readers and writers share.

1. In the package that reads and writes the frames, create a `pwkframe.RootDefault` for each root with `pwkframe.NewRootDefault`. Pass the generated `Set<Root>DefaultLimits` function and a preset, such as `pwkframe.PersistedLimits(wire.WithMaxBytes(...))`.
2. Add a `ConfigureFrameLimits` function that calls `Set` on each `RootDefault`. If users can change the limits, take them as a `FrameLimits` struct of config values.
3. Call `ConfigureFrameLimits` from `internal/bootstrap/container_frame_limits.go`.
4. Before code opens, verifies or encodes a frame with nil limits, call `Ensure` on the `RootDefault`. Nil limits then mean the registered default.
5. Set `verify_on_encode_default true` in the schema's `emit` block, so encoders check each frame against the same limits that readers apply.

`internal/archtest` fails when a generated `Set<Root>DefaultLimits` function is not wired through a `RootDefault`.

#### Use short headers only where the store protects the data

A short header holds the compatibility ID but no fingerprint or checksum. Use `wire.WithShortHeader(true)` only when the store already protects integrity, such as the orchestrator's database columns. Frames in files, logs, caches and network messages keep the full header and a checksum (`wire.WithChecksum(true)`). A reader that requires a fingerprint rejects short-header frames.

#### Register the schema with `piko inspect`

Every schema must be inspectable.

1. Add a `source.go` to the schema package that embeds the schema with `//go:embed`. A single file exposes `Source() string`. A lineage embeds `<lineage>/*.pwk` and exposes `Revisions() (map[string]string, error)`, keyed by revision file name. A schema that imports also exposes `Imports() (map[string]string, error)`, which returns its shared files from `pwkschema.Sources`. See `internal/collection/collection_schema/source.go`, `internal/pagecontract/pagecontract_schema/source.go` and `internal/registry/registry_schema/source.go`.
2. Add a `source_test.go` that parses the embedded text and compares its compatibility ID and fingerprint with the generated `Expected...` constants. Parse an importing schema with `periwinkle.NewMapLoader` over its `Imports`. For a lineage, list every revision, so a new revision fails the test until you add it.
3. Register the schema in `cmd/piko/internal/cli/cmd_inspect.go` with `newBuiltinSchema`, `newBuiltinSchemaWithImports` or `newBuiltinLineage`, add an `inspectType...` constant and a row in `inspectHandlers`, and update the usage text.

`internal/archtest` fails when a listed schema has no embedded source, or when `piko inspect` does not register it.

#### Add tests

- **Pinned identity.** Pin the compatibility ID of each published revision in `schema_identity_test.go`, with a message that tells the reader to add a revision instead of changing it.
- **Fuzz tests.** Every persisted or network schema needs a Go fuzz test beside its codec, such as `internal/persistence/codec_fuzz_test.go`. Seed it with real frames from Piko's own encoders through `pwkframetest.AddFuzzSeeds`, which adds cut and bit-flipped copies. Fuzz both Piko's decoder and the generated `Open<Root>Latest` opener, and check that bad input only returns errors. `go test -short` runs the seed corpus, and `./hack/fuzz/native.sh` finds the new target on its own.

#### Regenerate

Use `--only` to regenerate schemas whose paths start with the given prefix.

```bash
./hack/generate/periwinkle.sh --only internal/storage/storage_schema/storage_meta
```

Run `./hack/verify/schema-compat.sh` and the `internal/archtest` tests.

### Other bits

The `hack/` directory has scripts for building, testing, linting, and code generation. Most Make targets delegate to those scripts.

Framework packages keep OTEL metrics and traces in `otel.go`. Put the licence header and package comment in `doc.go`.

Piko ships a custom seven-level logger. TRACE and INTERNAL are framework-only and stay invisible to end users unless explicitly enabled. DEBUG and INFO target users directly, and the NOTICE, WARN, and ERROR levels serve both framework and user code.

---

## Conventions

- Minimise depth of nesting, prefer guard clauses.
- Prefer verbose code, no complicated boolean expressions.
- Piko is exclusively written in British English.
- Always use field initialisation for structs (`Foo{bar: 1}`, not `Foo{1}`).
- Table-driven tests, with field initialisation for all test cases.
- No `goto`.

---

## Licence header

Every source code file needs this header.

```go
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
```

The anti-fascism statement is mandatory and non-negotiable.

---

## Linting

```bash
golangci-lint run ./internal/yourpkg/...   # Lint one package
make lint-go                               # Lint every workspace module, untagged (what CI runs)
make lint-go-all                           # Also lint every build tag and platform variant
```

Configuration is in `.golangci.yml`. The limits that tend to come up are listed below.

| Rule | Limit |
|------|-------|
| Function length | 60 lines, 90 statements |
| Cyclomatic complexity | 20 |
| Cognitive complexity | 15 |
| Control nesting | 3 levels |
| Function arguments | 7 |
| Line length | 200 characters |

Suppress with `//nolint:linter // reason` when you have a good reason (for example `//nolint:revive // cyclomatic: dispatch table`).

Run `go fix -embedlit=false ./...` to keep empty struct literals followed by field
assignments. Combining them into a partial literal triggers `exhaustruct`.

---

## Testing

### Linux prerequisites

Some integration test packages create `fsnotify` watchers that recursively watch directory trees. When `go test ./...` runs packages in parallel, the test suite can exhaust the default kernel inotify limits, causing `too many open files` errors. Check your current limits and raise them if needed:

```bash
# Check current values
cat /proc/sys/fs/inotify/max_user_instances   # default 128 - needs raising
cat /proc/sys/fs/inotify/max_user_watches     # default 8192-65536 - needs raising
cat /proc/sys/fs/inotify/max_queued_events    # default 16384 - usually fine

# Temporary (resets on reboot)
sudo sysctl fs.inotify.max_user_instances=1024
sudo sysctl fs.inotify.max_user_watches=524288

# Permanent
cat <<'EOF' | sudo tee /etc/sysctl.d/90-inotify.conf
fs.inotify.max_user_instances = 1024
fs.inotify.max_user_watches = 524288
EOF
sudo sysctl --system
```

### Running tests

```bash
make test                              # Quick unit tests (-short, skips integration)
make test-sum                          # Short tests with coverage and gotestsum output
go test -tags safe -short piko.sh/piko/...        # Safe build mode (test both!)
make test-all                          # Full suite, run this before submitting a PR
```

The default `make test` (or `go test -race -short ./...`) is the recommended way to run tests during development. It skips stress tests and integration suites, keeping runs fast.

When running without `-short`, some packages (particularly the annotator test suites) spawn heavyweight Go toolchain subprocesses per testcase. With Go's default parallelism (`-p = GOMAXPROCS`), this can consume a large amount of memory. Use `-p 4` (or lower) to throttle concurrent package execution:

```bash
go test piko.sh/piko/... -race -count=1 -p 4 -timeout=60m
```

Integration tests require the `integration` build tag and are heavy. Run them one package at a time:

```bash
go test -tags integration -v ./tests/integration/storage/...
```

Frontend and plugin tests: `make test-frontend`, `make test-vscode`, `make test-idea`.

Run `make check` for vet, lint, the fast generated-file checks and short Go tests.

### Generated files and golden tests

Run `make verify-generated` for generated-file checks and the golden suites. To run selected golden suites, use `make test-goldens SUITES="generator pikotest"`.

Run `make budget-generation` to check generator allocations and SVG reads. After an intended change, run `make budget-generation-record` on the machine that checks the budget.

Install the optional hook to run `make verify-generated-fast` before each push.

```sh
ln -sf "$(git rev-parse --show-toplevel)/hack/hooks/pre-push.sh" "$(git rev-parse --git-path hooks)/pre-push"
```

Use `PIKO_PRE_PUSH_FULL=1 git push` to run the full check or `git push --no-verify` to skip the hook for one push.

### Running fuzz checks

Run `make fuzz-seeds` to check the native Go fuzz seed corpora.

Campaigns need Go 1.27, Linux cgroup v2 with access to a suitable cgroup or user
systemd scope, and `taskset` from util-linux. The launcher builds with `GOPROXY=off`,
so download the Go dependencies before running a campaign from the repository root.

```sh
./hack/fuzz/fuzz.sh doctor -target pages -mode compiled -browser off -n 4
./hack/fuzz/fuzz.sh campaign -target pages -mode compiled -browser off -seed 7 -n 4
```

Run `./hack/fuzz/fuzz.sh help` to list targets, or
`./hack/fuzz/fuzz.sh replay /path/to/finding` to reproduce a saved failure. For
interpreted campaigns, follow the [local Pipit setup](#unreleased-pipit-fixes).

### Extending the fuzz toolkit

Add fixed-seed generation and saved-case replay tests for new inputs. Give independent
assertions stable identifiers and verify that a deliberately wrong result fails the
check. Exercise application targets in each supported server and browser mode.

The fuzz module is part of the repository workspace. Run its tests from the
repository root.

```sh
go test -p 1 ./tests/fuzz/...
```

### Unreleased Pipit fixes

Piko builds against a released Pipit. Tests that require an unreleased fix call
`pipitpending.Skip` with the fix they need. Check out Pipit at `../pipit` and export
`PIKO_PIPIT_LOCAL=1` to run interpreted fuzz campaigns with the local workspace.
The launcher selects that workspace unless `GOWORK` already names an absolute path.
To run the Go tests directly, pass the workspace explicitly.

```sh
export PIKO_PIPIT_LOCAL=1
GOWORK="$(./hack/fuzz/fuzz.sh workspace --local-pipit)" go test -p 1 ./tests/fuzz/...
```

When a new Pipit release ships, update the module requirements, remove the skip
calls for fixes in the release, and rerun the affected tests without
`PIKO_PIPIT_LOCAL`.
