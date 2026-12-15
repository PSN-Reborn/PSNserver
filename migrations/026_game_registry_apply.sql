-- Generation contents remain in private configuration storage, never in audit.
CREATE TABLE game_registry_apply (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id UUID NOT NULL REFERENCES users(id),
    reason TEXT NOT NULL CHECK (octet_length(reason) BETWEEN 1 AND 500),
    previous_generation TEXT NOT NULL,
    next_generation TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','applied','rolled_back')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    CHECK(previous_generation <> next_generation),
    CHECK((state='pending') = (finished_at IS NULL))
);
CREATE UNIQUE INDEX game_registry_single_pending ON game_registry_apply((1)) WHERE state='pending';
