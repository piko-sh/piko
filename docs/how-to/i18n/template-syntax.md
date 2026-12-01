---
title: How to interpolate variables and reference other keys in translations
description: Use ${expression}, @key.path, and the \$ and \@ escapes inside translation strings.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 720
---

# How to interpolate variables and reference other keys in translations

Translation strings support three template constructs, which are variable interpolation with `${expression}`, key references with `@key.path`, and the two escape sequences `\$` and `\@` for literal `$` and `@` characters. The [i18n API reference](../../reference/i18n-api.md) describes the surrounding API, and [about i18n](../../explanation/about-i18n.md) explains why translations carry a small template language of their own.

## Interpolate a variable

Use `${expression}` to embed a variable. The expression evaluates at render time and supports the full Piko expression syntax, including operators and property access:

```json
{
  "greeting": "Hello, ${name}!",
  "summary": "${user} has ${count} items"
}
```

Bind the values with the typed setters on `Translation`, which [how to bind typed variables to translations](variable-binding.md) lists.

## Reference another translation key

Use `@key.path` to embed one translation inside another. Piko resolves linked keys recursively, stopping at a depth of 10 so that circular references cannot loop for ever, and variables from the outer scope flow through to the linked translation:

```json
{
  "common": {
    "appName": "My Application"
  },
  "welcome": "Welcome to @common.appName!"
}
```

Linked references save you from repeating the same brand name, product label or boilerplate phrase across several translation keys.

## Escape `$` and `@`

The parser recognises exactly two escape sequences, `\$` for a literal `$` and `\@` for a literal `@`. It processes no other backslash escape, so a backslash before any other character stays as it is, and `\\` in the rendered string stays as `\\` rather than becoming `\`.

Use these escapes when a literal `$` or `@` must sit next to text that would otherwise start an interpolation or key reference:

```json
{
  "email": "Contact us at support\\@example.com",
  "price": "The figure shown is in dollars: \\$"
}
```

The double backslash in JSON encodes a single backslash in the resulting string, which the template parser then consumes together with the following `$` or `@`. The `support\@example.com` form stops the parser from treating `@example` as a key reference, and the `\$` form yields a bare `$` without starting an interpolation.

## Combine all three in one entry

One entry can use all three constructs together:

```json
{
  "common": {
    "currency": "USD"
  },
  "checkout.summary": "Total: \\$${amount} @common.currency for ${name}"
}
```

`amount` and `name` come from the bound variables, and `@common.currency` comes from another translation. The leading `\\$` writes a literal `$` directly before the `${amount}` interpolation, so the rendered output starts with `Total: $` followed by the bound amount.

## See also

- [How to bind typed variables to translations](variable-binding.md) for `StringVar`, `IntVar`, `MoneyVar` and chaining.
- [How to pluralise translations](pluralisation.md) for Common Locale Data Repository (CLDR) plural forms.
- [I18n API reference](../../reference/i18n-api.md) for `T()`, `LT()` and the `Translation` methods.
