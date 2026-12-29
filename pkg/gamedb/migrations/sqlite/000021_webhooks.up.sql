-- Webhooks: the event feed (pkg/feed) sent to software, instead of software
-- asking for it. A team sets them up in the developer portal
-- (modules/developer) and modules/feed sends. The rules are in pkg/webhook and
-- pkg/apiaccess (webhooks.go).
--
-- developer_webhook: an address that one of an app's clients gets events at.
-- types are the kinds of events it wants, separated by spaces, or nothing for
-- all of them. secret is what deliveries are signed with. It is kept as it is
-- and not as a hash, because signing takes the secret itself; old_secret is
-- the one before it, which signs as well until old_until, so that a secret can
-- be changed without missing anything.
--
-- state is 'off', 'checking' (somebody asked for it to be turned on, and the
-- address has yet to show that it belongs to whoever has the secret) or 'on';
-- off_why is why it is off, a word that pkg/apiaccess knows. on_since is when
-- it was last turned on.
--
-- sent_to is the number of the last event it is done with (feed_event.seq),
-- nothing until it is turned on for the first time. batch_to is set while a
-- delivery has failed: the number of the last event that was in it, so that
-- the next attempt is the same delivery. problem says what went wrong last,
-- in words for the team; tries and failing_since are about the same failure.
-- due_at is when there may be another request to it.
--
-- feed_state.sender is the process that sends, of however many run, and
-- sender_until is how long it does so without saying that it is still there.

CREATE TABLE developer_webhook (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    client_id TEXT NOT NULL REFERENCES developer_client(client_id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    types TEXT NOT NULL,
    secret TEXT NOT NULL,
    old_secret TEXT NOT NULL DEFAULT '',
    old_until DATETIME,
    state TEXT NOT NULL CHECK (state IN ('off', 'checking', 'on')),
    off_why TEXT NOT NULL,
    on_since DATETIME,
    sent_to INTEGER,
    batch_to INTEGER,
    tries INTEGER NOT NULL DEFAULT 0,
    problem TEXT NOT NULL DEFAULT '',
    failing_since DATETIME,
    due_at DATETIME NOT NULL,
    delivered INTEGER NOT NULL DEFAULT 0,
    delivered_at DATETIME,
    created_at DATETIME NOT NULL,
    UNIQUE (client_id, url)
);

ALTER TABLE feed_state ADD COLUMN sender TEXT NOT NULL DEFAULT '';
ALTER TABLE feed_state ADD COLUMN sender_until DATETIME;
