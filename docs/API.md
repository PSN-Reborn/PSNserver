# API

Implemented endpoints are defined in `api/openapi.yaml`:

- `GET /healthz`
- `GET /readyz`
- `GET /v1/status`
- `POST /v1/auth/register`
- `POST /v1/auth/login`
- `POST /v1/auth/logout`
- `GET /v1/profile`

Additional implemented routes (OpenAPI expansion pending):

- `PATCH /v1/profile`: display_name, description (500 bytes maximum), privacy (`public`, `friends`, `private`); atomic update.
- `GET /v1/users/search?q=prefix`: authenticated, up to 25 privacy-filtered results.
- `POST /v1/friends/requests`: online_id; creates one request per unordered pair, duplicates return 409.
- `GET /v1/friends/requests?direction=incoming|outgoing&after=uuid`: up to 100 rows ordered by ID.
- `POST /v1/friends/requests/{id}/accept`: recipient only; creates symmetric friendship.
- `DELETE /v1/friends/requests/{id}`: recipient rejects or sender cancels.
- `GET /v1/friends?after=uuid`: up to 100 friends ordered by ID.
- `DELETE /v1/friends/{user_id}`: removes both directions.
- `POST /v1/blocks/{user_id}`: blocks and removes requests/friendship transactionally.
- `DELETE /v1/blocks/{user_id}`: unblocks.
- `GET /v1/blocks?after=uuid`: up to 100 blocked users ordered by ID.
- `POST /v1/auth/refresh`: rotates refresh credential; replay revokes session family.
- `DELETE /v1/sessions`: revokes all authenticated user's sessions.
- `POST /v1/auth/password`: current_password and new_password; revokes all sessions including caller on success.

For UUID-ordered lists, request the next page using the last returned ID as `after`; stop at an empty page. Lists do not provide snapshot isolation across requests. Social realtime notifications remain unimplemented.

Bearer tokens belong in `Authorization: Bearer <token>`. Registration requires Online ID 3–16 characters, letter first, alphanumeric/underscore/hyphen, plus a 12–128 character password. Account and session errors do not expose sensitive database details.
