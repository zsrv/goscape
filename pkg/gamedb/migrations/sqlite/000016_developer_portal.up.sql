-- The developer portal (modules/developer): software of other people that
-- uses goscape's APIs, and who looks after it.
--
-- developer_team owns everything. personal_account_id is set on the team that
-- everybody has for themselves; it has no other members and goes with the
-- account. Any other team belongs to its members: when one of them deletes
-- their account the team stays with the rest (see modules/developer/tidy.go
-- for a team that is left without a lead, or without anybody).
--
-- developer_invitation: a link that lets one person into a team. Its token is
-- stored as a hash. It goes when it is used, and with the account of whoever
-- made it.
--
-- developer_app is a piece of software. It has one developer_client for each
-- environment ("test", "production"): the id it will show to the APIs there.
--
-- developer_secret: a client's secrets, stored as hashes; hint is the last
-- few characters, by which people tell two of them apart. slot is what bounds
-- them to two at a time, which is as many as it takes to change one without
-- stopping the software that uses it.
--
-- public_id is what a row is called outside the database: in addresses,
-- forms and the audit log.

CREATE TABLE developer_team (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    personal_account_id INTEGER UNIQUE REFERENCES portal_account(id) ON DELETE CASCADE,
    created_at DATETIME NOT NULL
);

CREATE TABLE developer_member (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    team_id INTEGER NOT NULL REFERENCES developer_team(id) ON DELETE CASCADE,
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('lead', 'member')),
    joined_at DATETIME NOT NULL,
    UNIQUE (team_id, account_id)
);
CREATE INDEX idx_developer_member_account ON developer_member (account_id);

CREATE TABLE developer_invitation (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    team_id INTEGER NOT NULL REFERENCES developer_team(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL CHECK (role IN ('lead', 'member')),
    created_by INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    created_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL
);
CREATE INDEX idx_developer_invitation_team ON developer_invitation (team_id);
CREATE INDEX idx_developer_invitation_creator ON developer_invitation (created_by);

CREATE TABLE developer_app (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    team_id INTEGER NOT NULL REFERENCES developer_team(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    homepage TEXT NOT NULL DEFAULT '',
    created_by INTEGER REFERENCES portal_account(id) ON DELETE SET NULL,
    created_at DATETIME NOT NULL
);
CREATE INDEX idx_developer_app_team ON developer_app (team_id);
CREATE INDEX idx_developer_app_creator ON developer_app (created_by);

CREATE TABLE developer_client (
    client_id TEXT PRIMARY KEY,
    app_id INTEGER NOT NULL REFERENCES developer_app(id) ON DELETE CASCADE,
    environment TEXT NOT NULL CHECK (environment IN ('test', 'production')),
    UNIQUE (app_id, environment)
);

CREATE TABLE developer_secret (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    client_id TEXT NOT NULL REFERENCES developer_client(client_id) ON DELETE CASCADE,
    slot INTEGER NOT NULL CHECK (slot IN (1, 2)),
    secret_hash TEXT NOT NULL UNIQUE,
    hint TEXT NOT NULL,
    created_by INTEGER REFERENCES portal_account(id) ON DELETE SET NULL,
    created_at DATETIME NOT NULL,
    UNIQUE (client_id, slot)
);
CREATE INDEX idx_developer_secret_creator ON developer_secret (created_by);
