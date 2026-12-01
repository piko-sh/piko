---
title: How to loop over data in a template
description: Iterate over slices, maps, and ranges with `p-for`, and keep identity stable with `p-key`.
nav:
  sidebar:
    section: "how-to"
    subsection: "templates"
    order: 20
---

# How to loop over data in a template

`p-for` repeats an element for each item in a slice, array or map, and with a little help from `Render` it can count through a numeric range too. Pair it with `p-key` to give each item a stable identity when the list can change.

## Iterate over a slice

Use the value-only form when the index is not needed:

```piko
<template>
  <ul>
    <li p-for="item in state.Items" p-key="item.ID">
      {{ item.Name }}
    </li>
  </ul>
</template>
```

When you need the index as well, use the tuple form:

```piko
<li p-for="(idx, item) in state.Items" p-key="item.ID">
  {{ idx + 1 }}. {{ item.Name }}
</li>
```

If you do not need the index, write `_` in its place:

```piko
<li p-for="(_, item) in state.Items" p-key="item.ID">
  {{ item.Name }}
</li>
```

## Iterate over a map

Use the `(key, value)` form to iterate over a map:

```piko
<dl>
  <div p-for="(key, value) in state.Config" p-key="key">
    <dt>{{ key }}</dt>
    <dd>{{ value }}</dd>
  </div>
</dl>
```

Map iteration is **deterministic** in Piko, because the loop visits the keys in sorted order, so the same map renders in the same order on every request. This keeps the HTML predictable and the output stable for caches. For a different order, such as by value or by insertion, sort the entries inside `Render` and pass a slice of key-value structs to the template.

> **Note:** Plain Go visits map entries in random order, but Piko sorts the keys first, so the same map always renders in the same order.

## Iterate over a numeric range

PK expressions have no `range(start, end)` function, so build the slice in `Render` and iterate over that:

```go
type Response struct {
    Steps []int
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    steps := make([]int, 0, 5)
    for i := 1; i < 6; i++ {
        steps = append(steps, i)
    }
    return Response{Steps: steps}, piko.Metadata{}, nil
}
```

```piko
<div p-for="i in state.Steps" p-key="i">
  Step {{ i }}
</div>
```

## Use `p-key` for mutable lists

`p-key` gives Piko a stable identity for each rendered element. Without it, updates that reorder or remove items may reuse the wrong DOM nodes, which breaks focus, animation and form state.

Good keys include database IDs, slugs and UUIDs. Avoid array indices, because they change when items move:

```piko
<li p-for="item in state.Items" p-key="item.ID">
```

For static lists that never change after render, you can omit `p-key`.

## Nested loops

You can nest `p-for` freely, as long as each inner loop has its own `p-key`:

```piko
<section p-for="group in state.Groups" p-key="group.ID">
  <h2>{{ group.Name }}</h2>
  <ul>
    <li p-for="item in group.Items" p-key="item.ID">
      {{ item.Name }}
    </li>
  </ul>
</section>
```

## Empty-list fallback

Use `p-if` alongside the loop to show a placeholder when the list is empty:

```piko
<ul p-if="len(state.Items) > 0">
  <li p-for="item in state.Items" p-key="item.ID">{{ item.Name }}</li>
</ul>
<p p-else>No items to display.</p>
```

## Filter and sort before the template

Keep templates for presentation, and do filtering and sorting in `Render`. This example also needs `"sort"` in the script's imports:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    all := loadItems() // the full list from your data source

    visible := make([]Item, 0, len(all))
    for _, item := range all {
        if !item.Hidden {
            visible = append(visible, item)
        }
    }

    sort.Slice(visible, func(i, j int) bool {
        return visible[i].Created.After(visible[j].Created)
    })

    return Response{Items: visible}, piko.Metadata{}, nil
}
```

## See also

These pages cover related material:

- [Directives reference](../../reference/directives.md) for `p-for`, `p-key` and `p-if`.
- [How to conditionally render elements](conditionals.md).
- [How to memoise keyed rows with `p-memo`](memoise-keyed-rows.md) when a long list costs too much to re-patch.
- [Template syntax reference](../../reference/template-syntax.md).
