---
title: How to write browser tests
description: Set up the harness, drive the page through the fluent API, use device emulation, and lock in regressions with goldens and spec files.
nav:
  sidebar:
    section: "how-to"
    subsection: "testing"
    order: 150
---

# How to write browser tests

This guide walks through end-to-end browser tests with `wdk/browser`. Tests drive a real Chrome browser, through the chromedp library, against a built Piko binary, so they exercise the full request path through the server, actions and client components.

## Set up the harness in TestMain

The harness compiles the project once and shares the browser across every test in the package, so you set it up in `TestMain`:

```go
package browsertests

import (
    "os"
    "testing"
    "time"

    "piko.sh/piko/wdk/browser"
)

func TestMain(m *testing.M) {
    harness := browser.NewHarness(
        browser.WithProjectDir("../.."),
        browser.WithOutputDir("./testdata/output"),
        browser.WithBuildTimeout(2 * time.Minute),
    )
    if err := harness.Setup(); err != nil {
        harness.Cleanup()
        os.Exit(1)
    }
    code := m.Run()
    harness.Cleanup()
    os.Exit(code)
}
```

`Setup` builds the binary, starts the server on a free port and boots headless Chrome, and `Cleanup` shuts everything down again.

## Write a first test

Create a test that opens the login page, signs in and checks the greeting:

```go
func TestLoginFlow(t *testing.T) {
    page := browser.New(t)

    page.Navigate("/login")
    page.Fill("[name=email]", "alice@example.com")
    page.Fill("[name=password]", "hunter2")
    page.Click("button[type=submit]")
    page.WaitForText("h1", "Welcome, Alice")

    page.Assert("h1").HasText("Welcome, Alice")
    page.AssertNoConsoleErrors()
}
```

`browser.New(t)` returns a page bound to the test. Failures call `t.Fatalf`, so the first failed assertion stops the test.

## Wait for the page to settle

Piko pages usually load quickly, but interactive flows with client components sometimes need explicit synchronisation:

```go
page.WaitForVisible(".product-card")          // element becomes visible
page.WaitForText("h1", "Products")            // text content matches
page.WaitForNetworkIdle(500 * time.Millisecond) // 500 ms with no in-flight requests
page.WaitStable()                              // page reaches a stable state
```

`Wait` takes a duration and sleeps for that long, while `WaitFor` polls until a selector appears. `WaitForNetworkIdle(idleDuration, opts...)` needs the length of the idle window. `WaitForVisible`, `WaitForNotVisible`, `WaitForEnabled`, `WaitForDisabled`, `WaitForNotPresent` and `WaitForNetworkIdle` also accept `WaitOption` values such as `browser.WithTimeout`, so pass one when a page loads slowly:

```go
page.Wait(2 * time.Second)                     // sleep for 2 seconds
page.WaitFor(".slow-load")                     // poll until the selector appears
page.WaitForVisible(".slow-load", browser.WithTimeout(30 * time.Second))
```

## Test a form submission

To test a form, fill each field, submit the form and wait for the confirmation toast:

```go
func TestContactForm(t *testing.T) {
    page := browser.New(t)

    page.Navigate("/contact")
    page.Fill("[name=name]", "Alice Smith")
    page.Fill("[name=email]", "alice@example.com")
    page.Fill("textarea[name=message]", "Hello from a test")
    page.Click("button[type=submit]")

    page.WaitForText(".toast", "Message sent")
    page.Assert(".toast").HasClass("success")
}
```

## Emulate a device

To check a mobile or tablet layout, use one of the viewport and user-agent presets that ship for common devices:

```go
func TestMobileLayout(t *testing.T) {
    page := browser.New(t)
    page.EmulateIPhone14()

    page.Navigate("/")
    page.Assert(".mobile-menu").IsVisible()
    page.Assert(".desktop-nav").IsHidden()
}
```

Other presets include `EmulateIPhone13`, `EmulateIPhone14Pro`, `EmulateIPad`, `EmulateIPadPro`, `EmulateGalaxyS9`, `EmulateDesktop4K` and `EmulateDesktopHD`, and `ResetEmulation()` restores the default viewport.

## Replace backend calls in tests

`InterceptRequest(urlPattern, response)` answers matching `fetch` calls with a canned `browser.MockResponse` instead of the real backend. The mock belongs to the page that is currently loaded, so register it after `Navigate` and before the action that fetches:

```go
func TestCheckoutUsesMockedPrices(t *testing.T) {
    page := browser.New(t)
    page.Navigate("/checkout")
    page.InterceptRequest("/api/prices", browser.MockResponse{
        StatusCode: 200,
        Headers:    map[string]string{"Content-Type": "application/json"},
        Body:       `{"total": 42}`,
    })

    page.Click("#refresh-prices")
    page.Assert("#total").HasText("42")
}
```

`CheckRequestMade` and `WaitForRequest` take a `browser.RequestMatcher` (for example `browser.RequestMatcher{URLContains: "/api/orders", Method: "POST"}`) to find requests the page sent.

`RemoveRequestIntercept(urlPattern)` and `ClearRequestIntercepts()` tear intercepts down again.

## Drive Piko-specific behaviour

For pages that use the event bus or partial refresh, the page exposes helpers that reach into Piko's client runtime:

```go
page.PikoSetupEventLog()
page.Click(".chat-input [type=submit]")
page.PikoBusWaitForEvent("chat:message-sent", browser.WithTimeout(5*time.Second))

messages := page.PikoGetEventLog()
if len(messages) != 1 {
    t.Fatalf("expected one bus event, got %d", len(messages))
}
```

`PikoBusWaitForEvent(eventName, opts...)` returns the captured event detail as `map[string]any`. Use `browser.WithTimeout` to extend the default five-second wait.

To test a partial refresh, trigger the reload and then wait for it to finish:

```go
page.TriggerPartialReload("product-list", map[string]any{"category": "books"})
page.PikoWaitForPartialReload("product-list", browser.WithTimeout(5*time.Second))
```

`TriggerPartialReload(name, data)` takes the partial name and a payload map, and `PikoWaitForPartialReload(name, opts...)` accepts `WaitOption` values for the timeout.

## Lock regressions with goldens

`MatchGolden(selector, name)` captures the normalised HTML of the selected element and compares it against a stored snapshot on later runs. It is a markup-level check, not a pixel screenshot:

```go
func TestDashboardLook(t *testing.T) {
    page := browser.New(t)
    page.Navigate("/dashboard")
    page.WaitForNetworkIdle(500 * time.Millisecond)
    page.MatchGolden("body", "dashboard")
}
```

Golden files live under `testdata/golden/<name>.html`, relative to the test working directory. To create or update them, set the `PIKO_UPDATE_GOLDEN` environment variable or pass the `-update-goldens` test flag:

```bash
PIKO_UPDATE_GOLDEN=1 go test ./...
go test ./... -args -update-goldens
```

Specs compare goldens through `captureDOM` steps (see below). `RunSpec` also accepts the `WithUpdateGoldens` option, which rewrites the spec's golden files whatever the flag or environment say:

```go
browser.RunSpec(t, "testdata/dashboard.spec.json",
    browser.WithUpdateGoldens(true))
```

## Write a declarative spec

For flows with no test-specific Go logic, a JSON spec file is faster to write and review. A spec names the page to open in `requestURL` and lists the steps to run in `browserSteps`, so create `testdata/login.spec.json`:

```json
{
  "description": "Login succeeds",
  "requestURL": "/login",
  "browserSteps": [
    { "action": "fill", "selector": "[name=email]", "value": "alice@example.com" },
    { "action": "fill", "selector": "[name=password]", "value": "hunter2" },
    { "action": "click", "selector": "button[type=submit]" },
    { "action": "waitForText", "selector": "h1", "expected": "Welcome" },
    { "action": "checkText", "selector": "h1", "expected": "Welcome" },
    { "action": "captureDOM", "selector": "main", "goldenFile": "login-success" }
  ]
}
```

Then run the spec from an ordinary Go test:

```go
func TestLoginSpec(t *testing.T) {
    browser.RunSpec(t, "testdata/login.spec.json")
}
```

The spec actions mirror the `Page` API, and the [browser testing harness reference](../reference/browser-testing.md) lists all of them. When an interaction or wait step fails, the spec stops there. A failed `check*` assertion, however, only records the failure and lets the remaining steps run, so one run reports every broken assertion. The `captureDOM` step at the end compares the `main` element with `testdata/golden/login-success.html`, and you create or update that file in the same way as the golden files above.

## Debug a failing test interactively

When a test fails and you cannot see why, pass `-interactive`, and the harness pauses at each step in a terminal UI:

```bash
go test -run TestLoginFlow -interactive
```

`-headed` opens a visible browser window without the step-through UI, which suits debugging CSS. If the terminal UI does not work in your terminal, add `-interactive-simple` alongside `-interactive` for a basic text step-through instead.

Inside a test, `page.Pause()` opens the interactive UI at that point.

## Capture screenshots and PDFs

To keep a visual record of a page, save an element, the viewport or the whole page as a PDF:

```go
page.SaveScreenshot(".login-card", "login-card.png")
page.SaveScreenshotViewport("login-viewport.png")
page.SavePDF("login.pdf")
```

`SaveScreenshot(selector, path)` captures a single element, and `SaveScreenshotViewport(path)` captures the full viewport. Piko writes every output under the directory you passed to the harness's `WithOutputDir`.

## Troubleshoot

Most failures that are not in the code under test come from one of the following causes:

- If the build fails, read the harness output, because the harness runs `go build` on the project. You can also set `WithSkipBuild(true)` to reuse an existing binary.
- If the port is already in use, pass `WithPort(0)` so the harness picks a free port, and use an explicit port only when the test depends on a specific URL.
- If waits are flaky, use `WaitForVisible`, `WaitForText` and `WaitStable` rather than `time.Sleep`, because waits poll up to their timeout and return as soon as the condition holds.
- If Chrome is missing, install Chrome or Chromium on the machine that runs the tests, because chromedp starts a local Chrome binary.

## See also

The following pages cover browser testing and pikotest in more depth:

- [Browser testing harness reference](../reference/browser-testing.md) for the complete Page, Harness, and Spec API.
- [About browser testing](../explanation/about-browser-testing.md) for when to reach for browser tests versus pikotest unit tests.
- [Testing API reference](../reference/testing-api.md) for the AST-level pikotest surface.
- [How to test pages, components and actions](testing.md) for pikotest recipes.
