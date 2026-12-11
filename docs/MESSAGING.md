# Private messaging

`POST /v1/messages` accepts recipient_id, client_message_id (a client-generated UUID) and body (1–4096 bytes, non-whitespace). An active, unblocked friendship is required. The relationship transaction lock is shared with block and friendship removal. HTTP 201 means committed storage, not device delivery.

Retries use the same client_message_id. Identical content returns the original message with HTTP 200. Different content or recipient under that ID returns 409. Retry authorization still requires an unblocked friendship.

`GET /v1/messages/conversations/{user_id}?after={message_id}` returns at most 100 messages, ascending by message ID, involving only the authenticated account and that peer. Message IDs are decimal JSON strings to preserve 64-bit precision in JavaScript. Existing history remains accessible to both participants after a block or removal; those actions prevent new sends, not access to one's own retained correspondence.

`POST /v1/messages/{id}/read` records first read time, recipient only, idempotently. `GET /v1/messages/unread` returns the authenticated account's unread count.

Realtime delivery events and message rate limits are not implemented yet. No delivered status is claimed.
