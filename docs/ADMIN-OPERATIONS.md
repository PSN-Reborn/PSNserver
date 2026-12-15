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

## Remaining work

- Room inspection requires an administrative read contract in Matching2.
- Registry editing and maintenance switches need coordinated backend reloads.
- Timed suspensions and explicit session revocation need audited operations.
- Extend the audit beyond account status changes to all administrative writes.
- Add disk statistics, error aggregates, and independent service probes.
- Complete browser visual checks and live authenticated acceptance before deploy.

UI references: https://linear.app and https://vercel.com/design. Reborn uses its
own graphite/olive palette and typography, without third-party UI scripts.
