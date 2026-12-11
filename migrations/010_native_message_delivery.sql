CREATE TABLE native_message_delivery (
    message_id BIGINT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE
);
