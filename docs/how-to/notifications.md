---
title: How to send out-of-band notifications
description: Use the notification service to deliver alerts, transactional pings, and system messages through pluggable destination providers.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 140
---

# How to send out-of-band notifications

The notification service delivers system messages such as alerts, pings, deploy hooks and customer-state updates to one or more destinations. Your code builds a notification with a fluent builder, and the service passes it to the providers you registered, where a provider is a small adapter that delivers to one destination.

Piko does not ship adapters for Slack, PagerDuty, Discord, Microsoft Teams, Google Chat, ntfy or generic webhooks, so you write a small provider for each destination you need. When you register none, Piko uses a `stdout` provider that prints notifications, which is useful during development. Register your providers under the names in the constants `notification.ProviderSlack`, `ProviderDiscord`, `ProviderTeams`, `ProviderPagerDuty`, `ProviderGoogleChat`, `ProviderNtfy`, `ProviderWebhook` and `ProviderStdout`, so that routing rules and dashboards that match on names keep working. The [notification API reference](../reference/notification-api.md) lists every type in the `wdk/notification` package.

## Implement a provider

A provider is any type that implements `notification.ProviderPort`, which has the following methods:

```go
type ProviderPort interface {
    Send(ctx context.Context, params *notification.SendParams) error
    SendBulk(ctx context.Context, notifications []*notification.SendParams) error
    SupportsBulkSending() bool
    GetCapabilities() notification.ProviderCapabilities
    Close(ctx context.Context) error
}
```

The provider's name is not part of the interface, because you give it when you register the provider with `WithNotificationProvider(name, provider)`.

The following provider posts each notification to a Slack incoming webhook:

```go
package slacknotify

import (
    "bytes"
    "context"
    "encoding/json"
    "fmt"
    "net/http"

    "piko.sh/piko/wdk/notification"
)

type Provider struct {
    webhookURL string
    httpClient *http.Client
}

func New(webhookURL string) *Provider {
    return &Provider{webhookURL: webhookURL, httpClient: http.DefaultClient}
}

func (p *Provider) Send(ctx context.Context, params *notification.SendParams) error {
    body, err := json.Marshal(map[string]string{
        "text": fmt.Sprintf("*%s*\n%s", params.Content.Title, params.Content.Message),
    })
    if err != nil {
        return err
    }
    req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.webhookURL, bytes.NewReader(body))
    if err != nil {
        return err
    }
    req.Header.Set("Content-Type", "application/json")
    resp, err := p.httpClient.Do(req)
    if err != nil {
        return err
    }
    defer resp.Body.Close()
    if resp.StatusCode >= 300 {
        return fmt.Errorf("slack: status %d", resp.StatusCode)
    }
    return nil
}

func (p *Provider) SendBulk(ctx context.Context, notifications []*notification.SendParams) error {
    for _, params := range notifications {
        if err := p.Send(ctx, params); err != nil {
            return err
        }
    }
    return nil
}

func (p *Provider) SupportsBulkSending() bool { return false }

func (p *Provider) GetCapabilities() notification.ProviderCapabilities {
    return notification.ProviderCapabilities{}
}

func (p *Provider) Close(_ context.Context) error { return nil }
```

## Register at bootstrap

Register each provider under a name when you create the server:

```go
ssr := piko.New(
    piko.WithNotificationProvider("slack", slacknotify.New(os.Getenv("SLACK_WEBHOOK_URL"))),
    piko.WithNotificationProvider("pagerduty", pdnotify.New(os.Getenv("PD_TOKEN"))),
    piko.WithDefaultNotificationProvider("slack"),
)
```

`WithNotificationProvider(name, provider)` adds a provider to the service, and the default provider handles every notification that does not pick one itself. Without `WithDefaultNotificationProvider(name)`, the first provider you register becomes the default. Name the default explicitly when you register more than one, as the example does, so it does not depend on option order. In a project created with the Piko wizard, add these options to `baseOptions` in `internal/piko.go`.

## Build and send

To send a notification, get the default service, build the notification with the fluent builder, and finish with `Do(ctx)`:

```go
import "piko.sh/piko/wdk/notification"

func raiseDeployAlert(ctx context.Context, version string) error {
    svc, err := notification.GetDefaultService()
    if err != nil {
        return err
    }
    return svc.NewNotification().
        Title("Deploy in progress").
        Message(fmt.Sprintf("Rolling out version %s", version)).
        Field("version", version).
        Field("environment", "production").
        Priority(notification.PriorityHigh).
        Provider("slack").
        Do(ctx)
}
```

Chain any other builder methods you need, such as `Fields`, `Image` or `TraceID`, before `Do(ctx)`. The [notification API reference](../reference/notification-api.md#builder) lists every method.

`Do(ctx)` queues the notification and returns, as [Reliability](#reliability) describes. Add `Immediate()` before `Do(ctx)` to send synchronously instead, bypassing the queue and its retries.

## Send to multiple providers at once

To send one notification to several providers, list them with `ToProviders`:

```go
svc, err := notification.GetDefaultService()
if err != nil {
    return err
}
return svc.NewNotification().
    Title("Database failover").
    Message("Primary database is down, standby promoted").
    Priority(notification.PriorityCritical).
    ToProviders("slack", "pagerduty").
    Do(ctx)
```

## Bulk-send

For batches of messages, such as digests or a flush of queued alerts, call `SendBulk` on the service directly:

```go
service, err := notification.GetDefaultService()
if err != nil {
    return err
}
err = service.SendBulk(ctx, []*notification.SendParams{
    {Content: notification.NotificationContent{Title: "Item 1", Message: "..."}},
    {Content: notification.NotificationContent{Title: "Item 2", Message: "..."}},
})
```

`SendBulk` uses the default provider and `SendBulkWithProvider(ctx, "slack", ...)` targets one named provider. Both send straight away without the queue, so providers can use their native batch APIs. `SendToProviders(ctx, params, []string{"slack", "pagerduty"})` sends one notification to several providers and, like `Do`, goes through the queue.

## Reliability

`Do(ctx)` and `SendToProviders` hand the notification to a queue rather than sending it themselves. `Do(ctx)` first checks that every target provider is registered and then returns as soon as the notification is queued. The queue sends notifications in batches every second by default, retries a failing provider with exponential backoff and moves a notification that keeps failing to the dead-letter store. Because of this, a delivery error does not come back from `Do(ctx)`. When the caller needs the provider's error, call `Immediate()` before `Do(ctx)` to send straight away, accepting that the notification then gets no retries. For critical alerts, send to several providers with `ToProviders(...)`, so that one failing provider does not lose the message.

## See also

- [Notification API reference](../reference/notification-api.md) for every type and method.
- [How to run background tasks](background-tasks.md) for sending notifications from a background worker.
- [How to configure the watchdog](observability/configure-watchdog.md) for wiring the watchdog to a notification provider.
