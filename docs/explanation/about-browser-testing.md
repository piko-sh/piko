---
title: About browser testing
description: Where browser tests sit versus pikotest, why the harness is separate, and the trade-offs of goldens and declarative specs.
nav:
  sidebar:
    section: "explanation"
    subsection: "testing"
    order: 90
---

# About browser testing

Piko ships two layers for testing. Pikotest runs unit tests against compiled templates without a browser, working directly on the AST (the tree of nodes the compiler builds from a template). The browser harness in `wdk/browser` runs the full compiled server and drives it from a real headless browser, usually Chrome through Chromedp. Each layer has a role, and this page explains where the boundary sits and why both exist.

## The fast layer and the realistic layer

The two layers trade speed against realism. A pikotest test renders a component's AST, asserts on the structure and moves on, and it is fast because no browser boots, no server starts and nothing crosses the network, so a table-driven pass over twenty scenarios runs in milliseconds. The cost is that pikotest does not exercise the client-side runtime, which means PKC reactive state, the event bus, partial refresh and server actions do not run under it.

The browser harness is slow by comparison. A single test compiles the project, starts the server, boots the browser, loads a page, runs scripts and asserts against the rendered DOM, so one assertion takes hundreds of milliseconds even on a fast machine. That cost buys realism, because the test exercises the real browser against the real server.

The trade-off is familiar from other kinds of testing, where unit tests are fast and local, integration tests are slow and global, and most codebases need both. Pikotest handles the unit layer and the browser harness handles the integration layer.

## Where each layer shines

Each layer suits a different kind of question. Pikotest works best for:

- Assertions about what the template produces for a given data shape. "Given this customer, the customer card renders with their name and their plan."
- Branching logic that would be tedious to cover at the browser level. "Given an empty list, the empty state shows. Given one item, the singular-item layout shows. Given five items, the list layout shows."
- Action validation. "Given this input, the action returns a field-level error on `email`."
- Metadata assertions. "Given this page, the `<title>` and Open Graph tags are correct."

The browser harness works best for:

- PKC component behaviour. "When the user clicks the button, the counter increments and the DOM reflects the change."
- End-to-end flows. "The user fills the form, submits, sees a toast, and lands on the success page."
- Partial refresh. "When the server pushes an update through the event bus, the partial re-renders without the rest of the page reloading."
- Cross-page navigation with state. "The user logs in, visits a protected page, logs out, and the protected page now redirects."
- DOM regression. "The dashboard markup at this breakpoint matches the reference HTML snapshot."

In practice the boundary is simple. If a test can find its answer in the AST without running JavaScript, pikotest is the right layer, and if the answer needs the runtime, the browser harness is.

## Why the harness is separate from pikotest

Pikotest runs in the same process as the server code, so a failing test reports quickly without going through the network. Adding browser support to pikotest would pull Chromedp into the unit-test dependencies, which in turn would require a Chrome installation for every build. That cost is too high for the number of unit tests Piko wants to encourage.

Keeping the harness separate makes the trade-off visible in the imports, because a package that imports `pikotest` runs fast tests and a package that imports `wdk/browser` runs slow ones. Build engineers can then split the two into separate CI jobs, or run pikotest on every commit and browser tests on pull requests.

## Declarative specs as the cheap starting point

The programmatic Page API is expressive, because every assertion is Go code and every condition is a Go expression. Writing Go for a test that is a linear script (navigate, fill, click, assert) feels heavy, though, so the declarative `TestSpec` JSON format offers a cheaper option for those cases.

Store linear browser scenarios as JSON files in `testdata/`. Each step names an operation and its arguments. For example, navigate to a form, fill and submit it, then check the result with `checkText`.

Specs suit linear flows. When a test needs branching, conditional assertions or loops, it needs the full Page API, so a natural path is to start with a spec and move to Go once the test outgrows it. For complex flows, Go is the better starting point.

A `captureDOM` step and a Go test using `MatchGolden` can compare against the same HTML file.

## Goldens as regression triggers

Structural regression is a class of bug where the code looks correct but the rendered DOM is wrong, for example when a template tweak reorders elements, a refactor drops an attribute or a partial omits a slot. Unit tests often miss these, because the data stays the same while the surrounding markup shifts.

Golden files are pre-recorded HTML snapshots that the harness compares on each run. The harness fetches the matched element, runs it through `NormaliseDOM` (which strips volatile attributes and collapses whitespace), and compares the result with the file on disk, so a failing golden test is a strong signal that the markup changed.

`MatchGolden(selector, name)` compares the selected element with `testdata/golden/<name>.html` under the test working directory. Set `PIKO_UPDATE_GOLDEN=1` or pass `-update-goldens` to write the current snapshot. A declarative spec can also use `WithUpdateGoldens(true)`. Review the resulting diff before accepting it.

Because the comparison uses HTML instead of a screenshot, the harness cannot see purely visual regressions (CSS-only changes that do not alter the markup), so a dedicated screenshot tool is the better choice when exact pixels matter.

Golden tests tend to fail for three reasons, and each has a standard remedy:

- **Flaky goldens**. Time-sensitive content rendered into the DOM (a "last updated" timestamp) fails every run. To avoid this, freeze time in the test environment or scope the golden to a stable subtree.
- **Order-sensitive markup**. Maps and other unordered collections may serialise in a different order each time. To avoid this, make the template render in a deterministic order.
- **Viewport-sensitive markup**. Some templates omit nodes at certain breakpoints. To avoid this, apply a viewport preset before the assertion.

## Piko-specific hooks

The harness exposes methods starting with `Piko*` that reach into Piko's client runtime. They are a practical concession, because testing a PKC component's reactive state is much easier when the test can inspect that state directly, trigger a bus event from the harness or watch the event log.

The alternative would be to test only through observable DOM behaviour. That works for most assertions, but it becomes awkward when the test needs to confirm that a specific event fired and the DOM response is subtle, which is where the `PikoBus*` and `PikoPartial*` helpers save effort.

Using the hooks has a cost, because a test that asserts on bus events depends on Piko's event model and has to change when that model changes. The cost is acceptable, since such a test checks Piko behaviour rather than browser behaviour in general.

## The cost of keeping the harness running

Every browser test spends real time. Ten browser tests that each take two seconds cost twenty seconds, and a hundred such tests cost over three minutes, which starts to slow developers down. The harness ships two ways to reduce that cost:

- A shared harness, where `TestMain` sets up one harness for the whole package and every test reuses the compiled binary, the running server and the browser process, so the set-up cost is spread across the full test list.
- `WithSkipBuild(true)`, which skips the recompile when the binary is already built and helps when you change test code without touching application code.

The longer-term cost also grows, because a thousand browser tests that each take two seconds run for over half an hour. At that scale it pays to split the suite, running most tests on pull requests and a smaller smoke subset on every commit.

## When not to reach for the browser harness

The browser harness is the wrong tool for some jobs. Interactive debugging of a broken page is usually faster in a real browser than in the harness, because although the `-interactive` flag opens a TUI (a terminal interface) that pauses at each step, the browser's developer tools (JavaScript breakpoints, DOM inspection, live CSS editing) still offer more control. The harness is best kept for automated assertions rather than exploratory debugging.

Load testing needs a different tool, because a browser harness measures correctness rather than performance, and a single browser driving a Piko server cannot reproduce the concurrency of production traffic. A dedicated tool such as k6, vegeta or ab, pointed at the HTTP endpoint, does that job.

Accessibility testing through the harness is possible but partial. Automated accessibility checks (axe-core run from the browser) catch a wide range of violations, but they do not replace a manual screen-reader walkthrough, and a clean automated pass does not mean the page is accessible.

## See also

- [Browser testing harness reference](../reference/browser-testing.md) for the complete Page, Harness and Spec API.
- [How to browser testing](../how-to/browser-testing.md) for scaffolding a first test, using device emulation, writing a spec file and refreshing goldens.
- [Testing API reference](../reference/testing-api.md) for the AST-level pikotest surface.
- [How to testing](../how-to/testing.md) for pikotest recipes.
