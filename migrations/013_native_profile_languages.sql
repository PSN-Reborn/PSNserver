ALTER TABLE profiles
    ADD COLUMN native_language1 smallint NOT NULL DEFAULT 1 CHECK (native_language1 BETWEEN 0 AND 99),
    ADD COLUMN native_language2 smallint CHECK (native_language2 BETWEEN 0 AND 99),
    ADD COLUMN native_language3 smallint CHECK (native_language3 BETWEEN 0 AND 99);
