---
title: How to set up the Piko LSP in your editor
description: Install the Piko language server and configure VS Code, JetBrains, Zed, Neovim, Helix, Sublime Text, Claude Code, or other editors.
nav:
  sidebar:
    section: "how-to"
    subsection: "tooling"
    order: 10
---

# How to set up the Piko LSP in your editor

Piko ships a Language Server Protocol (LSP) server, `pikopls`, that provides completion, hover, navigation, references, diagnostics and more for `.pk` and `.pkc` files. It is a standalone binary rather than a `piko` subcommand, so configure your editor to launch `pikopls` directly. This guide covers installing the binary and configuring each editor.

## Install the LSP binary

The VS Code and JetBrains plugins bundle `pikopls`, and the Zed extension downloads it, so you only need a separate install for other editors or to use your own build.

The simplest way to install the binary is with Go:

```bash
go install piko.sh/piko/cmd/pikopls@latest
```

Alternatively, let the Piko CLI download a checksum-verified release into `~/.local/bin`, or into `/usr/local/bin` when that directory is on `PATH` and writable:

```bash
piko agents install
```

To build from source instead, clone the repository and run `make build-lsp`:

```bash
git clone https://github.com/piko-sh/piko
cd piko
make build-lsp
# Produces ./bin/lsp/pikopls for the current platform.
# (Run `make build-lsp-all` to cross-compile every supported target into
# ./bin/lsp/<goos>-<goarch>/pikopls.)
sudo cp bin/lsp/pikopls /usr/local/bin/pikopls
```

Whichever route you take, check the install with `pikopls --version`.

## VS Code

The Piko VS Code extension lives under [`plugins/vscode/`](https://github.com/piko-sh/piko/tree/master/plugins/vscode). To install it, run the following command from a checkout of the Piko repository:

```bash
make plugin-vscode-install
```

The extension bundles `pikopls`, registers the `.pk` and `.pkc` file associations and turns on syntax colouring. Reload the VS Code window after installation. The `piko.goplsPath`, `piko.goplsDisable`, `piko.goplsMaxChildren` and `piko.goplsMaxOverlays` settings control the gopls bridge described below.

## JetBrains plugin

The Piko IntelliJ plugin lives under [`plugins/idea/`](https://github.com/piko-sh/piko/tree/master/plugins/idea). To install it, run the following command from a checkout of the Piko repository:

```bash
make plugin-idea-install
```

The plugin adds syntax colouring, registers the file types and connects the IDE to the LSP. Restart the IDE after installation.

## Zed

The Piko Zed extension lives under [`plugins/zed/`](https://github.com/piko-sh/piko/tree/master/plugins/zed). Install it from the editor with these steps:

1. Open Zed.
2. Open the command palette and run **zed: install dev extension**.
3. Select the `plugins/zed/` directory.

Zed looks for the language server in a fixed order. It uses an explicit `lsp.pikopls.binary.path` setting first, then `pikopls` on `PATH`, and otherwise downloads the matching `pikopls` asset from [GitHub releases](https://github.com/piko-sh/piko/releases). To point Zed at a custom build, add the path to your Zed `settings.json`:

```jsonc
{
  "lsp": {
    "pikopls": {
      "binary": { "path": "/absolute/path/to/pikopls" }
    }
  }
}
```

Installing the dev extension clones the grammar repository into `plugins/zed/grammars/`, which takes about 300 MB. Git ignores the directory, and you can delete it safely, because Zed clones it again the next time you install the dev extension.

## Claude Code

The Piko repository is also a Claude Code plugin marketplace. Its `piko` plugin gives Claude the Piko skill together with live `pikopls` diagnostics, hover and navigation for `.pk` and `.pkc` files. To install it, run these commands inside Claude Code:

```text
/plugin marketplace add piko-sh/piko
/plugin install piko@piko-sh
```

To try a local checkout instead, run `/plugin marketplace add /path/to/piko`. The marketplace plugin launches `pikopls` from `PATH`, so install the binary first.

Alternatively, `piko agents install` installs the same skill and language-server configuration into `~/.claude/skills/piko/`, downloads `pikopls`, and pins its absolute path into the installed `.lsp.json`, so it works even when the binary's directory is not on the `PATH` that Claude Code inherits.

Both routes enable the gopls bridge through the `goBridge` initialisation option. `pikopls` inherits Claude Code's environment, so export `PIKO_GOPLS_PATH` before starting Claude Code if gopls is not on `PATH` or in a Go bin directory.

## Enable Go support inside `.pk` script blocks

For the embedded `<script type="application/x-go">` block, `pikopls` can hand requests to **gopls**, the official Go language server, so you get full Go hover, completion, go-to-definition, signature help, rename, code actions and diagnostics inside the block, just as in a real `.go` file. `pikopls` runs one gopls child process per Go module and maps positions between the `.pk` file and an in-memory Go document, so it writes nothing to disk.

The bridge needs gopls. Install it with `go install golang.org/x/tools/gopls@latest`. To use a particular executable, supply its path with `--gopls-path` or `PIKO_GOPLS_PATH`. An invalid path disables the bridge. For a bare executable name, `pikopls` searches `PATH`, then `GOBIN`, each `GOPATH/bin`, `~/go/bin` and `~/.local/bin`. Enable the bridge for your editor as follows.

- **Zed** turns the bridge on automatically, because the extension passes `--gopls-bridge=true` and a `--gopls-path` taken from `gopls` on your worktree `PATH`, unless `PIKO_GOPLS_PATH` is set.
- **VS Code** and **Claude Code** send `initializationOptions: { "goBridge": true }`.
- **Neovim, Helix, Sublime Text and generic LSP clients** need you to launch `pikopls` with `--gopls-bridge`, set `PIKO_LSP_GOPLS_BRIDGE=true`, or send `{ "goBridge": true }` as initialisation options.
- **JetBrains** should leave the bridge **off**, because IntelliJ's own Go support handles the block, so the bridge stays disabled by default.

When `pikopls` cannot find gopls, the bridge turns itself off and all template and state features keep working. The following flags and environment variables control the bridge:

| Flag | Environment variable | Purpose |
|---|---|---|
| `--gopls-bridge` | `PIKO_LSP_GOPLS_BRIDGE` | Turn the bridge on by default for every connection. |
| `--gopls-path=<path>` | `PIKO_GOPLS_PATH` | Use this gopls executable. |
| `--gopls-disable` | `PIKO_LSP_GOPLS_DISABLE` | Hard-disable the bridge, even when a client asks for it. |
| `--gopls-max-children=<n>` | `PIKO_LSP_GOPLS_MAX_CHILDREN` | Maximum concurrent gopls processes, 8 by default. Raise it for large multi-module workspaces. |
| `--gopls-max-overlays=<n>` | `PIKO_LSP_GOPLS_MAX_OVERLAYS` | Maximum open Go-block documents per gopls process, 1024 by default. |

Flags take precedence over environment variables. Boolean variables accept `1`, `true`, `yes`, or `on`.

## Syntax highlighting outside VS Code, JetBrains, and Zed

`pikopls` does not provide semantic tokens, so colouring comes from the editor itself. The tree-sitter grammar at [`plugins/zed/tree-sitter-piko/`](https://github.com/piko-sh/piko/tree/master/plugins/zed/tree-sitter-piko) works in any tree-sitter editor, and the Zed queries in [`plugins/zed/languages/piko/`](https://github.com/piko-sh/piko/tree/master/plugins/zed/languages/piko) (`highlights.scm`, `injections.scm`, `indents.scm`) are a starting point for that editor's query files. Some capture names are specific to Zed, so you may need to rename them to suit your editor.

## Neovim

To use `pikopls` in Neovim, associate the extensions with a filetype and start the server for it:

```lua
vim.filetype.add({
    extension = {
        pk  = "piko",
        pkc = "piko",
    },
})

vim.api.nvim_create_autocmd("FileType", {
    pattern = { "piko" },
    callback = function(args)
        vim.lsp.start({
            name = "pikopls",
            cmd = { "pikopls", "--gopls-bridge" },
            root_dir = vim.fs.root(args.buf, { "go.mod" }),
        })
    end,
})
```

For highlighting, register the grammar with nvim-treesitter, run `:TSInstall piko`, and copy the query files into `queries/piko/` on your runtime path:

```lua
require("nvim-treesitter.parsers").get_parser_configs().piko = {
    install_info = {
        url = "https://github.com/piko-sh/piko",
        location = "plugins/zed/tree-sitter-piko",
        files = { "src/parser.c", "src/scanner.c" },
        branch = "master",
    },
    filetype = "piko",
}
```

Newer nvim-treesitter releases register custom parsers from a `User TSUpdate` autocommand instead, but the `install_info` fields stay the same.

## Helix

To use `pikopls` in Helix, add the language, server and grammar to `~/.config/helix/languages.toml`:

```toml
[[language]]
name = "piko"
scope = "source.piko"
injection-regex = "^piko$"
file-types = ["pk", "pkc"]
roots = ["go.mod"]
language-servers = ["pikopls"]

[language-server.pikopls]
command = "pikopls"
args = ["--gopls-bridge"]

[[grammar]]
name = "piko"
source = { git = "https://github.com/piko-sh/piko", rev = "master", subpath = "plugins/zed/tree-sitter-piko" }
```

Then build the grammar and copy the query files from a checkout of the Piko repository:

```bash
hx --grammar fetch
hx --grammar build
mkdir -p ~/.config/helix/runtime/queries/piko
cp plugins/zed/languages/piko/{highlights,injections,indents}.scm ~/.config/helix/runtime/queries/piko/
```

Pin `rev` to a commit hash for reproducible builds, and run `hx --health piko` to confirm that Helix finds the server and grammar.

## Sublime Text

To use `pikopls` in Sublime Text, install the [LSP](https://packagecontrol.io/packages/LSP) package first. Sublime Text has no Piko syntax, so create a `Packages/User/Piko.sublime-syntax` file that extends HTML, which needs Sublime Text 4:

```yaml
%YAML 1.2
---
name: Piko
scope: text.html.piko
file_extensions: [pk, pkc]
extends: Packages/HTML/HTML.sublime-syntax
contexts: {}
```

Then add a client in **Preferences > Package Settings > LSP > Settings**:

```json
{
  "clients": {
    "pikopls": {
      "enabled": true,
      "command": ["pikopls", "--gopls-bridge"],
      "selector": "text.html.piko"
    }
  }
}
```

## Other editors with a generic LSP client

Any editor that supports LSP 3.16 or later can talk to `pikopls` over stdio. Configure the editor to launch `pikopls` for files with the `.pk` and `.pkc` extensions, using the language id `piko` for both. The server announces its capabilities during initialisation and registers its file watchers itself, so you do not need to pass extra flags. For debugging, `pikopls --tcp` listens on `127.0.0.1:4389`, which you can change with `--host` and `--port`, and `--max-connections` caps the number of concurrent clients.

## Capabilities

The following table lists what the LSP currently provides:

| Capability | Behaviour |
|---|---|
| Completion | Directive names such as `p-if` and `p-for`, state field names from the `Response` type, imported partial aliases and directive-attribute values. |
| Hover | Type information for expressions inside `{{ ... }}`, doc comments from the `Response` struct and partial prop documentation. |
| Go-to-definition, declaration, type definition | Jumps to the `Response` or `Props` struct field, to the imported partial, to actions referenced by `$form` or `action.*`, and to the types behind expressions. |
| References and document highlight | Finds every use of a field, prop, or partial and highlights occurrences in the current file. |
| Diagnostics | Template-expression type errors, missing imports and unknown directive attributes. Each diagnostic's code, such as `T141`, links to its explanation in the [diagnostics reference](../reference/diagnostics.md), and editors show it as a clickable code. |
| Rename | Renames a field across its struct declaration, template usage and TS/JS script blocks. |
| Symbols | Document outline and workspace symbol search. |
| Document links and colours | Clickable links to imported files and assets, and colour swatches for CSS values. |
| Inlay hints and type hierarchy | Inline type and parameter hints, and supertypes and subtypes of a type. |
| Code actions and commands | Quick fixes for diagnostics and a command to refresh diagnostics. |
| Formatting | Whole-document, range and on-type formatting when started with `--formatting`. |

## Troubleshooting

The following entries cover the problems people meet most often.

**The LSP does not start.** Run `pikopls --version` to check that `pikopls` is on `PATH` and executable. You can also launch `pikopls --tcp` in a terminal to confirm that it starts and listens before you point the editor at stdio mode.

**You need server logs.** Start the server with `--log-file=/tmp/pikopls.log`, or with `--file-logging` to write `pikopls-<pid>.log` in the system temporary directory.

**Diagnostics are missing.** The LSP needs to know the project root, which is the nearest directory containing `go.mod`. If the editor picks the wrong root, set it explicitly in the editor's LSP configuration.

**There is no Go intelligence in script blocks.** Confirm that the bridge is on for your editor and that gopls is installed, and set `--gopls-path` or `PIKO_GOPLS_PATH` when the editor's `PATH` does not include gopls.

**Memory use is too high or too low.** By default, `pikopls` sizes its soft memory limit to the workspace. Set `--memory-limit=512MiB` to request a size, or `--memory-limit=off` to leave the limit to Go. The server leaves headroom above the live heap even for a fixed size. A stdio client can set `memoryLimit` unless you pass the flag explicitly, and `GOMEMLIMIT` takes precedence over both. The default `GOGC` is 50.

By default, the server returns free memory after each full analysis and releases cached Go type information after 30 seconds of inactivity, so the first edit after a release may take longer. Set `--idle-release` to change that interval, or use `--idle-release=0` to turn off both releases. Use `--max-type-sessions` to keep type information for more than one module between edits.

**The editor disconnects under heavy load.** `pikopls` disconnects a client that has more than 1024 queued and running messages on one connection. If your editor sends many requests at once, raise the cap with `--max-pending-messages=<n>`.

**Completion is slow.** The LSP caches type information for each open buffer, so the first open in a large project takes a moment and later edits are fast.

## See also

- [Diagnostics reference](../reference/diagnostics.md) for what each diagnostic code means and how to fix it.
- [CLI reference](../reference/cli.md) for `piko fmt`, the formatter that the LSP also offers.
- [Client components reference](../reference/client-components.md) for the PKC file format the LSP understands.
- [PK file format reference](../reference/pk-file-format.md).
