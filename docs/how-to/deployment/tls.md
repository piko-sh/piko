---
title: How to terminate TLS directly
description: Configure TLS, mTLS, certificate hot reload, and health-probe TLS without a reverse proxy.
nav:
  sidebar:
    section: "how-to"
    subsection: "deployment"
    order: 30
---

# How to terminate TLS directly

Piko can serve HTTPS on the main application port without a reverse proxy. Direct TLS suits Kubernetes with cert-manager, service meshes that expect TLS between services, and service-to-service authentication with mTLS, and it leaves fewer moving parts in the deployment. A reverse proxy such as nginx, Caddy or Cloudflare is the better choice when you need advanced load balancing, path-based routing across several services on one domain, certificate management outside the binary, or proxy features such as buffering and a WAF.

This guide covers basic TLS, certificate hot reload, mutual TLS and a separately configured TLS listener for the health probe. The [bootstrap options reference](../../reference/bootstrap-options.md#tls-options) lists every option you can pass to `piko.WithTLS`.

## Basic TLS

Point Piko at a certificate file and a key file:

```go
ssr := piko.New(
    piko.WithTLS(
        piko.WithTLSCertFile("/certs/server.pem"),
        piko.WithTLSKeyFile("/certs/server.key"),
    ),
)
```

With TLS on, Piko sends HSTS headers automatically, restricts CORS to secure origins and negotiates HTTP/2 through ALPN, so it does not need the h2c cleartext wrapper.

## Certificate hot reload

Turn on hot reload so that you can rotate certificates without restarting the server:

```go
ssr := piko.New(
    piko.WithTLS(
        piko.WithTLSCertFile("/certs/server.pem"),
        piko.WithTLSKeyFile("/certs/server.key"),
        piko.WithTLSHotReload(true),
    ),
)
```

The loader watches the directories that contain the certificate and key rather than the files themselves, so it also catches symlink swaps. This matters for Kubernetes and cert-manager, which renew mounted Secrets by replacing symlinks.

When a file changes, the reload runs in five steps:

1. The filesystem watcher detects a change.
2. A 500 ms debounce waits for both files to settle.
3. Piko loads and validates the new certificate.
4. Piko swaps the certificate atomically, so the next TLS handshake uses the new one.
5. If the new certificate fails validation, the old one stays in place and Piko logs a warning.

### Kubernetes volume mount

Mount the certificate from a Secret into the directory that the options point at:

```yaml
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: app
      volumeMounts:
        - name: tls-certs
          mountPath: /certs
          readOnly: true
  volumes:
    - name: tls-certs
      secret:
        secretName: app-tls
```

With `piko.WithTLSHotReload(true)` set, cert-manager renewals take effect without a rolling restart.

## Mutual TLS

Require every client to present a certificate signed by a trusted CA:

```go
ssr := piko.New(
    piko.WithTLS(
        piko.WithTLSCertFile("/certs/server.pem"),
        piko.WithTLSKeyFile("/certs/server.key"),
        piko.WithTLSClientCA("/certs/ca.pem"),
        piko.WithTLSClientAuth("require_and_verify"),
    ),
)
```

`WithTLSClientAuth` accepts five modes, which decide whether Piko asks for a client certificate and whether it checks it:

| Mode | Behaviour |
|---|---|
| `none` | No client certificate requested. Default. |
| `request` | Requested but not required. |
| `require` | Required but not verified against the CA. |
| `verify` | Verified against the CA if provided. |
| `require_and_verify` | Required and verified against the CA. |

A rejected client fails during the TLS handshake, so no HTTP handler ever runs for it.

## Minimum TLS version

Piko accepts TLS 1.2 and later by default. To require TLS 1.3, set the minimum version:

```go
piko.WithTLS(
    piko.WithTLSCertFile("/certs/server.pem"),
    piko.WithTLSKeyFile("/certs/server.key"),
    piko.WithTLSMinVersion("1.3"),
)
```

## TLS for the health probe

The health probe runs on a separate port, so it has its own TLS configuration that does not depend on `piko.WithTLS`:

```go
ssr := piko.New(
    piko.WithHealthTLS(
        piko.WithHealthTLSCertFile("/certs/health.pem"),
        piko.WithHealthTLSKeyFile("/certs/health.key"),
    ),
)
```

Configure this when the health probe sits on a different trust boundary from the main application, or when the orchestrator requires HTTPS for probes.

## Redirect HTTP to HTTPS

Add `WithTLSRedirectHTTP` to run an HTTP-to-HTTPS redirector on a second port:

```go
piko.WithTLS(
    piko.WithTLSCertFile("/certs/server.pem"),
    piko.WithTLSKeyFile("/certs/server.key"),
    piko.WithTLSRedirectHTTP(80),
)
```

Requests to port 80 receive a 301 redirect to the HTTPS equivalent.

## Read certificate paths from the environment

Piko does not read TLS settings from the environment, so when the paths differ between environments, read them yourself in `func main` and pass the values to the matching option:

```go
ssr := piko.New(
    piko.WithTLS(
        piko.WithTLSCertFile(os.Getenv("APP_TLS_CERT")),
        piko.WithTLSKeyFile(os.Getenv("APP_TLS_KEY")),
    ),
)
```

## See also

- [How to build for production](production-build.md).
- [About configuration](../../explanation/about-configuration.md).
- [How to troubleshoot a deployment](troubleshooting.md).
- [Bootstrap options reference](../../reference/bootstrap-options.md#tls-options).
- [Scenario 013: TLS and HTTPS](../../../examples/scenarios/013_tls_https/).
