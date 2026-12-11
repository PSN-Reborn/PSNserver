# Administration and monitoring

Administrative status changes use `PATCH /v1/admin/users/{id}/status` with `{ "status": "active|suspended|banned", "reason": "..." }`. Active administrator account must authenticate with a first-party session. Admin accounts cannot be suspended or banned through this endpoint. Every changed status is recorded in `moderation_actions`; status changes revoke target sessions and increment account epoch, invalidating OAuth grants.

`GET /metrics` serves Prometheus text metrics only to loopback clients. It exposes request classes, in-flight requests, WebSocket capacity usage, and PostgreSQL pool counts. `/readyz` remains database readiness endpoint. JSON logs include request route, status, and latency at debug level.
