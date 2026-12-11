# Authentication and sessions

Registration and login currently use JSON over the local HTTP API. Passwords are 12–128 bytes, salted with 16 random bytes, and hashed with Argon2id (64 MiB, 3 iterations, 2 lanes, 32-byte output). Two concurrent password operations cap hashing memory; this concurrency bound is not a complete rate limiter.

Login returns an opaque access token, refresh token, session ID, Bearer token type and access lifetime in seconds. Access lifetime defaults to 15 minutes. Neither raw credential is stored in PostgreSQL; SHA-256 verifiers are stored instead. Access credentials use the Authorization header, never query parameters or cookies.

`POST /v1/auth/refresh` accepts `{"refresh_token":"..."}`. Each successful refresh consumes its verifier and returns new access and refresh credentials. Old access credentials become invalid immediately. Refresh expiry is fixed at 30 days from login; rotation does not extend it. Reusing a consumed refresh credential revokes the complete session family. Clients must serialize refresh attempts and log in again after an ambiguous lost refresh response rather than retrying an old credential.

`POST /v1/auth/logout` revokes the supplied access token's session. `DELETE /v1/sessions` revokes all the authenticated user's sessions. Suspended and banned users cannot authenticate or refresh. Session creation checks account status and password hash under an account row lock to avoid issuing credentials after concurrent password changes.

Email verification, password reset, password changes, scoped application grants and OAuth authorization flows remain incomplete. Current client_id is metadata, not a verified client registration. Do not treat these endpoints as a complete OAuth server.
