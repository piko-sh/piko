---
title: How to publish and subscribe to server-side events
description: Use Piko's Watermill-based router to broadcast and handle events within a single process or across a bus.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 60
---

# How to publish and subscribe to server-side events

This guide shows how to publish messages to Piko's server-side event bus and how to register a handler that consumes them. For events between client components in the browser, see [How to use the event bus for cross-component messaging](client-components/event-bus.md) instead. The event bus is built on the [Watermill](https://watermill.io) library, and the [events API reference](../reference/events-api.md) describes Piko's part of the API.

## Publish an event

To publish an event, get the shared publisher, encode the payload and publish a Watermill message to a topic:

```go
package main

import (
    "context"
    "encoding/json"

    "github.com/ThreeDotsLabs/watermill"
    "github.com/ThreeDotsLabs/watermill/message"
    "piko.sh/piko/wdk/events"
)

func publishCustomerCreated(ctx context.Context, customerID string) error {
    publisher, err := events.GetPublisher()
    if err != nil {
        return err
    }

    payload, err := json.Marshal(map[string]string{"id": customerID})
    if err != nil {
        return err
    }

    msg := message.NewMessage(watermill.NewUUID(), payload)
    return publisher.Publish("customer.created", msg)
}
```

`GetPublisher` returns the shared publisher that Piko configures at bootstrap. The first argument to `message.NewMessage` is a unique message ID, which backends use for deduplication and tracing, so generate a fresh one for every message. Topic names are free-form, so choose a convention such as `<bounded-context>.<event>` and use it everywhere.

## Handle events on startup

To consume events, register a handler on Piko's router during bootstrap:

```go
package main

import (
    "encoding/json"

    "github.com/ThreeDotsLabs/watermill/message"
    "piko.sh/piko"
    "piko.sh/piko/wdk/events"
)

func main() {
    ssr := piko.New()

    router, err := events.GetRouter()
    if err != nil {
        panic(err)
    }

    subscriber, err := events.GetSubscriber()
    if err != nil {
        panic(err)
    }

    router.AddConsumerHandler(
        "send-welcome-email",
        "customer.created",
        subscriber,
        func(msg *message.Message) error {
            var payload struct {
                ID string `json:"id"`
            }
            if err := json.Unmarshal(msg.Payload, &payload); err != nil {
                return err
            }
            return sendWelcomeEmail(msg.Context(), payload.ID)
        },
    )

    if err := ssr.Run(piko.RunModeProd); err != nil {
        panic(err)
    }
}
```

Use `AddConsumerHandler` when the handler only consumes messages. When the handler produces messages for another topic, use `AddHandler` instead, because the router then publishes those messages and acknowledges the input only after they are sent. The handler passes `msg.Context()` on, so cancellation and tracing from the router reach the work it does.

## Configure a non-default backend

By default, events travel through an in-process Go channel, so they never leave the server instance. To share events between instances, register the NATS provider at bootstrap:

```go
import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/events/events_provider_nats"
)

natsProvider, err := events_provider_nats.NewNATSProvider(events_provider_nats.Config{
    URL: "nats://localhost:4222",
})
if err != nil {
    panic(err)
}

ssr := piko.New(
    piko.WithEventsProvider(natsProvider),
)
```

Piko ships two providers under `wdk/events`, which are the in-process `events_provider_gochannel`, used by default, and `events_provider_nats` for messaging between instances.

## See also

The following pages cover events and related patterns:

- [Events API reference](../reference/events-api.md) for the functions and provider types.
- [How to run background tasks](background-tasks.md) for startup, periodic and post-request work.
- [Watermill documentation](https://watermill.io) for handler middleware and routing options.
