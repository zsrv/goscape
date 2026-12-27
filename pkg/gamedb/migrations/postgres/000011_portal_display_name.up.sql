-- The name a portal account goes by outside the game.
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_display_name (
    account_id BIGINT PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    character_id BIGINT NOT NULL REFERENCES portal_character(id) ON DELETE CASCADE,
    chosen_at timestamptz NOT NULL
);
