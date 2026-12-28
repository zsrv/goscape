-- The public event feed: what other software is told as it happens, such as
-- that a player has reached a new level. The rules are in pkg/feed; the login
-- service writes it and modules/feed serves it.
--
-- feed_event is the feed itself, kept for a week. seq is the order and is what
-- software goes on from, so it has to count up in the order in which events
-- become visible: it is not worked out by the database but taken from
-- feed_state inside the transaction that adds the events, which makes writers
-- wait for each other. origin_id is the id its sender gave the event, by which
-- one that is sent twice is known. at is when it happened and stored_at when
-- it came in. data is the part of the event that depends on its type, as JSON,
-- as it is served. account_id stays inside goscape: a player is named by the
-- public id and the name that the account row has when the feed is read.
--
-- feed_state has one row. last_seq is the last number given out, dropped_seq
-- the highest that is no longer kept: software that wants to go on from before
-- it has missed something. served_at is when a feed was last seen serving;
-- nothing is written down while there is none.
--
-- feed_farewell is a character that has been deleted and that the feed has not
-- said so about yet. It does at due_at, which is picked at random: characters
-- deleted together are one person's, and nobody is to learn that.
--
-- account.feed_hidden is set where the owner wants a character kept out.

ALTER TABLE account ADD COLUMN feed_hidden INTEGER NOT NULL DEFAULT 0;

CREATE TABLE feed_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    last_seq BIGINT NOT NULL,
    dropped_seq BIGINT NOT NULL,
    served_at timestamptz
);
INSERT INTO feed_state (id, last_seq, dropped_seq) VALUES (1, 0, 0);

CREATE TABLE feed_event (
    seq BIGINT PRIMARY KEY,
    origin_id TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL,
    account_id BIGINT NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    at timestamptz NOT NULL,
    stored_at timestamptz NOT NULL,
    data TEXT NOT NULL
);
CREATE INDEX idx_feed_event_account ON feed_event (account_id);

CREATE TABLE feed_farewell (
    account_id BIGINT PRIMARY KEY REFERENCES account(id) ON DELETE CASCADE,
    due_at timestamptz NOT NULL
);
