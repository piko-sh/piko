---
title: How to stream action responses with SSE
description: Write a server action that streams progress updates to the client using server-sent events.
nav:
  sidebar:
    section: "how-to"
    subsection: "actions"
    order: 20
---

# How to stream action responses with SSE

Long-running actions can stream progress to the client with Server-Sent Events (SSE), so the browser does not have to wait for one large response.

<p align="center">
  <img src="../../diagrams/sse-stream-sequence.svg"
       alt="A sequence diagram with Browser on the left and Server on the right, time flowing top to bottom. Browser invokes the action call which becomes a POST request with Accept text event-stream. The server's dispatcher picks StreamProgress because the Accept header matched. Activation bars on each lifeline mark when each side is active. The server emits progress events at percent 10, 40, 70 inside a Send loop, and the browser runs onProgress for each event to update state. The server then emits a final complete event carrying the typed response, the browser runs onComplete, and the stream closes. A footer notes that without the Accept header the dispatcher calls Call instead and returns a single JSON body."
       width="800"/>
</p>

## Implement `SSECapable`

A streaming action implements the `piko.SSECapable` interface in addition to its normal `Call` method:

```go
package task

import (
    "fmt"
    "time"

    "piko.sh/piko"
)

type ProcessInput struct {
    JobID string `json:"jobID" validate:"required"`
}

type ProcessResponse struct {
    JobID string `json:"job_id"`
}

type ProcessAction struct {
    piko.ActionMetadata
}

func (a *ProcessAction) Call(input ProcessInput) (ProcessResponse, error) {
    return ProcessResponse{JobID: input.JobID}, nil
}

func (a *ProcessAction) StreamProgress(stream *piko.SSEStream) error {
    for i := 0; i <= 100; i += 10 {
        event := map[string]any{
            "done":  i,
            "total": 100,
            "label": fmt.Sprintf("Processing step %d", i),
        }
        if err := stream.Send("progress", event); err != nil {
            return err
        }
        time.Sleep(500 * time.Millisecond)
    }

    return stream.SendComplete(ProcessResponse{JobID: "done"})
}
```

Piko runs `StreamProgress` when the client sends `Accept: text/event-stream`, and otherwise runs `Call` as a normal action.

## Consume the stream from the browser

Call the action with `.withOnProgress(callback).call()`, and the callback receives each streamed event:

```html
<template>
  <button p-on:click="handleClick">Start</button>
  <progress :value="state.Progress" max="100"></progress>
</template>

<script lang="ts">
async function handleClick(): Promise<void> {
    const result = await action.task.Process({ jobID: "abc-123" })
        .withOnProgress((data: unknown, eventType: string) => {
            const event = data as { done: number; total: number; label: string };
            state.Progress = (event.done / event.total) * 100;
        })
        .call();

    // `result` is the typed response returned from Call() (or SendComplete in StreamProgress).
    console.log("Finished", result.job_id);
}
</script>
```

Pick a payload shape and use it on both sides. The example above uses `{ done, total, label }` on both sides, because the server emits those fields and the client casts to the same type.

The callback receives two arguments. `data` is the payload of one event, and `eventType` is the event name passed to `stream.Send`. The final value from `.call()` is the typed response the action returned, usually through `stream.SendComplete`.

## Reach a stream with `EventSource`

The action client and the browser's own `EventSource` API reach a stream in different ways. `.withOnProgress(...).call()` sends a POST with `Accept: text/event-stream`, so it carries the CSRF token pair like any other action call and needs nothing extra.

The browser `EventSource` API is different, because it can only issue GET requests and cannot set headers, so it can never carry that token pair. An action therefore gets a GET route only if it asks for one, by implementing `piko.SSEGetAliasable`:

```go
func (a *NotifyAction) SSEGetAlias() {}
```

The same applies to `piko.sse.subscribe()`, which is built on `EventSource`, so without the declaration the connection fails.

## Resume after a dropped connection

When a connection drops, the action client reconnects and sends the ID of the last event it received in the `Last-Event-ID` header. To let the stream carry on from that point, read the last ID the client received, skip the steps it already has, and send an ID with each new event:

```go
func (a *ProcessAction) StreamProgress(stream *piko.SSEStream) error {
    start := 0
    if id, err := strconv.Atoi(stream.LastEventID()); err == nil && id > 0 && id <= len(steps) {
        start = id
    }

    for i := start; i < len(steps); i++ {
        event := map[string]any{
            "step": steps[i].Name,
            "done": i + 1,
        }
        if err := stream.SendWithID(strconv.Itoa(i+1), "progress", event); err != nil {
            return err
        }
    }
    return stream.SendComplete(nil)
}
```

`SendWithID(id, event, data)` takes the event ID first, then the event name, then the payload. `stream.LastEventID()` returns an empty string on the first connection, so the loop starts at the first step. Outside the stream callback, you can read the same header with `a.Request().Headers.Get("Last-Event-ID")`.

## Close on client disconnect

`a.Ctx().Done()` fires when the client closes the stream, so check it between iterations and stop work nobody will receive:

```go
for i := 0; i < len(steps); i++ {
    select {
    case <-a.Ctx().Done():
        return a.Ctx().Err()
    default:
    }
    // ... process step i
}
```

## Report errors mid-stream

Piko does not send an event by itself when `StreamProgress` returns an error. It logs the failure, records it on the trace span and closes the stream. To tell the client what went wrong, call `stream.SendError` yourself before returning:

```go
if err := runStep(step); err != nil {
    if sendErr := stream.SendError(err); sendErr != nil {
        return fmt.Errorf("sending error event: %w", sendErr)
    }
    return fmt.Errorf("step %d: %w", i, err)
}
```

`SendError` emits an `error` event whose payload holds the message. On the client, that event rejects the promise `.call()` returns with an `ActionError` carrying the message, so wrap `await ... .call()` in `try`/`catch`. Without `SendError`, the stream ends with no `complete` event and no message, so the client cannot tell the user what went wrong.

## See also

- [Server actions reference](../../reference/server-actions.md) for the full API including `SSECapable` and `SSEStream`.
- [About the action protocol](../../explanation/about-the-action-protocol.md) for how the client receives streamed responses.
- [How to handle form submissions with actions](forms.md) for non-streaming actions.
- [Scenario 010: progress tracker](../../../examples/scenarios/010_progress_tracker/) for a runnable walkthrough.
- [Scenario 008: event-bus chat](../../../examples/scenarios/008_event_bus_chat/) for a chat-style stream over the event bus.
