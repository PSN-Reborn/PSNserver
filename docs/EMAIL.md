# Email account security

Migration 008 adds one-use verification and password-recovery tokens. SMTP uses implicit TLS 1.2 or newer and requires `PSN_SMTP_ADDRESS`, `PSN_SMTP_FROM`; credentials use `PSN_SMTP_USERNAME` and `PSN_SMTP_PASSWORD`.

`POST /v1/auth/email/resend` requires an authenticated account and sends verification mail only while email remains unverified. `POST /v1/auth/email/verify` consumes verification token. `POST /v1/auth/recovery/request` queues a recovery lookup and returns without account existence details. `POST /v1/auth/recovery/complete` consumes reset token, requires verified email, changes password, and revokes all sessions.

Token delivery rate limits replacement to two minutes. SMTP is optional for deployments that do not use email account features; endpoints return service unavailable when delivery is not configured.
