CREATE TABLE game_maintenance (
    title_id TEXT NOT NULL,
    service TEXT NOT NULL CHECK (service IN ('matching','ranking')),
    enabled BOOLEAN NOT NULL,
    reason TEXT NOT NULL,
    updated_by UUID NOT NULL REFERENCES users(id),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY(title_id,service)
);
