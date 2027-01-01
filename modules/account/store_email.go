package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// SetPendingEmailChange records that the account asked to move to newEmail
// and will prove it with the token whose hash is tokenHash, within ttl. An
// earlier request of the account is replaced.
func (s *Store) SetPendingEmailChange(ctx context.Context, accountID int64, newEmail, tokenHash string, ttl time.Duration) error {
	newEmail = NormalizeEmail(newEmail)
	now := time.Now().UTC()
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_email_change WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: replace email change: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_email_change (account_id, new_email, token_hash, expires_at, created_at)
			 VALUES (?, ?, ?, ?, ?)`), accountID, newEmail, tokenHash, now.Add(ttl), now); err != nil {
			return fmt.Errorf("account: record email change: %w", err)
		}
		return nil
	})
}

// PendingEmailChange returns the address the account has asked to move to
// and not yet confirmed, or "" when there is no such request in force.
func (s *Store) PendingEmailChange(ctx context.Context, accountID int64) (string, error) {
	var email string
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT new_email FROM portal_email_change WHERE account_id = ? AND expires_at > ?`),
		accountID, time.Now().UTC()).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("account: pending email change: %w", err)
	}
	return email, nil
}

// CancelEmailChange drops the account's unconfirmed request, if any.
func (s *Store) CancelEmailChange(ctx context.Context, accountID int64) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_email_change WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: cancel email change: %w", err)
	}
	return nil
}

// ApplyEmailChange carries out the request the token was mailed for: the
// account's address becomes the new one, and counts as verified, since the
// link was read at it. What the old address could still get into the account
// with ends (endAccess). The request is used up either way.
//
// It returns ErrNotFound for a token that matches no request in force, and
// ErrEmailTaken when another account has the address by now (nothing is
// changed then).
func (s *Store) ApplyEmailChange(ctx context.Context, tokenHash string) (accountID int64, oldEmail, newEmail string, err error) {
	now := time.Now().UTC()
	taken := false
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, s.db.Rebind(
			`SELECT account_id, new_email FROM portal_email_change WHERE token_hash = ? AND expires_at > ?`),
			tokenHash, now).Scan(&accountID, &newEmail)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("account: email change lookup: %w", err)
		}
		if err := tx.QueryRowContext(ctx, s.db.Rebind(
			`SELECT email FROM portal_account WHERE id = ?`), accountID).Scan(&oldEmail); err != nil {
			return fmt.Errorf("account: email change: current address: %w", err)
		}
		// The address may have been registered by somebody else since the
		// request was made. It is looked up first rather than left to the
		// UNIQUE constraint: a failed statement ends a PostgreSQL
		// transaction, and the request still has to be used up in this one.
		var other int64
		err = tx.QueryRowContext(ctx, s.db.Rebind(
			`SELECT id FROM portal_account WHERE email = ? AND id <> ?`), newEmail, accountID).Scan(&other)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("account: email change: address lookup: %w", err)
		}
		taken = err == nil
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_email_change WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: email change: use up request: %w", err)
		}
		if taken {
			return nil
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_account SET email = ?, email_verified = 1, updated_at = ? WHERE id = ?`),
			newEmail, now, accountID); err != nil {
			if gamedb.IsUniqueViolation(err) {
				// Registered between the lookup and the update.
				return ErrEmailTaken
			}
			return fmt.Errorf("account: email change: %w", err)
		}
		return s.endAccess(ctx, tx, accountID)
	})
	if err != nil {
		return 0, "", "", err
	}
	if taken {
		return 0, "", "", ErrEmailTaken
	}
	return accountID, oldEmail, newEmail, nil
}
