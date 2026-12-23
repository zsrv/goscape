-- A limit on guessing one account's password, kept in the database so it
-- holds across restarts and across every copy of the account service.
--
-- portal_login_throttle counts password attempts in a row that did not end in
-- a right password, for one account and one scope. A row is deleted when the
-- right password is given. Once failures reaches the configured threshold,
-- locked_until is set and attempts are refused, unchecked, until it passes;
-- each further failure sets a longer wait.
--
-- scope is what keeps this from being a way to lock a player out by knowing
-- a character name. '' is the one counter shared by every network the
-- account has never logged in from. A network the account HAS logged in from
-- (portal_known_network) gets a counter of its own, under its network key,
-- so guesses from elsewhere never close the door on the owner at home.
--
-- portal_known_network lists those networks: an address prefix (IPv4 /24,
-- IPv6 /64 unless configured otherwise) from which the right password was
-- given, on the website or in the game.

CREATE TABLE portal_login_throttle (
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    failures INTEGER NOT NULL,
    last_failure_at DATETIME NOT NULL,
    locked_until DATETIME,
    PRIMARY KEY (account_id, scope)
);

CREATE TABLE portal_known_network (
    account_id INTEGER NOT NULL REFERENCES portal_account(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    first_seen_at DATETIME NOT NULL,
    last_seen_at DATETIME NOT NULL,
    PRIMARY KEY (account_id, network)
);
