---
title: Interpreter API
description: Pipit provider registration, resource limits, restricted imports, and bytecode emission.
nav:
  sidebar:
    section: "reference"
    subsection: "bootstrap"
    order: 25
---

# Interpreter API

The `piko.sh/piko/wdk/interp/interp_provider_pipit` package supplies Piko's Pipit interpreter provider. For setup instructions, see [how to run interpreted mode](../how-to/interpreted-mode.md). For the design and trade-offs, see [about interpreted mode](../explanation/about-interpreted-mode.md).

## Registration

| Function or method | Purpose |
|---|---|
| `interp_provider_pipit.NewProvider(opts ...ProviderOption)` | Creates the provider with the specified options. |
| `(*SSRServer).WithInterpreterProvider(provider)` | Registers the provider before `Run`. Required for `dev-i`. |
| `(*SSRServer).WithSymbols(symbols ...piko.SymbolExports)` | Registers additional native Go symbols. Optional. See [runtime symbols](runtime-symbols.md#register-custom-symbols). |

The registration methods belong to the server that `piko.New(...)` returns. Compiled `dev` and `prod` modes resolve Go symbols at build time.

## Resource limits

The following provider options apply to each interpreter the provider creates. Without explicit limits, development mode leaves these resources uncapped, apart from Pipit's built-in call-depth limit.

| Option | Bounds | Default with `WithRestrictedSymbolSurface()` |
|---|---|---|
| `WithMaxExecutionTime(time.Duration)` | Wall-clock time of one evaluation, including package initialisation during compilation. | 30 seconds |
| `WithCostBudget(int64)` | Metered computation cost of one execution. | No cap |
| `WithMaxCallDepth(int)` | Interpreted call-stack depth. | Pipit's built-in limit |
| `WithMaxAllocSize(int)` | Elements in one slice or channel allocation. | 16,777,216 elements |
| `WithMaxOutputSize(int)` | Bytes written by `print` and `println`. | 16 MiB |
| `WithMaxSourceSize(int)` | Total source bytes in one compilation. | 16 MiB |
| `WithMaxStringSize(int)` | Bytes produced by one string concatenation. | 64 MiB |
| `WithMaxGoroutines(int32)` | Concurrent interpreted goroutines. | 1,024 |
| `WithCallbackTimeout(time.Duration)` | One call of an interpreted closure from native code. Calls made during an evaluation also obey its deadline. | 30 seconds |

An explicit option overrides the restricted-mode default. Zero removes that cap, except for `WithMaxCallDepth(0)`, which keeps Pipit's built-in limit. Negative values behave as zero.

### Restricted imports

`WithRestrictedSymbolSurface()` limits imports to registered host namespaces, the script's local packages and queued modules. Language built-ins remain available. Other imports fail at compile time, including standard-library and Piko packages that the host has not registered. `unsafe` imports always fail in this mode.

The option also applies the resource defaults in the table above, and the registered host functions decide what a script can do.

### Module pins

By default, every module that the interpreter loads from a ref must carry a pin, so that each bundle is checked against a fingerprint the operator declared. `WithUnpinnedModuleLoads()` lets queued modules load without a pin, for development hosts that build bundles on the fly and have nothing to pin against.

## Bytecode emission

`WithBytecodeEmission(directory string)` turns on experimental diagnostic output. By default, the provider keeps bytecode in memory.

For each compilation, emission records source files and a manifest of package paths under the chosen directory. Successful compilation also writes `compiled/bytecode-*.bin` and a matching `.pkasm` disassembly. Failed compilation writes a matching `.error.txt` file instead of bytecode.

`piko inspect bytecode <file>` decodes an emitted binary, and the [set-up guide](../how-to/interpreted-mode.md#inspect-generated-bytecode) shows how to turn on emission and inspect a batch.

## See also

- [Bootstrap options](bootstrap-options.md#server-instance-methods-not-options) for server registration methods.
- [Runtime symbols](runtime-symbols.md) for the native packages available in interpreted mode.
- The provider source is in [`wdk/interp/interp_provider_pipit`](https://github.com/piko-sh/piko/tree/master/wdk/interp/interp_provider_pipit).
