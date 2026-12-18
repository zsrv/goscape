-- Two-factor login (TOTP, RFC 6238) for portal accounts.
--
-- portal_totp holds one authenticator secret an account. A row with
-- enabled = 0 is a setup that was started and not confirmed yet; it does
-- nothing at login. last_step is the last 30-second step a code was
-- accepted for: a code for that step or an earlier one is refused, so a
-- code that was watched cannot be used a second time.
--
-- secret is the base32 secret, or "enc:v1:" + base64 when
-- account.two_factor.encryption_key is set.
--
-- portal_recovery_code holds the single-use codes that stand in for the
-- authenticator when it is lost. Only hashes are stored.

CREATE TABLE portal_totp (
    account_id INTEGER PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    last_step INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL,
    enabled_at DATETIME
);

CREATE TABLE portal_recovery_code (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    used_at DATETIME,
    UNIQUE (account_id, code_hash)
);
