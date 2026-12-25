-- When a website session was last used, for the list its owner is shown.
-- Mirror of the sqlite file; see that file's header for design notes.

ALTER TABLE portal_session ADD COLUMN last_used_at timestamptz;
