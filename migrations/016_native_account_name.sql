ALTER TABLE users
    ADD COLUMN native_first_name TEXT NOT NULL DEFAULT '' CHECK (octet_length(native_first_name) <= 32),
    ADD COLUMN native_last_name TEXT NOT NULL DEFAULT '' CHECK (octet_length(native_last_name) <= 32);
