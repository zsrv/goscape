-- Questions that were answered by reading a whole table.

-- What was done to an account or a character: staff's view of it, a rename, a
-- deletion. An entry of an account that is deleted loses its actor.
CREATE INDEX idx_portal_audit_target ON portal_audit_log (target, id);
CREATE INDEX idx_portal_audit_actor ON portal_audit_log (actor_account_id);

-- Who is playing: a world that starts, the number of players on the website,
-- staff's list of worlds. Most characters are not in the game.
CREATE INDEX idx_account_login_playing ON account_login (profile, node_id) WHERE logged_in = 1;

-- The characters that were deleted lately, which the login service looks for
-- every hour.
CREATE INDEX idx_account_deleted ON account (deleted_at) WHERE deleted_at IS NOT NULL;

-- The sessions that are older than login.session_retention.
CREATE INDEX idx_session_login_time ON session (login_time);
