CREATE TABLE oauth_clients (
    client_id TEXT PRIMARY KEY CHECK (client_id ~ '^[A-Za-z0-9._~-]{3,100}$'),
    client_secret_hash BYTEA,
    name TEXT NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 160),
    redirect_uris TEXT[] NOT NULL CHECK (cardinality(redirect_uris) BETWEEN 1 AND 20),
    allowed_scopes TEXT[] NOT NULL CHECK (cardinality(allowed_scopes) >= 1),
    public_client BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((public_client AND client_secret_hash IS NULL) OR
        (NOT public_client AND octet_length(client_secret_hash) IS NOT DISTINCT FROM 32))
);

ALTER TABLE sessions ADD COLUMN oauth_client_id TEXT REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    ADD COLUMN oauth_scopes TEXT[],
    ADD CHECK ((oauth_client_id IS NULL AND oauth_scopes IS NULL) OR
        (oauth_client_id IS NOT NULL AND oauth_scopes IS NOT NULL AND cardinality(oauth_scopes) >= 1));
CREATE INDEX sessions_oauth_client_idx ON sessions(oauth_client_id) WHERE oauth_client_id IS NOT NULL;

CREATE TABLE oauth_authorization_codes (
    code_hash BYTEA PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    redirect_uri TEXT NOT NULL,
    scope TEXT[] NOT NULL,
    code_challenge TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX oauth_codes_expiry_idx ON oauth_authorization_codes(expires_at);
