---
title: About monitoring
description: Why Piko ships a dedicated gRPC monitoring transport, what it exposes, and how it composes with OpenTelemetry, the watchdog, and piko tui.
nav:
  sidebar:
    section: "explanation"
    subsection: "operations"
    order: 70
---

# About monitoring

A production Piko process offers two separate ways to observe it. The first is the OpenTelemetry pipeline, which pushes traces and metrics outwards through OTLP (the OpenTelemetry protocol) to a collector or vendor. The second is the **monitoring transport**, a local gRPC server that sits apart from the application's HTTP traffic and exposes the *current* state of the process to any client that connects. This page explains why both exist, what each does well, and why Piko treats them as complementary rather than as alternatives.

<p align="center">
  <img src="../diagrams/monitoring-transport.svg"
       alt="A Piko process with two outbound surfaces. On the left the OTLP pipeline pushes traces and metrics to an external collector. On the right the gRPC monitoring server exposes telemetry, the watchdog, profiling control, and inspector services to local consumers, including piko tui."
       width="640"/>
</p>

## Push and pull observability

The two surfaces differ in which side starts the conversation. OTLP is a push pipeline, in which the application periodically forwards traces, metrics and logs to an external collector, and a vendor backend stores the data points, indexes them and serves dashboards days or weeks later. The pipeline's strengths are durability and aggregation across a fleet of processes.

The monitoring transport is a pull endpoint. A local client (usually `piko tui`, sometimes a command such as `piko get` or `piko watch`) connects to the running process and asks for *what is true right now*, such as live metric counters, the current span backlog, file-descriptor pressure, the watchdog's recent decisions and the list of stored diagnostic profiles. The transport's strengths are low latency and the absence of external infrastructure, and it also reaches data that OTLP does not expose at all, such as the watchdog's event history, the in-process profile store and the inspector graph.

Both pipelines run together. The OpenTelemetry SDK factories passed to `WithMonitoringOtelFactories` feed the same span and metric streams into both surfaces, so the gRPC transport shows the operator what the OTLP pipeline is *about* to push.

## Why gRPC rather than another HTTP endpoint

The monitoring server uses gRPC because its client is long-lived and streams structured messages. `piko tui` subscribes to event streams, pulls strongly typed protobuf messages for each panel and makes small calls (`GetWatchdogStatus`, `ListProfiles`) to fill its views. HTTP with JSON would have worked, but it would have needed a hand-written schema layer and would not have provided streaming out of the box.

gRPC also lets the transport host every inspector service on one connection. Health, metrics, traces, watchdog, profiling, orchestrator and registry services all share that connection, which you can secure with TLS and client certificates, and adding a new service later does not change how the transport is deployed.

## Why the transport binds to localhost by default

The default bind address is `127.0.0.1`, because a misconfigured production server should not expose its profile store, span backlog and inspector graph to the open internet. Operators who need remote access use SSH tunnelling, `kubectl port-forward`, or an explicit `WithMonitoringBindAddress` together with `WithMonitoringTLS`, so remote exposure is always a deliberate choice.

When the transport needs TLS, `WithMonitoringTLS` covers the full set of settings, including certificate paths, mutual TLS (mTLS) through a client certificate authority, the minimum TLS version and hot reload, so rotating a certificate does not need a restart.

## Auto-port selection in development

Developers who run several processes at once, such as two Piko apps or a test alongside a long-lived server, often collide on the default monitoring port. `WithMonitoringAutoNextPort(true)` makes the server try up to 100 consecutive ports when the configured one is busy. The port it chooses appears in the start-up log, and `piko tui` accepts an `--endpoint` flag to point at that address.

Automatic port selection is off by default, because a port that moves without warning causes more confusion than a port that fails to bind, so the operator has to opt in.

## How the watchdog uses the transport

For most operators the watchdog is the main reason to enable the monitoring transport. The application configures it under `WithMonitoring`, and the watchdog then captures profiles to disk, records events in a fixed-size in-memory buffer and exposes that buffer as a gRPC service. `piko tui` reads the watchdog panels through the same connection it uses for metrics and health, so one tool shows the operator both the watchdog's recent decisions and the runtime telemetry behind them. [About the watchdog](about-the-watchdog.md) explains the watchdog itself.

## Profiling control shares the transport

`WithMonitoringProfiling()` registers a gRPC profiling service on the same transport. `piko profiling enable 30m` turns on block and mutex profiling remotely, and `piko profiling capture heap` downloads a heap profile from the running process and saves it locally, in the current directory or the one named by `--dir`. The pprof HTTP server stays available for local debugging through `WithProfiling`, but the gRPC route is the safe choice for an operator working from a remote shell.

Profiles captured this way stay on the operator's machine, while the watchdog keeps its own profiles in the process's profile store, which `piko watchdog list` shows.

## What this means for application code

Application code rarely touches the monitoring transport directly, because operators work with it through `piko tui`, `piko watchdog`, `piko profiling` and `piko get`. The application's job is to enable the transport with `WithMonitoring(...)`, pass it the OpenTelemetry factories that match the OTLP exporter and, almost always, enable the watchdog. Everything else is configuration, such as which thresholds to enforce, which profiles to keep and which channel to notify when something fires.

## See also

- [Monitoring API reference](../reference/monitoring-api.md) for the bootstrap options.
- [About the watchdog](about-the-watchdog.md) for the supervisor that runs on top of the transport.
- [How to enable the monitoring endpoint for piko tui](../how-to/observability/enable-monitoring.md) for the wiring recipe.
- [How to inspect a running app with piko tui](../how-to/observability/inspect-with-tui.md) for the consumer side.
- [About swappable providers](about-the-hexagonal-architecture.md) for the port-and-adapter split that the transport factories use.
