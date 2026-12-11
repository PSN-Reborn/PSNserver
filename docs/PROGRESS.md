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

CI has been added but has not run in this session. No commit or GitHub Actions result is claimed.
Go compilation was intentionally not run locally per project requirement.

## Remaining

Device authorization, client scopes, profile writes/search, friends, blocks, presence, messaging, trophies, admin, email workflows, WebSocket, OpenAPI, Docker release packaging, Windows runtime smoke test, and full two-user integration test.
