-- Mailboxes that have vouched for an account (gate.providers: email).
--
-- An account may create characters on the strength of its verified email
-- address alone, and one mailbox answers to many addresses: anything after a
-- "+" in the first part is ignored by most providers, and dots by some. The
-- hash is of the address with all that taken out, so one mailbox vouches for
-- one account, as one Discord user does (portal_identity, 000003). A row
-- stays when the account changes its address, and goes with the account.

CREATE TABLE portal_mailbox (
    mailbox_hash TEXT PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    claimed_at DATETIME NOT NULL
);
CREATE INDEX idx_portal_mailbox_account ON portal_mailbox (account_id);
