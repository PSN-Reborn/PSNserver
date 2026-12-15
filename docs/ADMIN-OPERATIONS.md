# Administration workspace

The Reborn workspace includes account search, live presence, Plus badges,
account moderation, message reports, moderation history, OAuth clients and
What's New editing. CPU and available RAM refresh every five seconds.

Operations metadata is administrator-only at `/v1/admin/operations`. It exposes
effective Discovery configuration and build identity, not registry credentials.
Configured routes are not live health checks or native-game acceptance results.

## Leaderboard reader

Set `PSN_ADMIN_RANKING_URL=http://127.0.0.1:20210` when the local leaderboards
read API is available at that origin. Verify the deployed service's actual port.
Only literal loopback HTTP origins are accepted. Browser requests go through
the authenticated administrator endpoint `/v1/admin/leaderboards`; backend
redirects are rejected and response size and request time are bounded.

The first view lists boards; each board exposes a paginated table of 50 entries.
Score moderation and audit-backed mutations are not implemented.

## Room reader and account operations

`PSN_ADMIN_MATCHMAKING_DATABASE_URL` connects a dedicated SELECT-only database
role to the Matchmaking database. Room reads use read-only transactions, a
five-second deadline and 50-row pages. Results omit join secrets, binary data
and network endpoints. Provision SELECT on `sessions` and `members` only.

Account cards support timed suspensions (up to 366 days) and session revocation.
Expiry runs every 15 seconds and after process startup. Revocation increments
the account epoch and invalidates stored sessions; existing connections detect
invalid credentials on their subsequent validation. Administrator accounts are
protected from these actions. Status changes, expiry, session revocation and
Plus writes are audited. Previous moderation history is migrated into the audit.

The overview includes CPU, RAM, filesystem free space, connected account counts,
in-game counts, and HTTP 4xx/5xx counters since process startup.

## Remaining work

Protocol diagnostics now distinguish XMPP TLS/stream features, signed Score
board policy, and Matching2 plain keepalive from authenticated gameplay.
`PSN_ADMIN_MATCHING_PROBE_ADDR` accepts only a literal loopback address and port.
The deployed adapter currently listens on `127.0.0.1:3478`, not port 3480.
A live keepalive reply was verified there; no room or authenticated session is
created. XMPP uses system CA roots and hostname verification. Score probes the
configured HTTPS host, verifies HMAC, and requires a configured registry board.
These probes do not establish successful login, persisted scores, or matchmaking.

Score moderation foundation: `POST /v1/admin/score/delete` requires a live admin
session and `PSN_ADMIN_SCORE_DATABASE_URL`. Input includes `title`, `board`,
`account`, `sub`, decimal-string `score`, RFC3339 `updated`, and nonempty `reason`.
The expected score and timestamp prevent deleting a newer submission. Install
`deploy/score-moderation.sql` in the Score database before enabling this endpoint.
Its security-definer function deletes exactly one composite key and writes the
authoritative `score_moderation_audit` in the same transaction. No direct delete
or audit mutation privileges should be granted to the admin connection role.
An uncertain response requires checking that audit before retrying.
`GET /v1/admin/score/entries?offset=0` returns up to 50 rows with the full key,
decimal-string score and original timestamp, without opaque game payloads.
The leaderboards section has a separate moderation form using this reader.
Deployment and successful HTTP integration acceptance remain pending.

The optional `deploy/registry-client.py` connects to a group-restricted systemd
socket (`psnreborn-registry.socket`). Its per-connection service calls the fixed
helper with only a validated service and generation ID. This preserves the main
server's `NoNewPrivileges=true`. Installation is not yet enabled on the VPS.
The socket adapter serializes individual installs with a nonblocking file lock;
it does not replace cross-process coordination of an entire registry transaction.
Helper, socket adapter, and configuration must be root-owned. The server needs a
private writable generation directory declared in its systemd sandbox. Production
apply/rollback acceptance remains pending.

Registry API wiring is opt-in with `PSN_GAME_REGISTRY`,
`PSN_GAME_REGISTRY_GENERATIONS` and `PSN_GAME_REGISTRY_HELPER`. GET/PUT
`/v1/admin/game-registry` requires an administrator. GET redacts passphrases;
PUT accepts `expected_generation`, `reason`, and `registry`, retaining existing
passphrases for existing services when their submitted value is empty. New
services require credentials. Startup restores pending operations before exposing
Discovery. The fixed helper example is `deploy/registry-helper.py`; it is not yet
installed or accepted on the VPS. Configure readiness against each actual adapter,
not only the shared database backend. End-to-end API apply tests and deployment
permission review remain required. The following coordinator notes describe its
implementation stages; API wiring now exists but production acceptance is open.

`internal/gameadmin` now provides an in-process generation coordinator: optimistic
generation checking, backend installation before Discovery publication, reverse
rollback including the failing backend, and recovery independent of request
cancellation. A failed rollback blocks further changes. This coordinator is not
yet wired to administrative endpoints or real backend adapters; persistent crash
recovery and audit-backed application remain required before production use.

Migration `026_game_registry_apply.sql` adds a persistent application journal,
one-pending-operation constraint, and atomic audit entries through DatabaseJournal.
The coordinator can restore pending operations on startup, including a crash after
Discovery publication but before completion was recorded. Startup recovery is not
yet wired into the server. PostgreSQL integration coverage runs under the existing
CI database environment; local runs without `PSN_DATABASE_URL` skip that test.

- Registry editing needs coordinated backend reloads. Maintenance switches are
  implemented per title and service: they change signed Discovery immediately
  and persist across restarts, without terminating existing matches.
- Score moderation still requires an audited backend mutation contract.
- OAuth creation/deletion, report reviews and news writes now have atomic audit
  entries. Account cards link to filtered action history and show suspension expiry.
- Diagnostics include the latest 100 HTTP errors (route patterns only) and explicit
  TCP checks of configured XMPP, Matching2 and Ranking routes. TCP success is not
  a TLS or application-protocol health result.
- Complete browser visual checks and live authenticated acceptance before deploy.

Fixture-only browser checks cover all 11 sections at 1440 and 390 px, including
leaderboard rows, navigation, JavaScript errors and horizontal overflow. These
checks do not establish live backend correctness.

UI references: https://linear.app and https://vercel.com/design. Reborn uses its
own graphite/olive palette and typography, without third-party UI scripts.
