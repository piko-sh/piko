---
title: Email API
description: Email service, builders, dispatcher, and provider registration.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 120
---

# Email API

Piko's email service sends transactional email through one of ten provider backends. Callers compose emails directly or render them from type-safe templates, and the service can dispatch them in the background with batching, retries and a dead-letter queue. For task recipes, see the [email templates how-to](../how-to/email-templates.md).

## Service

| Function | Returns |
|---|---|
| `email.NewService(defaultProviderName string, opts ...ServiceOption) Service` | Constructs a new service. |
| `email.GetDefaultService() (Service, error)` | Returns the service the bootstrap built. |

## Builders

Four constructors return a builder, either for a given service or for the default one:

```go
func NewEmailBuilder(service Service) (*EmailBuilder, error)
func NewEmailBuilderFromDefault() (*EmailBuilder, error)
func NewTemplatedEmailBuilder[PropsT any](service Service) (*TemplatedEmailBuilder[PropsT], error)
func NewTemplatedEmailBuilderFromDefault[PropsT any]() (*TemplatedEmailBuilder[PropsT], error)
```

The templated builder is generic on a `PropsT` struct that has the same fields as the template's props, so Piko compiles the body from a PK email template with typed inputs.

### Shared builder methods

Both `EmailBuilder` and `TemplatedEmailBuilder[PropsT]` expose a fluent interface that ends with `.Do(ctx)`, through these methods:

| Method | Purpose |
|---|---|
| `.To(addresses ...string)` | Appends recipient addresses. |
| `.Cc(addresses ...string)` | Appends CC addresses. |
| `.Bcc(addresses ...string)` | Appends blind carbon copy (BCC) recipients. |
| `.ReplyTo(addresses ...string)` | Appends addresses that replies go to instead of the sender, for example the visitor who filled in a contact form. Every provider supports it. |
| `.From(address string)` | Sets the sender address. |
| `.Subject(subject string)` | Sets the subject line. |
| `.Attachment(filename, mimeType string, content []byte)` | Attaches a file to the message. |
| `.Provider(name string)` | Overrides the provider for this send only. |
| `.Immediate()` | Skips the dispatcher queue and sends straight away. |
| `.ProviderOption(key string, value any)` | Passes a provider-specific option to the adapter. |
| `.Do(ctx context.Context) error` | Validates the email, then sends or queues it. |
| `.Build() email.SendParams` | Returns a deep copy of the configured parameters. |
| `.Clone()` | Returns an independent copy of the builder. |

### `EmailBuilder` body methods

`EmailBuilder` sets the body directly with these methods:

| Method | Purpose |
|---|---|
| `.BodyHTML(html string)` | Sets the HTML body. |
| `.BodyPlain(plain string)` | Sets the plain-text body. |

### `TemplatedEmailBuilder[PropsT]` template methods

`TemplatedEmailBuilder[PropsT]` renders the body from a template with these methods:

| Method | Purpose |
|---|---|
| `.BodyTemplate(templatePath string)` | Uses the PK email template at the given path, which `.Do` renders. |
| `.Props(props PropsT)` | Provides the typed template props. |
| `.Request(request *http.Request)` | Supplies the HTTP request used to resolve template paths. |
| `.PremailerOptions(opts email.PremailerOptions)` | Overrides the default CSS-inlining settings. Start from `email.DefaultPremailerOptions()`. |
| `.BodyPlain(plain string)` | Provides a custom plain-text body that replaces the template's generated text. |

## Types

| Type | Purpose |
|---|---|
| `Service` | Entry point that manages providers. |
| `ProviderPort` | Interface a provider implements. |
| `EmailBuilder` | Fluent composer for plain or HTML emails. |
| `TemplatedEmailBuilder[PropsT]` | Fluent composer for templated emails. |
| `SendParams` | Complete parameter struct accepted by the service. |
| `Attachment` | File attachment, with filename, MIME type and bytes. |
| `MultiError` | Error type that aggregates failures from bulk sends. |
| `PremailerOptions` | CSS-inlining settings for `.PremailerOptions(...)`. `email.DefaultPremailerOptions()` returns the defaults. |
| `ProviderOption` | Provider setting passed to a provider constructor. Build one with `email.WithRateLimit(callsPerSecond, burst)` or `email.WithUnlimitedRate()`. |

## Background dispatcher

| Type | Purpose |
|---|---|
| `DispatcherConfig` | Batching, retry, dead-letter queue (DLQ) and concurrency settings. |
| `DispatcherStats` | Runtime counters and latency data. |
| `DeadLetterEntry` | An email the dispatcher failed to deliver. |

## Providers

| Sub-package | Backend |
|---|---|
| `email_provider_smtp` | SMTP server, with STARTTLS and TLS support. |
| `email_provider_ses` | AWS Simple Email Service. |
| `email_provider_sendgrid` | SendGrid API. |
| `email_provider_mailgun` | Mailgun API. |
| `email_provider_postmark` | Postmark API. |
| `email_provider_mailchimp_transactional` | Mailchimp Transactional (formerly Mandrill). |
| `email_provider_gmail` | Gmail API. |
| `email_provider_disk` | Writes messages to disk, which suits snapshot tests. |
| `email_provider_stdout` | Logs messages to stdout, which is useful during development. |
| `email_provider_mock` | In-memory test double. |

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithEmailService(service)` | Replaces the bootstrap-built service with a pre-constructed one. |
| `piko.WithEmailProvider(name, provider)` | Registers a provider under a name. |
| `piko.WithDefaultEmailProvider(name)` | Marks a registered provider as default. |
| `piko.WithEmailDispatcher(cfg)` | Enables the background dispatcher. |
| `piko.WithEmailDeadLetterQueue(queue)` | Persists undeliverable emails. |
| `piko.WithPMLBreakpoint(width)` | Sets the screen width at which PML layouts stack, for example `"600px"`. Defaults to `480px`. |

## See also

- [How to write email templates](../how-to/email-templates.md) for composing PK email templates.
- [About email rendering](../explanation/about-email-rendering.md) for why emails reuse the PK substrate.
- [PML components reference](pml-components.md) for the email tag vocabulary.
- [Premailer reference](premailer.md) for the CSS-inlining and validation pipeline.
- [Scenario 026: email contact form](../../examples/scenarios/026_email_contact/) for a runnable example.
