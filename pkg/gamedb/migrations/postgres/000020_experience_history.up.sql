-- How players' experience grew, hour by hour. The rules are in pkg/experience;
-- the login service writes it down, from what the worlds report, and
-- modules/playerdata shows a player's to the apps they agreed to.
--
-- experience_hour is what a player gained in one skill in one hour. hour counts
-- the hours since 1970 began, in UTC. gained and total are tenths of a point,
-- as the game counts; total and level are those after the last gain of the
-- hour, which was at last_at.
--
-- experience_source is a run of a world that has reported, with the number of
-- its last report: one that comes twice, because the answer to the first time
-- was lost, is known by it and counts once.
--
-- experience_state has one row. served_at is when the history was last seen
-- being served; nothing is written down while nobody serves it.

CREATE TABLE experience_hour (
    account_id BIGINT NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    profile TEXT NOT NULL,
    hour BIGINT NOT NULL,
    skill TEXT NOT NULL,
    gained BIGINT NOT NULL,
    total BIGINT NOT NULL,
    level INTEGER NOT NULL,
    last_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, profile, hour, skill)
);
CREATE INDEX idx_experience_hour_hour ON experience_hour (hour);

CREATE TABLE experience_source (
    id TEXT PRIMARY KEY,
    last_batch BIGINT NOT NULL,
    seen_at timestamptz NOT NULL
);

CREATE TABLE experience_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    served_at timestamptz
);
INSERT INTO experience_state (id) VALUES (1);
