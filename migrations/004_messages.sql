CREATE TABLE messages (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id UUID NOT NULL REFERENCES users(id),
    recipient_id UUID NOT NULL REFERENCES users(id),
    client_message_id UUID NOT NULL,
    body TEXT NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 4096),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    read_at TIMESTAMPTZ,
    UNIQUE(sender_id,client_message_id),
    CHECK(sender_id <> recipient_id)
);
CREATE INDEX messages_conversation_idx ON messages(LEAST(sender_id,recipient_id),GREATEST(sender_id,recipient_id),id);
CREATE INDEX messages_unread_idx ON messages(recipient_id,id) WHERE read_at IS NULL;
