-- The login that a character is in the game by: the id that its world gave it,
-- as in session.session_uuid. A world that takes a login back names it, so that
-- this does nothing to one that came after it. What it holds after the
-- character has left means nothing.
ALTER TABLE account_login ADD COLUMN session_uuid TEXT NOT NULL DEFAULT '';
