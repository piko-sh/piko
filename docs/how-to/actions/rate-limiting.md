---
title: How to rate-limit an action
description: Set per-IP, per-user, or per-session rate limits on a server action.
nav:
  sidebar:
    section: "how-to"
    subsection: "actions"
    order: 740
---

# How to rate-limit an action

Implement `RateLimitable` on an action to tighten the default rate limiter on sensitive endpoints, such as login, password reset and sign-up, or to limit signed-in users by account rather than by address.

Piko keys each bucket as `ratelimit:<action name>:<identity>`. The identity is the value `KeyFunc` returns, and when `KeyFunc` is nil or returns an empty string, Piko uses the client IP instead. A custom `KeyFunc` therefore replaces the IP rather than adding to it.

## Throttle a login endpoint per IP

To allow five attempts per minute per IP, return a `*piko.RateLimit` from `RateLimit()`:

```go
func (a LoginAction) RateLimit() *piko.RateLimit {
    return &piko.RateLimit{
        RequestsPerMinute: 5,
        KeyFunc:           piko.RateLimitByIP,
    }
}
```

Five attempts per minute suits a typical login form, because it slows down password guessing without locking out real users who mistype a password.

## Limit each signed-in user

To give each signed-in user one limit, whichever address they connect from, use `piko.RateLimitByUser`:

```go
func (a ExportAction) RateLimit() *piko.RateLimit {
    return &piko.RateLimit{
        RequestsPerMinute: 30,
        KeyFunc:           piko.RateLimitByUser,
    }
}
```

For an `ExportAction` in package `accounts`, the key is `ratelimit:accounts.Export:user:<userID>`, so the same user shares one bucket across devices and addresses, and two users behind one shared NAT address get separate buckets. A caller who is not signed in falls back to their client IP, so anonymous traffic is still limited.

`piko.RateLimitBySession` keys on a session ID that your application sets on the request. Piko does not create sessions, so without one it falls back to the signed-in user and then to the client IP. To define your own identity, supply a `RateLimitKeyFunc` that returns it for a given request.

## Share limits across instances

Each process keeps its own rate limiter state by default. To enforce one limit across instances, register a shared remote cache provider and name it for the rate limiter:

```go
ssr := piko.New(
    piko.WithCacheProvider("redis", redisProvider),
    piko.WithRateLimiterCacheProvider("redis"),
)
```

A remote counter can stay active for up to two seconds past the end of its window, which allows for clock differences between instances, but the rate limit headers still report the nominal reset time.

The server refuses to start if the named provider cannot be used for rate limiting.

## See also

- [Server actions reference](../../reference/server-actions.md) for the full action API.
- [About the action protocol](../../explanation/about-the-action-protocol.md) for where rate limits sit in the dispatch pipeline.
- [How to harden a Piko site for production](../security.md) for CSRF, captcha and the wider abuse-prevention picture.
- [How to protect an action with a captcha](../captcha.md) for layering challenge-response on top of rate limits.
