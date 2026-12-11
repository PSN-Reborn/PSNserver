CREATE TABLE trophy_games (
    id TEXT PRIMARY KEY CHECK (id ~ '^[A-Z0-9][A-Z0-9_-]{2,31}$'),
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 160)
);

CREATE TABLE trophy_definitions (
    game_id TEXT NOT NULL REFERENCES trophy_games(id),
    trophy_id INTEGER NOT NULL CHECK (trophy_id BETWEEN 0 AND 65535),
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 160),
    grade TEXT NOT NULL CHECK (grade IN ('bronze', 'silver', 'gold', 'platinum')),
    PRIMARY KEY (game_id, trophy_id)
);

CREATE TABLE trophy_unlocks (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    game_id TEXT NOT NULL,
    trophy_id INTEGER NOT NULL,
    unlocked_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, game_id, trophy_id),
    FOREIGN KEY (game_id, trophy_id) REFERENCES trophy_definitions(game_id, trophy_id)
);
