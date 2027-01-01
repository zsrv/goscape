package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SetPassword gives the account another password, and ends with it what was
// begun with the old one; see endAccess.
func (s *Store) SetPassword(ctx context.Context, accountID int64, phc string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return s.setPassword(ctx, tx, accountID, phc, "") })
}

// ResetPassword is SetPassword for whoever holds a link that was mailed for
// it, which is used up. The link was read at the account's address, which
// counts as verified with that. It returns ErrNotFound for a link that matches
// none in force.
func (s *Store) ResetPassword(ctx context.Context, tokenHash, phc string) (accountID int64, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// Used up by whoever gets to change the row, so that of two at once one
		// finds nothing.
		err := tx.QueryRowContext(ctx, s.db.Rebind(
			`SELECT account_id FROM portal_token WHERE purpose = ? AND token_hash = ? AND used_at IS NULL AND expires_at > ?`),
			TokenPurposeResetPassword, tokenHash, time.Now().UTC()).Scan(&accountID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("account: reset link: %w", err)
		}
		res, err := tx.ExecContext(ctx, s.db.Rebind(`DELETE FROM portal_token WHERE token_hash = ?`), tokenHash)
		if err != nil {
			return fmt.Errorf("account: use up reset link: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return s.setPassword(ctx, tx, accountID, phc, `, email_verified = 1`)
	})
	if err != nil {
		return 0, err
	}
	return accountID, nil
}

// DropUnverifiedPassword takes the password away from an account whose address
// nobody has verified, and with it every link that was mailed. It changes
// nothing for an account that has been verified meanwhile.
func (s *Store) DropUnverifiedPassword(ctx context.Context, accountID int64, none string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_account SET password_hash = ?, updated_at = ? WHERE id = ? AND email_verified = 0`), none, time.Now().UTC(), accountID)
		if err != nil {
			return fmt.Errorf("account: drop password: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return s.endAccess(ctx, tx, accountID)
	})
}

func (s *Store) setPassword(ctx context.Context, tx *sql.Tx, accountID int64, phc, more string) error {
	res, err := tx.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_account SET password_hash = ?, updated_at = ?`+more+` WHERE id = ?`), phc, time.Now().UTC(), accountID)
	if err != nil {
		return fmt.Errorf("account: set password: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// A change of address that was asked for under the old password: resetting
	// the password is what the old address is told to do when its owner did not
	// ask for the change.
	if _, err := tx.ExecContext(ctx, s.db.Rebind(`DELETE FROM portal_email_change WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: drop email change: %w", err)
	}
	return s.endAccess(ctx, tx, accountID)
}

// endAccess ends everything that gets somebody into the account, or is about
// to, without the password or the address it has from now on: every session,
// what other software was given on them, logins that wait for a second factor
// or for a place to be approved, and every link that was mailed.
//
// Links are among it because more than one may be on its way: whoever reads an
// account's old mailbox, or has read it, could take the account back with an
// older one after its owner has set a new password or moved to a new address.
func (s *Store) endAccess(ctx context.Context, tx *sql.Tx, accountID int64) error {
	for _, table := range []string{"portal_session", "portal_oidc_code", "portal_oidc_token", "portal_token", "portal_mail_code", "portal_login_approval"} {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`DELETE FROM `+table+` WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: end access, %s: %w", table, err)
		}
	}
	return nil
}
