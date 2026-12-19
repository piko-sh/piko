# Middleware

Middleware runs before a page or action handles a request. Use middleware for auth, logging and rate limits.

An auth policy decides whether a request may continue. Each policy can read the session, the cookie and the request header.

Register middleware in the server config and order it with care. A component template never runs middleware itself.
