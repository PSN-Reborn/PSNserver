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

Session rotation implementation is pending verification: migration 003, dedicated `internal/sessions` store, hashed single-use refresh credentials, replay-triggered family revocation, fixed 30-day refresh expiry, logout-all endpoint, and concurrent replay test. See `docs/AUTHENTICATION.md` for the implemented contract and limitations.

Device authorization, client scopes, profile writes/search, friends, blocks, presence, messaging, trophies, admin, email workflows, WebSocket, OpenAPI, Docker release packaging, Windows runtime smoke test, and full two-user integration test.
