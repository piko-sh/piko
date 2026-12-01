---
title: How to troubleshoot a deployment
description: Diagnose startup failures, port conflicts, database errors, health-check problems, and 5xx responses in production.
nav:
  sidebar:
    section: "how-to"
    subsection: "deployment"
    order: 50
---

# How to troubleshoot a deployment

Use this guide to triage common production failures. Find your symptom below, and each section then walks through the commands and checks that narrow down the cause.

## Know which port serves what

Many symptoms depend on which port a request reached, because a running Piko server listens on up to four ports. You configure each of them through a `With*` option in `func main`:

| Server | Default port | Purpose | Option |
|---|---|---|---|
| Main application | 8080 | HTTP requests, pages, actions. | `piko.WithPort(...)` |
| Health probe | 9090 | Liveness, readiness, Prometheus metrics. | `piko.WithHealthProbePort(...)` |
| Profiler (pprof) | 6060 | `/_piko/debug/pprof/*` endpoints, profiler status, rolling traces. | `piko.WithProfiling(piko.WithProfilingPort(...))` |
| gRPC monitoring | 9091 | TUI monitoring (gRPC). | `piko.WithMonitoring(...)` |

Piko takes its settings through `With*` options in `func main`. It reads `config.json` from the project root for website settings only when you do not pass `piko.WithWebsiteConfig`, and it reads a few environment variables, such as `PIKO_LOG_LEVEL` and `PIKO_PORT`, as defaults that a matching `With*` option overrides. Read any other deploy-time values (environment variables, secret managers, mounted files) yourself in `func main` and pass them to the matching option.

## Application fails to start

### Binary exits immediately

Check the process manager first, then raise the log level to trace and run the binary in the foreground for one attempt:

```bash
# systemd
journalctl -u myapp -f
systemctl status myapp

# Turn up log level and run in the foreground for one attempt
PIKO_LOG_LEVEL=-8 ./app prod 2>&1 | head -200
```

The usual causes are these:

- The port is already in use, as [port conflicts](#port-conflicts) describes.
- The generated assets (`dist/`, `.piko/`) are missing from the working directory of a binary built with `--no-embed`. A default `piko build` binary embeds them, so it does not read the working directory.
- The database connection fails, as [database connection failed](#database-connection-failed) describes.
- A migration fails on startup, as [migration failure](#migration-failure) describes.

### Permission denied

Check who owns the binary, certificates and data directories, and how many file descriptors the process may open:

```bash
ls -la bin/app
stat bin/app
ls -la /path/to/certs /path/to/db

# File descriptor limits
ulimit -n
```

In a container, make sure the application user owns the working directory and any mounted volumes.

## Port conflicts

### Address already in use

Find the process that holds the port:

```bash
sudo lsof -i :8080
sudo lsof -i :9090

# Linux-only alternative
ss -tlnp | grep -E ':8080|:9090'
```

On Linux, the error names the process holding the port, for example `already in use by pid 4242 (main dev)`, so you rarely need these commands.

Once you know which process holds the port, choose one of these fixes:

- Stop the previous instance.
- Pass `piko.WithAutoNextPort(true)` to fall back to the next free port. Avoid this when traffic reaches the service through a fixed port.
- Change the configured port with `piko.WithPort(...)` or `piko.WithHealthProbePort(...)`, or set `PIKO_PORT` for the main port.
- Pass `piko.WithBindAddress("127.0.0.1")` to keep a development server off the network.

## Several instances share one project

A dev server started by your editor, a second one started by an AI agent to check a change, and a `piko build` can all run against the same project at once. The first instance to start owns `.piko`, which means it alone writes the registry and task queue there and recovers any work an earlier, crashed owner left unfinished. Every later instance logs `Another piko instance owns .piko; running with an in-memory copy and writing nothing to it`, with the owner's process ID. It starts from a read-only copy of the owner's registry, keeps everything it does in memory, and never touches the owner's files or tasks. A build started this way still produces a complete `dist/`. When the owner exits, the next instance to start takes over `.piko`.

Two dev servers still need different ports, as [port conflicts](#port-conflicts) explains.

### Cannot bind to 80 or 443

A process needs root, the `CAP_NET_BIND_SERVICE` capability or an orchestrator that maps the ports before it can listen on a privileged port. The capability is the safest of the three, so grant it to the binary:

```bash
sudo setcap 'cap_net_bind_service=+ep' ./bin/app
```

Under systemd you can grant it in the unit file with `AmbientCapabilities=CAP_NET_BIND_SERVICE` instead.

## Database connection failed

Confirm that the host can reach the database with the same credentials:

```bash
# PostgreSQL
psql -h dbhost -U user -d database -c 'SELECT 1'

# SQLite
sqlite3 /path/to/registry.db '.tables'

# Inside a container: check it can reach the database service
docker compose exec myapp nc -zv postgres 5432
```

If the host can connect, check the configuration the application uses:

- The Postgres DSN you pass to `piko.WithPostgresURL(...)` is correct. Load it from your environment or secret store inside `func main`.
- The SSL mode matches the server (`sslmode=require` or `sslmode=disable`).
- The secret resolver resolved the credentials. Run with `PIKO_LOG_LEVEL=-6` and look for resolver diagnostics.
- Network policies do not block outgoing traffic to the database.

## Migration failure

Piko runs SQL migrations at startup, and if one fails the server refuses to start. Read the startup logs at internal level for the exact error, then inspect the tracking tables:

```bash
# Check the startup logs at internal level for the exact error
PIKO_LOG_LEVEL=-6 ./app prod 2>&1 | grep -i migrat

# Inspect the migration tracking tables directly. Every dialect uses
# the same table names:
#   piko_migrations       - applied schema migrations
#   piko_registry_migrations, piko_orchestrator_migrations
#                         - applied migrations of Piko's own registry and orchestrator
#   piko_seeds            - applied data seeds
#   piko_migration_lock,
#   piko_seed_lock        - lock tables, used where no advisory lock is
#                           available (SQLite, CockroachDB, and PostgreSQL
#                           or TimescaleDB behind PgBouncer)
# Other dialects take an advisory lock keyed on the history table name
# (on MySQL and MariaDB, <database>.piko_migrations).
```

The binary embeds every migration, so you cannot skip one selectively. Fix the underlying issue (permissions, a schema conflict or a dialect difference) and restart.

If the error names a missing column of a history table, add the column as [Fix a history table with missing columns](../database/migrations.md#fix-a-history-table-with-missing-columns) describes, and then restart.

## 404 errors

### Routes not found

When a page returns 404, first verify that the generator ran before you built the binary. A default `piko build` binary embeds its artefacts at build time, so rebuild with `piko build` rather than inspecting the server's disk. For a `--no-embed` binary, check the working directory it serves from:

```bash
ls -la .piko dist dist/embed_gen.go 2>/dev/null
go run ./cmd/generator/main.go all
```

If the manifest or generated Go code is missing, the router has no routes to serve.

If you mounted the app under a subpath, also check the base-path configuration:

```go
ssr := piko.New(
    piko.WithBaseServePath("/app"),
)
```

### Static assets 404

The compiled manifest lives at `dist/manifest.bin`, and content-addressed asset blobs under `.piko/blobs`. A default `piko build` binary embeds both, so a missing asset means the generator did not run before the build, and the fix is to rebuild with `piko build`. A `--no-embed` binary reads them from disk, so include both `dist/` and `.piko/` in the deployment artefact (the file-based alternative in [how to production build](production-build.md) shows the COPY lines). A missing manifest usually shows up as assets returning 404 or as the browser loading an outdated build.

## 500 errors

Search the logs for panics and errors, then call the failing endpoint directly:

```bash
# Look for stack traces
PIKO_LOG_LEVEL=debug ./app prod 2>&1 | grep -i 'panic\|fatal\|error'

# A single failing action can be isolated via its endpoint
curl -v -X POST http://localhost:8080/_piko/actions/customer.Upsert -d '{}'
```

If the logs do not point straight at the cause, check these next:

- An external service (payment gateway, email, LLM) returned an unexpected response.
- A recent code or configuration change landed. Run `git log` for the last deploy window.
- The error page at `pages/!500.pk` (or `pages/!error.pk`) is present and does not fail itself.

## SSL/HTTPS issues

### Certificate errors

Inspect the certificate the server presents and validate it against your CA bundle:

```bash
# Inspect the certificate served
openssl s_client -connect yourdomain.com:443 -servername yourdomain.com < /dev/null 2>&1 | openssl x509 -noout -dates -subject -issuer

# Validate against a CA bundle
openssl verify -CAfile /etc/ssl/certs/ca-certificates.crt server.pem
```

The common causes are these:

- The certificate has expired.
- The hostname does not match, because the `CN` or `SAN` differs from the request's hostname.
- The chain is incomplete. Serve the intermediate bundle too, or use a full-chain file.
- Hot reload is off (no `piko.WithTLSHotReload(true)`), so a certificate renewed on disk is not picked up until the server restarts.

### Mixed-content warnings

When terminating TLS directly, add `piko.WithTLSRedirectHTTP(80)` to the TLS options so a plain HTTP listener redirects to the HTTPS server. When fronting with a proxy that terminates TLS, pass `piko.WithForceHTTPS(true)` so Piko redirects requests the proxy reports as plain HTTP. The proxy must also send `X-Forwarded-Proto: https`, because without it every request redirects in a loop. In addition, `piko.WithTrustedProxies(...)` must include the proxy's CIDR. Once trusted proxies are set, Piko ignores the forwarded scheme on connections from any other address. So if requests still loop after you add `WithTrustedProxies`, check that the range covers the address the proxy connects from.

## Health-check failures

Call each probe endpoint directly from the host:

```bash
curl -v http://localhost:9090/live
curl -v http://localhost:9090/ready
curl http://localhost:9090/metrics | head
```

If the probe server itself does not respond, check two things and then compare your options with the example below:

- Confirm that `piko.WithHealthEnabled(true)` applies, which it does by default.
- Confirm the bind address, because `127.0.0.1` rejects external probes. Use `0.0.0.0` for Kubernetes and Docker.

```go
ssr := piko.New(
    piko.WithHealthEnabled(true),
    piko.WithHealthProbePort(9090),
    piko.WithHealthBindAddress("0.0.0.0"),
    piko.WithHealthLivePath("/live"),
    piko.WithHealthReadyPath("/ready"),
    piko.WithHealthMetricsPath("/metrics"),
    piko.WithHealthMetricsEnabled(true),
    piko.WithHealthCheckTimeout(5*time.Second),
)
```

## Docker-specific issues

### Container exits immediately

Read the container's last log lines and its exit code:

```bash
docker logs myapp --tail 200
docker inspect myapp --format '{{.State.ExitCode}}'
```

The usual causes are these:

- `CMD` points at a path that does not exist in the image.
- The working directory is missing, because `WORKDIR` in the Dockerfile does not match what the binary expects.
- The generator artefacts (`dist/`, `.piko/`) were not copied into the runtime image of a binary built with `--no-embed`. The default self-contained image copies only the binary.

### Health checks fail in the container

The safe default bind address, `127.0.0.1`, refuses probes from outside the container. Set `piko.WithHealthBindAddress("0.0.0.0")` in `func main` and expose port 9090 in the `Dockerfile` and the Kubernetes manifest.

## Performance issues

### Slow response times

Find slow requests in the logs, then capture a CPU profile from the profiler port:

```bash
# Look at request latency in the logs
tail -f /var/log/myapp/app.log | jq 'select(.message=="Request completed") | {path, duration}'

# Capture an on-demand profile (profiler runs on its own port, default 6060)
curl "http://localhost:6060/_piko/debug/pprof/profile?seconds=30" > cpu.pprof
go tool pprof cpu.pprof
```

Profiling is off by default, so turn it on with `piko.WithProfiling(...)` in `func main`. It listens on port `6060` unless you change it with `piko.WithProfilingPort(...)`. See the [profiling how-to](../profiling.md) for the workflow.

### High memory usage

Capture a heap profile from the profiler port:

```bash
curl "http://localhost:6060/_piko/debug/pprof/heap" > heap.pprof
go tool pprof heap.pprof
```

Then check for goroutine leaks:

```bash
curl "http://localhost:6060/_piko/debug/pprof/goroutine?debug=1" | head -50
```

## Rollback

Return to the previous binary or image with the command for your platform:

```bash
# Binary
mv bin/app bin/app-failed
mv bin/app-previous bin/app
systemctl restart myapp

# Docker
docker stop myapp
docker run -d --name myapp myapp:previous-tag

# Kubernetes
kubectl rollout undo deployment/myapp
```

Keep the previous binary or image reachable until the new deploy has been healthy for long enough to be confident in it.

## Common error messages

Match the message in your logs against this table to find the likely cause:

| Message | Likely cause |
|---|---|
| `bind: address already in use` | Another process is using 8080 or 9090. |
| `Another piko instance owns .piko` | A second instance is running in the same project. This is informational. See [several instances share one project](#several-instances-share-one-project). |
| `connection refused` | The app is not running, the port is wrong or a firewall blocks it. |
| `no such file or directory` | Generated assets are missing (`--no-embed` builds) or the working directory is wrong. |
| `permission denied` | File permissions, SELinux or AppArmor, or a privileged port without the capability. |
| `database connection failed` | The URL is wrong, the database is down, a network policy blocks it or the SSL mode does not match. |
| `Release digest conflict` | Two different builds share one release identifier. Set `WithReleaseID` per build, or retire the conflicting release. See [how to run canary and rolling deploys](canary-and-rolling-deploys.md). |

## Debug checklist

During an incident, work through this list in order:

1. Check the application logs at `internal` level (run with `PIKO_LOG_LEVEL=-6` or pass `piko.WithLogLevel("internal")`).
2. Test both health endpoints (`/live` and `/ready` on port 9090).
3. Scrape `/metrics` for any out-of-range counters.
4. Confirm ports 8080 and 9090 are available.
5. Exercise the database connection from the host.
6. Verify file permissions on the binary, certs, and data directories.
7. Check disk space (`df -h`).
8. Review the last deploy change.
9. Reproduce locally with the production build.
10. Regenerate assets if routes or static content are missing.

## See also

- [Bootstrap options reference](../../reference/bootstrap-options.md) for every option and its default.
- [How to build for production](production-build.md).
- [About configuration](../../explanation/about-configuration.md).
- [How to set up production logging, metrics and alerts](monitoring.md).
- [How to profile a Piko application](../profiling.md).
- [CLI reference](../../reference/cli.md).
