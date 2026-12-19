---
title: Schemas reference
description: Periwinkle schema files, the schemas directory layout, generated packages, the compatibility snapshot, commands, options and diagnostics.
nav:
  sidebar:
    section: "reference"
    subsection: "file-formats"
    order: 30
---

# Schemas reference

Define a binary message format in a [Periwinkle](https://github.com/piko-sh/periwinkle/tree/v0.4.1) schema (`.pwk`). Piko generates a Go package that encodes and reads messages called *frames*. See [how to define a binary format](../how-to/schemas.md) for a working example.

## What a schema can express

Piko passes each schema to Periwinkle v0.4.0, so every feature of the [schema language](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/schema-language.md) works in a Piko project. Lineage revisions are the one exception: they cannot use `import`.

| Feature | Syntax | Use it for |
|---|---|---|
| Records, structs and unions | `type Order record`, `type Money struct`, `type Payment union` | Messages, inline values and alternative payloads. |
| Enums | `type Status enum uint8` | Named integers. Mark an enum `@open` so older readers accept members added later. |
| Dynamic values | `value`, `?value`, `[]value`, `map[string]value` | Data whose shape is only known at run time, such as metadata. A `value` holds null, a boolean, a number, a string, bytes, a time with its zone offset, a list or a map. Go structs store a `wire.Value` and views return a `wire.ValueView` that reads the frame without copying. See [dynamic values](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/frame-apis.md#dynamic-values). |
| Optional and nullable fields | `?string`, `?string @nullable` | Values that may be absent. `@nullable` tells a missing string apart from an empty one. |
| Slices, fixed arrays and maps | `[]Line`, `[4]uint8`, `map[string]int64` | Repeated values and lookups. |
| Sorted sequences | `@sorted_by(SKU)` | Record slices searched by key. The encoder sorts them and rejects duplicate keys. |
| Recursive data | `@tree`, `@dag`, `@shared` | Trees and graphs, with or without shared references. |
| Compatible additions | `@since(N)`, `@deprecated` | Adding fields or secondary roots without breaking stored frames. |
| Several roots | more than one `@root` record | A request and its reply in one schema. See [dispatch frames with several roots](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/dispatch-roots.md). |
| Digest identity | `@field_id(N)`, `@renamed_from(Old)` | Stable [logical digests](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/explanation/logical-digests.md) when you turn on `EmitDigest`. |
| Generated APIs | an `emit` block | Choosing the generated APIs inside the schema. See [the emit block](#the-emit-block). |

### Imports

Put declarations that several schemas share in a directory whose name starts with `_`, such as `schemas/_shared/money.pwk`. Piko never generates a package from these shared files. A shared file needs its own `package` and `schema` lines, and any `@root` markers in it are ignored.

```pwk
package order

schema order

import "_shared/money.pwk"
import audit "_shared/audit.pwk"

@root
type Order record {
	ID      uint64
	Total   Money
	Created audit.Event
}
```

- Import paths are relative to the schemas directory, wherever the importing file is.
- Only `.pwk` files inside the schemas directory can be imported. Piko refuses paths that leave the directory, and paths that pass through a symbolic link or special file.
- Imported files can import other files. Cycles cause `P070`. Unreadable or missing files cause `P072`.
- A finding inside an imported file names that file and records the `import` line that reached it.
- The [compatibility snapshot](#compatibility-snapshot) records the imported files too, so a breaking change in a shared file is caught in every package that imports it.
- Saving a shared file in development mode or in the language server regenerates every package that imports it.
- Lineage revisions cannot use `import`, because a published revision must never change through an edit to a shared file. An import in a revision causes `S011`. Copy the declarations into the revision instead.

The [import limits](#limits) bound the depth, file count and combined size of the files one schema imports.

The generated packages also support [batches of small messages](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/batch-readings.md), [lineage upcasting](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/read-a-lineage.md) and [reusable buffers](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/reuse-buffers.md). To compress frames, import the optional `piko.sh/periwinkle/zstd` module. See [compress frames with Zstandard](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/compress-frames.md).

## The schemas directory

Schemas live under `schemas/` in the project root. Change the directory with [`WithSchemasSourceDir`](bootstrap-options.md#source-paths). Set `PIKO_SCHEMAS_SOURCE_DIR` to the same path when using [`piko inspect`](cli.md#inspecting-a-schema-frame).

Piko recognises three layouts.

| Layout | Example | Generated into |
|---|---|---|
| A schema file at the top of the schemas directory | `schemas/order.pwk` | `schemas/order/` |
| One unversioned file in a subdirectory | `schemas/billing/invoice.pwk` | `schemas/billing/` |
| A directory of numbered revisions (a lineage) | `schemas/events/v1_initial.pwk`, `schemas/events/v2_amounts.pwk` | `schemas/events/` |

Each subdirectory can define one package. Multiple unversioned schemas in the same subdirectory cause `S001`. A top-level file and a directory that both define the same package cause `S002`.

Piko skips names starting with `.` or `_` and directories named `testdata`. Directories whose names start with `_` hold [shared files](#imports) for other schemas to import.

### Lineage file names

Name each revision `v<N>.pwk` or `v<N>_<label>.pwk`.

- Use a positive 32-bit unsigned integer without leading zeros for `N`.
- The label holds ASCII letters, digits, `_` and `-`.
- Use consecutive numbers. Gaps and duplicate numbers cause `S003`.

Each revision must declare one root and keep the same schema and root names. Revisions need distinct wire identities. Use `@since` for compatible additions. Remove older revisions only when you no longer need to read their frames.

### Package names and import paths

Piko derives the Go package name from the output directory, overriding the schema's `package` declaration.

- ASCII letters become lower case, and digits and `_` are kept. Every other character becomes `_`, and leading or trailing `_` is removed.
- A name that starts with a digit gets a `schema_` prefix, and a Go keyword or `main` gets a `_schema` suffix.
- A name with no usable characters becomes `schema`.

In module `example.com/shop`, import the package for `schemas/order.pwk` as `example.com/shop/schemas/order`. An invalid import path causes `S010`.

## Generated files

Commit the schema and the following files in each package directory.

- The generated Go files let a fresh checkout build without running generation first. Piko rewrites changed files and removes obsolete ones marked with the Periwinkle generation header.
- `.piko-schema-options` records the [generation options](#generation-options) you set in `WithSchemaGeneration`. The language server needs this file to regenerate the package on save. Change the options in your generator and run `piko generate schemas` to update it.
- `.periwinkle-snapshot.pwk` records the schema, and any files it imports, used for [compatibility checks](#compatibility-snapshot).

Each generated Go file starts with `// Code generated by periwinkle v<version>. DO NOT EDIT.`. The version is the Periwinkle module linked into Piko (`periwinkle.ModuleVersion()`), so the headers change when you upgrade Piko to a release with a newer Periwinkle. A build that replaces Periwinkle with a local checkout writes `v0.0.0-devel`.

Deleting a schema removes its generated Go files and options on the next full generation. Piko keeps the snapshot so it can check the schema if you restore it.

## Compatibility snapshot

Piko checks the current schema against the saved snapshot before replacing generated files. A first generation has no previous format to check. In warning mode, generation leaves the snapshot untouched even when none exists.

For a lineage, Piko compares the saved revision with the matching revision on disk. When you convert a single schema to a lineage, Piko compares the old snapshot with the oldest revision. Each snapshot update records the newest revision. Keep published revisions unchanged so older frames remain readable.

A breaking change produces Periwinkle diagnostics followed by `S005`. See [how to make a breaking change](../how-to/schemas.md#make-a-breaking-change) to keep existing data readable.

### Compatibility modes

| Mode | Breaking change | Generated code | Snapshot |
|---|---|---|---|
| `enforce` | Error | Skips the affected package | Updates after compatible generation |
| `warn` | Warning | Updates | Unchanged |
| `accept-breaking` | Warning | Updates | Updates |

`piko generate` and `piko build` default to `enforce`. Development mode defaults to `warn`. Set `PIKO_SCHEMAS_COMPATIBILITY` or call `WithSchemaCompatibilityMode` in `NewGenerator` to choose a mode. The option wins over the variable. The `--accept-breaking` flag wins over both for one build or generation. Accept a break only when you no longer need frames written in the previous format.

## Commands

Run `piko generate schemas` to generate only schema packages. The default `piko generate` mode generates them before processing pages, so you can import new types in the same run. Use `piko fmt -w -r schemas` to format the source files.

Generation runs Periwinkle's checks once for each schema. Warnings, such as `P050` for padding, appear in the output alongside errors but do not stop generation.

### Inspecting a frame

Run `piko inspect --schema schemas/order.pwk order.bin` to print a frame as JSON. Piko parses the schema at run time and checks the frame with Periwinkle's runtime inspection, so the generated package is not needed and no Go toolchain runs. Pass a lineage directory to use the revision whose identity matches the frame header. See the [inspection flags and limits](cli.md#inspecting-a-schema-frame) for roots, salts, limits and timeouts.

## Generation options

Set [`WithSchemaGeneration`](bootstrap-options.md#build-and-code-generation) in `NewGenerator` in `internal/piko.go`.

Piko decides each setting in this order:

1. A non-nil field in `WithSchemaGeneration` applies to every schema package.
2. Otherwise the schema's own [emit block](#the-emit-block) decides for its package.
3. Otherwise the Periwinkle default in the table below applies.

| Field | Default | Effect |
|---|---|---|
| `Accessors *piko.SchemaAccessorSet` | every family | The optional view accessor families, such as `piko.SchemaAccessorIter`. Decoding, and JSON inspection when you turn it on, add the families they need. |
| `EmitEncoder *bool` | on | The `Encode<Root>` functions and the reusable encoder. |
| `EmitBuilder *bool` | on with the encoder | The reusable arena builder. |
| `EmitVerifyOnEncode *bool` | on | Lets the encoder verify its output when you pass encode limits. |
| `EmitViews *bool` | on | The views, the `Open<Root>` functions and decoding. |
| `EmitDecode *bool` | on | `Decode`, `DecodeInto` and the reusable decoder. |
| `DecodeMode *periwinkle.DecodeMode` | full | The scope of decoding: `periwinkle.DecodeModeRoot` keeps only root decoding and `periwinkle.DecodeModeNone` removes it. It wins over `EmitDecode` when both are set. Import `piko.sh/periwinkle` to name the modes. |
| `EmitPartialViews *bool` | on | The section and directory views. |
| `EmitTrustedView *bool` | follows `EmitPartialViews` | The trusted root views. |
| `EmitSaltedIdentity *bool` | on | The identity types and `WithIdentity` entry points used with a [fingerprint salt](#salted-fingerprints). |
| `EmitJSONInspect *bool` | off | The generated `Inspect<Root>JSON` helpers. `piko inspect --schema` does not need them, and `periwinkle.InspectJSON` renders frames from a parsed schema without them. |
| `EmitDigest *bool` | off | Logical value digest helpers (`pwkd1-sha256`). Requires `SchemaAccessorBytes` when views are on. |
| `EmitTests *bool` | off | Generated Go test files for each package. |
| `Limits piko.SchemaLimits` | see below | The limits of one generation run. |

Generation writes the fields you set to `.piko-schema-options` in each package, using keys such as `emit-builder` and `decode-mode`. Fields left nil are not recorded, so the schema's emit block stays in charge. The language server reads this file to regenerate the same code on save.

```go
piko.WithSchemaGeneration(&piko.SchemaGenerationOptions{
    EmitTests:   new(true),
    EmitBuilder: new(false),
    Limits:      piko.SchemaLimits{MaxSchemaFiles: 500},
})
```

### Limits

Nonpositive limits use the defaults below. Input and discovery limits produce `S006`. Generated code that exceeds an output limit can produce `S008`.

| Field | Default |
|---|---|
| `MaxSchemaBytes` | 16 MiB for one schema file |
| `MaxTotalSchemaBytes` | 512 MiB of schema text in one run |
| `MaxSchemaFiles` | 10,000 schema files |
| `MaxPackages` | 4,096 packages |
| `MaxRevisions` | 64 revisions in one lineage |
| `MaxDirectoryDepth` | 64 directory levels |
| `MaxDirectoryEntries` | 200,000 files and directories visited |
| `MaxGeneratedFileBytes` | 64 MiB for one generated file |
| `MaxGeneratedTotalBytes` | 256 MiB for one package |
| `LockTimeout` | 10 minutes |

`LockTimeout` is how long a run waits while another generation run, such as the development server or the language server, holds the schema lock in `.piko/schemas.lock`. When it expires, generation fails with a "timed out waiting for the schema lock" error.

The parse limits bound the work of reading one schema. They default to the Periwinkle defaults.

| Field | Default |
|---|---|
| `MaxTokens` | 1,000,000 tokens and comments |
| `MaxTypeDepth` | 32 levels of type nesting. Periwinkle caps larger values at its own maximum. |
| `MaxDeclarations` | 16,384 top-level declarations |
| `MaxRoots` | 1,024 `@root` records |
| `MaxFields` | 65,536 fields, enum members and union variants |
| `MaxIdentifierBytes` | 4,096 bytes for one identifier |
| `MaxDiagnostics` | 64 findings in one report |
| `MaxTypeExpansion` | 1,048,576 expanded inline fields, union cases and type nodes |
| `MaxGraphWalkSteps` | 65,536 path steps in each group of recursive records |
| `MaxGraphPathDepth` | 12 records and unions between graph vertices |

The import limits bound the files one schema imports. They also default to the Periwinkle defaults, and an import over a limit causes a Periwinkle limit finding.

| Field | Default |
|---|---|
| `MaxImportDepth` | 16 levels of nested imports. Periwinkle caps larger values at 64. |
| `MaxImportedFiles` | 64 distinct imported files. Periwinkle caps larger values at 1,024. |
| `MaxSchemaBytesWithImports` | 16 MiB for one schema and every file it imports |

Imported files also count towards `MaxSchemaBytes` for each file and `MaxTotalSchemaBytes` for the run.

### The emit block

A schema can choose its own generated APIs with an `emit` block after the `schema` line. The block does not change the wire format or the fingerprint.

```pwk
package order

schema order

emit {
    builder   false
    decode    root
    accessors pinned, bytes
}
```

The keys are `encoder`, `builder`, `views`, `decode`, `partial`, `trusted`, `identity`, `verify_on_encode`, `verify_on_encode_default` and `accessors`. `verify_on_encode_default` makes the encoder verify with the root's package default limits when you pass none. It has no `WithSchemaGeneration` field, so set it in the emit block. See the [emit block reference](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/generation.md#schema-emit-block) for their values. A non-nil field in `WithSchemaGeneration` overrides the matching key for every schema, so leave a field nil to let each schema decide.

## Reading frames safely

Pass a `wire.VerifyLimits` preset from `piko.sh/piko/wdk/schema` to `Open<Root>` when opening a frame.

| Function | Use it for | Checksum | Exact schema required |
|---|---|---|---|
| `schema.PersistedLimits` | Frames stored in a database or file that outlive a release | Required | No |
| `schema.NetworkLimits` | Frames from another process or the network. Frames are capped at 16 MiB and strings at 1 MiB. | Required | No |
| `schema.CacheLimits` | Frames a process writes and reads back itself | Required | Yes |
| `schema.BuildOutputLimits` | Frames written at build time and read at start-up | Required | Yes |
| `schema.EmbeddedLimits` | Frames compiled into the binary | Checked when present | No |

Each preset takes `wire.VerifyOption` values that are applied last, such as `wire.WithMaxBytes(1 << 20)`. When the preset requires a checksum, encode with `wire.WithChecksum(true)`.

If opening a frame fails, check for truncation first.

- `schema.IsTruncated(frame, err)` recognises `wire.ErrTruncated`, a frame shorter than a header or a valid header declaring more bytes than are available.
- `schema.IsSchemaMismatch(err)` recognises a schema mismatch, an unsupported wire version or invalid magic bytes.

Keep the frame unchanged while using a view or any borrowed bytes or pinned strings. `Open<Root>Clone` opens a private copy. The view's `Decode()` method returns an independent Go value.

### Salted fingerprints

A fingerprint salt gives frames a private schema identity, so readers without the salt reject them. Create the identity once with `order.NewOrderIdentity(salt)`. Pass it to `order.OpenOrderWithIdentity` and to the encoder's `EncodeWithIdentity` method. Pass the same salt in hex to `piko inspect --salt`. See [verification](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/frame-apis.md#verification) for the identity APIs.

## Diagnostics

Run `piko explain S005` for an explanation and a suggested fix. The [schema diagnostics table](diagnostics.md#schemas-codes) lists Piko's codes. The [Periwinkle diagnostic table](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/diagnostics.md) covers codes beginning with `P`.

## Interpreted mode

Use `piko dev` for projects that import generated schema packages. [Interpreted mode](../how-to/interpreted-mode.md#projects-with-periwinkle-schemas) does not support those imports.

## See also

- [How to define a binary format with a schema](../how-to/schemas.md) for a step-by-step guide.
- [CLI reference](cli.md) for `piko generate`, `piko fmt`, `piko explain` and `piko inspect`.
- [Bootstrap options](bootstrap-options.md) for `WithSchemasSourceDir` and `WithSchemaGeneration`.
- [Periwinkle schema language](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/schema-language.md) for records, enums, unions, `@since` and every attribute.
- [Periwinkle lineages](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/how-to/read-a-lineage.md) for upcasters, `Match<Root>` and `Open<Root>WithUpcaster`.
- [Periwinkle frame APIs](https://github.com/piko-sh/periwinkle/blob/v0.4.1/docs/reference/frame-apis.md) for views, verification, ownership and decoding.
