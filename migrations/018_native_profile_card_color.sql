ALTER TABLE profiles ADD COLUMN native_card_color text
    CHECK (native_card_color ~ '^[0-9a-f]{16}$');
