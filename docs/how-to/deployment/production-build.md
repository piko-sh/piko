---
title: How to build for production
description: Build the generator and binary, configure production mode, and run the compiled application.
nav:
  sidebar:
    section: "how-to"
    subsection: "deployment"
    order: 10
---

# How to build for production

This guide walks through building a Piko application for production, from compiling the assets and building the server binary to choosing a run mode and handing the binary to a process manager.

## Project layout

A scaffolded Piko project has two entry points under `cmd/`:

```text
my-app/
├── cmd/
│   ├── generator/
│   │   └── main.go    # Asset/manifest generator
│   └── main/
│       └── main.go    # Server entry point
├── actions/
├── components/
├── pages/
└── partials/
```

`cmd/generator/main.go` produces the template and asset manifests, and `cmd/main/main.go` runs the HTTP server.

## The short version

One command generates the assets and builds the binary:

```bash
piko build
```

`piko build` runs the generator and then compiles a **self-contained** binary to `bin/app`. The `piko_embed` build tag embeds the compiled manifest, pages, collections, asset blobs, storage and registry snapshot, so the binary serves with no `dist/` or `.piko/` beside it. Pass `--no-embed` if you want a binary that reads both from disk instead. The steps below describe what `piko build` does and how to run each step by hand.

## Step 1: Generate assets

Build and run the generator first. It compiles every `.pk` template, processes the assets, writes the manifest that the server reads at startup and writes the embedded runtime payload (`dist/embed/` plus `dist/embed_gen.go`).

```bash
go build -o bin/generator cmd/generator/main.go
bin/generator all
```

`all` runs `piko.GenerateModeAll`, which covers template compilation, SQL querier generation and asset processing. If you need finer control, run one of the other modes instead:

| Command | Mode constant | Effect |
|---|---|---|
| `bin/generator manifest` | `piko.GenerateModeManifest` | Compile templates and emit the manifest only. |
| `bin/generator sql` | `piko.GenerateModeSQL` | Run the querier generator only. |
| `bin/generator assets` | `piko.GenerateModeAssets` | Asset processing only. |
| `bin/generator all` | `piko.GenerateModeAll` | Everything. |

To support native builds, import `piko.sh/piko/aot/aotgen` in `cmd/generator` and pass `aotgen.Option()` to the generator's server constructor.

`piko build --native-aot` sets `PIKO_NATIVE_AOT=1` for the generator and verifies that it wrote a fresh `dist/aot/manifest.json`. The CLI compiles both the generator and the server with `go build`, so their release identifiers reflect the same Git revision. Source archives and builds with `GOFLAGS=-buildvcs=false` use `unversioned` unless the application specifies `WithReleaseID`. The manifest identifies the generated JavaScript, its source maps and type sidecars. It also covers the framework bundles copied into `dist/aot/framework`. To request these outputs when running a generator directly, use `PIKO_NATIVE_AOT=1 bin/generator all`.

The manifest schema is `piko.aot/3`. Its build identity contains the application
release and Piko version. Each entry has a `kind` (`script` or `wasm`) and a
`media_type`, and names the digest of its exact bytes. A `wasm` entry is a
WebAssembly module the native build translates to C with wasm2c and links into
the application. It may name an `abi` C header and an `imports` JSON list
(`<module>.wasm.h` and `<module>.wasm.imports.json` beside the module, or copies
under `dist/aot/wasm`), each with its own SHA-256 digest, and `piko build
--native-aot` checks the module and both sidecars against those digests. The
`source_map` and `types` fields name optional relative paths with independent
SHA-256 digests. Entries for served assets include an origin-relative immutable
URL, a variant and a SHA-384 subresource integrity value. A retained application
blob can have an immutable URL even after another release takes its logical
URL. The manifest includes both framework variants. `SSRServer.BuildInfo()`
returns the assets selected by the running server. A Go consumer can decode
any manifest version (`piko.aot/1` to `piko.aot/3`) with
`aot.Decode(reader, aot.Limits{})`; entries of older versions are all scripts.

## Step 2: Build the server binary

Build a statically linked, stripped, self-contained binary:

```bash
CGO_ENABLED=0 go build \
  -tags piko_embed \
  -ldflags="-s -w" \
  -o bin/app \
  ./cmd/main
```

Each flag has a specific job:

- `-tags piko_embed` compiles the generated runtime payload into the binary, which makes it self-contained. Omit the tag for a binary that serves `dist/` and `.piko/` from disk. Always regenerate (step 1) before a tagged build so that the payload matches the sources.
- `CGO_ENABLED=0` produces a static binary with no C dependencies. Use it unless you are linking a SQLite driver that needs CGO.
- `-ldflags="-s -w"` strips debug symbols and DWARF information to make the binary smaller.

Development builds (`go run ./cmd/main dev`, `go test`) never carry the payload, because the generated file is excluded without the tag, and even a tagged binary run in dev mode serves from files.

## Step 3: Configure the application

Configure the framework with `With*` options when you call `piko.New`. If you need different settings in different environments, branch on a build flag, an environment variable or the run-mode argument:

```go
ssr := piko.New(
    piko.WithPublicDomain("yourdomain.com"),
    piko.WithForceHTTPS(true),
    piko.WithAutoNextPort(false),
)
```

`WithForceHTTPS(true)` redirects plain HTTP requests to HTTPS. Behind a TLS-terminating proxy, the proxy must send `X-Forwarded-Proto: https` (or `Forwarded: proto=https`), otherwise every request redirects. Also pass the proxy's address range to `piko.WithTrustedProxies(...)`, for example `piko.WithTrustedProxies("10.0.0.0/8")`. Piko then honours those headers only on connections from the proxy, so a client that reaches the server directly cannot claim https to avoid the redirect. Without trusted proxies, Piko honours the headers from any connection.

The run mode (`dev` or `prod`) that you pass to `ssr.Run` also turns watch mode on or off. Use `piko.WithWatchMode(...)` if you need to override that default.

## Step 4: Run the binary

Piko applications take the run mode as the first command-line argument, so start the binary in production mode like this:

```bash
./bin/app prod
```

Each run mode has a matching constant in the `piko` package:

| Run mode | Constant | Behaviour |
|---|---|---|
| `dev` | `piko.RunModeDev` | Hot reload, file watching, verbose dev output. |
| `dev-i` | `piko.RunModeDevInterpreted` | Development only. Pipit compiles generated Go to bytecode without rebuilding the server for template edits. |
| `prod` | `piko.RunModeProd` | Compiled templates, AST caching, production HTTP stack. |

A minimal `cmd/main/main.go` reads the argument and passes it to `ssr.Run`:

```go
package main

import (
    "os"

    "piko.sh/piko"
    "piko.sh/piko/wdk/logger"
)

func main() {
    logger.AddPrettyOutput()

    command := piko.RunModeDev
    if len(os.Args) > 1 {
        command = os.Args[1]
    }

    ssr := piko.New()
    if err := ssr.Run(command); err != nil {
        panic(err)
    }
}
```

A project scaffolded with `piko new` goes one step further and builds the server with `internal.NewServer(command)`, a small wrapper in `internal/piko.go` that holds the shared option set. Because `cmd/main` and `cmd/generator` both use it, they configure the framework the same way, so edit `internal/piko.go` to change framework options rather than adding `piko.With*` calls to each binary.

Switch `AddPrettyOutput()` to `AddJSONOutput()` for structured logs in production.

## Step 5: Expose the health probe

Piko runs two HTTP servers. One serves the application on port 8080 by default, and the other serves the health probe on port 9090. The health probe binds to `127.0.0.1` by default, which keeps it off the public network, so expose it to the orchestrator by binding it to all interfaces:

```go
ssr := piko.New(
    piko.WithHealthEnabled(true),
    piko.WithHealthProbePort(9090),
    piko.WithHealthBindAddress("0.0.0.0"),
    piko.WithHealthLivePath("/live"),
    piko.WithHealthReadyPath("/ready"),
    piko.WithHealthMetricsPath("/metrics"),
    piko.WithHealthMetricsEnabled(true),
)
```

## Step 6: Wire up a process manager

Piko does not supervise itself, so run it under a process manager that restarts the binary when it crashes.

### systemd

Save this unit as `/etc/systemd/system/myapp.service` so that systemd restarts the binary when it exits with an error:

```ini
[Unit]
Description=MyApp (Piko)
After=network.target

[Service]
ExecStart=/opt/myapp/bin/app prod
WorkingDirectory=/opt/myapp
Restart=on-failure
User=myapp
EnvironmentFile=/etc/myapp/env

[Install]
WantedBy=multi-user.target
```

### Docker

A multi-stage Dockerfile builds the binary in a Go image and copies only the result into a small runtime image:

```dockerfile
# Build stage
FROM golang:1.27 AS build
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=0
ENV GOOS=linux
RUN go build -o bin/generator ./cmd/generator
RUN bin/generator all
RUN go build -tags piko_embed -ldflags="-s -w" -o bin/app ./cmd/main

# Runtime stage
FROM gcr.io/distroless/static:nonroot
WORKDIR /app

COPY --from=build /app/bin/app /app/app

CMD ["/app/app", "prod"]
```

The `distroless/static:nonroot` base image keeps the container small and runs as a non-root user by default. Because the `piko_embed` tag embeds the manifest, pages, collections, blobs, storage and registry snapshot, the runtime stage copies nothing else and runs with a read-only root filesystem out of the box. If your project serves raw static files such as favicons or images from a top-level `assets/` directory, copy that directory too with `--chown=nonroot:nonroot`.

For a **file-based image**, build without the tag and copy `dist/` and `.piko/` with `--chown=nonroot:nonroot`. The ownership matters because the default runtime opens read-write sandboxes under `.piko` at boot (blob storage, temporary upload files, the AST cache and the registry's write-ahead log), while the build stage runs as root with restrictive modes. A `.piko` that the runtime user cannot write, or a read-only `.piko` mount, therefore fails when the log opens. Prune the regenerable `.piko/cache`, `.piko/logs` and `.piko/tmp` in the build stage first.

Whichever image you build, anything written inside the container at runtime is lost on restart or rollout. Send runtime writes to a configured backend instead, registering `storage_provider_s3` (or another external provider) for the bytes and a shared Postgres registry for the metadata. A shared backend also lets two releases run side by side during a canary or rolling deploy, as [how to run canary and rolling deploys](canary-and-rolling-deploys.md) describes.

### Kubernetes

A minimal Deployment manifest runs three replicas and points the kubelet's probes at the health port:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: myapp
spec:
  replicas: 3
  selector:
    matchLabels:
      app: myapp
  template:
    metadata:
      labels:
        app: myapp
    spec:
      containers:
        - name: myapp
          image: registry.example.com/myapp:latest
          ports:
            - containerPort: 8080
              name: http
            - containerPort: 9090
              name: health
          livenessProbe:
            httpGet:
              path: /live
              port: health
            initialDelaySeconds: 10
            periodSeconds: 30
          readinessProbe:
            httpGet:
              path: /ready
              port: health
            initialDelaySeconds: 5
            periodSeconds: 10
          envFrom:
            - secretRef:
                name: myapp-secrets
```

## Production checklist

Before the first deploy, work through this list:

- **HTTPS.** Terminate TLS directly with `piko.WithTLS(...)`, as the [TLS how-to](tls.md) shows, or put a reverse proxy in front.
- **Security headers.** These are on by default, and you can tune them with `piko.WithSecurityHeaders(...)`.
- **CSRF.** Protection is on by default for actions.
- **Secrets.** Load them in `func main` from any source (environment variables, a secret manager, mounted files) and pass them to the matching `With*` option, as the [secrets how-to](../secrets.md) and [secrets resolvers](secrets-resolvers.md) guides show.
- **Rate limiting.** Configure `piko.WithRateLimit(...)` if the site is exposed to the public internet.
- **Assets.** Run the generator before building the binary.
- **Logging.** Switch to JSON output in production with `logger.AddJSONOutput()`.
- **Health probe.** Make it reachable by the orchestrator with `piko.WithHealthBindAddress("0.0.0.0")`.
- **Metrics.** Enable `/metrics` on the health probe server with `piko.WithHealthMetricsEnabled(true)`.
- **Process manager.** Configure it to restart the binary on failure.

## Upgrades and rolling back

The orchestrator's task store, kept in `.piko/wal/persistence/orchestrator`, uses a new record format from this release. Older releases cannot read it, so after the new release has written one task you cannot roll back to an earlier release with the same task store. The older binary fails to open its task store at start-up. No data is lost or truncated, but its orchestrator does not start.

Before you upgrade, back up `.piko/wal/persistence`. To roll back, do one of these:

- Restore the backup taken before the upgrade, then start the earlier release.
- Start the earlier release with an empty task store. Pending and scheduled tasks are lost; tasks that the application dispatches again at start-up are recreated.

Rolling forward again to this release, or a later one, always works.

## Prepare to run more than one instance

Before you add replicas, move every piece of per-instance state into an external store, because any instance may serve any request:

- Back sessions with Redis, Valkey or the database through the cache service.
- Store uploads with `storage_provider_s3`, `storage_provider_gcs` or another external provider.
- Use `cache_provider_redis`, `cache_provider_valkey` or a multilevel cache.
- Give the rate limiter a Redis backend, so that its counters survive restarts and every replica shares them.

To get more out of a single instance instead, tune `GOMAXPROCS`, the database connection pool (`piko.WithPostgresMaxConns`, `piko.WithPostgresMinConns`) and the HTTP request timeout (`piko.WithRequestTimeout`).

## See also

- [About configuration](../../explanation/about-configuration.md).
- [How to terminate TLS directly](tls.md).
- [How to set up production logging, metrics and alerts](monitoring.md).
- [How to run canary and rolling deploys](canary-and-rolling-deploys.md).
- [How to troubleshoot a deployment](troubleshooting.md).
- [About single-binary deployment](../../explanation/about-single-binary-deployment.md).
- [CLI reference](../../reference/cli.md).
- [Bootstrap options reference](../../reference/bootstrap-options.md).
