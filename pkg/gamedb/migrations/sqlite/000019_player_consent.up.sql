-- What players let other people's software see of their characters. The rules
-- are in pkg/apiaccess (consent.go); the account portal asks the players
-- (modules/account), and the software is what is registered in the developer
-- portal.
--
-- developer_redirect: the addresses that people may be sent back to from the
-- account portal, with an answer that is meant for the software alone. One
-- that is not here is never gone to.
--
-- player_consent: the owner of a character lets a client see something of it,
-- and what (scope). player_id is the character's public id (account.public_id),
-- or in the test environment that of a made-up one, which has no row anywhere.
-- Each character is a consent of its own, so that nobody learns from goscape
-- which characters are one person's. last_used_at is when the client last got a
-- token for it: a consent that is not used for a while is over.
--
-- player_consent_code: what the software exchanges for its tokens, good for a
-- minute and once. used_at is kept rather than the row deleted, so that a code
-- that turns up twice is known, and what it gave out is taken back.
--
-- player_consent_token: what the software gets a new access token with, for as
-- long as the consent lasts. The access tokens themselves are in
-- developer_token, with the consent they are for; a client's own tokens have
-- none there.
--
-- Codes and tokens are stored as hashes.

CREATE TABLE developer_redirect (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    client_id TEXT NOT NULL REFERENCES developer_client(client_id) ON DELETE CASCADE,
    uri TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    UNIQUE (client_id, uri)
);

CREATE TABLE player_consent (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    client_id TEXT NOT NULL REFERENCES developer_client(client_id) ON DELETE CASCADE,
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    player_id TEXT NOT NULL,
    scope TEXT NOT NULL,
    granted_at DATETIME NOT NULL,
    last_used_at DATETIME NOT NULL,
    UNIQUE (client_id, account_id, player_id)
);
CREATE INDEX idx_player_consent_account ON player_consent (account_id);

CREATE TABLE player_consent_code (
    code_hash TEXT PRIMARY KEY,
    consent_id INTEGER NOT NULL REFERENCES player_consent(id) ON DELETE CASCADE,
    redirect_uri TEXT NOT NULL,
    scope TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    expires_at DATETIME NOT NULL,
    used_at DATETIME
);
CREATE INDEX idx_player_consent_code_consent ON player_consent_code (consent_id);

CREATE TABLE player_consent_token (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash TEXT NOT NULL UNIQUE,
    consent_id INTEGER NOT NULL REFERENCES player_consent(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    scope TEXT NOT NULL,
    created_at DATETIME NOT NULL
);
CREATE INDEX idx_player_consent_token_consent ON player_consent_token (consent_id);
CREATE INDEX idx_player_consent_token_code ON player_consent_token (code_hash);

ALTER TABLE developer_token ADD COLUMN consent_token_id INTEGER REFERENCES player_consent_token(id) ON DELETE CASCADE;
CREATE INDEX idx_developer_token_consent ON developer_token (consent_token_id);
