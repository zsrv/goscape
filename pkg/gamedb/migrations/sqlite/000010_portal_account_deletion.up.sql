-- Deleting a portal account, asked for by its owner.
--
-- portal_account_deletion is the request: the account stays as it is until
-- due_at, and the owner can take the request back until then. reminded_at is
-- when the owner was mailed that the day is near. The row goes with the
-- account.
--
-- portal_burned_identity is what stays of a linked account (a Discord user,
-- say) once the portal account it vouched for is deleted: a hash, by which
-- the same identity is recognised if it is offered again, and nothing that
-- says whose it was. Without it, deleting an account would be a way to have
-- the same Discord user vouch for another one (see the UNIQUE constraints of
-- portal_identity, 000003).
--
-- account.deleted_at marks a character whose owner's account was deleted. The
-- row stays: it keeps the name from being given to somebody else, and a ban
-- on record. The login service, which has the save files, deletes the
-- character's when it sees the mark.

CREATE TABLE portal_account_deletion (
    account_id INTEGER PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    requested_at DATETIME NOT NULL,
    due_at DATETIME NOT NULL,
    reminded_at DATETIME
);
CREATE INDEX idx_portal_account_deletion_due ON portal_account_deletion (due_at);

CREATE TABLE portal_burned_identity (
    provider TEXT NOT NULL,
    user_hash TEXT NOT NULL,
    burned_at DATETIME NOT NULL,
    PRIMARY KEY (provider, user_hash)
);

ALTER TABLE account ADD COLUMN deleted_at DATETIME;
