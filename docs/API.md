# API

Canonical contract: `api/openapi.yaml`. All JSON endpoints reject unknown fields and require `Content-Type: application/json`; OAuth token endpoints require `application/x-www-form-urlencoded`.

## Authentication and accounts

- `POST /v1/auth/register`, `POST /v1/auth/login`, `POST /v1/auth/logout`
- `POST /v1/auth/refresh`, `DELETE /v1/sessions`, `POST /v1/auth/password`
- `POST /v1/auth/email/verify`, `POST /v1/auth/email/resend`
- `POST /v1/auth/recovery/request`, `POST /v1/auth/recovery/complete`

Bearer tokens are opaque, short-lived, and stored only as SHA-256 verifiers. Refresh credentials rotate; replay revokes session family. Password changes, recovery, moderation, and account status changes revoke sessions.

## OAuth and device authorization

- `GET /v1/oauth/authorize`: validates PKCE request and renders browser consent form.
- `POST /v1/oauth/authorize`: JSON first-party approval, or same-origin form submission with account credentials and explicit approval/denial.
- `POST /v1/oauth/token`: authorization-code, refresh-token, and RFC 8628 device-code grants.
- `POST /v1/oauth/revoke`: client-authenticated token revocation.
- `POST /v1/oauth/device/authorize`, `GET/POST /v1/oauth/device/consent`.

OAuth client metadata is PostgreSQL-owned. Redirect URIs match exactly. Confidential clients use HTTP Basic authentication. Public clients omit secret and require PKCE. Scopes: `profile`, `friends`, `messages`, `trophies`.

Browser clients must validate `state` after callback. Server emits `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, and restrictive CSP on consent responses. Form POST requires matching `Origin` and account credentials.

## Social, messaging, trophies, realtime

- Profile: `GET/PATCH /v1/profile`, `GET /v1/users/search`.
- Social: friends, requests, blocks, privacy filtering, cursor pagination.
- Messaging: `POST /v1/messages`, unread count, conversation history, recipient-only read state.
- Trophies: `POST /v1/trophies/{game}/sync`, `GET /v1/trophies/{game}`.
- Realtime: authenticated `GET /v1/realtime` using subprotocol `psn-reborn.v1`; `GET /v1/presence/{id}`.

WebSocket queues are bounded. Presence is process-local and reflects active connections. Message and friend events use versioned JSON event envelopes.

## Administration and operations

- `PATCH /v1/admin/users/{id}/status`: active administrator moderation with reason audit.
- `GET /healthz`, `GET /readyz`, `GET /metrics`.

Metrics is loopback-only. Default bind address is `127.0.0.1:8080`; configure trusted reverse proxy and TLS outside server process before remote exposure.
