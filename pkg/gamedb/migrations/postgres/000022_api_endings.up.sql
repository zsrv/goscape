-- How a version of an API comes to its end. An administrator announces it in
-- the developer portal (modules/developer), the APIs say so and in the end
-- stop answering (pkg/apiaccess, ending.go), and the account portal tells the
-- people whose software uses it (modules/account).
--
-- api_ending: a major version of one of our APIs that is deprecated, from
-- deprecated_at on. api is the API as the developer portal's addresses have
-- it ("hiscores"), version the number in its paths (1 for /v1). From ends_at
-- on it answers nothing. That can be put off until retired_at is set, which is
-- for good. instead is what to use in its place, for people to read, and page
-- the address of what the developer portal says about it. A version without a
-- row here is one that nobody is ending.
--
-- api_ending_told: what a lead of a team that uses it was told last: which
-- end, and how close it was then (pkg/apiaccess, Notice).

CREATE TABLE api_ending (
    api TEXT NOT NULL,
    version INTEGER NOT NULL,
    deprecated_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    instead TEXT NOT NULL,
    page TEXT NOT NULL,
    retired_at timestamptz,
    PRIMARY KEY (api, version)
);

CREATE TABLE api_ending_told (
    api TEXT NOT NULL,
    version INTEGER NOT NULL,
    account_id BIGINT NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    ends_at timestamptz NOT NULL,
    notice INTEGER NOT NULL,
    PRIMARY KEY (api, version, account_id),
    FOREIGN KEY (api, version) REFERENCES api_ending (api, version) ON DELETE CASCADE
);
CREATE INDEX idx_api_ending_told_account ON api_ending_told (account_id);
