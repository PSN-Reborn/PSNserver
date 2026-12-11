# PSN Reborn Server

Go modular monolith. PostgreSQL source of truth. Local default binds `127.0.0.1:8080`.

## Current implementation

Implemented: health/readiness, PostgreSQL migrations, account registration, Online ID and email uniqueness, Argon2id password storage, opaque expiring sessions, logout, authenticated own-profile read, bounded HTTP requests, graceful shutdown, CI race tests, and Windows/Linux build artifacts.

Not implemented yet: device authorization, OAuth/PKCE clients, friends, presence, messaging, trophies, administration, email delivery, WebSocket protocol, and release packaging.

## Local use

1. Install PostgreSQL or use a local PostgreSQL container. Keep database port loopback-only.
2. Download CI/release-built executable. Go compiler not required.
3. Copy `.env.example` to `.env`; set `PSN_DATABASE_URL` with local credentials.
4. Run `scripts/start-local.ps1 -Migrate` from PowerShell to explicitly apply migrations and start in foreground.
5. Check `scripts/status-local.ps1` or `http://127.0.0.1:8080/readyz`.

Normal startup checks schema without changing it. Press Ctrl+C in the server console for graceful shutdown. `scripts/stop-local.ps1` explains shutdown; automated Windows process control remains incomplete.

API contract: `api/openapi.yaml`. Architecture and status: `docs/PROGRESS.md`.
