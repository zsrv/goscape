-- The id a character goes by outside goscape.
--
-- account.id counts up, so it tells how many characters there are and which
-- came first, and it is what everything inside goscape is keyed by: it stays
-- inside. A name may be changed by its owner one day. public_id is what
-- an API gives other software to remember a character by: a random UUID that
-- says nothing, is the character's for good, and is never given to another.
-- It stays on the row when the character is deleted.
--
-- The database makes it, not the code that creates a character, because
-- several programs create them, and some may be older than this column. SQLite
-- takes no such default on a column that is added later, hence the trigger;
-- PostgreSQL has a default.

ALTER TABLE account ADD COLUMN public_id TEXT;

UPDATE account SET public_id = lower(
    hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
    substr('89ab', 1 + (random() & 3), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6)));

CREATE UNIQUE INDEX idx_account_public_id ON account (public_id);

CREATE TRIGGER account_public_id AFTER INSERT ON account WHEN NEW.public_id IS NULL
BEGIN
    UPDATE account SET public_id = lower(
        hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
        substr('89ab', 1 + (random() & 3), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6)))
    WHERE id = NEW.id;
END;
