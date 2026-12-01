---
title: Server actions and forms
description: Build a validated contact form, then extend it with a streaming progress action.
nav:
  sidebar:
    section: "tutorials"
    subsection: "learning-path"
    order: 30
---

# Server actions and forms

In this tutorial we build a contact form with server-side validation and a typed response, and then add a streaming action that drives a progress bar from the server.

<p align="center">
  <img src="../diagrams/tutorial-03-preview.svg"
       alt="Preview of the finished contact form: name, email with an inline validation error, and message fields, with a Send button beside a progress bar showing 62 per cent during a streaming action."
       width="500"/>
</p>

Before starting, complete [Adding interactivity](02-adding-interactivity.md), so that you have a project with a layout partial and the dev server running.

## Step 1: Create the action

An action is a Go struct that the browser can call like a function, and each package under `actions/` becomes a group of actions. Create `actions/contact/submit.go`:

```go
package contact

import (
    "piko.sh/piko"
)

type SubmitInput struct {
    Name    string `json:"name"    validate:"required,min=2"`
    Email   string `json:"email"   validate:"required,email"`
    Message string `json:"message" validate:"required,min=10"`
}

type SubmitResponse struct {
    Ticket string `json:"ticket"`
}

type SubmitAction struct {
    piko.ActionMetadata
}

func (a *SubmitAction) Call(input SubmitInput) (SubmitResponse, error) {
    return SubmitResponse{Ticket: "T-12345"}, nil
}
```

The generator writes the code that connects the browser to your new action, so run it now:

```bash
go run ./cmd/generator/main.go all
```

For action discovery rules and the full API, see the [server actions reference](../reference/server-actions.md). For why actions use typed RPC instead of free-form HTTP handlers, see [about the action protocol](../explanation/about-the-action-protocol.md).

## Step 2: Create the form page

The form lives on an ordinary page, and a small TypeScript block on the same page calls the action when the form is submitted. Create `pages/contact.pk`:

```piko
<template>
    <piko:partial is="layout" :server.page_title="'Contact us'">
        <h1>Contact us</h1>

        <form id="contact-form" p-on:submit.prevent="handleSubmit($event, $form)" class="contact-form">
            <label>
                Your name
                <input type="text" name="name" required minlength="2" />
            </label>

            <label>
                Email
                <input type="email" name="email" required />
            </label>

            <label>
                Message
                <textarea name="message" required minlength="10"></textarea>
            </label>

            <button type="submit">Send</button>
        </form>
    </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{Title: "Contact us"}, nil
}
</script>

<script lang="ts">
async function handleSubmit(event: SubmitEvent, form: FormDataHandle): Promise<void> {
    try {
        const data = await action.contact.Submit(form).call();
        console.log("Submitted. Ticket:", data.ticket);
    } catch (err) {
        console.error("Submit failed", err);
    }
}
</script>
```

Open `http://localhost:8080/contact`, submit valid values and check the browser console for `Submitted. Ticket: T-12345`. The browser checks the form constraints before submitting. If a short message reaches the server, the configured validator returns HTTP 422 before `Call` runs.

For the contract between `Call` and the client runtime, see the [server actions reference](../reference/server-actions.md#call-signature).

## Step 3: Add field-level validation and a success toast

The `validate:"required,email"` tag already rejects malformed emails before `Call` runs, so we add a rule of our own on top of it. The new rule blocks disposable mailbox addresses and shows the error against the `email` field. We also queue a success toast that slides in once the submission goes through. Replace the contents of `actions/contact/submit.go` with:

```go
package contact

import (
    "strings"

    "piko.sh/piko"
)

type SubmitInput struct {
    Name    string `json:"name"    validate:"required,min=2"`
    Email   string `json:"email"   validate:"required,email"`
    Message string `json:"message" validate:"required,min=10"`
}

type SubmitResponse struct {
    Ticket string `json:"ticket"`
}

type SubmitAction struct {
    piko.ActionMetadata
}

var disposableEmailDomains = map[string]struct{}{
    "mailinator.com": {},
    "guerrillamail.com": {},
    "tempmail.org": {},
}

func (a *SubmitAction) Call(input SubmitInput) (SubmitResponse, error) {
    domain := strings.ToLower(input.Email[strings.IndexByte(input.Email, '@')+1:])
    if _, blocked := disposableEmailDomains[domain]; blocked {
        return SubmitResponse{}, piko.ValidationField("email", "Please use a non-disposable email address.")
    }

    ticket := generateTicket()

    a.Response().AddHelper("showToast", "Message sent. We will reply shortly.", "success")

    return SubmitResponse{Ticket: ticket}, nil
}

func generateTicket() string {
    return "T-12345"
}
```

The `validate` tags run before `Call`, and `piko.ValidationField` attaches further errors from inside `Call`. Piko renders each error next to the input whose `name` attribute matches the JSON key. See [about the action protocol](../explanation/about-the-action-protocol.md) for the validation pipeline.

Enable `piko.ModuleToasts` in the `baseOptions()` slice in `internal/piko.go` so the browser can display the queued toast.

```go
return []Option{
    piko.WithModuleName("myapp"),
    piko.WithCSSReset(piko.WithCSSResetComplete()),
    piko.WithAutoMemoryLimit(automemlimit.Provider()),
    piko.WithImageProvider("imaging", imaging.NewProvider(imaging.Config{})),
    piko.WithAutoNextPort(true),
    piko.WithValidator(playground.NewValidator()),
    piko.WithFrontendModule(piko.ModuleToasts),
    // ... existing WithWebsiteConfig, etc.
}
```

The `WithValidator(playground.NewValidator())` line is the one that makes the `validate` tags run. Without it, Piko ignores `validate` tags and logs a warning at startup. If your file does not have this line, add it together with the `playground "piko.sh/piko/wdk/validation/validation_provider_playground"` import.

After Air rebuilds, submit `someone@mailinator.com` with a valid name and message. The disposable-mailbox error should appear under the email field. Submit a valid address to see the “Message sent. We will reply shortly.” toast.

For the full list of validation and action-error constructors, see the [errors reference](../reference/errors.md).

## Step 4: Add a streaming action

Some work takes long enough that the user should see progress, so the next action streams updates to the browser while it runs. Create `actions/task/process.go`:

```go
package task

import (
    "fmt"
    "time"

    "piko.sh/piko"
)

type ProcessInput struct {
    JobID string `json:"jobId" validate:"required"`
}

type ProcessResponse struct {
    Total int `json:"total"`
}

type ProcessAction struct {
    piko.ActionMetadata
}

func (a *ProcessAction) Call(input ProcessInput) (ProcessResponse, error) {
    return ProcessResponse{Total: 10}, nil
}

func (a *ProcessAction) StreamProgress(stream *piko.SSEStream) error {
    total := 10

    for i := 1; i <= total; i++ {
        if err := stream.Send("progress", map[string]any{
            "done":  i,
            "total": total,
            "label": fmt.Sprintf("Processing step %d of %d", i, total),
        }); err != nil {
            return err
        }

        select {
        case <-a.Ctx().Done():
            return a.Ctx().Err()
        case <-time.After(400 * time.Millisecond):
        }
    }

    return stream.SendComplete(ProcessResponse{Total: total})
}
```

`Call` is the entry point for normal, non-streaming calls. `StreamProgress` runs instead when the client asks for Server-Sent Events (SSE) with `.withOnProgress(...).call()`, so only one of the two methods runs per request. The action struct embeds `piko.ActionMetadata`, which gives us `a.Ctx()` so the loop can stop when the client cancels.

Run `go run ./cmd/generator/main.go all` again to pick up the new action.

For the full streaming signature, cancellation and reconnection, see [how to stream progress with SSE](../how-to/actions/streaming-with-sse.md).

## Step 5: Consume the stream on the client

A client component calls the streaming action and updates a progress bar each time an event arrives. Create `components/pp-progress.pkc`:

```pkc
<template name="pp-progress">
    <div class="progress">
        <button p-if="state.status == 'idle'" p-on:click="start">
            Start
        </button>

        <div p-if="state.status == 'running' || state.status == 'done'">
            <progress :value="state.done" :max="state.total"></progress>
            <p>{{ state.label }}</p>
        </div>

        <p p-if="state.status == 'done'">Complete! Job: {{ state.jobId }}</p>
        <p p-if="state.status == 'error'" class="error">{{ state.error }}</p>
    </div>
</template>

<script lang="ts">
    const state = {
        status: 'idle' as 'idle' | 'running' | 'done' | 'error',
        done: 0 as number,
        total: 0 as number,
        label: '' as string,
        jobId: '' as string,
        error: '' as string,
    };

    async function start() {
        state.status = 'running';
        state.done = 0;
        state.label = 'Starting...';

        const jobId = crypto.randomUUID();
        try {
            const result = await action.task.Process({ jobId })
                .withOnProgress((data: unknown, eventType: string) => {
                    const event = data as { done: number; total: number; label: string };
                    state.done = event.done;
                    state.total = event.total;
                    state.label = event.label;
                })
                .call();

            state.status = 'done';
            state.jobId = jobId;
            state.total = result.total;
            state.done = result.total;
        } catch (err) {
            state.status = 'error';
            state.error = (err as Error).message;
        }
    }
</script>

<style>
    progress { width: 100%; height: 1rem; }
    .error { color: #b91c1c; }
</style>
```

## Step 6: Drop the component on a page

As before, the component needs a page to mount it. Create `pages/progress.pk`:

```piko
<template>
    <piko:partial is="layout" :server.page_title="'Progress demo'">
        <h1>Progress demo</h1>
        <p>Click Start to begin a long-running task.</p>
        <pp-progress></pp-progress>
    </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    layout "myapp/partials/layout.pk"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
    return piko.NoResponse{}, piko.Metadata{Title: "Progress demo"}, nil
}
</script>
```

Visit `http://localhost:8080/progress` and click Start. The progress bar advances in ten steps, one for each `time.After` tick in the action, and the label underneath updates with every step. When the run finishes, "Complete! Job: &lt;uuid&gt;" appears below the progress bar.

For the `withOnProgress(...).call()` builder, see [how to stream progress with SSE](../how-to/actions/streaming-with-sse.md).

## Where to next

When you are ready, continue with one of these:

- Next tutorial: [Shipping a real site](04-shipping-a-real-site.md) assembles the pieces into a deployable project.
- Reference: [Server actions reference](../reference/server-actions.md), and the [errors reference](../reference/errors.md) for the full set of validation and error constructors.
- Explanation: [About the action protocol](../explanation/about-the-action-protocol.md) covers why actions use typed RPC instead of free-form HTTP handlers.
- How-to: [Forms](../how-to/actions/forms.md), [streaming with SSE](../how-to/actions/streaming-with-sse.md) and [rate limiting](../how-to/actions/rate-limiting.md).
- Runnable source: [`examples/scenarios/002_contact_form/`](../../examples/scenarios/002_contact_form/) and [`examples/scenarios/010_progress_tracker/`](../../examples/scenarios/010_progress_tracker/).
