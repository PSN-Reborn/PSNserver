# Trophy synchronization

Trophy metadata is server-owned and must be loaded into `trophy_games` and `trophy_definitions` by an administrator or future catalog import. Server does not claim Sony authenticity.

On the PSN Reborn VPS, `NPWR05636_00` was loaded from the English `TROP_01.SFM`
inside the locally installed Minecraft `NPUB31419` trophy archive. PostgreSQL
returned 94 definitions: 50 bronze, 32 silver, 11 gold and 1 platinum. This
loads catalog metadata only. No Minecraft unlock was created by the import.

`POST /v1/trophies/{game}/sync` accepts up to 100 unlocks with integer `trophy_id` and RFC3339 `unlocked_at`. Unknown definitions reject entire transaction. Existing `(user,game,trophy)` rows remain unchanged, making offline retries idempotent. Future timestamps beyond five minutes are rejected. Response reports inserted and existing counts.

`GET /v1/trophies/{game}?after={trophy_id}` returns catalog entries, per-user unlock timestamps, and summary counts. It returns up to 100 rows after cursor. Trophy identifiers are validated against definitions. Users can only read their own unlock records through this endpoint.
