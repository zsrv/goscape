-- OpenID Connect: other software logs people in with their portal account.
-- The software itself (its id, secret and addresses) is in the configuration,
-- account.oidc.clients; client_id here names an entry of that list.
--
-- portal_oidc_grant: the owner agreed that this software may be told who they
-- are. scope is what they agreed to, space-separated.
--
-- portal_oidc_code: an authorization code: good for a minute and once.
-- used_at is kept rather than the row deleted, so that a code that turns up a
-- second time is known for one that was stolen, and the token it gave out is
-- taken back.
--
-- portal_oidc_token: an access token, good for asking who the account is and
-- for nothing else.
--
-- Codes and tokens are stored as hashes, as sessions are.

CREATE TABLE portal_oidc_grant (
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    granted_at DATETIME NOT NULL,
    last_used_at DATETIME NOT NULL,
    PRIMARY KEY (account_id, client_id)
);

CREATE TABLE portal_oidc_code (
    code_hash TEXT PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    redirect_uri TEXT NOT NULL,
    scope TEXT NOT NULL,
    nonce TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    auth_time DATETIME NOT NULL,
    expires_at DATETIME NOT NULL,
    used_at DATETIME
);
CREATE INDEX idx_portal_oidc_code_account ON portal_oidc_code (account_id);

CREATE TABLE portal_oidc_token (
    token_hash TEXT PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    expires_at DATETIME NOT NULL
);
CREATE INDEX idx_portal_oidc_token_account ON portal_oidc_token (account_id);
CREATE INDEX idx_portal_oidc_token_code ON portal_oidc_token (code_hash);
