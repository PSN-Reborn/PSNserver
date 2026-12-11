# Realtime protocol

`GET /v1/realtime` upgrades to WebSocket. Authenticate with `Authorization: Bearer <access token>` during the HTTP upgrade. Query-string tokens are rejected because URLs leak through logs and browser history.

Server events are JSON objects with integer `version`, string `type`, and optional `data`. Current connection event is `pong`; clients must send `{"type":"ping"}` at least once every 90 seconds. Server closes connections that send another message type, exceed the bounded write queue, or exceed the per-account limit of eight active sockets. Each socket has a 32-event bounded queue; slow consumers disconnect rather than grow memory.

Presence is process-local and reflects active authenticated WebSocket observations. Multiple sockets keep an account online until final disconnect. Presence is not persisted as a permanent boolean. Cross-process presence and friend/message notification fanout require a future shared broker or single-process deployment constraint.
