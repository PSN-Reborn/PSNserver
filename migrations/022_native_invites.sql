ALTER TABLE messages ADD COLUMN native_invite TEXT
    CHECK (native_invite IS NULL OR octet_length(native_invite) BETWEEN 1 AND 8192);
