ALTER TABLE users ADD COLUMN suspended_until TIMESTAMPTZ;
CREATE INDEX users_timed_suspensions ON users(suspended_until) WHERE status='suspended' AND suspended_until IS NOT NULL;
CREATE TABLE admin_audit (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id UUID REFERENCES users(id),
    target_id UUID REFERENCES users(id),
    action TEXT NOT NULL,
    reason TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX admin_audit_created ON admin_audit(created_at DESC, id DESC);
INSERT INTO admin_audit(actor_id,target_id,action,reason,created_at)
SELECT actor_id,target_id,'account.'||status,reason,created_at FROM moderation_actions;
