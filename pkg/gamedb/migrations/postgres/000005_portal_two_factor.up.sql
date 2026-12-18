-- Two-factor login (TOTP) for portal accounts. Mirror of the sqlite
-- file; see that file's header for design notes.

CREATE TABLE portal_totp (
    account_id BIGINT PRIMARY KEY REFERENCES portal_account(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    last_step BIGINT NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    enabled_at timestamptz
);

CREATE TABLE portal_recovery_code (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    created_at timestamptz NOT NULL,
    used_at timestamptz,
    UNIQUE (account_id, code_hash)
);
