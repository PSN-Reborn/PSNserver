ALTER TABLE users
    ADD COLUMN native_scex_opt_in boolean NOT NULL DEFAULT false,
    ADD COLUMN native_affiliates_opt_in boolean NOT NULL DEFAULT false;
