# Realtime protocol

`GET /v1/realtime` upgrades to WebSocket. Use a first-party `Authorization: Bearer <access token>` header and negotiate `psn-reborn.v1`. Server checks `Origin` against request host when supplied. Native WebSocket clients can set the authorization header; browser WebSocket APIs cannot set it directly. Do not pass credentials in the URL.

Server sends text JSON frames with integer `version` (currently `1`), string `type`, and `data` (`null` for `ready`, `{"id":"…"}` for resource events). Events: `ready`, `message.received`, `friend.requested`, `friend.accepted`. Notification delivery is best-effort; fetch persisted state through HTTP after reconnecting.

Server sends WebSocket Ping frames every 20 seconds. Respond with WebSocket Pong frames. Client application frames are not supported. Server revalidates access tokens before notifications and heartbeats. Reconnect using the new access token after refresh.

Limits: eight connections per account, 256 upgrade or open connections per process, 32 queued events per connection. Slow consumers disconnect. `GET /v1/presence/{id}` reports process-local connection presence to the account itself and eligible friends; private profiles and blocks hide presence from other users.
