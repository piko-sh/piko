---
title: How to debug your Piko app with breakpoints
description: Run your Piko app under Delve to set breakpoints in Go code and step through page renders, actions, and partials.
nav:
  sidebar:
    section: "how-to"
    subsection: "tooling"
    order: 11
---

# How to debug your Piko app with breakpoints

The scaffolded `.air.toml` is ready for breakpoint debugging with [Delve](https://github.com/go-delve/delve), the Go debugger. Swapping two lines of configuration makes Air, the live-reload runner, start `dlv exec ./bin/main` instead of the plain `./bin/main`, and any IDE that speaks the Delve protocol, such as VS Code, GoLand or Neovim, can then attach on port `2345`. From there the debugger pauses on breakpoints in your Go code, in your generated `dist/` page renderers and, because the scaffold turns on DWARF line directives, in your `.pk` files.

## Install Delve

Install Delve with the Go toolchain:

```bash
go install github.com/go-delve/delve/cmd/dlv@latest
```

Then confirm that `dlv` is on your `PATH`:

```bash
dlv version
```

## Switch Air to launch the binary under Delve

Open `.air.toml` at the project root. The scaffolded file already contains both `full_bin` lines, so comment out the plain one and uncomment the Delve line:

```toml
[build]
cmd = "go build -o ./bin/generator ./cmd/generator/main.go && PIKO_DWARF_LINE_DIRECTIVES=true ./bin/generator all && go build -gcflags \"all=-N -l\" -o ./bin/main ./cmd/main/main.go"
bin = "./bin/main"
# full_bin = "./bin/main"
full_bin = "dlv --continue --accept-multiclient --listen=:2345 --headless=true --api-version=2 exec ./bin/main --"
```

The `-gcflags "all=-N -l"` flag in `cmd` is already there. It turns off compiler optimisations and inlining, so that line numbers and variable values match your source. `PIKO_DWARF_LINE_DIRECTIVES=true` makes the generator emit `//line` directives, which let breakpoints set in `.pk` files resolve. Keep the `-gcflags` flag while you debug, but remove it from `cmd` before you measure performance, because switching `full_bin` back alone still runs an unoptimised binary.

Now restart Air. The runner wraps every rebuild in `dlv exec`, and because of `--continue` the server starts straight away, so you can attach a debugger whenever you need one.

## Attach your IDE

Each editor needs a small piece of configuration that points it at the Delve server on port `2345`.

### VS Code

Add the following configuration to `.vscode/launch.json`:

```json
{
    "version": "0.2.0",
    "configurations": [
        {
            "name": "Attach to Piko (Delve)",
            "type": "go",
            "request": "attach",
            "mode": "remote",
            "host": "127.0.0.1",
            "port": 2345
        }
    ]
}
```

Press F5 to attach, then set breakpoints by clicking to the left of any line in a `.go` file, including files under `dist/`.

### GoLand / IntelliJ

Choose **Run > Edit Configurations**, add a **Go Remote** configuration with host `localhost` and port `2345`, then click the bug icon to attach.

### Neovim (nvim-dap)

Add the following adapter and configuration to your nvim-dap setup:

```lua
local dap = require("dap")
dap.adapters.delve = {
    type = "server",
    host = "127.0.0.1",
    port = 2345,
}
dap.configurations.go = {
    {
        type = "delve",
        name = "Attach to Piko",
        request = "attach",
        mode = "remote",
    },
}
```

## Choose where to set breakpoints

The following table shows which code Delve can stop in under this setup:

| Target | Status |
|---|---|
| Your action handlers, services, lifecycle hooks (any `.go` file) | Supported |
| Generated page renderers under `dist/` | Supported |
| Generator output for partials, components, collections | Supported |
| `.pk` source lines, through `//line` directives (`PIKO_DWARF_LINE_DIRECTIVES=true`, experimental) | Supported |
| Go code inside `<script lang="go">` blocks running under `dev-i` (interpreted mode) | Not supported, because the interpreter runs it as bytecode, so use `dev` for breakpoint debugging |

To step through what happens when a request hits a page, set a breakpoint in `dist/pages/<route>/<hash>/page.go` inside the rendered function and reload the page in the browser.

## Switch back before measuring performance

A binary built with `-N -l` runs more slowly and allocates memory differently, so do not trust any benchmark, watchdog reading or load-test figure captured in this configuration. Before any performance work, switch back to the plain `full_bin = "./bin/main"` line, remove `-gcflags "all=-N -l"` from `cmd`, and rebuild.

## Reattach without restarting

`--accept-multiclient` keeps the Delve session alive across IDE disconnects and Air rebuilds, so you can detach, edit code, let Air rebuild and attach again without restarting the runner. Without this flag, Delve exits as soon as the first client disconnects.

## Troubleshooting

The following problems come up most often when you debug under Air.

**Air rebuilds but the IDE never hits the breakpoint.** Confirm that `cmd` still contains `-gcflags "all=-N -l"`, because without it the compiler inlines and reorders code, so line numbers in the binary do not match your source.

**`dlv` exits immediately on rebuild.** Check `air.log` for the build output, because a failed `go build` leaves `dlv` with no binary to launch. The `stop_on_error = true` line in `.air.toml` keeps Air paused on a failed build, so you can read the error.

**Breakpoint set in `dist/` does not bind.** Every `.pk` edit regenerates the `dist/` tree, which invalidates the source path that Delve resolved. Set the breakpoint again after the generator runs, or set it on a stable function name and let your IDE bind it again when it attaches.

**`address already in use` on port 2345.** A previous Delve process is still holding the port, so find it and stop it:

```bash
lsof -i :2345
kill <pid>
```

**A breakpoint in a `.pk` file never binds.** Check that the generator runs with `PIKO_DWARF_LINE_DIRECTIVES=true`, because without it the generated code carries plain comments instead of `//line` directives. Line mapping is experimental, so if the breakpoint still does not bind, set it in the generated `dist/.../page.go` file, where the rendered function follows the order of your template.

## See also

The following pages cover build modes, profiling and Delve itself:

- [CLI reference](../reference/cli.md) for `piko` build modes.
- [How to profile a Piko app](profiling.md) for non-breakpoint performance work.
- [About interpreted mode](../explanation/about-interpreted-mode.md) for how `dev-i` runs your code without a recompile.
- [Delve documentation](https://github.com/go-delve/delve/tree/master/Documentation) for the full client protocol.
