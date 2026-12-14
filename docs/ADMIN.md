# Administration and monitoring

Open `/admin` over HTTPS. Sign in with the email and password of an active administrator. The panel provides account search, status changes, message report review, moderation history, OAuth client registration/deletion, and What’s New publishing. The panel keeps its access token in memory; reopening the page requires signing in again. Administrators can change their password from the panel.

In **Новости**, enter a title and plain-text article, then upload a 486×405 PNG (up to 700 KiB). Save as draft or publish. Editing can keep the existing image. Saving a published article as draft takes its article and image offline. What’s New lists the eight most recently published articles before the built-in Minecraft and GTA V tiles. XMB clients can cache the feed for up to five minutes.

Administrative status changes use `PATCH /v1/admin/users/{id}/status` with `{ "status": "active|suspended|banned", "reason": "..." }`. Active administrator account must authenticate with a first-party session. Admin accounts cannot be suspended or banned through this endpoint. Every changed status is recorded in `moderation_actions`; status changes revoke target sessions and increment account epoch, invalidating OAuth grants.

OAuth client management uses `PUT /v1/admin/oauth/clients/{id}` and `DELETE /v1/admin/oauth/clients/{id}`. Registration accepts `name`, `redirect_uris`, `scopes`, and `public`. Confidential registration returns `client_secret` once; only its SHA-256 verifier persists. Deleting a client deletes its pending grants and token families. Re-registering its ID does not restore those grants.

After applying migrations, a trusted operator can create a dedicated account with `psnctl create-admin <email> <online-id>`. Supply `PSN_DATABASE_URL` in the environment and a unique 20–128 byte password on standard input. The command refuses existing account IDs and emails.

`GET /metrics` serves Prometheus text metrics only to loopback clients. It exposes request classes, in-flight requests, WebSocket capacity usage, and PostgreSQL pool counts. `/readyz` remains database readiness endpoint. JSON logs include request route, status, and latency at debug level.
