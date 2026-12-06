---
title: About single-binary deployment
description: Why the production binary carries its own assets, the base-and-overlay store model, what stays ephemeral, and when to add shared backends.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 30
---

# About single-binary deployment

`piko build` produces one file, and that file is the release. The compiled manifest, the pages, the collections, the asset files and the registry of what exists all travel inside the binary. Nothing needs to sit beside it on disk, nothing gets unpacked at boot, and nothing on the server can drift out of agreement with it. This page explains why the binary takes that form, how the store model makes it work and where the boundary sits between what the binary carries and what a deployment must still provide.

## The binary is the release

Much of the pain in deployment comes from keeping separate files in agreement. A binary that reads its assets from a folder must trust that the folder matches the build that produced it. Copy the folder late and the new binary's HTML references assets that do not exist yet. Copy it early and the old binary, still serving, references assets that are already gone. Tools grow up around the problem, such as sync steps, versioned buckets and boot-time checks that compare manifests and repair differences.

Piko removes the problem instead of managing it. At build time, the generator copies the runtime payload into the `dist/` package and emits a small generated file that embeds it, and `piko build` compiles that payload into the binary. The result is immutable in the same way as any Go binary, because the assets a release serves are fixed the moment it is linked, and two copies of the binary are the same release by construction. Deployment becomes a file copy and a restart, and rollback becomes running the previous file.

The payload sits behind a build tag, so this costs development nothing. A plain `go build`, a test run or the Air live-reload loop never compiles the payload, so development keeps serving from the working folders. Only a production build carries the extra size, and only a production run reads it.

## A deployment is a stack of stores

Inside the binary, the payload becomes a read-only base layer, which holds records in memory and serves bytes straight from the embedded filesystem. Above it sits an optional writable overlay for anything created at runtime, such as uploads and on-demand image variants. Reads check both the base and the overlay and merge the result, while writes only ever touch the overlay. Nothing can modify or evict the base, so it cannot lose an asset while the process runs.

Each kind of deployment is a choice of overlay, and nothing else changes:

- **No overlay.** A static site runs in a minimal (distroless) container with a read-only root filesystem, and the binary serves its base and writes nothing.
- **In-memory overlay.** A single instance keeps runtime assets in bounded memory with `WithInMemoryRuntimeStore`, so they serve until the process restarts.
- **Local overlay.** A single server keeps runtime data in a disk-backed store. The base still serves the release, and the overlay holds what users add.
- **Shared overlay.** Several instances run behind a load balancer, with Postgres holding the records and S3 holding the bytes. Each instance serves its own release from its own base and shares runtime data through the overlay.

Development is the simplest case, with no base layer and only the working folders, which is why the model adds no friction to the edit loop. Development and production run the same code over a different stack of stores.

## Ephemeral by default, durable by choice

A container filesystem does not survive a restart, so Piko refuses to treat it as storage. With no overlay configured, the binary declines runtime writes rather than storing them in a location that will vanish. Piko skips generating on-demand image variants, and the page cache runs without persistence. No request fails because of this, and nothing pretends to be durable.

Durability is therefore an explicit decision. Runtime data that must survive a restart needs a real backend, made up of a storage provider for the bytes and a registry database for the records that describe them, and registering both is all it takes. The framework will not write to a folder inside the container without telling you and then let a rollout delete user uploads, because losing data without warning is worse than asking for one configuration decision.

## Releases can coexist

A rolling deploy always has a moment when two releases serve traffic at once, and a browser that loaded HTML from the old release is still fetching that page's assets. Piko handles this with release identity. Every build carries a release identifier, which is taken from the version control revision by default and can be set with `WithReleaseID`. When a shared registry database is configured, each instance publishes its release's records into it at boot, as its own layer keyed by that identifier. Publishing is idempotent, which means repeating it has no further effect, so any number of instances of one release publish exactly once between them.

Asset URLs are content-addressed, which means each URL is derived from the file's contents. A lookup by content address is deliberately exempt from freshness rules, because it asks for those exact bytes on behalf of HTML that was generated against them. So during a rollout, a request for an old-release asset that lands on a new-release instance still resolves, and the half-loaded page completes. Deploy tooling retires old releases explicitly, or Piko removes them automatically once every instance of the release has stopped renewing its lease. Retiring one release removes only its own layer, and content shared between releases survives because the store counts references to it.

Publishing is an optimisation for multi-instance serving, never a requirement. An instance always serves its own release from its own base, so a failed publish affects only serving across releases, and a binary that cannot reach the database still works.

## What the model costs

The model has three costs.

**The binary grows with the site.** `EmbedAll` bakes every asset file into the binary, so a site with a lot of media produces a large binary and a slower first build while the payload is copied. That is also exactly the kind of site that should keep its media in external storage, which removes the extra size again. If you prefer files on disk, `piko build --no-embed` produces a binary that reads `dist/` and `.piko/` from the directory beside it.

**Regeneration must precede a tagged build.** The payload is frozen at generation time. `piko build` runs the generator first for exactly this reason, whereas a manual `go build -tags piko_embed` against a stale payload ships stale assets.

**Runtime state inside the container is disposable.** This is intended, but it can still catch you out, so remember that anything that must survive a restart needs a backend.

## See also

- [How to build for production](../how-to/deployment/production-build.md) for the build commands, the Dockerfile, and the file-based alternative.
- [How to run canary and rolling deploys](../how-to/deployment/canary-and-rolling-deploys.md) for the multi-release flow on a shared backend.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithReleaseID`, `WithEmbedScope`, and the embed overrides.
- [CLI reference](../reference/cli.md) for `piko generate`, `piko build`, and `piko dev`.
- [About project structure](about-project-structure.md) for the source-versus-generated folder contract the payload is built from.
