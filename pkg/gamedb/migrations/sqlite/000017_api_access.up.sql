-- What the software registered in the developer portal may use, and how much
-- of it it does. The rules are in pkg/apiaccess; the decisions are made in
-- the developer portal (modules/developer).
--
-- developer_grant: the app may use a permission ("hiscores:read") in
-- production, per_minute requests a minute. reviewed is 0 while nobody has
-- looked at it: such apps share one more limit between them. The test
-- environment is open to every app and has no rows here.
--
-- developer_request: a team asks for a permission, or for a higher limit than
-- they have. An app has one for each permission: a new one takes the place of
-- the answered one before it.
--
-- developer_token: what an app shows to an API, given out by the account
-- portal for one of its secrets and gone with that secret. It is stored as a
-- hash.
--
-- developer_usage: what an app has asked for, by the day (UTC). refused is
-- what was over its limit and is not in requests.
--
-- developer_app.paused_at is set while an administrator has the app stopped,
-- and pause_reason is what its team is told. developer_secret.last_used_at is
-- when a token was last given out for the secret, to the minute.

ALTER TABLE developer_app ADD COLUMN paused_at DATETIME;
ALTER TABLE developer_app ADD COLUMN pause_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE developer_secret ADD COLUMN last_used_at DATETIME;

CREATE TABLE developer_grant (
    app_id INTEGER NOT NULL REFERENCES developer_app(id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    per_minute INTEGER NOT NULL CHECK (per_minute > 0),
    reviewed INTEGER NOT NULL DEFAULT 0,
    granted_at DATETIME NOT NULL,
    PRIMARY KEY (app_id, permission)
);

CREATE TABLE developer_request (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    app_id INTEGER NOT NULL REFERENCES developer_app(id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    per_minute INTEGER NOT NULL CHECK (per_minute > 0),
    purpose TEXT NOT NULL,
    created_by INTEGER REFERENCES portal_account(id) ON DELETE SET NULL,
    created_at DATETIME NOT NULL,
    decision TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'approved', 'declined')),
    answer TEXT NOT NULL DEFAULT '',
    decided_at DATETIME,
    UNIQUE (app_id, permission)
);
CREATE INDEX idx_developer_request_creator ON developer_request (created_by);

CREATE TABLE developer_token (
    token_hash TEXT PRIMARY KEY,
    secret_id INTEGER NOT NULL REFERENCES developer_secret(id) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    expires_at DATETIME NOT NULL
);
CREATE INDEX idx_developer_token_secret ON developer_token (secret_id);

CREATE TABLE developer_usage (
    client_id TEXT NOT NULL REFERENCES developer_client(client_id) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    day TEXT NOT NULL,
    requests INTEGER NOT NULL,
    refused INTEGER NOT NULL,
    PRIMARY KEY (client_id, permission, day)
);
CREATE INDEX idx_developer_usage_day ON developer_usage (day);
