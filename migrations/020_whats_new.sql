CREATE TABLE whats_new_news (
    id INTEGER GENERATED ALWAYS AS IDENTITY (START WITH 1900100000) PRIMARY KEY,
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 160),
    body TEXT NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 8000),
    image_png BYTEA NOT NULL CHECK (octet_length(image_png) BETWEEN 1 AND 716800),
    published_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by UUID NOT NULL REFERENCES users(id)
);
CREATE INDEX whats_new_news_published_idx ON whats_new_news (published_at DESC, id DESC) WHERE published_at IS NOT NULL;
