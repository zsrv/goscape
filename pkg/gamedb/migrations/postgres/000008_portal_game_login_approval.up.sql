-- A second factor for game logins: the networks an account may log in to
-- the game from, and the logins from elsewhere that wait for its owner.
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_trusted_network (
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    approved_at timestamptz NOT NULL,
    approved_via TEXT NOT NULL,
    last_used_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, network)
);

CREATE TABLE portal_login_approval (
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    address TEXT NOT NULL,
    character_name TEXT NOT NULL,
    token_hash TEXT,
    created_at timestamptz NOT NULL,
    last_attempt_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, network)
);
CREATE UNIQUE INDEX idx_portal_login_approval_token ON portal_login_approval (token_hash);
