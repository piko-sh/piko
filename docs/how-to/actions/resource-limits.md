---
title: How to set resource limits on an action
description: Cap request body size, execution timeout, concurrent calls, slow-action threshold and SSE connection duration on a server action.
nav:
  sidebar:
    section: "how-to"
    subsection: "actions"
    order: 750
---

# How to set resource limits on an action

Implement `ResourceLimitable` on an action when you want to bound its request body size, execution time, number of concurrent calls or SSE connection lifetime.

## Limit upload size and timeout

To cap a file upload at 50 MB and abort after two minutes:

```go
func (a FileAction) ResourceLimits() *piko.ResourceLimits {
    return &piko.ResourceLimits{
        MaxRequestBodySize: 50 * 1024 * 1024,
        Timeout:            2 * time.Minute,
    }
}
```

The body cap rejects oversize requests before the handler runs. When the timeout passes, Piko cancels the action's context, so database calls and HTTP requests that use `a.Ctx()` stop too.

## Limit how many calls run at once

To stop an expensive action, such as a report export, from running more than four times in parallel, set `MaxConcurrent`:

```go
func (a ExportAction) ResourceLimits() *piko.ResourceLimits {
    return &piko.ResourceLimits{
        MaxConcurrent: 4,
    }
}
```

Piko does not queue the extra calls. When four calls are already running, a fifth gets a `503 Service Unavailable` response with a `Retry-After: 1` header, so the client can try again a moment later. A value of `0` means no limit.

## Log slow actions without aborting them

To log a slow-action entry when a request takes longer than a threshold, while still letting it finish, set `SlowThreshold`:

```go
func (a FileAction) ResourceLimits() *piko.ResourceLimits {
    return &piko.ResourceLimits{
        Timeout:       2 * time.Minute,
        SlowThreshold: 30 * time.Second,
    }
}
```

## Cap an SSE stream's lifetime

To force a clean reconnect every thirty minutes, set `MaxSSEDuration`:

```go
func (a NotificationStream) ResourceLimits() *piko.ResourceLimits {
    return &piko.ResourceLimits{
        MaxSSEDuration: 30 * time.Minute,
    }
}
```

Piko does not send periodic heartbeats by itself, so call `stream.SendHeartbeat()` from inside `StreamProgress` if proxies in front of your server close idle connections. See [How to stream action responses with SSE](streaming-with-sse.md) for the full streaming pattern.

## See also

- [Server actions reference](../../reference/server-actions.md) for the full action API.
- [About the action protocol](../../explanation/about-the-action-protocol.md) for the dispatch pipeline that enforces these limits.
- [How to cache action responses](caching.md), [How to rate-limit an action](rate-limiting.md), and [How to override an action's HTTP method](method-override.md) for the interfaces that compose with `ResourceLimitable`.
- [How to stream action responses with SSE](streaming-with-sse.md) for streaming responses.
