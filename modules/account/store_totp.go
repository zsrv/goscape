package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// ErrTwoFactorEnabled is returned when a setup is started for an account
// that already has two-factor login turned on.
var ErrTwoFactorEnabled = errors.New("account: two-factor login is already enabled")

// TwoFactor is an account's authenticator row. Secret is in its stored
// form (see secretBox).
type TwoFactor struct {
	Secret   string
	Enabled  bool
	LastStep int64
}

func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("account: begin tx: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("account: commit: %w", err)
	}
	return nil
}

// TwoFactor returns the account's authenticator row, or ErrNotFound.
func (s *Store) TwoFactor(ctx context.Context, accountID int64) (*TwoFactor, error) {
	var (
		tf      TwoFactor
		enabled int
	)
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT secret, enabled, last_step FROM portal_totp WHERE account_id = ?`), accountID).
		Scan(&tf.Secret, &enabled, &tf.LastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account: fetch two-factor: %w", err)
	}
	tf.Enabled = enabled == 1
	return &tf, nil
}

// SetPendingTwoFactor stores a secret that is not confirmed yet, in place
// of any earlier one that was not confirmed either. It never touches a
// secret that is in use: ErrTwoFactorEnabled.
func (s *Store) SetPendingTwoFactor(ctx context.Context, accountID int64, storedSecret string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_totp WHERE account_id = ? AND enabled = 0`), accountID); err != nil {
			return fmt.Errorf("account: clear pending two-factor: %w", err)
		}
		_, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_totp (account_id, secret, enabled, last_step, created_at)
			 VALUES (?, ?, 0, 0, ?)`), accountID, storedSecret, time.Now().UTC())
		if gamedb.IsUniqueViolation(err) {
			return ErrTwoFactorEnabled
		}
		if err != nil {
			return fmt.Errorf("account: store pending two-factor: %w", err)
		}
		return nil
	})
}

// EnableTwoFactor turns a pending secret on, in place of codes by mail where
// the account had those (mailstep.go), records the step of the code
// that confirmed it (that code cannot be used again), and stores the
// recovery codes. ErrNotFound when there is no pending secret.
func (s *Store) EnableTwoFactor(ctx context.Context, accountID, step int64, codeHashes []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_totp SET enabled = 1, last_step = ?, enabled_at = ?
			 WHERE account_id = ? AND enabled = 0`), step, time.Now().UTC(), accountID)
		if err != nil {
			return fmt.Errorf("account: enable two-factor: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_mail_step WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: replace mail step: %w", err)
		}
		return s.replaceRecoveryCodes(ctx, tx, accountID, codeHashes)
	})
}

// AdvanceTwoFactorStep records that a code for step was accepted. It
// reports false when a code for that step or a later one was accepted
// already: the WHERE clause is what makes a code single-use when two
// requests carry it at once.
func (s *Store) AdvanceTwoFactorStep(ctx context.Context, accountID, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_totp SET last_step = ?
		 WHERE account_id = ? AND enabled = 1 AND last_step < ?`), step, accountID, step)
	if err != nil {
		return false, fmt.Errorf("account: advance two-factor step: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// DeleteTwoFactor turns two-factor login off, whichever kind it is: the
// secret and every recovery code go. Nothing to delete is not an error.
func (s *Store) DeleteTwoFactor(ctx context.Context, accountID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_mail_step WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: delete mail step: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_totp WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: delete two-factor: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_recovery_code WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: delete recovery codes: %w", err)
		}
		return nil
	})
}

func (s *Store) replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, accountID int64, codeHashes []string) error {
	if _, err := tx.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_recovery_code WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: delete recovery codes: %w", err)
	}
	now := time.Now().UTC()
	for _, h := range codeHashes {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_recovery_code (account_id, code_hash, created_at) VALUES (?, ?, ?)`),
			accountID, h, now); err != nil {
			return fmt.Errorf("account: store recovery code: %w", err)
		}
	}
	return nil
}

// ReplaceRecoveryCodes swaps the account's recovery codes for a new set;
// the old ones stop working.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, accountID int64, codeHashes []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		return s.replaceRecoveryCodes(ctx, tx, accountID, codeHashes)
	})
}

// ConsumeRecoveryCode marks an unused code used and reports whether there
// was one. The WHERE clause is the single-use guarantee.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, accountID int64, codeHash string) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_recovery_code SET used_at = ?
		 WHERE account_id = ? AND code_hash = ? AND used_at IS NULL`),
		time.Now().UTC(), accountID, codeHash)
	if err != nil {
		return false, fmt.Errorf("account: consume recovery code: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RecoveryCodesLeft counts the account's unused recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, accountID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT COUNT(*) FROM portal_recovery_code WHERE account_id = ? AND used_at IS NULL`),
		accountID).Scan(&n); err != nil {
		return 0, fmt.Errorf("account: count recovery codes: %w", err)
	}
	return n, nil
}
