---
title: How to override an action's HTTP method
description: Register a server action under GET, PUT, PATCH, DELETE, HEAD or OPTIONS with a Method() receiver.
nav:
  sidebar:
    section: "how-to"
    subsection: "actions"
    order: 720
---

# How to override an action's HTTP method

Actions respond to POST by default. An action that declares a `Method()` receiver returning a `piko.HTTPMethod` registers under that method instead, and the generated client calls it with the same method.

## Available constants

The root package exports one constant for each method:

| Constant | HTTP method |
|---|---|
| `piko.MethodGet` | GET |
| `piko.MethodPost` | POST (default) |
| `piko.MethodPut` | PUT |
| `piko.MethodPatch` | PATCH (partial update) |
| `piko.MethodDelete` | DELETE |
| `piko.MethodHead` | HEAD |
| `piko.MethodOptions` | OPTIONS |

## Declare the method

Add a `Method()` receiver whose body returns one of the constants:

```go
func (a DeleteAction) Method() piko.HTTPMethod {
    return piko.MethodDelete
}
```

After regeneration the action mounts at `/_piko/actions/<package>.<StructName minus "Action">` and accepts only DELETE. The generated client sends DELETE as well, so calls to `action.<package>.<Name>(...)` in templates and PKC components keep working without changes.

Keep the body to a single `return` of a `piko.Method*` constant, of a method string such as `"GET"` or of `piko.HTTPMethod("GET")`, because Piko reads the method from the source during generation. If the body works the method out at run time, for example by branching on a field, generation fails with a `T147` error that points at the receiver.

## Pass arguments to a GET or HEAD action

A GET or HEAD request has no body, so the client sends the arguments in the query string instead. Because query values arrive as text, take an input struct when a GET action needs numbers, booleans or lists, and Piko then converts each value to the field's Go type. The client sends a list as indexed keys, such as `?tag[0]=a&tag[1]=b`, and a nested field as a quoted key, such as `?address['city']=London`.

A GET or HEAD request carries at most 1000 argument values and a URL of at most 8192 characters, and it cannot carry files. An action with several parameters also cannot take an object or a list over GET or HEAD, so use POST in those cases. PUT, PATCH, DELETE and OPTIONS actions send a JSON body, just as POST actions do.

## See also

- [Server actions reference](../../reference/server-actions.md) for the full action API.
- [How to cache action responses](caching.md), [How to rate-limit an action](rate-limiting.md) and [How to set resource limits on an action](resource-limits.md) for the other interfaces an action can implement on the same struct.
- [About the action protocol](../../explanation/about-the-action-protocol.md) for the design rationale.
- [How to test pages, components and actions](../testing.md) for `NewActionTester` and method-aware assertions.
