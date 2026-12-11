# Administration and monitoring

Administrative status changes use `PATCH /v1/admin/users/{id}/status` with `{ "status": "active|suspended|banned", "reason": "..." }`. Active administrator account must authenticate with a first-party session. Admin accounts cannot be suspended or banned through this endpoint. Every changed status is recorded in `moderation_actions`; status changes revoke target sessions and increment account epoch, invalidating OAuth grants.

OAuth client management uses `PUT /v1/admin/oauth/clients/{id}` and `DELETE /v1/admin/oauth/clients/{id}`. Registration accepts `name`, `redirect_uris`, `scopes`, and `public`. Confidential registration returns `client_secret` once; only its SHA-256 verifier persists. Deleting a client deletes its pending grants and token families. Re-registering its ID does not restore those grants.

Bootstrap the first administrator through PostgreSQL using a trusted operator connection: `UPDATE users SET administrator=true WHERE online_id_normalized='your_online_id';`. Confirm exactly one row changed before using the administrative API.

`GET /metrics` serves Prometheus text metrics only to loopback clients. It exposes request classes, in-flight requests, WebSocket capacity usage, and PostgreSQL pool counts. `/readyz` remains database readiness endpoint. JSON logs include request route, status, and latency at debug level.
