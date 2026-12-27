-- Two-factor login with a code by mail, for people without an authenticator
-- app.
--
-- portal_mail_step: the account's logins are asked for a mailed code. The row
-- being there is what turns it on. An account has this or an authenticator
-- (portal_totp, 000005), never both: turning the app on removes the row.
--
-- portal_mail_code: the one code an account can use now. It is deleted by
-- being used, and replaced by asking for another.

CREATE TABLE portal_mail_step (
    account_id INTEGER PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    enabled_at DATETIME NOT NULL
);

CREATE TABLE portal_mail_code (
    account_id INTEGER PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    expires_at DATETIME NOT NULL
);
