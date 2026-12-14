CREATE TABLE native_message_reports (
    message_id BIGINT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    reason TEXT NOT NULL CHECK (octet_length(reason) BETWEEN 1 AND 128),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_at TIMESTAMPTZ,
    reviewer_id UUID REFERENCES users(id),
    decision TEXT CHECK (decision IN ('dismissed', 'actioned')),
    review_note TEXT CHECK (octet_length(review_note) BETWEEN 1 AND 500),
    CHECK (num_nonnulls(reviewed_at, reviewer_id, decision, review_note) IN (0, 4))
);
CREATE INDEX native_message_reports_pending_idx ON native_message_reports (created_at, message_id) WHERE reviewed_at IS NULL;
