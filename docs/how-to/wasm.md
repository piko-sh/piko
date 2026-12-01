---
title: How to compile Piko to WebAssembly
description: Build the Piko WASM binary, wire its JavaScript surface, and call generate, render, and analyse from the browser.
nav:
  sidebar:
    section: "how-to"
    subsection: "tooling"
    order: 13
---

# How to compile Piko to WebAssembly

Piko ships a complete WebAssembly (WASM) entry point at [`cmd/wasm/main.go`](https://github.com/piko-sh/piko/blob/master/cmd/wasm/main.go), which runs the generator, interpreter and renderer in the browser. This guide shows how to compile it, serve it and call its JavaScript functions, including `piko.init`, `piko.generate`, `piko.render`, `piko.dynamicRender`, `piko.analyse` and `piko.validate`. For what WASM Piko can and cannot do, see [about WebAssembly in Piko](../explanation/about-wasm.md), and for a complete example you can run, see [Scenario 021: live playground](../../examples/scenarios/021_live_playground/).

## Build the WASM binary

The WASM entry point is its own Go module inside the Piko repository, so build it from a checkout of the repository with Go's WASM target:

```bash
GOOS=js GOARCH=wasm go build -o piko.wasm ./cmd/wasm
```

Serve `piko.wasm` with the `wasm_exec.js` file from the same Go installation.

```bash
cp $(go env GOROOT)/lib/wasm/wasm_exec.js ./assets/wasm/
mv piko.wasm ./assets/wasm/
```

Serve both files from the same origin as the page that loads them.

## Boot the runtime

Load the glue file and the binary from the host page, then wait for Piko to start:

```html
<script src="/assets/wasm/wasm_exec.js"></script>
<script>
    const go = new Go();
    WebAssembly.instantiateStreaming(
        fetch("/assets/wasm/piko.wasm"),
        go.importObject,
    ).then(async (result) => {
        go.run(result.instance);
        await waitForPiko();
        await piko.init();
        // piko.generate(...), piko.render(...), etc. are now callable.
    });

    function waitForPiko(timeoutMs = 10000) {
        return new Promise((resolve, reject) => {
            const start = Date.now();
            const tick = () => {
                if (typeof piko !== "undefined") return resolve();
                if (Date.now() - start > timeoutMs) return reject(new Error("piko timeout"));
                setTimeout(tick, 10);
            };
            tick();
        });
    }
</script>
```

`go.run(...)` starts the Go runtime in the background and returns immediately. Because the WASM module installs the `piko` global asynchronously, wait for it before calling `piko.init()`.

## Call the JavaScript functions

The `piko` global provides methods to type-check Go source (`analyse` and `validate`), compile `.pk` files (`generate`), render pages (`render` and `dynamicRender`) and support an editor (`getCompletions` and `getHover`). Each method that takes a request takes a single plain object and returns a Promise, and the [WASM API reference](../reference/wasm-api.md) lists every request and response field.

Use `render` for a static preview or `dynamicRender` to evaluate the template’s Go script. Calls to `parseTemplate` and `renderPreview` always reject.

```js
const result = await piko.render({
    sources: {
        "pages/main.pk": "<template><h1>Hello</h1></template>",
    },
    moduleName: "playground",
});

if (result.success) {
    document.getElementById("preview").innerHTML = result.html;
} else {
    console.error(result.error);
}
```

`piko.dynamicRender` takes the same kind of request and also runs the templates' Go script blocks through the embedded interpreter.

## Serve the WASM binary

Browsers require the `application/wasm` MIME type. Piko's static-asset handler sets it when the file extension is `.wasm`, but a separate development server may need you to set it yourself.

The binary compresses well, so serve it with Brotli or gzip through your reverse proxy, because Go's `http.FileServer` does not compress on the fly.

## Configure CSP

Running WASM needs an explicit content security policy (CSP) permission, so add `'wasm-unsafe-eval'` to `script-src`:

```go
ssr := piko.New(
    piko.WithCSP(func(b *piko.CSPBuilder) {
        b.ScriptSrc(piko.CSPSelf, piko.CSPWasmUnsafeEval)
    }),
)
```

Without it, the browser refuses to start the WebAssembly module.

## Add your own JavaScript bindings

Most projects use the shipped `cmd/wasm/main.go` unchanged. You cannot build a custom WASM entry outside the Piko repository yet, because the packages it needs are not public. To add JavaScript bindings or change how the entry is put together, fork the repository, or contribute upstream, and edit `cmd/wasm/main.go`, which also lists every option.

## Check performance

WASM Piko runs more slowly than server-rendered Piko because of the bridge between JavaScript and Go and the lack of native compilation, so benchmark your own workload before relying on any figures. Because it needs no network round trip, live playgrounds and editor previews still respond faster than they would through a server.

## Debug problems

The following tips help when the module does not behave as expected:

- The browser devtools console shows WASM instantiation errors. Open it before loading the page.
- Go panics inside `syscall/js` callbacks appear as JavaScript exceptions, and the shipped `cmd/wasm/main.go` catches each one and rejects the Promise with the panic message.
- Use `js.Global().Get("console").Call("log", ...)` to print from Go.
- `piko.getRuntimeInfo()` returns the runtime's internal state, which helps when a render call silently returns empty output.

## See also

- [WASM API reference](../reference/wasm-api.md) for every method, request and response.
- [About WebAssembly in Piko](../explanation/about-wasm.md) for what WASM Piko can and cannot do.
- [Scenario 021: live playground](../../examples/scenarios/021_live_playground/) for a runnable WASM-based playground.
- [Runtime symbols reference](../reference/runtime-symbols.md) for what the embedded interpreter exposes.
- [`cmd/wasm/main.go`](https://github.com/piko-sh/piko/blob/master/cmd/wasm/main.go) for the source of the entry point.
