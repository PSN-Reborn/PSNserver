# API

Implemented endpoints are defined in `api/openapi.yaml`:

- `GET /healthz`
- `GET /readyz`
- `GET /v1/status`
- `POST /v1/auth/register`
- `POST /v1/auth/login`
- `POST /v1/auth/logout`
- `GET /v1/profile`

Bearer tokens belong in `Authorization: Bearer <token>`. Registration requires Online ID 3–16 characters, letter first, alphanumeric/underscore/hyphen, plus a 12–128 character password. Account and session errors do not expose sensitive database details.
