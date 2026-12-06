---
title: WASM API
description: The piko global that the WebAssembly build installs in the browser, with every method's request and response shape.
nav:
  sidebar:
    section: "reference"
    subsection: "tooling"
    order: 30
---

# WASM API

The browser’s global `piko` object can type-check Go source, compile `.pk` files and render pages without a server. See [How to compile Piko to WebAssembly](../how-to/wasm.md) for setup and [About WebAssembly in Piko](../explanation/about-wasm.md) for supported features.

## Methods

Every method except `getRuntimeInfo` returns a Promise. Pass requests as a single object. An unreadable request rejects the Promise immediately. The runtime gives `analyse`, `generate`, `render` and `dynamicRender` a 30-second deadline. These methods reject when the operation returns an error after the deadline.

| Method | Request | Resolves to | Purpose |
|---|---|---|---|
| `piko.init()` | none | `{ success: true }` | Starts the orchestrator. Call it once, after the module has loaded and before any other method. |
| `piko.analyse(req)` | [`AnalyseRequest`](#analyse) | [`AnalyseResponse`](#analyse) | Type-checks Go source and lists its types, functions and imports. |
| `piko.validate(req)` | [`ValidateRequest`](#validate) | [`ValidateResponse`](#validate) | Runs a quick syntax check on one Go file. |
| `piko.generate(req)` | [`GenerateRequest`](#generate) | [`GenerateResponse`](#generate) | Compiles `.pk` sources to Go and returns the generated files and manifest. |
| `piko.render(req)` | [`RenderRequest`](#render) | [`RenderResponse`](#render) | Renders a page to HTML using static evaluation only. |
| `piko.dynamicRender(req)` | [`DynamicRenderRequest`](#dynamicrender) | [`DynamicRenderResponse`](#dynamicrender) | Generates the page, runs its Go script block in the embedded interpreter and renders the result. |
| `piko.getCompletions(req)` | [`CompletionRequest`](#getcompletions-and-gethover) | [`CompletionResponse`](#getcompletions-and-gethover) | Returns code completions at a cursor position. |
| `piko.getHover(req)` | [`HoverRequest`](#getcompletions-and-gethover) | [`HoverResponse`](#getcompletions-and-gethover) | Returns hover text at a cursor position. |
| `piko.getRuntimeInfo()` | none | [`RuntimeInfo`](#getruntimeinfo) | Returns information about the runtime. This method returns the object directly, not a Promise. |
| `piko.parseTemplate(req)` | none | Always rejects | Template parsing is unavailable through this method. |
| `piko.renderPreview(req)` | none | Always rejects | Preview rendering is unavailable through this method. |

## Shared types

Several responses share the following shapes:

```ts
interface Location {
    filePath: string;
    line: number;
    column: number;
}

interface Diagnostic {
    severity: string;
    message: string;
    code?: string;
    location: Location;
}
```

Every response except `RuntimeInfo` and `ValidateResponse` has a `success` field, and when it is `false`, the `error` field holds the reason.

## `analyse`

`analyse` type-checks a set of Go files and describes what they declare:

```ts
interface AnalyseRequest {
    sources: Record<string, string>; // file path to Go source
    moduleName?: string;
}

interface AnalyseResponse {
    success: boolean;
    error?: string;
    types?: TypeInfo[];
    functions?: FunctionInfo[];
    imports?: ImportInfo[];
    diagnostics?: Diagnostic[];
}

interface TypeInfo {
    name: string;
    kind: string;
    documentation?: string;
    fields?: { name: string; typeString: string; tag?: string; documentation?: string; isEmbedded?: boolean }[];
    methods?: { name: string; signature: string; documentation?: string; isPointerReceiver?: boolean }[];
    location: Location;
    isExported: boolean;
}

interface FunctionInfo {
    name: string;
    signature: string;
    documentation?: string;
    location: Location;
    isExported: boolean;
}

interface ImportInfo {
    path: string;
    alias?: string;
    isUsed: boolean;
}
```

## `validate`

`validate` checks one Go file for syntax errors without type-checking it:

```ts
interface ValidateRequest {
    source: string;
    filePath?: string;
}

interface ValidateResponse {
    valid: boolean;
    diagnostics?: Diagnostic[];
}
```

## `generate`

`generate` compiles `.pk` sources into Go and returns every generated file:

```ts
interface GenerateRequest {
    sources: Record<string, string>; // file path to .pk source
    moduleName: string;
    baseDir?: string;
}

interface GenerateResponse {
    success: boolean;
    error?: string;
    artefacts?: GeneratedArtefact[];
    manifest?: { pages?: Record<string, object>; partials?: Record<string, object> };
    diagnostics?: Diagnostic[];
}

interface GeneratedArtefact {
    path: string;
    content: string;
    type: "page" | "partial" | "action" | "register" | "manifest" | "js" | "ts";
    sourcePath?: string;
}
```

## `render`

`render` renders a page from its sources using static evaluation, which means it does not run the page's Go code:

```ts
interface RenderRequest {
    sources: Record<string, string>;
    moduleName?: string;
    entryPoint?: string;
}

interface RenderResponse {
    success: boolean;
    error?: string;
    html?: string;
    css?: string;
    diagnostics?: Diagnostic[];
    isStaticOnly: boolean;
}
```

For a single page, omit `entryPoint`. An explicit source path can produce a response with `success: false` and the error `no component found to render` even when the page is present.

## `dynamicRender`

`dynamicRender` generates the page, runs its Go script block through the interpreter and renders the output, so use it when the page's `Render` function computes data:

```ts
interface DynamicRenderRequest {
    sources: Record<string, string>;
    moduleName: string;
    props?: Record<string, unknown>;
    requestURL?: string;
}

interface DynamicRenderResponse {
    success: boolean;
    error?: string;
    html?: string;
    css?: string;
    scripts?: { path: string; content: string }[];
    runtimeImports?: string[];
    diagnostics?: Diagnostic[];
}
```

## `getCompletions` and `getHover`

Both editor methods accept a cursor position with one-based line and column numbers.

```ts
interface CompletionRequest {
    source: string;
    line: number;
    column: number;
    filePath?: string;
    moduleName?: string;
}

interface CompletionResponse {
    success: boolean;
    error?: string;
    items?: { label: string; kind: string; detail?: string; documentation?: string; insertText?: string; sortText?: string }[];
}

interface HoverResponse {
    success: boolean;
    error?: string;
    content?: string;
    range?: { start: { line: number; column: number }; end: { line: number; column: number } };
}
```

`HoverRequest` has the same fields as `CompletionRequest`.

## `getRuntimeInfo`

`getRuntimeInfo` describes the running module, which helps when a call returns less than you expect:

```ts
interface RuntimeInfo {
    version: string;
    goVersion: string;
    stdlibPackages: string[];
    capabilities: string[];
}
```

## See also

- [How to compile Piko to WebAssembly](../how-to/wasm.md) for building, loading and serving the module.
- [About WebAssembly in Piko](../explanation/about-wasm.md) for what belongs in a WASM build.
