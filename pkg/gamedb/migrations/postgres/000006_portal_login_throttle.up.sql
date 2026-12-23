-- A limit on guessing one account's password, kept in the database.
-- Mirror of the sqlite file; see that file's header for design notes.

CREATE TABLE portal_login_throttle (
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    failures INTEGER NOT NULL,
    last_failure_at timestamptz NOT NULL,
    locked_until timestamptz,
    PRIMARY KEY (account_id, scope)
);

CREATE TABLE portal_known_network (
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    first_seen_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, network)
);
