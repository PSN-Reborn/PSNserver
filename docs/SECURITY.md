# Security baseline

Default listener is loopback-only. PostgreSQL is not exposed by application configuration. Passwords use Argon2id. Session values are generated with `crypto/rand`; only SHA-256 token verifiers persist. Sessions expire, can be revoked, and are rejected for suspended or banned accounts. Login returns one generic credential error for unknown email and wrong password.

Current API is local-development HTTP. Public deployment requires TLS termination, strict CORS allowlists, trusted proxy configuration, rate limiting, email verification, recovery workflows, and review of all future scopes.

Request limits now enforce 300 requests/minute per direct remote IP, with 30 authentication requests/minute and 60 message sends/minute. Each fixed-window limiter stores at most 4096 keys and fails closed at capacity. Forwarded headers are ignored. Two concurrent Argon2 operations bound password memory separately. Per-account and per-registered-client policies remain outstanding; shared NAT users share these IP limits.

JSON endpoints require application/json, reject unknown fields and multiple values, and cap bodies at 1 MiB. Oversized first JSON values return 413. Bearer authentication does not use cookies. Browser cross-origin access is not enabled yet.
