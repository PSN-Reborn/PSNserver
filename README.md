# PSN Reborn Server

Production-oriented Go modular monolith with PostgreSQL source of truth. Default bind: `127.0.0.1:8080`.

Implemented domains: accounts, Online IDs, Argon2id passwords, opaque sessions and rotating refresh tokens, profiles/privacy, friends/blocks, persistent messaging, trophies, OAuth 2.0 PKCE, RFC 8628 device authorization, WebSocket notifications/presence, email verification/recovery, admin moderation, OAuth client management, metrics, migrations, Docker, and hosted Windows/Linux release smoke tests.

Canonical API: `api/openapi.yaml`. Detailed contracts: `docs/API.md`, `docs/OAUTH.md`, `docs/EMAIL.md`, `docs/REALTIME.md`, `docs/ADMIN.md`.

## Windows local use

1. Install PostgreSQL or start Docker Compose. Keep database and server ports loopback-only.
2. Download Windows artifact from GitHub Actions or GitHub Releases. Go compiler not required.
3. Copy `.env.example` to `.env`; set `PSN_DATABASE_URL`.
4. Apply migrations and start: `scripts/start-local.ps1 -Migrate`.
5. Check `scripts/status-local.ps1` or `http://127.0.0.1:8080/readyz`.

Normal startup checks schema without changing it. Ctrl+C performs graceful shutdown. Docker path: `scripts/docker-local.ps1`.

## Configuration

`PSN_DEVICE_VERIFICATION_URI` enables device-code consent URL. Email features require implicit-TLS `PSN_SMTP_ADDRESS`, `PSN_SMTP_FROM`; optional credentials use `PSN_SMTP_USERNAME` and `PSN_SMTP_PASSWORD`. `PSN_LOG_LEVEL` supports standard `slog` levels. Never expose `.env` or SMTP credentials.

## Verification

GitHub-hosted Actions run formatting, `go vet`, PostgreSQL integration tests, race tests, cross-builds, and portable Windows/Linux smoke tests. Local Go compilation is intentionally not part of workflow. Tags matching `v*.*.*` trigger publication after portable smoke tests pass. See [verification evidence and limits](docs/PROGRESS.md).
