---
title: Piko documentation
description: Piko is a website development kit for Go that builds server-side-rendered web applications with reactive client components and swappable backends.
nav:
  sidebar:
    section: "get-started"
    subsection: "overview"
    order: 10
---

# Piko documentation

Piko is a website development kit for building server-side-rendered web applications with interactive client-side components ([about SSR](../explanation/about-ssr.md), [about reactivity](../explanation/about-reactivity.md)). It combines Go's performance and type safety with a Vue-inspired templating syntax ([about Piko, Vue, and Nuxt](../explanation/about-piko-vs-vue.md)). Because every backend sits behind an interface, a project can swap storage, caching, email or AI providers without touching application code ([about swappable providers](../explanation/about-the-hexagonal-architecture.md)).

<p align="center">
  <img src="../diagrams/one-binary.svg"
       alt="Before and after architecture. On the left is a traditional split, with a Go API and a Next.js frontend connected across a CORS boundary, deployed as two services. On the right a single Piko binary containing both concerns, deployed once."
       width="540"/>
</p>

A Piko project ships as one Go binary. The HTTP server, compiled templates, actions and assets all live inside that single file, which `go build` produces.

## A quick look

A single PK file contains a template, Go code and CSS. Piko compiles the template against the Go types declared in the file and serves the rendered HTML.

```piko
<template>
  <div class="container">
    <h1>HTTP Headers</h1>
    <ul>
      <li p-for="(key, value) in state.Headers" p-key="key">
        {{ key }}: {{ value }}
      </li>
    </ul>
  </div>
</template>

<script type="application/x-go">
  package main

  import "piko.sh/piko"

  type Response struct {
      Headers map[string]string
  }

  func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
      return Response{
          Headers: map[string]string{
              "Content-Type": "text/html",
              "X-Request-ID": "abc-123",
          },
      }, piko.Metadata{}, nil
  }
</script>

<style>
.container {
    font-family: monospace;
    ul {
        list-style: circle;
    }
}
</style>
```

Template expressions inside `{{ }}` compile to Go and run on the server. See the [PK file format reference](../reference/pk-file-format.md) for each section and [Concepts](concepts.md) for the project vocabulary. To run the example locally, follow [Install and run](install.md).

## Where to read next

- **Tutorials** teach Piko step by step. Start with [Your first page](../tutorials/01-your-first-page.md) after the dev server is running.
- **How-to guides** answer "how do I?" for specific tasks, such as routing, forms, collections, i18n, testing and deployment.
- **Reference** documents every public API, directive, file format and configuration option.
- **Explanation** answers "why", covering topics such as the rendering model, the action protocol and the hexagonal architecture.

## Requirements

Piko targets Go 1.27 or later, and [Install and run](install.md) gives the full setup steps.
