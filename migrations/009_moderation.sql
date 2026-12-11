ALTER TABLE users ADD COLUMN administrator BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN account_epoch BIGINT NOT NULL DEFAULT 0;
ALTER TABLE oauth_authorization_codes ADD COLUMN account_epoch BIGINT NOT NULL DEFAULT 0;
ALTER TABLE oauth_device_grants ADD COLUMN account_epoch BIGINT;
UPDATE oauth_device_grants SET account_epoch=0 WHERE user_id IS NOT NULL;
ALTER TABLE oauth_device_grants ADD CHECK ((account_epoch IS NULL) = (user_id IS NULL));

CREATE TABLE moderation_actions (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id UUID NOT NULL REFERENCES users(id),
    target_id UUID NOT NULL REFERENCES users(id),
    previous_status TEXT NOT NULL,
    status TEXT NOT NULL,
    reason TEXT NOT NULL CHECK (octet_length(reason) BETWEEN 1 AND 500),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
