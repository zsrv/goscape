-- Mailboxes that have vouched for an account (gate.providers: email).
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_mailbox (
    mailbox_hash TEXT PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    claimed_at timestamptz NOT NULL
);
CREATE INDEX idx_portal_mailbox_account ON portal_mailbox (account_id);
