---
title: How to define a binary format with a Periwinkle schema
description: Write a .pwk schema, generate its Go package, encode and read frames, change the schema safely and inspect stored frames.
nav:
  sidebar:
    section: "how-to"
    subsection: "database"
    order: 60
---

# How to define a binary format with a Periwinkle schema

Use a schema to store an order in a database column or send it through a queue. This guide uses an existing Piko project and the [Piko CLI](../get-started/install.md). Projects created with `piko new` include a `schemas/` directory.

## Write a schema

Create `schemas/order.pwk` with the following contents.

```pwk
package order

schema order

@root
type Order record {
    ID       uint64
    Customer string
    Total    int64
}
```

The `@root` record is the value a frame holds. The [Periwinkle schema language](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/schema-language.md) describes the other types, such as enums, unions, slices and maps. The [schemas reference](../reference/schemas.md#what-a-schema-can-express) lists the features you can use.

Format the schema with `piko fmt`.

```bash
piko fmt -w -r schemas
```

## Generate the Go package

Generate the package for your order.

```bash
piko generate schemas
```

Piko writes the Go package to `schemas/order/`. The default `piko generate`, `piko build` and `piko dev` commands also generate schema packages.

If the Go tool reports that `piko.sh/periwinkle` is missing from `go.mod`, run `go mod tidy`.

Commit the schema, generated Go files, `.periwinkle-snapshot.pwk` and `.piko-schema-options`. Piko uses the snapshot to detect breaking changes. Your editor uses the options file to regenerate the same code on save.

## Encode and read a frame

In `pkg/orders/orders.go`, import the generated package and add helpers to encode and decode an order.

```go
package orders

import (
    "fmt"

    "piko.sh/periwinkle/wire"
    "piko.sh/piko/wdk/schema"

    "example.com/shop/schemas/order"
)

func Encode(value order.Order) ([]byte, error) {
    return order.EncodeOrder(nil, &value, wire.WithChecksum(true))
}

func Decode(frame []byte) (order.Order, error) {
    view, err := order.OpenOrder(frame, schema.PersistedLimits())
    if err != nil {
        return order.Order{}, fmt.Errorf("opening order frame: %w", err)
    }
    return view.Decode(), nil
}
```

Replace `example.com/shop` with your module path. You can call these helpers from an action or page.

`schema.PersistedLimits()` requires a checksum, so `Encode` uses `wire.WithChecksum(true)`. Keep the input bytes unchanged until `view.Decode()` finishes. The returned order owns its data.

See [reading frames safely](../reference/schemas.md#reading-frames-safely) for other presets and how to distinguish truncated frames from schema mismatches.

## Add a field without breaking stored data

Append the field to the record and mark it with `@since` and the next epoch number.

```pwk
@root
type Order record {
    ID       uint64
    Customer string
    Total    int64
    Notes    string @since(1)
}
```

Run `piko generate schemas` again to update the package and snapshot. In older frames, `Notes` reads as an empty string.

## Make a breaking change

Changing the type of `Total` can make stored frames unreadable. By default, `piko generate` and `piko build` report the incompatible change and stop with `S005`. Development mode warns and keeps the old snapshot.

To keep reading existing orders, group the revisions in a *lineage*.

1. Move the unchanged published schema from `schemas/order.pwk` to `schemas/order/v1_initial.pwk`.
2. Save the new schema as `schemas/order/v2_total_cents.pwk`. Keep the schema name and root record name.
3. Run `piko generate schemas`.

The import path stays the same. The package defines `OrderV1` and `OrderV2`, with `Order` as an alias for the latest revision. Use `order.OpenOrderLatest` for new frames. To read either revision, implement `OrderUpcaster.UpcastV1ToV2` and pass the upcaster to `order.DecodeOrderWithUpcaster`.

If no stored frames need the previous format, you can accept the break explicitly.

```bash
piko generate schemas --accept-breaking
```

The command updates the snapshot. Old frames may no longer open.

## Inspect a stored frame

Save the frame to `order.bin` and inspect it with the schema.

```bash
piko inspect --schema schemas/order.pwk order.bin
```

Piko prints JSON. It reads the schema at run time, so you can inspect a frame without generating or compiling anything. For a schema with several roots, Piko selects the root from the frame header. See [inspection flags](../reference/cli.md#inspecting-a-schema-frame) to choose a root or supply a fingerprint salt.

## Troubleshooting

Use `piko explain` with the reported code, such as `piko explain S001`. Check the [package layout rules](../reference/schemas.md#the-schemas-directory) if two schemas share a directory.

## Interpreted mode

Use `piko dev` for projects that import generated schema packages. [Interpreted mode](../how-to/interpreted-mode.md#projects-with-periwinkle-schemas) does not support those imports.

## See also

- [Schemas reference](../reference/schemas.md) for the layout rules, options, limits and every diagnostic.
- [CLI reference](../reference/cli.md) for `piko generate`, `piko fmt`, `piko explain` and `piko inspect`.
- [Periwinkle schema language](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/schema-language.md) for the types and attributes a schema can use.
- [Periwinkle frame APIs](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/frame-apis.md) for views, verification and decoding.
- [Read a Periwinkle lineage](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/read-a-lineage.md) for upcasters.
