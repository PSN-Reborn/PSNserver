# Progress

## Implemented

- Go module pinned to Go 1.27.5.
- PostgreSQL pool, migration table, advisory-locked migrations, schema compatibility checks.
- Users and profiles schema.
- Online ID validation and case-insensitive uniqueness.
- Argon2id password hashing with random salts.
- Opaque random bearer sessions, SHA-256 token verifiers, expiry, logout, account-status enforcement.
- `/healthz`, `/readyz`, `/v1/status`, registration, login, logout, own profile.
- Loopback-first PowerShell startup helpers.
- GitHub Actions formatting, vet, race tests, PostgreSQL service, and cross-platform builds.

## Verification

Baseline commit `10b1cf3f295de951a1b3bfb81e632c91e4ba37ab` passed:

- CI run https://github.com/PSN-Reborn/PSNserver/actions/runs/48838870353 (formatting, vet, race, PostgreSQL migration/account tests).
- Build run https://github.com/PSN-Reborn/PSNserver/actions/runs/48838870280 (Windows amd64, Linux amd64/arm64).
- No native Windows startup check or local runtime check yet.

No local Go compilation or formatting commands have run.

## Social implementation in progress

Migration 002 adds friend requests, symmetric friendships and blocks. HTTP handlers add profile updates, privacy-filtered prefix search, incoming/outgoing requests, acceptance, rejection/cancellation, removal, blocking and unblocking. Pair advisory locks serialize request creation, acceptance, cancellation, removal and blocking. Two-user tests cover duplicates, consent ownership, symmetry, private search and block enforcement.

Social commit `108deceecaaf8ac7d0368666ed8c10292701ad6b` passed CI run 48840554218 and Build run 48840554092. Cursor pagination, block listing and password change were subsequently added and need CI verification. Typed response conversion and storage extraction remain unfinished.

## Remaining

Commit `62ea139567741038fd0cfead764c1f0882018aa4` passed CI run 48841157365 and Build run 48841157076. This verifies migration 003, dedicated `internal/sessions` store, hashed single-use refresh credentials, replay-triggered family revocation, fixed 30-day refresh expiry, logout-all endpoint, concurrent replay test, password change, cursor-based friend/request lists and block listing. See `docs/AUTHENTICATION.md` for limitations.

Persistent messaging added next: migration 004, idempotent sends, friendship/block authorization, history, recipient-only read state, unread counts. Two-user API tests added; these changes await CI. Realtime and rate limiting remain outstanding.

Migration 005 and trophy endpoints now add catalog-backed, idempotent batch unlock sync and per-user game summaries. Tests add catalog setup, invalid batch rollback, duplicate sync, and account isolation. CI verification pending.

Migration 006 adds OAuth client metadata and one-use PKCE authorization codes. Authorization-code and refresh-token exchange retain client scope on server sessions. Hosted CI verification pending.

Migration 007 adds RFC 8628 device authorization with pending, slow-down, denied, expired, and one-time approved outcomes. OAuth clients, PKCE, refresh rotation, and device flow are covered by server paths; hosted CI verification pending.

Docker image, Compose local PostgreSQL stack, tagged release packaging, checksums, and GitHub Release workflow added. Release workflow requires pushing a semantic `v*.*.*` tag.

Migration 008 adds email verification and verified-account password recovery. SMTP implicit TLS delivery, asynchronous recovery lookup, one-use tokens, session revocation, and Windows/Linux portable smoke workflows added. Hosted verification pending.

Migration 009 adds audited administrator moderation, account epochs for OAuth/session invalidation, loopback Prometheus metrics, and configurable structured log level. Hosted verification pending.

Device authorization, client scopes, profile writes/search, friends, blocks, presence, messaging, trophies, admin, email workflows, WebSocket, OpenAPI, Docker release packaging, Windows runtime smoke test, and full two-user integration test.
