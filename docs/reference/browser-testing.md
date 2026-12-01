---
title: Browser testing harness
description: End-to-end browser-driven tests with a fluent page API and optional declarative specs.
nav:
  sidebar:
    section: "reference"
    subsection: "testing"
    order: 240
---

# Browser testing harness

The `wdk/browser` test harness runs Piko projects in Chromium. A test drives the browser
with `Page` or runs a declarative `TestSpec` JSON file. For recipes, see the
[browser testing guide](../how-to/browser-testing.md). For a comparison with pikotest,
see [about browser testing](../explanation/about-browser-testing.md).

## Harness and pages

```go
func NewHarness(opts ...HarnessOption) *Harness
func (h *Harness) Setup() error
func (h *Harness) Cleanup()
func (h *Harness) ServerURL() string
func (h *Harness) IsInteractive() bool
func (h *Harness) NewSession() (*Session, error)

func New(t testing.TB) *Page
func RunSpec(t testing.TB, specPath string, opts ...SpecOption)
```

`NewHarness` builds a reusable harness, which a project usually creates once in `TestMain` so that every test shares a single server build. `New(t)` returns a per-test `Page` bound to `t`, which cleans up automatically. `NewSession` returns a `Session` for code that prefers returned errors over `t.Fatalf`. `RunSpec` runs a declarative JSON test spec.

## Browser sessions for running applications

`browser.OpenSession(ctx, browser.DefaultBrowserOptions())` opens a private Chromium
session for an application that is already running. The caller defers `session.Close()`
after checking the returned error. The opening context bounds start-up and the session's
lifetime, so a shorter context passed to one operation limits only that operation. The
session offers these operations:

| Operation | API |
| --- | --- |
| Navigate and read the final HTTP document status and URL | `NavigateResponse(ctx, url)` |
| Open another tab that shares the primary tab's cookies | `NewTab(ctx)`, then close the returned tab |
| Wait for an exported page handler or another DOM condition | `WaitForExpression(ctx, expression, timeout)` |
| Decode a JavaScript result, including a promise | `Evaluate(ctx, script, &value)`, `Await(ctx, script, &value)` |
| Send pointer, keyboard or native text input | `Click(ctx, selector)`, `PressKey(ctx, "ArrowDown", "Shift")`, `Key(ctx, text)`, `InsertText(ctx, text)` |
| Correlate requests, responses, cookie inclusion and script exceptions | `ObserveNetwork(ctx, callback)`, `RequestPostData(ctx, id)`, `ResponseBody(ctx, id)` |
| Collect precise JavaScript function coverage for a page | `StartJSCoverage(ctx)`, `StopJSCoverage(ctx, options)` |

Network observers must be installed before navigation. Response bodies can be read only
after the response completes and outside the observer callback. Coverage that starts
before navigation also captures top-level script execution, and the URL filter and the
source, script and range limits in `JSCoverageOptions` bound how much it collects. While
coverage is active, breakpoints and `debugger` statements do not pause the tab.

`browser.OpenFirefoxSession(ctx)` opens a headless Firefox tab in a private profile,
which `NavigateURL`, `SetViewport`, `Key`, `PressKey` and `EvaluateString` drive. If
cancellation interrupts a command in flight, the session cannot be reused, so the caller
closes it and opens a new one. `Version()` reports the Firefox version. `Close()` stops Firefox and removes
its temporary profile.

## Harness options

These options configure `NewHarness`:

| Option | Purpose |
|---|---|
| `WithProjectDir(dir)` | Project root to compile and serve. Defaults to `.`. |
| `WithOutputDir(dir)` | Destination for screenshots, downloads and logs. Defaults to the current working directory. |
| `WithPort(port)` | Explicit listen port. Zero picks a random free port. |
| `WithHeadless(bool)` | Runs the browser headless or with a window. Defaults to headless unless the test run passes `-headed` or `-interactive`. |
| `WithInteractive(bool)` | Step-through mode with a terminal user interface (TUI). It also turns off headless mode. |
| `WithSimpleInteractive()` | Basic ANSI interactive mode, without the TUI. |
| `WithBuildTimeout(d)` | Maximum time for the project build. Default 5 minutes. |
| `WithSkipBuild(bool)` | Reuses a pre-built binary. |
| `WithEnv(k, v)` | Sets an environment variable on the server process. |
| `WithServerCommand(args...)` | Alternative command that starts the server. The default runs a prebuilt `server` binary from the project root when one exists, and otherwise `go run ./cmd/main` (or `go run ./cmd/server` when only that package exists). |
| `WithServerArgs(args...)` | Extra arguments appended to the server command. |
| `WithSandboxFactory(factory)` | `safedisk.Factory` for file-operation sandboxing. |

### Command-line flags

The harness reads these flags from the `go test` command line:

| Flag | Effect |
|---|---|
| `-headed` | Runs the browser with a visible window. |
| `-interactive` | Turns on step-through mode with the TUI. |
| `-interactive-simple` | Uses basic ANSI interactive mode. |
| `-update-goldens` | Regenerates golden files instead of comparing against them, like `PIKO_UPDATE_GOLDEN=1`. It applies to `MatchGolden`, `Assert(...).MatchesGolden` and spec `captureDOM` steps. |

## Spec options

These options configure `RunSpec`:

| Option | Purpose |
|---|---|
| `WithUpdateGoldens(bool)` | Regenerates the spec's `captureDOM` golden files. Defaults to the `-update-goldens` flag, and `PIKO_UPDATE_GOLDEN=1` also forces regeneration. |
| `WithSpecTimeout(d)` | Bounds the whole spec run, navigation included. Default 5 minutes. Zero disables the limit. |

## Wait options

| Option | Purpose |
|---|---|
| `WithTimeout(d time.Duration)` | Maximum time to wait. Default 5 seconds. |

It works with any wait method that accepts `opts ...WaitOption`, for example `page.WaitForVisible("#thing", browser.WithTimeout(30 * time.Second))`.

## Page API

A `*Page` exposes the full browser-driving surface. The sections below group methods by role.

### Navigation

These methods move between pages and read the current one: `Navigate(url)`, `Reload()`, `Back()`, `Forward()`, `Stop()`, `Title() string`, `URL() string`.

### Waiting

| Method | Purpose |
|---|---|
| `Wait(d time.Duration)` | Sleeps for a fixed duration. |
| `WaitFor(selector string)` | Waits for `selector` to appear in the DOM. |
| `WaitForText(selector, text string)` | Waits until `selector` contains `text`. It uses a fixed 5-second timeout and does not accept `WaitOption`. |
| `WaitStable()` | Waits for the DOM to settle, with no mutations within the stability window. |
| `WaitForVisible(selector string, opts ...WaitOption)` | Waits until `selector` is visible. |
| `WaitForNotVisible(selector string, opts ...WaitOption)` | Waits until `selector` becomes hidden or leaves the DOM. |
| `WaitForEnabled(selector string, opts ...WaitOption)` | Waits until `selector` becomes enabled. |
| `WaitForDisabled(selector string, opts ...WaitOption)` | Waits until `selector` becomes disabled. |
| `WaitForNotPresent(selector string, opts ...WaitOption)` | Waits until `selector` is no longer in the DOM. |

### Interaction

| Method | Purpose |
|---|---|
| `Click(selector)`, `DoubleClick(selector)`, `RightClick(selector)` | Mouse interaction. |
| `Fill(selector, value)` | Clears the field, then types `value`. |
| `Clear(selector)` | Empties a field. |
| `Focus(selector)`, `Blur(selector)` | Focus management. |
| `Check(selector)`, `Uncheck(selector)` | Checkbox state. |
| `Select(selector string, start, end int)` | Sets a text-selection range on `selector`. It does not choose `<select>` options, so a test chooses one with `Click(...)` on the option element or with `Eval(...)`. |
| `Submit(selector)` | Submits a form. |
| `Type(text string)` | Types `text` into the focused element. It takes no selector, so a test calls `Focus(selector)` first. |
| `Press(keys ...string)` | Sends a sequence of key chord strings, for example `Press("Enter")`, `Press("Shift+Tab")` or `Press("Control+k")`. It takes no selector and acts on the focused element. |
| `PressAndHold(key string)` / `Release(key string)` | Presses a key without releasing it, then releases it later. |
| `Hover(selector)` | Mouse-over. |
| `Scroll(selector string, position int)` | Scrolls the page so that the named element sits at the given vertical pixel position. |
| `ScrollIntoView(selector string)` | Scrolls the named element into the viewport. |
| `DragAndDrop(sourceSelector, targetSelector)`, `DragAndDropHTML5(sourceSelector, targetSelector)` | Drag operations between elements. |
| `DragTo(sourceSelector string, targetX, targetY float64)` | Drags from `sourceSelector` to absolute viewport coordinates. |
| `DragByOffset(selector string, offsetX, offsetY float64)` | Drags from `selector` by a relative pixel offset. |
| `SetViewport(width, height int64)` | Resizes the viewport. |

### Frames

These methods work inside frames: `ClickInFrame`, `FillInFrame`, `WaitForElementInFrame`, `GetTextInFrame`, `EvalInFrame`, `GetFrameDocument`, `CountFrames`, `GetFrames`, `IsFrameLoaded`.

### Assertions

`Assert(selector) *Assertion` returns a builder with these methods: `.Exists()`, `.NotExists()`, `.Count(n)`, `.HasText(expected)`, `.ContainsText(substring)`, `.HasHTML(expected)`, `.HasAttribute(name, expected)`, `.HasClass(className)`, `.HasStyle(property, expected)`, `.HasValue(expected)`, `.IsChecked()`, `.IsUnchecked()`, `.IsFocused()`, `.IsVisible()`, `.IsHidden()`, `.IsEnabled()`, `.IsDisabled()`, `.MatchesGolden(name)`. Assertions can be chained for composite checks.

The console checks are `AssertNoConsoleErrors()`, `AssertNoConsoleWarnings()` and the richer `AssertConsole() *ConsoleAssertion` builder with `.HasMessage(contains)`, `.HasError(contains)`, `.HasWarning(contains)`, `.HasLog(contains)`, `.NoErrors()`, `.NoWarnings()`.

### Console

These methods read and clear the browser console: `ConsoleLogs()`, `ConsoleLogsWithLevel()`, `HasConsoleErrors()`, `ConsoleErrors()`, `ClearConsole()`.

### Storage

Cookies: `SetCookie`, `GetCookie`, `GetCookieValue`, `GetAllCookies`, `DeleteCookie`, `HasCookie`, `ClearCookies`.
Local storage: `SetLocalStorageItem`, `GetLocalStorageItem`, `HasLocalStorageItem`, `RemoveLocalStorageItem`, `GetAllLocalStorage`, `ClearLocalStorage`.
Session storage: `SetSessionStorageItem`, `GetSessionStorageItem`, `HasSessionStorageItem`, `RemoveSessionStorageItem`, `GetAllSessionStorage`, `ClearSessionStorage`.

### Network

| Method | Purpose |
|---|---|
| `InterceptRequest(urlPattern string, response MockResponse)` | Replies to requests that match `urlPattern` with a canned `MockResponse`. |
| `RemoveRequestIntercept(urlPattern string)`, `ClearRequestIntercepts()` | Remove intercepts. |
| `SetBasicAuthHeader`, `SetAuthorisationHeader` | Auth headers. |
| `SetCustomHeader`, `SetExtraHTTPHeaders`, `ClearExtraHTTPHeaders` | Custom headers. |
| `SetAcceptLanguageHeader`, `SetUserAgent` | Locale and user agent. |
| `GetResponseHeaders()` | Returns the most recent response headers. |
| `CheckRequestMade(matcher RequestMatcher) bool` | Returns `true` if any captured request matched. |
| `WaitForRequest(matcher RequestMatcher, opts ...WaitOption)`, `WaitForNetworkIdle(idleDuration time.Duration, opts ...WaitOption)` | Request synchronisation. |

`RequestMatcher` (`URLContains`, `URLPattern`, `Method`), `MockResponse` (`StatusCode`, `Headers`, `Body`), `NetworkRequest` and `DownloadInfo` are exported from `wdk/browser`, so tests build them as ordinary struct literals such as `browser.MockResponse{StatusCode: 200, Body: "ok"}`. The package also exports `Cookie`, `CookieOptions`, `ConsoleLog`, `FrameInfo`, `PartialReloadOptions`, `PDFOptions`, `ScreenshotOptions` and `ScreenshotFormat` for the other `Page` methods that take or return them.

### Output

Screenshots: `Screenshot`, `ScreenshotFull`, `ScreenshotViewport`, `ScreenshotRegion`, `ScreenshotWithOptions`, `ScreenshotJPEG`, `ScreenshotWebP`, `ScreenshotElementWithPadding`, `SaveScreenshot`, `SaveScreenshotViewport`.

`ScreenshotRegion(x, y, width, height float64, opts ...ScreenshotOption)` and `ScreenshotElementWithPadding(selector string, padding float64, opts ...ScreenshotOption)` accept `browser.WithScreenshotTimeout(d time.Duration)`, which bounds the capture. The default is 60 seconds.

`CompareScreenshots` compares two PNG images. `MatchGolden(selector, name)` compares the selected element’s normalised HTML with `testdata/golden/<name>.html`.

PDF output: `PrintToPDF`, `PrintToPDFA4`, `PrintToPDFLandscape`, `PrintToPDFNoBackground`, `PrintToPDFWithHeaderFooter`, `PrintToPDFPageRange`, `PrintToPDFWithOptions`, `SavePDF`.

### Emulation

| Method | Purpose |
|---|---|
| `EmulateDevice(device)` | Applies a `Device` preset. |
| `EmulateViewportByName(name)` | Named viewport preset. |
| `EmulateDesktop4K`, `EmulateDesktopHD`, `EmulateMobile`, `EmulateTablet` | Common presets. |
| `EmulateIPhone13`, `EmulateIPhone14`, `EmulateIPhone14Pro` | iPhone presets. |
| `EmulateIPad`, `EmulateIPadPro` | iPad presets. |
| `EmulateGalaxyS9` | Android preset. |
| `ResetEmulation` | Clears emulation. |

### Attributes and dimensions

These methods read and change element attributes and size: `GetAttribute`, `GetAttributes`, `SetAttribute`, `RemoveAttribute`, `GetDimensions`.

### JavaScript

These methods run scripts in the page: `Eval(script)`, `EvalReturn(script)`, `EvalInFrame(frameSelector, script)`, `CaptureDOM(selector string) string` (returns the live HTML of `selector`).

### Dialogues

These methods handle alerts, confirmations and prompts: `HandleAlert`, `HandleConfirm`, `HandlePrompt`, `SetupDialogAutoAccept`, `SetupDialogAutoDismiss`, `AcceptDialog`, `DismissDialog` (method names match the underlying Chromedp API).

### Downloads

| Method | Purpose |
|---|---|
| `SetDownloadPath(path string)` | Sets the download directory for future downloads. |
| `WaitForDownload(downloadDir string, trigger func()) *DownloadInfo` | Runs `trigger`, then waits for a file to appear in `downloadDir`. |
| `TriggerDownload(url, filename string)` | Starts a download from `url` and saves it as `filename`. |
| `GetDownloadedFile(sandbox safedisk.Sandbox, filename string) []byte` | Reads a downloaded file through a sandbox. |
| `CreateBlobDownload(content, mimeType, filename string)` | Creates and triggers a blob download in the page. |

### Cursor and selection

These methods move the cursor, change the selection and attach files: `GetCursorOffset`, `SetCursor`, `PlaceCursorInElement`, `CollapseToStart`, `CollapseToEnd`, `SelectAll`, `GetSelectionRange`, `SetFiles(selector, paths...)`.

### Piko-specific helpers

For Piko projects under test, the page exposes helpers for Piko's partial refresh and event bus:

| Method | Purpose |
|---|---|
| `PikoBusEmit(eventName string, detail map[string]any)` | Emits a bus event in the browser. |
| `PikoBusWaitForEvent(eventName string, opts ...WaitOption) map[string]any` | Waits for a bus event. `browser.WithTimeout` sets the timeout. |
| `PikoCheckBusEventReceived(eventName string) bool` | Reports whether an event fired. |
| `PikoGetEventLog()`, `PikoSetupEventLog()`, `PikoClearEventLog()` | Set up, read and clear the event log. |
| `TriggerBusEvent(event string, payload any)` | Dispatches a bus event from the test side. |
| `PikoPartialReload(partialName string, data map[string]any)` | Forces a refresh of the named partial. |
| `PikoPartialReloadWithLevel(partialName string, data map[string]any, refreshLevel int)` | As above, with an explicit refresh level. |
| `WaitForPartialReload(partialName string)` | Waits for a partial reload, with a fixed 5-second timeout and no `WaitOption`. |
| `PikoWaitForPartialReload(partialName string, opts ...WaitOption)` | Waits for a partial reload. `browser.WithTimeout` sets the timeout. |
| `PikoDispatchFragmentMorph(selector, newHTML string)` | Dispatches a fragment morph against `selector`. |
| `PikoGetPartialState(partialName string) map[string]any` | Reads the named partial's state. |
| `TriggerPartialReload(name string, data map[string]any)` | Forces a partial reload from the test side. |
| `PikoDebugIsAvailable() bool`, `PikoDebugIsConnected(selector string) bool` | Debug-runtime presence. |
| `PikoDebugGetPartialInfo(selector string)`, `PikoDebugGetCleanupCount(selector string)`, `PikoDebugGetRegisteredCallbacks(selector string)`, `PikoDebugGetAllConnectedPartials()` | Debug-runtime introspection. |

### Utility

`Close()` closes the page, and `Pause()` pauses the test.

## Types

| Type | Purpose |
|---|---|
| `Harness` | Test environment manager. |
| `Page` | Browser page with fluent API. Bound to a `testing.TB`. |
| `Session` | Standalone session. Returns errors instead of calling `t.Fatalf`. |
| `Assertion` | Assertion builder returned by `Page.Assert`. |
| `Dimensions` | Bounding box (`X`, `Y`, `Width`, `Height` as floats). |
| `Device` | Device configuration (`Name`, `Width`, `Height`, `Scale`, `Mobile`). |
| `Capturer` | Low-level headless driver for page capture. |
| `TestSpec` | Struct describing a declarative test case. Fields: `Description`, `RequestURL`, `BrowserSteps []BrowserStep`, `PKCComponents`, `NetworkMocks`, `ExpectedStatus`, `ShouldError`, `ErrorContains`, `TLS`, `RequiresMarkdown`, `Partials`, `AdditionalGoldenFiles`. |
| `BrowserStep` | Single declarative step inside `TestSpec.BrowserSteps`. |
| `CaptureResult` | Page capture output. Fields: `URL string`, `HTML string`, `Screenshot []byte` (set when `CaptureOptions.ChunkScreenshots` is `false`), `Screenshots []ScreenshotChunk` (set when `ChunkScreenshots` is `true`). |
| `CaptureOptions` | Capture configuration. |

## Capturer

```go
func NewCapturer(opts CaptureOptions) (*Capturer, error)
func DefaultCaptureOptions() CaptureOptions
```

`Capturer` drives one headless browser and captures the HTML and screenshots of each URL in an isolated page, which suits regression diffs and review artefacts. `CaptureURL(url)` returns a `*CaptureResult`, and `Close()` shuts the browser down.

## Declarative test specs

`RunSpec` navigates to `requestURL` when set, then runs `browserSteps` in order. It does not apply the spec’s `expectedStatus`, `networkMocks` or `partials` fields.

Action and assertion names use camelCase. The table lists the names that a spec step accepts in its `action` field:

| Category | Action names |
|---|---|
| Navigation | `navigate`, `goBack`, `goForward`, `stop` |
| Interaction | `click`, `doubleClick`, `rightClick`, `hover`, `fill`, `setValue`, `clear`, `submit`, `check`, `uncheck`, `setFiles`, `focus`, `blur`, `scroll`, `scrollIntoView`, `press`, `type`, `keyDown`, `keyUp`, `setCursor`, `setSelection`, `selectAll`, `collapseSelection` |
| Waiting | `wait`, `waitForSelector`, `waitForText`, `waitForVisible`, `waitForNotVisible`, `waitForEnabled`, `waitForDisabled`, `waitForNotPresent`, `waitForPartialReload` |
| Piko bus / partials | `dispatchEvent`, `triggerPartialReload`, `triggerBusEvent`, `pikoBusEmit`, `pikoPartialReload` |
| Misc | `eval`, `comment`, `clearConsole`, `setAttribute`, `removeAttribute`, `setViewport` |
| Assertions | `checkText`, `checkTextContains`, `checkTextNotContains`, `checkValue`, `checkAttribute`, `checkAttributeContains`, `checkAttributeNotContains`, `checkClass`, `checkStyle`, `checkFocused`, `checkNotFocused`, `checkVisible`, `checkHidden`, `checkEnabled`, `checkDisabled`, `checkChecked`, `checkUnchecked`, `checkElementCount`, `checkHTML`, `checkFormData`, `checkConsoleMessage`, `checkNoConsoleMessage`, `checkNoConsoleErrors`, `checkNoConsoleWarnings` |
| Golden | `captureDOM` |

Interaction, navigation and wait steps stop the spec when they fail. Assertion steps report a failure and let the remaining steps run. Assertions read the expected value from the step's `expected` field.

```json
{
  "description": "Login flow",
  "requestURL": "/login",
  "expectedStatus": 200,
  "browserSteps": [
    { "action": "fill", "selector": "[name=email]", "value": "alice@example.com" },
    { "action": "fill", "selector": "[name=password]", "value": "hunter2" },
    { "action": "click", "selector": "button[type=submit]" },
    { "action": "waitForText", "selector": "h1", "expected": "Welcome" },
    { "action": "checkText", "selector": "h1", "expected": "Welcome" },
    { "action": "captureDOM", "selector": "main", "goldenFile": "welcome" }
  ]
}
```

A `captureDOM` step captures the normalised HTML of `selector`, including shadow roots unless `excludeShadowRoots` is `true`, and compares it with `testdata/golden/<goldenFile>.html`. The `.html` suffix on `goldenFile` is optional, and a mismatch is reported as a test error. `RunSpec` does not read the spec's `additionalGoldenFiles` field.

## See also

- [About browser testing](../explanation/about-browser-testing.md) for where the harness ends and pikotest begins, when to use each, and why goldens and spec files exist.
- [How to write browser tests](../how-to/browser-testing.md) for scaffolding a first test, using device emulation, writing a spec file, and refreshing goldens.
- [Testing API reference](testing-api.md) for AST-level pikotest unit tests.
- The source is [`wdk/browser/`](https://github.com/piko-sh/piko/tree/master/wdk/browser).
