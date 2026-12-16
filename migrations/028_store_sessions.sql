CREATE TABLE store_sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_epoch bigint NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX store_sessions_expiry_idx ON store_sessions (expires_at);
