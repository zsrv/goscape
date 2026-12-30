-- Characters can be given another name (pkg/charname has the rules).
--
-- account.username is the name a character has now. What a character has done
-- hangs on account.id, and what other software knows it by is
-- account.public_id; both stay when the name changes.
--
-- account.save_name is what its save files are called, without the ending, in
-- every profile's folder. NULL, as for nearly everybody, means that it is the
-- username. A character that is renamed keeps the files it has, under the name
-- they have. Whoever is given a name that somebody's files still go by has
-- theirs called by its public id.
--
-- former_name is the names that characters had. Until held_until nobody else
-- can have the name, and what still arrives under it (a ban, a save that was
-- held up) is taken for the character that had it. NULL: nobody can ever have
-- the name again, the character that had it included.

ALTER TABLE account ADD COLUMN save_name TEXT;
CREATE UNIQUE INDEX idx_account_save_name ON account (save_name);

CREATE TABLE former_name (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id INTEGER NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    given_up_at DATETIME NOT NULL,
    held_until DATETIME
);
CREATE INDEX idx_former_name_name ON former_name (name);
CREATE INDEX idx_former_name_account ON former_name (account_id);
