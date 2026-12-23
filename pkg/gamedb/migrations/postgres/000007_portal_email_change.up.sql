-- A change of a portal account's email address that waits to be confirmed
-- from the new address. Mirror of the sqlite file; see that file's header.

CREATE TABLE portal_email_change (
    account_id BIGINT PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    new_email TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL
);
