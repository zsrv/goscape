-- When a website session was last used, for the list its owner is shown
-- under Settings. expires_at does not say: it is the last use plus the idle
-- lifetime until the absolute lifetime cuts it short, and both are settings.
--
-- NULL is a session from before this migration that has not been used since;
-- readers take created_at instead.

ALTER TABLE portal_session ADD COLUMN last_used_at DATETIME;
