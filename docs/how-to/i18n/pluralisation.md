---
title: How to pluralise translations
description: Write CLDR-compliant plural forms for English, French, Slavic, Arabic, and East Asian languages with the pipe separator.
nav:
  sidebar:
    section: "how-to"
    subsection: "i18n"
    order: 730
---

# How to pluralise translations

Piko implements the Common Locale Data Repository (CLDR) plural rules, so a single key handles every plural form of each supported language. Separate the forms with the pipe character (`|`) and call `.Count(n)` on the translation.

## Write English-style two-form plurals

Write the singular form first and the plural form second, separated by a pipe:

```json
{
  "items": "one item|${count} items"
}
```

```go
r.T("items").Count(0)  // "0 items"
r.T("items").Count(1)  // "one item"
r.T("items").Count(5)  // "5 items"
```

The first form covers the singular (`n == 1`), and every other count uses the second form.

## Write two-form plurals for French

French treats both 0 and 1 as singular, so the same two forms split differently:

```json
{
  "articles": "un article|${count} articles"
}
```

```go
r.T("articles").Count(0)  // "un article"
r.T("articles").Count(1)  // "un article"
r.T("articles").Count(2)  // "2 articles"
```

Piko selects the form using the locale's CLDR rules, so the same key produces different output in `en` and `fr` without per-language code.

## Add a zero form with three forms

To give a count of zero its own wording in English or any language outside the `Few` group listed below, write three forms in the order zero, one, other:

```json
{
  "items": "no items|one item|${count} items"
}
```

```go
T("items").Count(0)  // "no items"
T("items").Count(1)  // "one item"
T("items").Count(5)  // "5 items"
```

A count of exactly `0` selects the first form. A count in the locale's `One` category selects the second form, and every other count selects the third. In French `0` takes the zero form rather than the singular. In Chinese, Japanese and the other single-form languages, which have no `One` category, every count other than `0` takes the third form.

Piko reads three forms as one, few and other for Russian, Ukrainian, Belarusian, Serbian, Croatian, Bosnian, Polish and Arabic, as the next sections show. Arabic also uses the first of its three forms for zero. Every other language reads three forms as zero, one and other. This includes languages such as Czech, Slovak, Slovenian, Lithuanian and Romanian, because Piko applies the English one and other rule to them rather than their own CLDR rules.

## Write Slavic three-form plurals

Russian, Ukrainian, Belarusian, Serbian, Croatian and Bosnian need three forms, chosen by the last digits of the count:

```json
{
  "apples": "${count} яблоко|${count} яблока|${count} яблок"
}
```

<!-- vale Piko.WeaselWords = NO -->
| CLDR category | Form | Example counts |
|---|---|---|
| One | First | 1, 21, 31, 101, 121 |
| Few | Second | 2-4, 22-24, 32-34 |
| Many | Third | 0, 5-20, 25-30, 100 |
<!-- vale Piko.WeaselWords = YES -->

## Write Polish three-form plurals

Polish also uses three forms, but its rule differs from the rest of the Slavic group because only `1` takes the `One` form. The counts `21`, `31`, `101` and `121`, which take `One` in Russian, take the `Many` form in Polish:

```json
{
  "apples": "${count} jabłko|${count} jabłka|${count} jabłek"
}
```

<!-- vale Piko.WeaselWords = NO -->
| CLDR category | Form | Example counts |
|---|---|---|
| One | First | 1 |
| Few | Second | 2-4, 22-24, 32-34 |
| Many | Third | 0, 5-21, 25-31, 100, 101, 121 |
<!-- vale Piko.WeaselWords = YES -->

## Write Arabic six-form plurals

Arabic has the most categories, with six forms. Its rule looks at the count modulo 100, so counts above 100 cycle through the Few and Many forms again:

```json
{
  "items": "صفر|واحد|اثنان|قليل|كثير|آخر"
}
```

<!-- vale Piko.WeaselWords = NO -->
| CLDR category | Form | Example counts |
|---|---|---|
| Zero | First | 0 |
| One | Second | 1 |
| Two | Third | 2 |
| Few | Fourth | 3-10, 103-110 |
| Many | Fifth | 11-99, 111-199 |
| Other | Sixth | 100-102, 200-202 |
<!-- vale Piko.WeaselWords = YES -->

## Write single-form translations for East Asian languages

Chinese, Japanese, Korean, Vietnamese, Thai, Indonesian and Malay use one form whatever the count, so provide a single string with no pipe separator:

```json
{
  "items": "${count}个项目"
}
```

`Count(n)` substitutes `${count}` and returns the same string for every value of `n`.

## Escape a literal pipe

When a form needs a literal pipe character, write a double pipe (`||`), which Piko renders as a single `|`:

```json
{
  "options": "Option A || B|Options: ${count}"
}
```

The first form contains a literal pipe between `A` and `B`. The pipe between the two forms still acts as the separator.

## See also

- [I18n API reference](../../reference/i18n-api.md) for `T()`, `LT()` and `.Count(n)`.
- [How to bind typed variables to translations](variable-binding.md) for typed substitution.
- [How to interpolate variables and reference other keys in translations](template-syntax.md) for the broader template DSL.
- [About i18n](../../explanation/about-i18n.md) for the design rationale behind CLDR plurals.
