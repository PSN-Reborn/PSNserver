# Security baseline

Default listener is loopback-only. PostgreSQL is not exposed by application configuration. Passwords use Argon2id. Session values are generated with `crypto/rand`; only SHA-256 token verifiers persist. Sessions expire, can be revoked, and are rejected for suspended or banned accounts. Login returns one generic credential error for unknown email and wrong password.

Current API is local-development HTTP. Public deployment requires TLS termination, strict CORS allowlists, trusted proxy configuration, rate limiting, email verification, recovery workflows, and review of all future scopes.
