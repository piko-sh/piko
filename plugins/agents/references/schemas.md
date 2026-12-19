# Periwinkle schemas

Use a `.pwk` schema to describe bytes stored in a database, cache or queue. See the [order example](https://piko.sh/docs/how-to/schemas) for a complete schema and its Go code. The [schemas reference](https://piko.sh/docs/reference/schemas#what-a-schema-can-express) lists the schema features, such as enums, unions, `@since`, several roots and the `emit` block.

## Generate and import a package

- Put independent schemas at the top of `schemas/`. For example, `schemas/order.pwk` generates the package `<module>/schemas/order`.
- Each subdirectory defines one package. Put one schema or a sequence of numbered revisions there. Avoid defining a package both as a top-level file and inside its output directory.
- Run `piko fmt -w -r schemas` and `piko generate schemas`. Commit the schema, generated Go, `.periwinkle-snapshot.pwk` and `.piko-schema-options`.
- Set generation options in `NewGenerator` and regenerate. The editor reads the options file on save.
- Use `piko dev` for projects that import generated packages. Interpreted mode does not support those imports.

## Read frames

Encode stored frames with `wire.WithChecksum(true)` and open them with `schema.PersistedLimits()`. Use `schema.NetworkLimits()` for frames from another process. Keep the bytes unchanged while using a view or borrowed data. Call `view.Decode()` for an independent copy.

Run `piko inspect --schema schemas/order.pwk order.bin` to inspect a frame directly from its schema. You can do this before generating the Go package.

## Change a schema

Append fields with `@since(N)` using the next epoch number. For a breaking change, keep the published schema as `schemas/order/v1_initial.pwk` and add the changed schema as `v2_<label>.pwk` in the same directory. Implement the generated `OrderUpcaster` interface (its `UpcastV1ToV2` method converts an `OrderV1` to an `OrderV2`) and pass it to `order.DecodeOrderWithUpcaster` to read older frames.

Run `piko explain S005` if compatibility checks fail. Accept a break with `--accept-breaking` only if no stored data needs the old schema. Development mode warns by default and keeps the old snapshot.

See the [schemas reference](https://piko.sh/docs/reference/schemas) for naming rules, limits, compatibility modes and the `emit` block.
