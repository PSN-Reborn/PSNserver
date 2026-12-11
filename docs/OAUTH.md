# OAuth 2.0

OAuth endpoints use authorization-code flow with mandatory PKCE S256. A client must be registered in `oauth_clients`; registration is administrative data and is not exposed publicly. Redirect URIs require exact matching. HTTPS is required except loopback `127.0.0.1` and `::1` clients.

Browser clients navigate to `GET /v1/oauth/authorize` with `client_id`, `redirect_uri`, `response_type=code`, `scope`, `state`, `code_challenge`, and `code_challenge_method=S256`. Server displays registered client, callback, and requested permissions. GET cannot approve a grant. User submits account credentials and an explicit decision through the same-origin form. Client must validate returned `state` before exchanging the code.

`POST /v1/oauth/authorize` accepts JSON containing `client_id`, exact `redirect_uri`, `response_type: "code"`, space-separated `scope`, `state`, `code_challenge`, `code_challenge_method: "S256"`, and explicit `approve: true|false`. Request requires existing Bearer session. Approval redirects with one-use code; denial redirects with `access_denied`.

`POST /v1/oauth/token` requires `application/x-www-form-urlencoded`. It supports `grant_type=authorization_code` and `grant_type=refresh_token`. Confidential clients authenticate with HTTP Basic client credentials. Public clients omit secret and still require PKCE. Authorization codes expire after 60 seconds and are atomically consumed. OAuth sessions retain client and scopes; refresh tokens rotate and replay revokes session family.

Delegated permissions are limited to these routes:

| Scope | Permissions |
| --- | --- |
| `profile` | Read own profile |
| `friends` | List friends and friend requests; read visible presence |
| `messages` | Send, read conversation history and unread count, mark received messages read |
| `trophies` | Read own trophy data and sync unlocks |

Other protected routes, including WebSocket upgrade and all account, moderation, and client management actions, require first-party credentials. Each delegated request checks both the session's granted scopes and the current client allowlist.
