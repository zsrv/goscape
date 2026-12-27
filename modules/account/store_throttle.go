package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// maxKnownNetworks bounds portal_known_network per account: the networks
// most recently logged in from are kept, older ones forgotten.
const maxKnownNetworks = 32

// KnownNetwork reports whether the account has logged in from network.
func (s *Store) KnownNetwork(ctx context.Context, accountID int64, network string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT 1 FROM portal_known_network WHERE account_id = ? AND network = ?`), accountID, network).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("account: known network: %w", err)
	}
	return true, nil
}

// TouchKnownNetwork records a login from network at now, and forgets the
// account's oldest networks beyond maxKnownNetworks. It reports whether the
// account had logged in before, and never from there.
func (s *Store) TouchKnownNetwork(ctx context.Context, accountID int64, network string, now time.Time) (newPlace bool, err error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_known_network SET last_seen_at = ? WHERE account_id = ? AND network = ?`),
		now, accountID, network)
	if err != nil {
		return false, fmt.Errorf("account: touch known network: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, nil
	}
	res, err = s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_known_network (account_id, network, first_seen_at, last_seen_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (account_id, network) DO NOTHING`), accountID, network, now, now)
	if err != nil {
		return false, fmt.Errorf("account: add known network: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 { // of two logins at once, one adds it
		var known int
		if err := s.db.QueryRowContext(ctx, s.db.Rebind(
			`SELECT COUNT(*) FROM portal_known_network WHERE account_id = ?`), accountID).Scan(&known); err != nil {
			return false, fmt.Errorf("account: count known networks: %w", err)
		}
		newPlace = known > 1
	}
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_known_network
		 WHERE account_id = ? AND network NOT IN (
		     SELECT network FROM portal_known_network
		     WHERE account_id = ? ORDER BY last_seen_at DESC LIMIT ?)`),
		accountID, accountID, maxKnownNetworks); err != nil {
		return newPlace, fmt.Errorf("account: prune known networks: %w", err)
	}
	return newPlace, nil
}

// LoginThrottleState returns the counter for (account, scope): how many
// attempts in a row have not ended in the right password, and until when
// attempts are refused (zero when they are not).
func (s *Store) LoginThrottleState(ctx context.Context, accountID int64, scope string) (failures int, lockedUntil time.Time, err error) {
	var until sql.NullTime
	err = s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT failures, locked_until FROM portal_login_throttle WHERE account_id = ? AND scope = ?`),
		accountID, scope).Scan(&failures, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, nil
	}
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("account: login throttle state: %w", err)
	}
	if until.Valid {
		lockedUntil = until.Time
	}
	return failures, lockedUntil, nil
}

// ReserveLoginAttempt counts one password attempt for (account, scope) at
// now, before the password is looked at, and reports its place in the run
// of attempts. ok is false when the account is in a wait: then nothing is
// counted and the password must not be checked.
//
// The attempt that brings the count to the threshold is counted by the
// very statement that sets the wait, so of any number of requests sent
// at once exactly one gets through; the wait it sets is the shortest one,
// which ExtendLoginLock lengthens once the password has turned out wrong.
// ClearLoginThrottle undoes the count when it turns out right.
//
// The statements are deliberately plain (no CASE over parameters, no
// RETURNING): they have to mean the same on SQLite and on PostgreSQL.
func (s *Store) ReserveLoginAttempt(ctx context.Context, accountID int64, scope string, t LoginThrottleConfig, now time.Time) (failures int, ok bool, err error) {
	wrap := func(err error) error { return fmt.Errorf("account: reserve login attempt: %w", err) }

	// A run nobody has added to for ResetAfter is over.
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_login_throttle
		 WHERE account_id = ? AND scope = ? AND last_failure_at <= ?
		   AND (locked_until IS NULL OR locked_until <= ?)`),
		accountID, scope, now.Add(-t.ResetAfter), now); err != nil {
		return 0, false, wrap(err)
	}

	firstWait := now.Add(t.delay(t.Threshold))
	current := func() (int, error) {
		n, _, err := s.LoginThrottleState(ctx, accountID, scope)
		return n, err
	}
	// Each pass tries, in order: the attempt that reaches the threshold,
	// an attempt below it, the first attempt of a run. A pass in which
	// none applies means another request changed the row in between;
	// three passes are far more than that needs.
	for range 3 {
		res, err := s.db.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_login_throttle
			 SET failures = failures + 1, last_failure_at = ?, locked_until = ?
			 WHERE account_id = ? AND scope = ?
			   AND (locked_until IS NULL OR locked_until <= ?)
			   AND failures + 1 >= ?`),
			now, firstWait, accountID, scope, now, t.Threshold)
		if err != nil {
			return 0, false, wrap(err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			failures, err := current()
			return failures, err == nil, err
		}

		res, err = s.db.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_login_throttle
			 SET failures = failures + 1, last_failure_at = ?
			 WHERE account_id = ? AND scope = ?
			   AND (locked_until IS NULL OR locked_until <= ?)
			   AND failures + 1 < ?`),
			now, accountID, scope, now, t.Threshold)
		if err != nil {
			return 0, false, wrap(err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			failures, err := current()
			return failures, err == nil, err
		}

		var wait sql.NullTime
		if t.Threshold <= 1 {
			wait = sql.NullTime{Time: firstWait, Valid: true}
		}
		res, err = s.db.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_login_throttle (account_id, scope, failures, last_failure_at, locked_until)
			 VALUES (?, ?, 1, ?, ?)
			 ON CONFLICT (account_id, scope) DO NOTHING`),
			accountID, scope, now, wait)
		if err != nil {
			return 0, false, wrap(err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return 1, true, nil
		}

		// The row is there and neither update took it: it is in a wait,
		// unless another request moved it between the statements.
		_, until, err := s.LoginThrottleState(ctx, accountID, scope)
		if err != nil {
			return 0, false, err
		}
		if until.After(now) {
			return 0, false, nil
		}
	}
	return 0, false, nil
}

// ExtendLoginLock lengthens the wait of (account, scope) to until. It never
// shortens one.
func (s *Store) ExtendLoginLock(ctx context.Context, accountID int64, scope string, until time.Time) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_login_throttle SET locked_until = ?
		 WHERE account_id = ? AND scope = ? AND (locked_until IS NULL OR locked_until < ?)`),
		until, accountID, scope, until); err != nil {
		return fmt.Errorf("account: extend login wait: %w", err)
	}
	return nil
}

// ClearLoginThrottle ends the run of (account, scope): the right password
// was given.
func (s *Store) ClearLoginThrottle(ctx context.Context, accountID int64, scope string) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_login_throttle WHERE account_id = ? AND scope = ?`), accountID, scope); err != nil {
		return fmt.Errorf("account: clear login throttle: %w", err)
	}
	return nil
}

// ClearAllLoginThrottles ends every run of the account, whatever network it
// was counted for: its password has been replaced.
func (s *Store) ClearAllLoginThrottles(ctx context.Context, accountID int64) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_login_throttle WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: clear login throttles: %w", err)
	}
	return nil
}
