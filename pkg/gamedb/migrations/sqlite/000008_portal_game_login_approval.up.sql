-- A second factor for game logins: the networks an account may log in to
-- the game from, and the logins from elsewhere that wait for its owner.
--
-- The game client sends a character name and a password and nothing else, so
-- the second factor cannot be asked for at the login screen. Instead the
-- owner approves the PLACE a game login comes from, on the website (which
-- has the second factor) or by a link mailed to the account's address, and
-- the game then lets that network in on the password alone.
--
-- portal_trusted_network is not portal_known_network (000006). A known
-- network is one the right password was given from; it only decides which
-- counter a wrong password is counted on. A trusted network is one the owner
-- approved with something besides the password.
--
-- A network is an address prefix, as in 000006 (account.network).

CREATE TABLE portal_trusted_network (
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    approved_at DATETIME NOT NULL,
    approved_via TEXT NOT NULL,
    last_used_at DATETIME NOT NULL,
    PRIMARY KEY (account_id, network)
);

-- One row per (account, network) a refused game login came from, until it is
-- approved, refused or lapses. token_hash is set when a link was mailed that
-- can approve it (accounts without two-factor login).
CREATE TABLE portal_login_approval (
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    address TEXT NOT NULL,
    character_name TEXT NOT NULL,
    token_hash TEXT,
    created_at DATETIME NOT NULL,
    last_attempt_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL,
    PRIMARY KEY (account_id, network)
);
CREATE UNIQUE INDEX idx_portal_login_approval_token ON portal_login_approval (token_hash);
