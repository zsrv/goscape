-- The name a portal account goes by outside the game: on the website, and in
-- software that shares the login. It is one of the account's characters,
-- which the owner picks. A character's name is unique and never given to
-- anybody else, so a name shown there belongs to the person who plays it.
--
-- A table of its own rather than a column of portal_account: portal_character
-- already points at portal_account, and the two would point at each other.

CREATE TABLE portal_display_name (
    account_id INTEGER PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    character_id INTEGER NOT NULL REFERENCES portal_character(id) ON DELETE CASCADE,
    chosen_at DATETIME NOT NULL
);
