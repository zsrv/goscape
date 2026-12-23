-- A change of a portal account's email address that waits to be confirmed
-- from the new address.
--
-- One row per account: asking again replaces the earlier request. The row
-- holds the hash of the token mailed to new_email, like portal_token does for
-- its links; it needs a table of its own because the link has to carry the
-- address it is for. A password change or reset deletes the row: whoever
-- asked for the change may no longer be the one who knows the password.

CREATE TABLE portal_email_change (
    account_id INTEGER PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    new_email TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL
);
