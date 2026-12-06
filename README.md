<div align="center">

# Piko

**Drop your JavaScript frontend. Ship one Go binary.**

Piko compiles `.pk` templates to typed Go code. Build and deploy your site as one binary with `piko build`. No Node.js toolchain is required.

<img src="docs/images/mascot.png" alt="Piko" width="480"/>

[![Go Version](https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat&logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![Status](https://img.shields.io/badge/Status-Alpha-orange.svg)]()

[![Go Coverage](https://img.shields.io/badge/Go_Coverage-78%25-yellowgreen?logo=go)](hack/test/test.sh)
[![Frontend Coverage](https://img.shields.io/badge/Frontend_Coverage-85%25-green?logo=typescript)](frontend/core/)
[![VSCode Plugin Coverage](https://img.shields.io/badge/VSCode_Plugin-45%25-red?logo=visualstudiocode)](plugins/vscode/)
[![IntelliJ Plugin Coverage](https://img.shields.io/badge/IntelliJ_Plugin-32%25-red?logo=intellijidea)](plugins/idea/)

[Getting Started](#getting-started) |
[Documentation](docs/) |
[Examples](examples/scenarios/) |
[Contributing](CONTRIBUTING.md)

</div>

---

> **Alpha:** Piko is under active development. Expect breaking changes between releases. The API stabilises at version 0.5.0, with a 1.0.0 release after that.

---

## About

If you run Go on the backend and React, Vue, Next.js, or Nuxt on the frontend, you maintain two codebases in two languages. That means two build systems and two deploys. Your Go structs get serialised to JSON, then re-typed in TypeScript, then validated again on the client. A field rename means updating both sides and hoping nothing falls through.

Piko removes the frontend codebase. You write `.pk` templates alongside your Go code. The generator compiles them to Go source. Your types flow from struct definition to rendered HTML without a serialisation layer or API contract in between.

<img src="docs/diagrams/one-binary.svg" alt="Architecture: before (Go API + Next.js + CORS + two deploys) vs after (one Piko binary)" width="600"/>

A Piko application starts in an ordinary Go `main` function.

```go
func main() {
    ssr := piko.New(
        piko.WithCacheProvider("redis", redisProvider),
        piko.WithEmailProvider("ses", sesProvider),
        piko.WithMonitoring(),
    )

    // Add your own chi middleware and routes alongside file-based routing
    ssr.AppRouter.Use(myAuthMiddleware)
    ssr.AppRouter.Get("/api/health", healthHandler)

    if err := ssr.Run(piko.RunModeDev); err != nil {
        log.Fatal(err)
    }
}
```

---

## How it works

<img src="docs/diagrams/how-it-works.svg" alt="Piko generates Go source from .pk files and compiles the site into a deployable binary." width="700"/>

### .pk templates compile to Go

`.pk` files look like Vue single-file components, with a `<template>`, a `<script type="application/x-go">` block, and optional `<style>`. The runtime does not interpret them.

The Piko generator statically analyses your Go types and compiles each template into Go source code. A `p-if` becomes a Go `if`. A `p-for` becomes a Go `for`. A comparison like `state.Count == 1` compiles to a direct integer comparison because the generator already knows the type. The generated code has no reflection and no `interface{}` boxing.

If you rename a field or change its type, the compiler identifies templates that still use the old definition. See the [complete page example](#pages).

<img src="docs/diagrams/types-flow.svg" alt="Go struct flows into .pk template, compiles to generated Go with full type information" width="500"/>

### Hot reload without full rebuilds

During development, Piko can run the generated Go through [Pipit](https://github.com/piko-sh/pipit), a Go bytecode interpreter, instead of rebuilding the binary. You edit a `.pk` file, Piko generates updated Go source, and Pipit compiles and runs it without restarting the server. In production, Piko runs statically compiled templates.

### One format for pages, emails, and PDFs

The `.pk` template format is the same whether you are rendering a web page, a transactional email, or a PDF document. The directives, Go script block, and scoped CSS all work across output types. Email templates use PML elements (`pml-row`, `pml-col`, `pml-button`) that produce Outlook-compliant HTML with VML fallbacks.

<img src="docs/diagrams/same-syntax.svg" alt="One .pk file produces web pages, emails, and PDFs" width="500"/>

---

## Getting started

### Prerequisites

- Go 1.27 or later

### Installation

```bash
# Add Piko to an existing Go project
go get piko.sh/piko

# Or start a new project with the CLI wizard
go install piko.sh/piko/cmd/piko@latest
piko new

# After the wizard creates your project:
cd my-app
air   # Compiles .pk templates and starts the dev server with hot reload
```

[Air](https://github.com/air-verse/air) runs the generator and development server together. To run them separately, use `go run ./cmd/generator/main.go all` and `go run ./cmd/main/main.go dev`.

---

## Usage

### Pages

Each page is a `.pk` file with three blocks: a `<template>` for HTML, a `<script type="application/x-go">` block for Go logic, and an optional `<style>` for scoped CSS. The Go block defines a `Response` struct and a `Render` function. Whatever `Render` returns becomes `state` in the template.

The template directives (`p-if`, `p-for`, `p-key`, `:class`, `p-on:click`) look familiar if you have used Vue. The difference is that these compile to Go, not JavaScript. The generated code has direct field access with no type assertions or map lookups at runtime.

```html
<!-- pages/customers.pk -->
<template>
  <piko:partial is="layout" :server.page_title="state.Title">
    <h1>{{ state.Title }}</h1>

    <p p-if="state.Total == 0">No customers found.</p>

    <ul p-else>
      <li p-for="(i, customer) in state.Customers"
          p-key="customer.ID"
          :class="{ 'highlight': customer.IsVIP }">
        {{ customer.Name }} - {{ customer.Email }}
        <button p-on:click="action.customer.Delete(customer.ID)">Remove</button>
      </li>
    </ul>

    <p>Showing {{ state.Total }} customers</p>
  </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "my-app/partials/layout.pk"
)

type Customer struct {
    ID    int64
    Name  string
    Email string
    IsVIP bool
}

type Response struct {
    Title     string
    Customers []Customer
    Total     int
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    customers := fetchCustomers(r.Context())
    return Response{
        Title:     "Customers",
        Customers: customers,
        Total:     len(customers),
    }, piko.Metadata{}, nil
}
</script>

<style>
.highlight { background-color: #fef3c7; }
</style>
```

The `Render` function runs on the server. Its return value is available in the template as `state`, and the `Metadata` struct controls SEO tags, caching, and other page-level behaviour.

The `layout "my-app/partials/layout.pk"` import looks unusual, but the generator rewrites it into a standard Go import of the layout's generated package. This means you can import public types and functions from other `.pk` files the same way you would between normal Go packages.

See the [directive reference](docs/reference/directives.md) for conditionals, loops, two-way binding and event handling.

### Actions

Actions let templates call Go methods on the server. Piko generates the client and dispatches each call to its Go method.

<img src="docs/diagrams/actions-rpc.svg" alt="A template calls action.customer.Create with a name and email. The Go method receives both arguments." width="600"/>

Actions accept file uploads and can stream results with server-sent events. They map structured errors to HTTP status codes, including 422 for validation errors, 404 for missing resources and 403 for forbidden requests. Each action can opt into rate limiting, caching, CAPTCHA checks and resource limits.

### Email templates

Email templates use the same `.pk` format as pages. PML elements such as `pml-row`, `pml-col` and `pml-button` produce email layouts with Outlook fallbacks.

```html
<!-- emails/welcome.pk -->
<template>
  <pml-row class="header">
    <pml-col>
      <pml-img src="@/lib/email/logo.png" width="180px" alt="My App"></pml-img>
    </pml-col>
  </pml-row>

  <pml-row>
    <pml-col>
      <pml-p class="greeting">Welcome, {{ props.Name }}!</pml-p>
      <pml-p>Click the button below to activate your account.</pml-p>
      <pml-button :href="props.ActivationURL" background-color="#007bff">
        Activate Account
      </pml-button>
    </pml-col>
  </pml-row>
</template>

<style>
.header { background-color: #f5f5f5; }
.greeting { font-size: 20px; font-weight: bold; }
</style>

<script type="application/x-go">
package main

import "piko.sh/piko"

type WelcomeProps struct {
    Name          string
    ActivationURL string
}

func Render(r *piko.RequestData, props WelcomeProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{Title: "Welcome!"}, nil
}
</script>
```

Piko wraps loose content in the required `pml-row` and `pml-col` structure, so you can write flat markup without boilerplate.

---

## IDE support

The `pikopls` language server provides hover documentation, completions and diagnostics for Go types in Piko templates.

- **VS Code**, with syntax colouring, completions and diagnostics ([plugin](plugins/vscode/))
- **Zed**, with syntax colouring, completions and diagnostics ([plugin](plugins/zed/))
- **JetBrains IDEs**, through the [Piko plugin](plugins/idea/) and LSP4IJ
- **Any LSP-compatible editor**, through the `pikopls` language server

See [language server setup](docs/how-to/lsp-setup.md) for installation instructions and editor settings.

### Hover documentation

Hover over `props` or `state` references in a template to see the full Go struct definition, including field names, types, and struct tags.

<img src="docs/images/ide-1.png" alt="IDE hover popup showing the Go struct definition for a pagination component's Props type, with fields CurrentPage, TotalPages, TotalItems, ItemsPerPage, BasePath, and QueryParams" width="830"/>

### Autocomplete

Completions list every property available in the current context, with its type shown inline.

<img src="docs/images/ide-2.png" alt="IDE autocomplete dropdown listing available props fields - BasePath (string), CurrentPage (int), ItemsPerPage (int), QueryParams (string), TotalItems (int), TotalPages (int)" width="830"/>

### Property validation

When you reference a property that does not exist, the IDE flags it.

<img src="docs/images/ide-3.png" alt="IDE error tooltip showing 'Property DoesNotExist does not exist on type partials_pagination Props' when accessing an invalid property in a template" width="830"/>

### Type checking

Comparing a `string` field with an `int` field produces an inline type diagnostic.

<img src="docs/images/ide-4.png" alt="IDE error tooltip showing 'Invalid operation: cannot strictly compare type string to int' when comparing two props of different types in a template expression" width="830"/>

---

## Contributing

Contributions are welcome. Read the [Contributing Guide](CONTRIBUTING.md) for details on the Piko development process, how to submit pull requests, and coding standards.

---

## Licence

Distributed under the Apache 2.0 License. See [LICENSE](LICENSE) for more information.
