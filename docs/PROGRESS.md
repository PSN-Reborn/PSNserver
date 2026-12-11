# Progress

## Verified on GitHub Actions

Commit `84d2f8a` passed:

- [CI 48867124936](https://github.com/PSN-Reborn/PSNserver/actions/runs/48867124936): formatting, `go vet`, race-enabled PostgreSQL integration tests, and Docker Compose migration/readiness.
- [Build 48867125112](https://github.com/PSN-Reborn/PSNserver/actions/runs/48867125112): Windows x64, Linux x64, and Linux arm64 binaries.
- [Release smoke 48867124932](https://github.com/PSN-Reborn/PSNserver/actions/runs/48867124932): native Windows x64, Linux x64, and Linux arm64 archive startup against PostgreSQL. Windows also exercised registration, login, and profile lookup. Publication skipped on the branch run.

No local Go commands ran.

## Implemented and exercised

- [x] PostgreSQL migrations through 009, schema checks, registration, profiles, privacy, and Online IDs.
- [x] Argon2id, opaque bearer credentials, concurrent refresh replay handling, password changes, and session revocation.
- [x] Friends, blocks, messaging, WebSocket delivery, presence, and trophy sync with rollback and idempotency checks.
- [x] PKCE code exchange, scoped access, refresh, revocation, client administration, and RFC 8628 polling and consent APIs.
- [x] Email verification and password recovery token consumption, replay rejection, and session revocation.
- [x] Account moderation, audit rows, health/readiness, loopback metrics, and structured logs.
- [x] Windows portable ZIP and Linux archives, PowerShell helpers, Docker image, and Compose.

## Operational limits and remaining verification

- [ ] Verify live SMTP delivery using deployment credentials. Recovery integration tests insert token verifiers to exercise consumption without contacting an external mail system.
- [x] Publish [v0.1.0-rc.1](https://github.com/PSN-Reborn/PSNserver/releases/tag/v0.1.0-rc.1); [tagged build and smoke](https://github.com/PSN-Reborn/PSNserver/actions/runs/48867566535) passed and SHA-256 matched all three downloaded archives.
- [x] [CI for `da229fa`](https://github.com/PSN-Reborn/PSNserver/actions/runs/48869381764) passed with browser PKCE consent and SMTP transport over a runner-local TLS fixture with certificate validation (without external provider credentials).
- [x] [CI for `014ce54`](https://github.com/PSN-Reborn/PSNserver/actions/runs/48869756236) passed delegated route isolation and invalidation of access and refresh when a scope is removed from the client allowlist. [Cross-build](https://github.com/PSN-Reborn/PSNserver/actions/runs/48869756303) and [archive smoke](https://github.com/PSN-Reborn/PSNserver/actions/runs/48869756381) passed.
- [x] [CI for `da26b38`](https://github.com/PSN-Reborn/PSNserver/actions/runs/48870021425) passed expanded endpoint checks for health, readiness, metrics, email-disabled behavior, blocks, friend acceptance/rejection, and authenticated API isolation. [Build](https://github.com/PSN-Reborn/PSNserver/actions/runs/48870021462) and [release smoke](https://github.com/PSN-Reborn/PSNserver/actions/runs/48870021338) passed.
- [x] Published stable [v0.1.0](https://github.com/PSN-Reborn/PSNserver/releases/tag/v0.1.0) at `28694a6`. [Tagged CI](https://github.com/PSN-Reborn/PSNserver/actions/runs/48870635571) and [tagged packaging, Windows/Linux smoke, and publication](https://github.com/PSN-Reborn/PSNserver/actions/runs/48870635704) passed. Independently downloaded all three archives and matched SHA-256 values against the published manifest.
- [x] Gateway resource and native country discovery registration at `3a00e43` passed [CI](https://github.com/PSN-Reborn/PSNserver/actions/runs/48886182681), [cross-build](https://github.com/PSN-Reborn/PSNserver/actions/runs/48886182728), and [archive smoke](https://github.com/PSN-Reborn/PSNserver/actions/runs/48886182801). These runs do not exercise an actual console.
- [x] Public HTTPS readiness: issued a Let's Encrypt certificate for `psn.lcereborn.xyz`, enabled Nginx on TCP 443, and verified `200 {"status":"ready"}` both directly at the origin and through public DNS.
- [x] HTTPS persistence: certificate renewal timer active; TCP 443 rule persisted in `/etc/iptables/rules.v4` through `netfilter-persistent`.
- [x] Ubuntu native deployment: artifact `cb2bca3` SHA-256 `E9BD5E5A8386919B263EC4F3A74A9DBABD748F1AD973A58CF5B70EB8C405DC28` installed. Ed25519 ticket key is root-owned and readable by `psnreborn`; public TLS cert is copied to service-readable files. Nginx proxies HTTPS to backend TLS; XMPP TLS listens on `:5223`.
- [x] Deployment smoke: local XMPP TLS certificate verification passed for `psn.lcereborn.xyz`; public `https://psn.lcereborn.xyz/readyz` returned `200`; HTTP returned `308` HTTPS redirect.
- [x] Native public smoke: HTTPS TTL `200`, clock `/nav/auth` `200`, country discovery `200`, update-list `200`, public XMPP TLS `:5223` negotiated TLS 1.3, and public `/metrics` returned `404`. Invalid native credentials returned native `X-I-5-Status: NG; reason=14`.
- [ ] Verify native XMB routing, trust, clock sync and sign-in on an authorized console. See [XMB wire compatibility](XMB.md).
- [ ] Run authorized XMB acceptance in OpenPak Pier. See [acceptance gates and evidence table](RPCS3-ACCEPTANCE.md). No run against PSN Reborn has completed.
- [x] Pier test host prepared with nightly Windows artifact and authorized PS3 firmware 4.93. All nine PUP entries passed an independent HMAC check with the public key. Pier still reported `Hash check failed` with that key configured, before XMB boot.
- [x] Pier ran the original RPCS3-extracted `vsh.self` offline with a local external key file. A responsive Vulkan window confirmed execution; mounted firmware paths and network acceptance remain unverified.
- [x] Native XMPP stream replay (ticket SASL, resource bind, and roster) passed in [CI for `3e02ebe`](https://github.com/PSN-Reborn/PSNserver/actions/runs/48891332567). [Build](https://github.com/PSN-Reborn/PSNserver/actions/runs/48891332643) and [archive smoke](https://github.com/PSN-Reborn/PSNserver/actions/runs/48891332499) passed.
- [x] [CI](https://github.com/PSN-Reborn/PSNserver/actions/runs/48893718701), [Build](https://github.com/PSN-Reborn/PSNserver/actions/runs/48893718788), and [archive smoke](https://github.com/PSN-Reborn/PSNserver/actions/runs/48893718671) passed for `631858f` with signed discovery, XMPP friend subscriptions, presence, and text delivery. This does not establish XMB acceptance.
- [x] Hosted CI and packaging for native account/profile/trophy layers: [CI `11dfed3`](https://github.com/PSN-Reborn/PSNserver/actions/runs/48889976910), [Build](https://github.com/PSN-Reborn/PSNserver/actions/runs/48889976897), and [Release](https://github.com/PSN-Reborn/PSNserver/actions/runs/48889977005) passed. Tests run through PostgreSQL integration and race checks; no console acceptance claim.
- [ ] Complete request/response schema and security coverage for every route.
- Device consent UI lives at configured `PSN_DEVICE_VERIFICATION_URI`; this repository supplies consent APIs. Realtime presence and delivery are single-process and best-effort.
