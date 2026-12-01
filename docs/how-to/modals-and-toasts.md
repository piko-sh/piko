---
title: How to configure modals and toasts
description: Enable the Modals and Toasts frontend modules, tune their behaviour, and trigger them from server actions.
nav:
  sidebar:
    section: "how-to"
    subsection: "client-components"
    order: 60
---

# How to configure modals and toasts

Piko ships three built-in frontend modules, `ModuleAnalytics`, `ModuleModals` and `ModuleToasts`, which are optional pieces of browser code that a project turns on when it needs them. Once a module is on, your actions can open and close modals or show toasts by adding response helpers. This guide covers the modal and toast modules.

## Enable the modules

Pass each module you want to `WithFrontendModule` when you create the server. Some modules also accept a typed configuration value:

```go
ssr := piko.New(
    piko.WithFrontendModule(piko.ModuleModals, piko.ModalsConfig{
        DisableCloseOnEscape:   false,
        DisableCloseOnBackdrop: false,
    }),
    piko.WithFrontendModule(piko.ModuleToasts, piko.ToastsConfig{
        Position:        "top-right",
        DefaultDuration: 5000,
        MaxVisible:      5,
    }),
)
```

The configuration value is the optional second argument, so omit it to keep the module's defaults. In a project created with the Piko wizard, add these options to `baseOptions` in `internal/piko.go`.

## Mark an element as a modal

The modals module does not render modals itself. Instead, you give your own modal element a `modal` attribute. The element can be a PKC component or a plain `<dialog>`, and the module then closes it when the user presses Escape or clicks its backdrop. If the element's backdrop is a child rather than the element itself, add a `modal-backdrop` attribute to that child.

```piko
<dialog modal="customer-edit">
  <div modal-backdrop></div>
  <form>...</form>
</dialog>
```

To make the user close a modal with an explicit button, set `DisableCloseOnEscape` or `DisableCloseOnBackdrop` to `true`. The module then stops those events before they reach the modal, so a component that closes itself on Escape stays open as well.

## Trigger from an action

Call `a.Response().AddHelper(...)` to queue browser-side calls that the frontend runtime runs after the action returns. The `showToast` helper comes from the toasts module, while `closeModal`, `updateModal` and `reloadPartial` come from the modals module, so turn on whichever modules your helpers need:

```go
func (a *CustomerSaveAction) Call(input CustomerSaveInput) (CustomerSaveResponse, error) {
    customer, err := saveCustomer(a.Ctx(), input)
    if err != nil {
        a.Response().AddHelper("showToast", "Could not save customer", "error")
        return CustomerSaveResponse{}, piko.NewError("save failed", err)
    }

    a.Response().AddHelper("showToast", "Customer saved", "success", 3000)
    a.Response().AddHelper("closeModal")
    a.Response().AddHelper("reloadPartial", "#customer-list")

    return CustomerSaveResponse{ID: customer.ID}, nil
}
```

Pass `0` as the third `showToast` argument when the user must dismiss the toast themselves. Call `updateModal` after an action changes the data that an open modal shows, so that the modal fetches its body again. When you call `reloadPartial`, pass a CSS selector such as `#customer-list`, because a bare name such as `customer-list` matches a `<customer-list>` element rather than a partial with that name. The [modals and toasts reference](../reference/frontend-modals-and-toasts.md#response-helpers) lists every helper argument.

## Trigger from client TypeScript

From client code, call `pk.modal.open(...)` to open a modal, because the helper names `showToast`, `showModal`, `closeModal`, `updateModal` and `reloadPartial` only work when an action response queues them. The frontend runtime registers each helper with `pk.registerHelper(...)` and runs it when an action queues it through `Response().AddHelper(...)`, so the helpers are not methods on the `piko` namespace and calls such as `piko.showModal(...)` are not part of the public API.

To open a modal from a PKC component, pass a `ModalRequestOptions` object to `pk.modal.open(...)`:

```typescript
await pk.modal.open({
    selector: "#customer-edit-modal",
    params: new Map([["customerId", "42"]]),
    title: "Edit customer",
    triggerElement: event.currentTarget as HTMLElement,
});
```

`selector` finds the modal element in the current DOM, which is often rendered behind a `p-if`. `triggerElement` lets the runtime scope events and animations correctly, and `params` reaches the modal body request as query parameters.

To show a toast from client code, dispatch the `pk-show-toast` custom event that the toasts module listens for:

```typescript
document.dispatchEvent(new CustomEvent("pk-show-toast", {
    detail: { message: "Saved", variant: "success", duration: 5000 },
    cancelable: true,
}));
```

To close a modal you already hold a reference to, call its `close()` method directly. In the same way, call `update()` on a modal to refresh its body, or `reload()` on a partial element to fetch it again.

## Draw toasts yourself

When you want toasts to look or behave differently from the module's own, keep the module on and take over its event. Add a `pk-show-toast` listener and call `event.preventDefault()` in it, and the module then skips its own rendering for that event:

```typescript
document.addEventListener("pk-show-toast", (event) => {
    event.preventDefault();
    const { message, variant } = (event as CustomEvent).detail;
    myToastLibrary.show(message, variant);
});
```

This works for toasts that actions queue as well, because the `showToast` helper always dispatches a cancelable event.

## Style toasts

The toasts module ships default styles, and you change them by setting its CSS custom properties at the document root:

```css
:root {
    --piko-toast-background: #1f2937;
    --piko-toast-color: #f9fafb;
    --piko-toast-border-radius: 8px;
    --piko-toast-success: #16a34a;
    --piko-toast-error: #dc2626;
}
```

Rules in your own stylesheet always win over the defaults, so you can also restyle the toast classes directly. The [modals and toasts reference](../reference/frontend-modals-and-toasts.md#toast-styling) lists every variable and class. The modals module ships no styles, so style your modal element as you would any other component.

## See also

- [Frontend modals and toasts modules](../reference/frontend-modals-and-toasts.md) for the configuration fields, helper arguments and styling hooks.
- [Server actions reference](../reference/server-actions.md) for `Response().AddHelper` and the full helper list.
- [Bootstrap options reference](../reference/bootstrap-options.md) for `WithFrontendModule` and `WithCustomFrontendModule`.
- [How to handle form submissions with actions](actions/forms.md) for a form flow that triggers toasts after submission.
