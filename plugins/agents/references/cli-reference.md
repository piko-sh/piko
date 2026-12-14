# CLI Reference

Use this guide when running Piko CLI commands for project creation, formatting, code generation, or development.

## Project creation

```bash
# Interactive wizard
piko new

# Creates project structure, runs go mod tidy
```

The wizard prompts for:
1. Project name
2. Destination (new folder or current directory)
3. Go module path
4. Optional features (checklist)

## Formatting

### Format files

```bash
# Format a single file
piko fmt path/to/file.pk

# Format recursively
piko fmt -r .

# Format all .pk files in a directory
piko fmt -r ./pages ./partials

# Format Periwinkle schemas.
piko fmt -r ./schemas
```

### Check mode (CI)

```bash
# Exit code 1 if any files need formatting
piko fmt -check -r .

# List files that need formatting
piko fmt -l -r .
```

### What gets formatted

| Section | Formatter |
|---------|-----------|
| Template (HTML) | Piko formatter (2-space indent, attribute sorting, 100-char wrap) |
| Script (Go) | `go/format` (same as `gofmt`) |
| Style (CSS) | esbuild CSS parser |
| i18n (JSON) | 2-space indentation |

The formatter is idempotent - running it twice produces identical output.

### Whitespace-sensitive elements

`<pre>`, `<code>`, and `<textarea>` preserve content exactly.

### Self-closing tags

Void elements are formatted with self-closing syntax: `<img />`, `<br />`, `<hr />`.

## Code generation

```bash
# Generate all assets (pages, partials, actions, components).
# Required after adding new pages, partials, or actions.
go run ./cmd/generator/main.go all

# Generate only the Periwinkle schema packages.
piko generate schemas

# Accept a breaking change only when no stored frames need the old format.
piko generate schemas --accept-breaking
piko build --accept-breaking
```

## Diagnostics and inspection

```bash
# Explain a template or schema diagnostic.
piko explain T141
piko explain S005

# Inspect a frame using its schema file or revision directory.
piko inspect --schema schemas/order.pwk order.bin
piko inspect --schema schemas/events --root Signup event.bin
```

## Development server

```bash
# With live reloading (recommended)
air

# Without live reloading
go run ./cmd/main/main.go
```

Default address: `http://localhost:8080`

## LSP server

`pikopls` is a standalone binary, not a `piko` subcommand. Install it with
`go install piko.sh/piko/cmd/pikopls@latest` (the binary is named `pikopls`) or
`piko agents install`, which downloads a checksum-verified release and pins its
absolute path into the Claude Code plugin's `.lsp.json`.

```bash
# Stdio mode (default, for editor integration)
pikopls

# TCP mode (for debugging)
pikopls --tcp --port 4389

# File logging for debugging
pikopls --file-logging
pikopls --log-file=/tmp/pikopls.log

# Go intelligence inside <script type="application/x-go"> via a child gopls
pikopls --gopls-bridge --gopls-path="$(command -v gopls)"
```

### LSP flags

| Flag | Description | Default |
|------|-------------|---------|
| `--version` | Print the pikopls version and exit | |
| `--tcp` | Use TCP instead of stdio | `false` |
| `--host` | TCP host to bind (with `--tcp`) | `127.0.0.1` |
| `--port` | TCP port (with `--tcp`) | `4389` |
| `--max-connections` | Maximum concurrent TCP connections | `64` |
| `--formatting` | Enable document formatting | `false` |
| `--file-logging` | Write debug logs to `$TMPDIR/pikopls-<pid>.log` | `false` |
| `--log-file=<path>` | Write debug logs to this path (implies `--file-logging`) | |
| `--pprof` | Start the pprof HTTP server | `false` |
| `--pprof-port` | pprof port (with `--pprof`) | `6060` |
| `--gopls-bridge` | Delegate Go script blocks to a child gopls by default | `false` |
| `--gopls-path` | Path to gopls (otherwise PATH, then GOBIN, GOPATH/bin, ~/go/bin, ~/.local/bin) | |
| `--gopls-disable` | Hard-disable the gopls bridge, even when a client asks for it | `false` |
| `--gopls-max-children` | Maximum concurrent gopls child processes (0 uses the default) | `8` |
| `--gopls-max-overlays` | Maximum open Go-block overlays per gopls child (0 uses the default) | `1024` |
| `--memory-limit` | Use a workspace-based soft limit (`auto`), leave it to Go (`off`), or specify a size such as `1GiB`. | `auto` |
| `--idle-release` | Release cached types after this idle interval. Return free memory then and after full analysis. Use `0` to disable both releases. | `30s` |
| `--max-type-sessions` | Maximum modules with cached Go type information between edits. | `1` |

Clients can enable the bridge per connection with `{"goBridge": true}`, as the
Claude Code plugin does. Stdio clients can set `memoryLimit` to `"auto"`, `"off"`,
a size such as `"1GiB"`, or a number of mebibytes. An explicit `--memory-limit`
overrides the client setting. `GOMEMLIMIT` takes precedence over both.

### LSP capabilities

| Feature | Description |
|---------|-------------|
| Hover | Type info and documentation |
| Completion | Context-aware suggestions (triggered by `.`, `-`, and `"`) |
| Signature Help | Parameter hints for function calls |
| Diagnostics | Type errors, undefined variables, missing imports |
| Go to Definition / Declaration / Type Definition | Navigate to symbol, declaration, and type definitions |
| Find References | Locate all references to a symbol |
| Document Highlight | Highlight other occurrences of the symbol under the cursor |
| Document and Workspace Symbols | Outline of a file and symbol search across the workspace |
| Document Links | Clickable links to imported files and assets |
| Colours | Colour swatches and picker for CSS colour values |
| Inlay Hints | Inline type and parameter hints |
| Type Hierarchy | Supertypes and subtypes of a type |
| Go to Implementation | Jump to implementations |
| Folding Ranges | Fold template elements and blocks |
| Document Formatting | Format entire document (needs `--formatting`) |
| Quick Fixes | Auto-fix diagnostics (add coerce, add import, etc.) |
| Rename | Rename symbols across workspace |
| Linked Editing | Edit matching HTML tags simultaneously |

With the gopls bridge on, Go script blocks also get full gopls hover, completion,
navigation, rename, code actions, and diagnostics.

## Production build

```bash
go build -o app ./cmd/main
./app prod
```

## Docker

The scaffolded project includes a `Dockerfile`:

```bash
docker build -t my-piko-app .
docker run -p 8080:8080 my-piko-app
```

## Environment variables

| Variable | Description | Default |
|----------|-------------|---------|
| `PIKO_LSP_DRIVER` | LSP transport: `stdio` or `tcp` | `stdio` |
| `PIKO_LSP_TCP_ADDR` | TCP address for LSP | `127.0.0.1:4389` |
| `PIKO_LSP_GOPLS_BRIDGE` | Enable the gopls bridge by default (`1`, `true`, `yes`, `on`) | off |
| `PIKO_GOPLS_PATH` | Path to the gopls executable (same as `--gopls-path`) | discovered |
| `PIKO_LSP_GOPLS_DISABLE` | Hard-disable the gopls bridge (`1`, `true`, `yes`, `on`) | off |
| `PIKO_LSP_GOPLS_MAX_CHILDREN` | Maximum concurrent gopls child processes | `8` |
| `PIKO_LSP_GOPLS_MAX_OVERLAYS` | Maximum open Go-block overlays per gopls child | `1024` |

Command-line flags take precedence over these variables. pikopls inherits the
environment of the editor or Claude Code session that starts it, so export
`PIKO_GOPLS_PATH` before launching the editor when gopls is somewhere unusual.

## LLM mistake checklist

- Forgetting to run `go run ./cmd/generator/main.go all` after adding pages/partials
- Using `piko fmt` without `-r` flag (subdirectories are skipped)
- Forgetting to run `go mod tidy` after changing dependencies
- Passing `--accept-breaking` to make a schema error go away when stored data still uses the old schema (add a lineage revision instead)

## Related

- `references/project-structure.md` - directory layout and config files
- `references/schemas.md` - Periwinkle schemas, generation and `piko inspect --schema`
