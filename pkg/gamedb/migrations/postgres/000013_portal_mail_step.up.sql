-- Two-factor login with a code by mail.
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_mail_step (
    account_id BIGINT PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    enabled_at timestamptz NOT NULL
);

CREATE TABLE portal_mail_code (
    account_id BIGINT PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    expires_at timestamptz NOT NULL
);
