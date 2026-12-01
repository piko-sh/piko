---
title: How to control route priority
description: Order overlapping routes so the right page handles the request, using path depth, static-segment count, and registration logs.
nav:
  sidebar:
    section: "how-to"
    subsection: "routing"
    order: 750
---

# How to control route priority

When two pages could serve the same URL, Piko sorts routes by category (static, then dynamic, then catch-all), then by depth, then by the number of static segments, and finally alphabetically, as the [routing rules reference](../../reference/routing-rules.md#precedence) describes. This guide shows how to resolve an ambiguity, check the order the server uses and change it.

## Resolve a nested-dynamic ambiguity

Consider this page tree, in which two routes overlap:

```text
pages/
├── {category}/
│   ├── index.pk           ->  /{category}
│   └── {id}.pk            ->  /{category}/{id}
└── docs/
    └── {id}.pk            ->  /docs/{id}
```

A request to `/docs/42` could match either `/docs/{id}` or `/{category}/{id}`. Both routes have the same depth, so the router picks `/docs/{id}`, because it has one static segment (`docs`) and the other route has none.

## Verify the registration order

The server logs every page route in priority order as it starts, at internal level. Start it with `PIKO_LOG_LEVEL=internal` and search for `Registering page route`. For the tree above, the `routePattern` fields appear in this order (other fields are omitted here):

```text
Registering page route routePattern=/docs/{id}
Registering page route routePattern=/{category}/{id}
Registering page route routePattern=/{category}
```

If a page is missing or appears in an unexpected position, the cause is the file layout rather than the router, so check that each conflicting page sits at the path you expect.

## Disambiguate by adding a static segment

When two dynamic routes collide and the priority rules do not pick the route you want, the most reliable fix is to add a static segment to one of them. Renaming `pages/{category}/{id}.pk` to `pages/{category}/items/{id}.pk` changes the route to `/{category}/items/{id}`, which sorts above any sibling `/{a}/{b}` route.

## See also

- [Routing rules reference](../../reference/routing-rules.md) for the base rules and pattern syntax.
- [About routing](../../explanation/about-routing.md) for why Piko computes precedence from filename shape.
- [How to add a catch-all route](catch-all-routes.md) for the lowest-priority matcher.
- [How to add a dynamic route](dynamic-routes.md) for parameter binding.
