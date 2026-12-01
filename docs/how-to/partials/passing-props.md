---
title: How to pass props to partials
description: Declare typed props, set defaults, coerce strings to typed values, and bind props to query parameters.
nav:
  sidebar:
    section: "how-to"
    subsection: "partials"
    order: 30
---

# How to pass props to partials

A partial's `Props` struct defines the typed values the partial accepts from its caller, and struct tags control whether each prop is required, its default, type conversion and query binding.

## Declare props

Inside the partial's `<script>`, declare a `Props` struct and accept it in `Render`:

```go
type Props struct {
    Title       string `prop:"title"`
    Description string `prop:"description"`
    Count       int    `prop:"count"`
    IsActive    bool   `prop:"is_active"`
}

func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    return Response{
        Title:       props.Title,
        Description: props.Description,
        Count:       props.Count,
        IsActive:    props.IsActive,
    }, piko.Metadata{}, nil
}
```

The `prop:"name"` tag maps a Go field to an HTML attribute name. Without the tag, the attribute name is the field name in lower case.

## Pass values from the caller

The caller sets each prop as an attribute on `<piko:partial>`, using the prop name from the `prop:"..."` tag. A leading colon `:` makes the value an expression, and without it the value is a literal string:

```piko
<piko:partial is="card"
  :title="state.Product.Name"
  :description="state.Product.Description"
  :count="state.CartCount"
  :is_active="state.IsActive" />
```

The same call also works with the `server.` prefix, because the compiler treats `server.title` and `title` as the same prop. Use the prefix when you want to be explicit that an attribute is a prop and not a passthrough HTML attribute:

```piko
<piko:partial is="card" :server.title="state.Product.Name" />
```

A bare attribute that does not match any prop name passes through as a plain HTML attribute on the partial's root element. A `server.` attribute that matches no prop instead raises a build-time "Unknown prop" warning, which is useful when you want the compiler to catch typos. The `request.` prefix sets a declared prop as a request override, and Piko warns at build time in the same way when the partial has no prop of that name.

## Coerce strings to typed values

A literal attribute value is always a string, so add `coerce:"true"` when you want Piko to convert it to the field's type:

```go
type Props struct {
    IsActive bool    `prop:"is-active" coerce:"true"`
    Count    int     `prop:"count" coerce:"true"`
    Price    float64 `prop:"price" coerce:"true"`
}
```

With `coerce:"true"`, the caller can pass a string literal without a leading colon, and Piko parses it into the field's type at compile time. Bare and `server.`-prefixed attributes both work:

```piko
<piko:partial is="display" is-active="true" count="42" price="19.99" />
```

## Require a prop

When a partial cannot work without a value, mark the prop as required with `validate:"required"`:

```go
type Props struct {
    Title string `prop:"title" validate:"required"`
    Theme string `prop:"theme"`
}
```

If a caller leaves out `title`, the build fails with:

```
error: Missing required prop 'title' for component <card>
```

## Set a default value

A prop that the caller leaves out takes its zero value unless you give it a default. Static defaults use `default:"value"`:

```go
type Props struct {
    Theme string `prop:"theme" default:"light"`
    Size  string `prop:"size" default:"medium"`
}
```

For defaults that do not fit a string literal, use a factory function. The function must take no arguments and return the prop type:

```go
func GetDefaultOptions() AvatarOptions {
    return AvatarOptions{Size: 48, Shape: "circle"}
}

type Props struct {
    Options AvatarOptions `prop:"options" factory:"GetDefaultOptions"`
}
```

Piko calls the factory at render time when the caller omits the prop. A single field can have `default` or `factory`, but not both.

## Bind a prop to a query parameter

`query:"param"` binds a prop to a URL query parameter when the caller does not supply a value:

```go
type Props struct {
    Page int `prop:"page" query:"page" coerce:"true"`
}
```

A request to `/products?page=2` sets `Page` to 2 when the caller omits an explicit `page` attribute.

Query parameters arrive as strings, so bind them to `string` or `*string`, or add `coerce:"true"` for other types. Piko warns if you leave `coerce` off a non-string field, and rejects slices and maps.

## Optional props with pointer types

A pointer type lets the partial tell an omitted prop apart from an empty one, because the pointer is `nil` when the caller leaves the prop out:

```go
type Props struct {
    Title    string              `prop:"title"`
    Subtitle *string             `prop:"subtitle"`
    Profile  *models.UserProfile `prop:"profile"`
}
```

Callers pass pointer-type props in the same way, and Piko takes the address automatically when the caller supplies a non-pointer expression.

## Combine tags

A single field can carry several of these tags at once:

```go
type Props struct {
    Title string `prop:"card-title" validate:"required"`
    Theme string `prop:"card-theme" default:"default"`
    Priority int `prop:"priority" coerce:"true" default:"1"`
    Options models.Config `prop:"options" factory:"GetDefaultConfig"`
    Page int `prop:"page" query:"page" coerce:"true"`
}
```

## Dynamic defaults inside `Render`

For values that depend on the request, set defaults inside `Render` instead of in struct tags:

```go
func Render(r *piko.RequestData, props Props) (Response, piko.Metadata, error) {
    if props.Locale == "" {
        props.Locale = r.Locale()
    }
    return Response{Locale: props.Locale}, piko.Metadata{}, nil
}
```

`r.Locale()` returns the resolved request locale, and `r.DefaultLocale()` returns the configured fallback.

## See also

These pages cover the related tasks:

- [How to use a layout partial](layout.md).
- [How to nest partials](nested.md).
- [PK file format reference](../../reference/pk-file-format.md).
- [About PK files](../../explanation/about-pk-files.md) for typed props in the wider PK model.
