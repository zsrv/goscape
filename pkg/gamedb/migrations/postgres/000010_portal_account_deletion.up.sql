-- Deleting a portal account, asked for by its owner.
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_account_deletion (
    account_id BIGINT PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    requested_at timestamptz NOT NULL,
    due_at timestamptz NOT NULL,
    reminded_at timestamptz
);
CREATE INDEX idx_portal_account_deletion_due ON portal_account_deletion (due_at);

CREATE TABLE portal_burned_identity (
    provider TEXT NOT NULL,
    user_hash TEXT NOT NULL,
    burned_at timestamptz NOT NULL,
    PRIMARY KEY (provider, user_hash)
);

ALTER TABLE account ADD COLUMN deleted_at timestamptz;
