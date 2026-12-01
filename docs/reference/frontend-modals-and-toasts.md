---
title: Frontend modals and toasts modules
description: Configuration, helpers, events and styling hooks of the ModuleModals and ModuleToasts frontend modules.
nav:
  sidebar:
    section: "reference"
    subsection: "frontend"
    order: 20
---

# Frontend modals and toasts modules

`piko.ModuleModals` and `piko.ModuleToasts` are built-in frontend modules. The modals module adds keyboard and backdrop handling to modal elements that your own templates render, and the toasts module renders toast notifications. Both modules are enabled with `WithFrontendModule`, and each one accepts an optional typed configuration value. For step-by-step recipes, see [How to configure modals and toasts](../how-to/modals-and-toasts.md).

## `piko.ModalsConfig`

The modals module reads the following fields:

| Field | Default | Behaviour |
|---|---|---|
| `DisableCloseOnEscape` | `false` | When `false`, pressing Escape closes the most recently opened modal. When `true`, the module stops the key press before it reaches the modal's own listeners. |
| `DisableCloseOnBackdrop` | `false` | When `false`, a click on a backdrop closes the modal that owns it. When `true`, the module stops the click before it reaches the modal's own listeners. |

Because the module stops the event itself, a component that closes itself on Escape or on a backdrop click also stays open when the matching field is `true`. Components can read the settings with `piko.getModuleConfig("modals")`.

## Modal elements

The modals module renders nothing and ships no styles. Instead, it acts on elements that carry a `modal` attribute, such as a PKC component or a `<dialog>`.

The module treats such an element as open while `pk.modal.open` reports it open, or while the element has an `open` attribute or an `open` property set to `true`. A backdrop is the modal element itself, or any element inside it that carries a `modal-backdrop` attribute. To close a modal, the module calls the element's `close()` method, and it removes the `open` attribute when the element has no such method.

## `piko.ToastsConfig`

The toasts module reads the following fields:

| Field | Default | Purpose |
|---|---|---|
| `Position` | `"bottom-right"` | One of `"top-right"`, `"top-left"`, `"bottom-right"`, `"bottom-left"`, `"top-centre"` and `"bottom-centre"`. The module also accepts the `"center"` spellings, and it falls back to `"bottom-right"` for any other value. |
| `DefaultDuration` | `5000` | Display time in milliseconds for a toast that sets no duration of its own. |
| `MaxVisible` | `5` | Maximum number of toasts on screen at once. When a new toast would exceed it, the oldest toast closes. |

The module renders each toast into a fixed container at the configured position, and every toast has a dismiss button. Screen readers announce error and warning toasts as alerts and the other variants as status messages.

## Response helpers

Actions queue these helpers with `a.Response().AddHelper(name, args...)`, and the frontend runtime runs them after the action returns. The toasts module registers `showToast`, and the modals module registers `closeModal`, `updateModal` and `reloadPartial`.

### `showToast`

The helper takes the following arguments in order:

| Position | Type | Purpose |
|---|---|---|
| 1 | `string` | Message body. |
| 2 | `string` | Variant, which is one of `"success"`, `"error"`, `"warning"` and `"info"`. |
| 3 | `number` (optional) | Duration in milliseconds, which overrides `DefaultDuration` for this toast. A value of `0` keeps the toast until the user dismisses it. |

### `closeModal`

The helper takes one optional argument:

| Position | Type | Purpose |
|---|---|---|
| 1 | `string` (optional) | Modal name, matched against the `modal="<name>"` attribute. When the name is omitted, the helper closes the nearest ancestor `[modal]` of the trigger element. |

### `updateModal`

The helper takes one optional argument:

| Position | Type | Purpose |
|---|---|---|
| 1 | `string` (optional) | Modal name, matched against the `modal="<name>"` attribute. When the name is omitted, the helper updates the nearest ancestor `[modal]` of the trigger element. |

The helper calls the modal element's `update()` method, which fetches the modal body from the server again and swaps it in.

### `reloadPartial`

The helper takes one argument:

| Position | Type | Purpose |
|---|---|---|
| 1 | `string` | CSS selector for the partial element. |

The runtime finds the first element that matches the selector, fetches the partial from the server again and swaps it in without a full-page reload. Because the argument is a CSS selector, a bare name such as `customer-list` matches a `<customer-list>` element rather than a partial with that name.

## The `pk-show-toast` event

The toasts module listens for a `pk-show-toast` custom event on `document`. The event's `detail` object has the following fields:

| Field | Type | Purpose |
|---|---|---|
| `message` | `string` | Message body. |
| `variant` | `string` | One of `"success"`, `"error"`, `"warning"` and `"info"`. |
| `duration` | `number` (optional) | Duration in milliseconds. When it is absent, the module uses `DefaultDuration`. |

When another listener calls `event.preventDefault()` on a cancelable event, the module skips its own rendering for that event. The `showToast` helper always dispatches a cancelable event.

## Toast styling

The toasts module ships default styles that any rule in your own stylesheet overrides. The styles read the following CSS custom properties:

| Variable | Default | Purpose |
|---|---|---|
| `--piko-toast-background` | `#1f2937` | Toast background. |
| `--piko-toast-color` | `#f9fafb` | Text colour. |
| `--piko-toast-border-radius` | `8px` | Corner radius. |
| `--piko-toast-padding` | `12px 16px` | Inner spacing. |
| `--piko-toast-shadow` | `0 10px 25px rgba(0, 0, 0, 0.2)` | Drop shadow. |
| `--piko-toast-font` | `inherit` | Font shorthand. |
| `--piko-toast-width` | `360px` | Container width. |
| `--piko-toast-gap` | `8px` | Space between toasts. |
| `--piko-toast-offset` | `16px` | Distance from the screen edges. |
| `--piko-toast-z-index` | `10000` | Stacking order of the container. |
| `--piko-toast-success`, `--piko-toast-error`, `--piko-toast-warning` and `--piko-toast-info` | Green, red, amber and blue | Accent bar colour for each variant. |

The module renders the following elements and classes:

| Selector | Element |
|---|---|
| `.piko-toast-container` | The fixed container, with a `data-position` attribute that holds the configured position. |
| `.piko-toast` | One toast, with a `data-variant` attribute that holds its variant. |
| `.piko-toast__message` | The message text inside a toast. |
| `.piko-toast__close` | The dismiss button inside a toast. |
| `.piko-toast--leaving` | Added to a toast while it animates out. |

## See also

- [How to configure modals and toasts](../how-to/modals-and-toasts.md) for recipes that use these modules.
- [Server actions reference](server-actions.md) for `Response().AddHelper` and the full helper list.
- [Bootstrap options reference](bootstrap-options.md) for `WithFrontendModule`.
- [Frontend analytics module](frontend-analytics.md) for the third built-in frontend module.
