---
title: How to add a dynamic route
description: Create a page whose URL segment captures a runtime value.
nav:
  sidebar:
    section: "how-to"
    subsection: "routing"
    order: 20
---

# How to add a dynamic route

A dynamic route captures one URL segment at runtime, which you mark with curly braces in the file name. This guide covers routes with one parameter and with several, and the [routing rules reference](../../reference/routing-rules.md) describes the precedence rules.

## Single parameter

Create a file whose name contains `{paramName}`:

```text
pages/blog/{slug}.pk
```

This matches `/blog/anything` and makes `anything` available as `slug`, which the page reads in `Render`:

```piko
<template>
  <piko:partial is="layout" :server.page_title="state.Post.Title">
    <article>
      <h1>{{ state.Post.Title }}</h1>
      <p>{{ state.Post.Body }}</p>
    </article>
  </piko:partial>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    "myapp/pkg/domain"
    layout "myapp/partials/layout.pk"
)

type Response struct {
    Post domain.Post
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    slug := r.PathParam("slug")

    post, err := domain.GetPostBySlug(slug)
    if err != nil {
        return Response{}, piko.Metadata{}, &piko.NotFoundError{
            Resource: "post",
            ID:       slug,
        }
    }

    return Response{Post: post}, piko.Metadata{Title: post.Title}, nil
}
</script>
```

`r.PathParam("slug")` returns the captured value as a string.

## Multiple parameters

Every segment can be dynamic. Create `pages/users/{userId}/posts/{postId}.pk` and read each parameter by name:

```go
func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    userID := r.PathParam("userId")
    postID := r.PathParam("postId")

    post, err := domain.GetUserPost(userID, postID)
    if err != nil {
        return Response{}, piko.Metadata{}, &piko.NotFoundError{
            Resource: "post",
            ID:       postID,
        }
    }

    return Response{Post: post}, piko.Metadata{}, nil
}
```

The URL `/users/123/posts/456` invokes this handler with `userID = "123"` and `postID = "456"`.

## Read query parameters alongside

Query parameters are separate from path parameters, and you read them with their own methods:

```go
// URL: /blog/123?sort=date&tag=go&tag=web

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    postID := r.PathParam("id")
    sort := r.QueryParam("sort")               // "date"
    tags := r.QueryParamValues("tag")          // []string{"go", "web"}

    return Response{PostID: postID, Sort: sort, Tags: tags}, piko.Metadata{}, nil
}
```

`QueryParam` returns the first value of a repeated parameter, so use `QueryParamValues` to get every value.

## Return a 404 when the parameter has no match

The page handler always writes `200 OK` after a successful render. To produce a 404, return a `piko.NotFoundError`, or any other error that implements `piko.ActionError`, because the router reads the status from the error type:

```go
if err != nil {
    return Response{}, piko.Metadata{}, &piko.NotFoundError{
        Resource: "post",
        ID:       slug,
    }
}
```

The default 404 page handles the response, and the [error pages guide](../error-pages.md) shows how to customise it.

Do not set `piko.Metadata.Status` instead, because only the test harness reads it. In production the response writer ignores it, so the status stays at 200 unless you return an error.

## See also

- [Routing rules reference](../../reference/routing-rules.md).
- [About routing](../../explanation/about-routing.md) for why filename patterns map to URL parameters.
- [How to add a catch-all route](catch-all-routes.md) for paths with an unknown number of segments.
- [How to add custom error pages](../error-pages.md) to customise 404 and other error responses.
- [Scenario 004: product catalogue](../../../examples/scenarios/004_product_catalogue/) uses dynamic slug routing end-to-end.
