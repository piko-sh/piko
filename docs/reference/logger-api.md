---
title: Logger API
description: Structured, context-aware logger based on slog, with OpenTelemetry and integration support.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 190
---

# Logger API

Use `wdk/logger` to write structured records to a console, JSON stream or rotating file. Use `logger.From` to select the request logger when one is available.

## Accessors

```go
func GetLogger(name string) *Logger
func From(ctx context.Context, fallback *Logger) (context.Context, *Logger)
func WithLogger(ctx context.Context, l *Logger) context.Context
func MustFrom(ctx context.Context) *Logger
func HasLogger(ctx context.Context) bool
```

The `name` parameter groups loggers for filtering and level overrides. By convention the name is a dotted path, such as `GetLogger("myapp.actions.customer")`.

`From` returns the context and its logger. When the context has no logger, `From` uses the fallback, and a nil fallback selects the default logger. The returned context carries the logger, so it is the one to pass to downstream calls.

## Logging methods

Every logging method takes the request or span context as its first argument, so that handlers can include the trace and span IDs in each entry:

```go
func (l *Logger) Trace(ctx context.Context, message string, arguments ...Attr)
func (l *Logger) Debug(ctx context.Context, message string, arguments ...Attr)
func (l *Logger) Info(ctx context.Context, message string, arguments ...Attr)
func (l *Logger) Notice(ctx context.Context, message string, arguments ...Attr)
func (l *Logger) Warn(ctx context.Context, message string, arguments ...Attr)
func (l *Logger) Error(ctx context.Context, message string, arguments ...Attr)
func (l *Logger) Enabled(ctx context.Context, level slog.Level) bool
func (l *Logger) ReportError(ctx context.Context, span trace.Span, err error, message string, attrs ...Attr)
func (l *Logger) With(attrs ...Attr) *Logger
func (l *Logger) Span(ctx context.Context, spanName string, attrs ...Attr) (context.Context, trace.Span, *Logger)
func (l *Logger) RunInSpan(ctx context.Context, spanName string, operation func(context.Context) error, attrs ...Attr) error
```

`Span` returns the span context, the span and its logger, and the caller ends the span with `End` when the work finishes. `RunInSpan` ends the span itself and passes only the span context to the callback, so code inside the callback retrieves the logger with `logger.From(ctx, log)`.

## Log levels

The following table lists the exported log levels, from the most verbose to the most severe.

| Constant | Meaning |
|---|---|
| `LevelTrace` | The most verbose level, for step-by-step tracing. |
| `LevelDebug` | Detailed debugging. |
| `LevelInfo` | General operational messages. This is the default level. |
| `LevelNotice` | Important events. |
| `LevelWarn` | Recoverable issues. |
| `LevelError` | Errors that need attention. |

## Attribute constructors

The package provides typed attribute constructors, which avoid building `slog.Attr` values by hand:

```go
String(key, value string) Attr
Strings(key string, value []string) Attr
Int(key string, value int) Attr
Int64(key string, value int64) Attr
Uint64(key string, value uint64) Attr
Float64(key string, value float64) Attr
Bool(key string, value bool) Attr
Time(key string, value time.Time) Attr
Duration(key string, value time.Duration) Attr
Error(err error) Attr
Field(key string, value any) Attr
```

`Error` is a single-argument helper that always emits the attribute under the key `"error"`. An error under a different key needs `Field("custom_key", err.Error())` or a hand-built `slog.Attr`.

## Standard field keys

The package defines constants for the field keys that Piko uses:

| Constant | Key | Meaning |
|---|---|---|
| `FieldStrContext` | `"ctx"` | Contextual attributes. |
| `FieldStrMethod` | `"method"` | Method name. |
| `FieldStrComponent` | `"component"` | Component name. |
| `FieldStrAdapter` | `"adapter"` | Adapter name. |
| `FieldStrService` | `"service"` | Service name. |
| `FieldStrError` | `"error"` | Error message. |
| `FieldStrPath` | `"path"` | Path. |
| `FieldStrFile` | `"file"` | File name. |
| `FieldStrDir` | `"dir"` | Directory path. |

## Integrations

Each shipped integration attaches to the existing logger pipeline, and you enable it through its own constructor:

| Sub-package | Purpose |
|---|---|
| `logger_integration_sentry` | Sentry error reporting. |
| `logger_integration_otel_grpc` | OpenTelemetry export over gRPC. |
| `logger_integration_otel_http` | OpenTelemetry export over HTTP. |

## Bootstrap

`piko.New(...)` initialises the logger automatically. To change where logs go, call `AddPrettyOutput`, `AddJSONOutput` or `AddFileOutput` before `piko.New`, because there is no bootstrap option for outputs. The functions have the following signatures:

```go
func AddPrettyOutput(opts ...OutputOption)
func AddJSONOutput(opts ...OutputOption)
func AddFileOutput(ctx context.Context, name, path string, opts ...OutputOption)
```

`AddPrettyOutput` and `AddJSONOutput` write to stdout. `AddFileOutput` takes a context, which controls the background goroutine that rotates the file, a name that identifies the output in logs, and a target path.

Each helper takes one or more `OutputOption` values:

| Option | Effect |
|---|---|
| `WithLevel(level slog.Level)` | Overrides the level for this output. Without it, the output uses the `LOG_LEVEL` environment variable, or `INFO` when that is unset. |
| `WithJSON()` | Emits JSON instead of the pretty or text format. |
| `WithNoColour()` | Strips ANSI colour codes. File outputs set it automatically. |

The following example adds a debug-level console output and a JSON file that records only errors:

```go
logger.AddPrettyOutput(logger.WithLevel(slog.LevelDebug))
logger.AddFileOutput(ctx, "errors", "/var/log/app.errors.log",
    logger.WithLevel(slog.LevelError),
    logger.WithJSON(),
)
```

`logger.AddHandler` adds any `slog.Handler` as an output, and `logger.AddWrapper` wraps the existing handlers.

## See also

- [How to profile a Piko application](../how-to/profiling.md) for runtime logging and tracing patterns.
- [`doc.go`](https://github.com/piko-sh/piko/blob/master/wdk/logger/doc.go) for the design rationale.
