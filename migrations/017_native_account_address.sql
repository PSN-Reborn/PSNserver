ALTER TABLE users
    ADD COLUMN native_address_1 TEXT NOT NULL DEFAULT '',
    ADD COLUMN native_address_2 TEXT NOT NULL DEFAULT '',
    ADD COLUMN native_address_3 TEXT NOT NULL DEFAULT '',
    ADD COLUMN native_address_city TEXT NOT NULL DEFAULT '',
    ADD COLUMN native_address_province TEXT NOT NULL DEFAULT '',
    ADD COLUMN native_address_postal TEXT NOT NULL DEFAULT '';
