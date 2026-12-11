ALTER TABLE sessions ADD COLUMN refresh_expires_at TIMESTAMPTZ;

CREATE TABLE session_refresh_tokens (
    token_hash BYTEA PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    session_id UUID NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    consumed_at TIMESTAMPTZ
);
CREATE INDEX session_refresh_tokens_session_idx ON session_refresh_tokens(session_id);
