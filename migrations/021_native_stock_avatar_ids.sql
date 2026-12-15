-- Older Reborn versions stored WWS_A selections 1–40 by CDN filename.
-- The native picker uses 101–140 for WWS_A and 1–40 for WWS_J.
UPDATE profiles
SET native_avatar_id = native_avatar_id + 100
WHERE native_avatar_id BETWEEN 1 AND 40;
