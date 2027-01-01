package account

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/moderation"
)

// ErrIdentityBurned is a third-party identity that vouched for an account
// that has been deleted since.
var ErrIdentityBurned = errors.New("account: identity vouched for a deleted account")

// burnedIdentityHash is how an identity is remembered after its account is
// deleted. It has to come out the same each time, so there is no salt of its
// own; that a provider's user ids can be tried one after the other is
// answered with a slow hash instead. The parameters are part of what is
// stored: changing them forgets every identity burned before.
func burnedIdentityHash(provider, providerUserID string) string {
	return hex.EncodeToString(argon2.IDKey([]byte(provider+":"+providerUserID), []byte("goscape burned identity 1"), 2, 64*1024, 1, 32))
}

// identityBurned reports whether the identity vouched for an account that
// has been deleted.
func (s *Store) identityBurned(ctx context.Context, provider, providerUserID string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT 1 FROM portal_burned_identity WHERE provider = ? AND user_hash = ?`),
		provider, burnedIdentityHash(provider, providerUserID)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("account: burned identity lookup: %w", err)
	}
	return true, nil
}

// RequestDeletion records that the account is to be deleted at due. A
// request that is there already stands as it is. reminded says that no
// reminder is wanted.
func (s *Store) RequestDeletion(ctx context.Context, accountID int64, now, due time.Time, reminded bool) error {
	var r sql.NullTime
	if reminded {
		r = sql.NullTime{Time: now.UTC(), Valid: true}
	}
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_account_deletion (account_id, requested_at, due_at, reminded_at)
		 VALUES (?, ?, ?, ?) ON CONFLICT (account_id) DO NOTHING`), accountID, now.UTC(), due.UTC(), r); err != nil {
		return fmt.Errorf("account: request deletion: %w", err)
	}
	return nil
}

// DeletionDue returns when the account is to be deleted; the zero time means
// nobody asked for it.
func (s *Store) DeletionDue(ctx context.Context, accountID int64) (time.Time, error) {
	var due time.Time
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT due_at FROM portal_account_deletion WHERE account_id = ?`), accountID).Scan(&due)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, fmt.Errorf("account: deletion lookup: %w", err)
	}
	return due, nil
}

// CancelDeletion takes the request back and reports whether there was one.
func (s *Store) CancelDeletion(ctx context.Context, accountID int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_account_deletion WHERE account_id = ?`), accountID)
	if err != nil {
		return false, fmt.Errorf("account: cancel deletion: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// pendingDeletion is a request to delete an account.
type pendingDeletion struct {
	AccountID int64
	Email     string
	Due       time.Time
}

func (s *Store) deletionsWhere(ctx context.Context, where string, args ...any) ([]pendingDeletion, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT d.account_id, a.email, d.due_at FROM portal_account_deletion d
		 JOIN portal_account a ON a.id = d.account_id
		 WHERE `+where+` ORDER BY d.due_at`), args...)
	if err != nil {
		return nil, fmt.Errorf("account: deletions: %w", err)
	}
	defer rows.Close()
	var out []pendingDeletion
	for rows.Next() {
		var d pendingDeletion
		if err := rows.Scan(&d.AccountID, &d.Email, &d.Due); err != nil {
			return nil, fmt.Errorf("account: deletions: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DueDeletions lists the accounts whose time is up at now.
func (s *Store) DueDeletions(ctx context.Context, now time.Time) ([]pendingDeletion, error) {
	return s.deletionsWhere(ctx, `d.due_at <= ?`, now.UTC())
}

// ClaimDeletionReminders lists the accounts that are deleted before until,
// have time left at now and have not been reminded, and marks them reminded:
// each is returned once, whoever asks.
func (s *Store) ClaimDeletionReminders(ctx context.Context, now, until time.Time) ([]pendingDeletion, error) {
	all, err := s.deletionsWhere(ctx, `d.reminded_at IS NULL AND d.due_at > ? AND d.due_at <= ?`, now.UTC(), until.UTC())
	if err != nil {
		return nil, err
	}
	var mine []pendingDeletion
	for _, d := range all {
		res, err := s.db.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_account_deletion SET reminded_at = ? WHERE account_id = ? AND reminded_at IS NULL`), now.UTC(), d.AccountID)
		if err != nil {
			return mine, fmt.Errorf("account: claim deletion reminder: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			mine = append(mine, d)
		}
	}
	return mine, nil
}

// UnclaimDeletionReminder has a reminder that could not be sent be claimed
// again.
func (s *Store) UnclaimDeletionReminder(ctx context.Context, accountID int64) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_account_deletion SET reminded_at = NULL WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: unclaim deletion reminder: %w", err)
	}
	return nil
}

// DeleteAccount deletes an account whose time is up, and what the game has
// about its characters. It reports false, and deletes nothing, when there is
// no request that is due: the owner took it back, or another account service
// was faster.
//
// What stays, and why:
//
//   - the game's `account` row of each character: its name, so that nobody
//     else is given it, and a ban or mute, which is on the character. The row
//     loses its staff level and is marked deleted;
//   - a hash of each identity that vouched for the account;
//   - the audit log's entries about the account, without their details, which
//     is where addresses are; and the entries about its characters, which are
//     the bans and mutes, without the reasons that staff wrote down. Both go
//     with the log's own retention.
//
// Everything else the portal has hangs on the portal_account row and goes
// with it. The save files are the login service's to delete: it goes by
// account.deleted_at.
func (s *Store) DeleteAccount(ctx context.Context, accountID int64, now time.Time) (bool, error) {
	now = now.UTC()
	ids, err := s.IdentitiesByAccount(ctx, accountID)
	if err != nil {
		return false, err
	}
	// Outside the transaction: each takes a moment on purpose.
	hashes := make([]string, len(ids))
	for i, id := range ids {
		hashes[i] = burnedIdentityHash(id.Provider, id.ProviderUserID)
	}
	tables := []string{"session", "account_login", "hiscore", "hiscore_large", "experience_hour", "friendlist", "ignorelist"}
	// The log of login attempts, with addresses. Nothing writes it any more
	// and not every revision has had it, but an older database may hold rows.
	if ok, err := s.db.HasTable(ctx, "login"); err != nil {
		return false, err
	} else if ok {
		tables = append(tables, "login")
	}
	deleted := false
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		exec := func(what, q string, args ...any) (int64, error) {
			res, err := tx.ExecContext(ctx, s.db.Rebind(q), args...)
			if err != nil {
				return 0, fmt.Errorf("account: delete account: %s: %w", what, err)
			}
			n, _ := res.RowsAffected()
			return n, nil
		}
		// Claims the request; from here on it cannot be taken back.
		if n, err := exec("request", `DELETE FROM portal_account_deletion WHERE account_id = ? AND due_at <= ?`, accountID, now); err != nil || n == 0 {
			return err
		}
		// Holds off a character being created now (CreateCharacter starts
		// with the same row), and one created before is in the list below.
		if _, err := exec("account", `UPDATE portal_account SET status = ?, updated_at = ? WHERE id = ?`, StatusDisabled, now, accountID); err != nil {
			return err
		}
		const mine = `(SELECT game_account_id FROM portal_character WHERE account_id = ?)`
		if _, err := exec("characters",
			`UPDATE account SET password = ?, registration_ip = '', staff_mod_level = 0, deleted_at = ? WHERE id IN `+mine,
			SentinelGamePassword, now, accountID); err != nil {
			return err
		}
		// Before their rows are gone, by which the entries are found.
		if err := s.forgetReasons(ctx, tx, accountID); err != nil {
			return err
		}
		// The event feed says that they are gone, each at a time of its own.
		rows, err := tx.QueryContext(ctx, s.db.Rebind(`SELECT game_account_id FROM portal_character WHERE account_id = ?`), accountID)
		if err != nil {
			return fmt.Errorf("account: delete account: characters: %w", err)
		}
		defer rows.Close()
		var chars []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return fmt.Errorf("account: delete account: characters: %w", err)
			}
			chars = append(chars, id)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("account: delete account: characters: %w", err)
		}
		for _, id := range chars {
			if err := feed.Deleted(ctx, s.db, tx, id, now); err != nil {
				return err
			}
		}
		for _, table := range tables {
			if _, err := exec(table, `DELETE FROM `+table+` WHERE account_id IN `+mine, accountID); err != nil {
				return err
			}
		}
		if _, err := exec("friends' lists", `DELETE FROM friendlist WHERE friend_account_id IN `+mine, accountID); err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := exec("identities", `INSERT INTO portal_burned_identity (provider, user_hash, burned_at)
				VALUES (?, ?, ?) ON CONFLICT (provider, user_hash) DO NOTHING`, id.Provider, hashes[i], now); err != nil {
				return err
			}
		}
		if _, err := exec("audit log", `UPDATE portal_audit_log SET details = '' WHERE target = ?`, accountTarget(accountID)); err != nil {
			return err
		}
		if _, err := exec("audit log", `INSERT INTO portal_audit_log (action, target, details, created_at) VALUES ('account.delete', ?, '', ?)`,
			accountTarget(accountID), now); err != nil {
			return err
		}
		if _, err := exec("account", `DELETE FROM portal_account WHERE id = ?`, accountID); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	return deleted && err == nil, err
}

// forgetReasons takes what staff wrote out of the audit log's entries about
// the characters of an account.
func (s *Store) forgetReasons(ctx context.Context, tx *sql.Tx, accountID int64) error {
	rows, err := tx.QueryContext(ctx, s.db.Rebind(`SELECT id, details FROM portal_audit_log
		WHERE target IN (SELECT 'character:' || username FROM portal_character WHERE account_id = ?)`), accountID)
	if err != nil {
		return fmt.Errorf("account: delete account: reasons: %w", err)
	}
	defer rows.Close()
	without := map[int64]string{}
	for rows.Next() {
		var id int64
		var details string
		if err := rows.Scan(&id, &details); err != nil {
			return fmt.Errorf("account: delete account: reasons: %w", err)
		}
		if d := moderation.WithoutReason(details); d != details {
			without[id] = d
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("account: delete account: reasons: %w", err)
	}
	for id, details := range without {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE portal_audit_log SET details = ? WHERE id = ?`), details, id); err != nil {
			return fmt.Errorf("account: delete account: reasons: %w", err)
		}
	}
	return nil
}
