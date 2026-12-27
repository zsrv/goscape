-- OpenID Connect: other software logs people in with their portal account.
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_oidc_grant (
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    granted_at timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, client_id)
);

CREATE TABLE portal_oidc_code (
    code_hash TEXT PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    redirect_uri TEXT NOT NULL,
    scope TEXT NOT NULL,
    nonce TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    auth_time timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz
);
CREATE INDEX idx_portal_oidc_code_account ON portal_oidc_code (account_id);

CREATE TABLE portal_oidc_token (
    token_hash TEXT PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX idx_portal_oidc_token_account ON portal_oidc_token (account_id);
CREATE INDEX idx_portal_oidc_token_code ON portal_oidc_token (code_hash);
