---
title: How to back a collection with a custom data source
description: Implement a runtime provider so a collection can read live data from a CMS, database, or HTTP API instead of markdown files.
nav:
  sidebar:
    section: "how-to"
    subsection: "collections"
    order: 30
---

# How to back a collection with a custom data source

Implement `pikoruntime.Provider` to load a collection from a database, CMS or API at request time.

For the differences between runtime, build-time and hybrid providers, see [About collections](../../explanation/about-collections.md).

## Implement a runtime provider

A runtime provider satisfies `pikoruntime.Provider`, which has two methods:

```go
type Provider interface {
    Name() string
    Fetch(ctx context.Context, collectionName string, options *FetchOptions, target any) error
}
```

- `Name()` returns the identifier referenced by `<template p-collection="X" p-provider="THIS">` in `.pk` files.
- `Fetch` fills `target`, a pointer to a slice of the page's struct such as `*[]Product`, with collection data. Read `options.Locale`, `options.FilterGroup` (or the simpler `options.Filters`), `options.Sort` and `options.Pagination` if your source can apply them. When both filter fields are set, `FilterGroup` takes priority.

The following provider reads products from a SQL database:

```go
package providers

import (
    "context"
    "database/sql"
    "fmt"

    pikoruntime "piko.sh/piko/wdk/runtime"
)

type Product struct {
    SKU   string
    Name  string
    Price int
}

type ProductsProvider struct {
    db *sql.DB
}

func NewProductsProvider(db *sql.DB) *ProductsProvider {
    return &ProductsProvider{db: db}
}

func (p *ProductsProvider) Name() string { return "products-sql" }

func (p *ProductsProvider) Fetch(
    ctx context.Context,
    collectionName string,
    _ *pikoruntime.FetchOptions,
    target any,
) error {
    out, ok := target.(*[]Product)
    if !ok {
        return fmt.Errorf("products-sql: target must be *[]Product, got %T", target)
    }

    rows, err := p.db.QueryContext(ctx,
        `SELECT sku, name, price FROM products`)
    if err != nil {
        return fmt.Errorf("products-sql: query: %w", err)
    }
    defer rows.Close()

    var items []Product
    for rows.Next() {
        var item Product
        if err := rows.Scan(&item.SKU, &item.Name, &item.Price); err != nil {
            return fmt.Errorf("products-sql: scan: %w", err)
        }
        items = append(items, item)
    }
    if err := rows.Err(); err != nil {
        return fmt.Errorf("products-sql: rows: %w", err)
    }

    *out = items
    return nil
}
```

Piko passes `target` as a pointer to a slice of the struct the page asks for, such as `*[]Product`, so a type assertion is the simplest way to fill it. A provider that serves any struct can use reflection (`reflect.ValueOf(target).Elem()`) instead.

## Register at startup

Register the provider in `cmd/main/main.go` before the server runs. The scaffolded `main.go` builds the server with `internal.NewServer`, so add the registration above that call:

```go
package main

import (
    "database/sql"
    "fmt"
    "os"

    _ "github.com/jackc/pgx/v5/stdlib"

    pikoruntime "piko.sh/piko/wdk/runtime"

    "myapp/internal"
    "myapp/providers"
)

func main() {
    conn, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
    if err != nil {
        fmt.Fprintf(os.Stderr, "opening database: %v\n", err)
        os.Exit(1)
    }

    if err := pikoruntime.RegisterRuntimeProvider(providers.NewProductsProvider(conn)); err != nil {
        fmt.Fprintf(os.Stderr, "registering provider: %v\n", err)
        os.Exit(1)
    }

    command := internal.RunModeDev
    if len(os.Args) > 1 {
        command = os.Args[1]
    }

    ssr := internal.NewServer(command)
    if err := ssr.Run(command); err != nil {
        fmt.Fprintf(os.Stderr, "piko: %v\n", err)
        os.Exit(1)
    }
}
```

`RegisterRuntimeProvider` returns an error when two providers share a name, so register each provider once at startup rather than per request.

## Use the provider from a page

Set `p-provider` to the registered name so the page calls `Fetch` at request time. For the SQL provider above, import `myapp/providers` and replace the example page’s local `Product` declaration with `type Product = providers.Product`. The provider checks the Go type itself, so matching field names alone is insufficient.

```piko
<template p-collection="products" p-provider="products-sql">
  <article>
    <h1 p-text="state.Name"></h1>
    <p>Price: {{ state.Price }}</p>
  </article>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Product struct {
    SKU   string
    Name  string
    Price int
}

type Response struct {
    Name  string
    Price int
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    p := piko.GetData[Product](r)
    return Response{Name: p.Name, Price: p.Price}, piko.Metadata{Title: p.Name}, nil
}
</script>
```

For a listing, or anywhere else you need the whole collection rather than a single item, call the typed accessor on `RequestData`:

```piko
<article p-for='(_, post) in r.GetCollection[Product]("products")'>
  <h2 p-text="post.Name"></h2>
</article>
```

## Skip the provider for Markdown files

For Markdown files you need no provider code, because `piko.WithMarkdownParser(...)` registers the built-in build-time provider automatically.

## See also

- [Collections API reference](../../reference/collections-api.md) for every collection type.
- [About collections](../../explanation/about-collections.md) for the provider model and design rationale.
- [How to build a Markdown-driven page](markdown.md) for the default build-time source.
- [How to filter, sort and paginate collection items](querying-and-filtering.md) for applying `FetchOptions` to your items.
- Source: [`wdk/runtime/facade.go`](https://github.com/piko-sh/piko/blob/master/wdk/runtime/facade.go) for `Provider` and `RegisterRuntimeProvider`.
