package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// Bounds per account: the networks most recently used and the requests most
// recently made are kept, older ones dropped.
const (
	maxTrustedNetworks = 32
	maxLoginApprovals  = 8
)

// How a network came to be trusted (portal_trusted_network.approved_via).
const (
	trustViaWebLogin       = "web_login"        // a completed website login, second factor included
	trustViaTwoFactorSetup = "two_factor_setup" // two-factor login was turned on from it
	trustViaDashboard      = "dashboard"        // approved on the dashboard
	trustViaEmail          = "email"            // approved by the mailed link
	// The account's address was verified from it: the same proof as the
	// mailed link, given before the first game login.
	trustViaEmailVerification = "email_verification"
)

// TrustedNetwork is a network the account may log in to the game from.
type TrustedNetwork struct {
	Network     string
	ApprovedAt  time.Time
	ApprovedVia string
	LastUsedAt  time.Time
}

// LoginApproval is a game login from a network that is not trusted, waiting
// for the account's owner.
type LoginApproval struct {
	Network       string
	Address       string
	Character     string
	CreatedAt     time.Time
	LastAttemptAt time.Time
	ExpiresAt     time.Time
}

// UseTrustedNetwork reports whether the account trusts network at now, and
// if it does, marks it used. A network not used for ttl has lapsed; ttl 0
// means trust does not lapse.
func (s *Store) UseTrustedNetwork(ctx context.Context, accountID int64, network string, now time.Time, ttl time.Duration) (bool, error) {
	q := `UPDATE portal_trusted_network SET last_used_at = ? WHERE account_id = ? AND network = ?`
	args := []any{now, accountID, network}
	if ttl > 0 {
		q += ` AND last_used_at > ?`
		args = append(args, now.Add(-ttl))
	}
	res, err := s.db.ExecContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return false, fmt.Errorf("account: use trusted network: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// TrustNetwork makes network one the account may log in to the game from,
// and settles a request that was waiting for it.
func (s *Store) TrustNetwork(ctx context.Context, accountID int64, network, via string, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_trusted_network SET approved_at = ?, approved_via = ?, last_used_at = ?
			 WHERE account_id = ? AND network = ?`), now, via, now, accountID, network)
		if err != nil {
			return fmt.Errorf("account: trust network: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.ExecContext(ctx, s.db.Rebind(
				`INSERT INTO portal_trusted_network (account_id, network, approved_at, approved_via, last_used_at)
				 VALUES (?, ?, ?, ?, ?)
				 ON CONFLICT (account_id, network) DO NOTHING`), accountID, network, now, via, now); err != nil {
				return fmt.Errorf("account: trust network: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_login_approval WHERE account_id = ? AND network = ?`), accountID, network); err != nil {
			return fmt.Errorf("account: settle login approval: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_trusted_network
			 WHERE account_id = ? AND network NOT IN (
			     SELECT network FROM portal_trusted_network
			     WHERE account_id = ? ORDER BY last_used_at DESC LIMIT ?)`),
			accountID, accountID, maxTrustedNetworks); err != nil {
			return fmt.Errorf("account: prune trusted networks: %w", err)
		}
		return nil
	})
}

// TrustedNetworks lists the networks the account trusts at now, the most
// recently used first.
func (s *Store) TrustedNetworks(ctx context.Context, accountID int64, now time.Time, ttl time.Duration) ([]TrustedNetwork, error) {
	q := `SELECT network, approved_at, approved_via, last_used_at FROM portal_trusted_network WHERE account_id = ?`
	args := []any{accountID}
	if ttl > 0 {
		q += ` AND last_used_at > ?`
		args = append(args, now.Add(-ttl))
	}
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q+` ORDER BY last_used_at DESC, network`), args...)
	if err != nil {
		return nil, fmt.Errorf("account: trusted networks: %w", err)
	}
	defer rows.Close()
	var out []TrustedNetwork
	for rows.Next() {
		var n TrustedNetwork
		if err := rows.Scan(&n.Network, &n.ApprovedAt, &n.ApprovedVia, &n.LastUsedAt); err != nil {
			return nil, fmt.Errorf("account: trusted networks: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ForgetTrustedNetwork ends the account's trust in network. It reports
// whether there was any.
func (s *Store) ForgetTrustedNetwork(ctx context.Context, accountID int64, network string) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_trusted_network WHERE account_id = ? AND network = ?`), accountID, network)
	if err != nil {
		return false, fmt.Errorf("account: forget trusted network: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RecordLoginApproval notes a game login from a network the account does
// not trust. A request already waiting for that network is brought up to
// date (the latest address and character); otherwise one is opened, good
// for ttl, and created is true: that is the moment to tell the owner.
func (s *Store) RecordLoginApproval(ctx context.Context, accountID int64, network, address, character string, now time.Time, ttl time.Duration) (created bool, err error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_login_approval SET address = ?, character_name = ?, last_attempt_at = ?
		 WHERE account_id = ? AND network = ? AND expires_at > ?`),
		address, character, now, accountID, network, now)
	if err != nil {
		return false, fmt.Errorf("account: record login approval: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, nil
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// A lapsed request for the same network makes way. Only a lapsed
		// one: a live one that another login opened a moment ago stays,
		// and the insert below fails on it.
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_login_approval WHERE account_id = ? AND network = ? AND expires_at <= ?`),
			accountID, network, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_login_approval (account_id, network, address, character_name, created_at, last_attempt_at, expires_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`), accountID, network, address, character, now, now, now.Add(ttl)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_login_approval
			 WHERE account_id = ? AND network NOT IN (
			     SELECT network FROM portal_login_approval
			     WHERE account_id = ? ORDER BY last_attempt_at DESC LIMIT ?)`),
			accountID, accountID, maxLoginApprovals)
		return err
	})
	if err != nil {
		if gamedb.IsUniqueViolation(err) {
			// Another login from the same network opened it first.
			return false, nil
		}
		return false, fmt.Errorf("account: open login approval: %w", err)
	}
	return true, nil
}

// LoginApprovals lists the account's requests that can still be approved at
// now, the latest first.
func (s *Store) LoginApprovals(ctx context.Context, accountID int64, now time.Time) ([]LoginApproval, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT network, address, character_name, created_at, last_attempt_at, expires_at
		 FROM portal_login_approval WHERE account_id = ? AND expires_at > ?
		 ORDER BY last_attempt_at DESC, network`), accountID, now)
	if err != nil {
		return nil, fmt.Errorf("account: login approvals: %w", err)
	}
	defer rows.Close()
	var out []LoginApproval
	for rows.Next() {
		var a LoginApproval
		if err := rows.Scan(&a.Network, &a.Address, &a.Character, &a.CreatedAt, &a.LastAttemptAt, &a.ExpiresAt); err != nil {
			return nil, fmt.Errorf("account: login approvals: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LoginApproval returns the account's live request for network, or
// ErrNotFound.
func (s *Store) LoginApproval(ctx context.Context, accountID int64, network string, now time.Time) (*LoginApproval, error) {
	var a LoginApproval
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT network, address, character_name, created_at, last_attempt_at, expires_at
		 FROM portal_login_approval WHERE account_id = ? AND network = ? AND expires_at > ?`),
		accountID, network, now).Scan(&a.Network, &a.Address, &a.Character, &a.CreatedAt, &a.LastAttemptAt, &a.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account: login approval: %w", err)
	}
	return &a, nil
}

// DeleteLoginApproval drops the account's request for network. It reports
// whether there was one.
func (s *Store) DeleteLoginApproval(ctx context.Context, accountID int64, network string) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_login_approval WHERE account_id = ? AND network = ?`), accountID, network)
	if err != nil {
		return false, fmt.Errorf("account: delete login approval: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeleteLoginApprovals drops every request of the account.
func (s *Store) DeleteLoginApprovals(ctx context.Context, accountID int64) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_login_approval WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: delete login approvals: %w", err)
	}
	return nil
}

// LoginApprovalMailed reports whether a link was mailed for the account's
// request for network.
func (s *Store) LoginApprovalMailed(ctx context.Context, accountID int64, network string) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT COUNT(*) FROM portal_login_approval
		 WHERE account_id = ? AND network = ? AND token_hash IS NOT NULL`), accountID, network).Scan(&n); err != nil {
		return false, fmt.Errorf("account: login approval mailed: %w", err)
	}
	return n > 0, nil
}

// SetLoginApprovalToken stores the hash of the token mailed for the
// account's request for network: whoever opens that link can approve it.
func (s *Store) SetLoginApprovalToken(ctx context.Context, accountID int64, network, tokenHash string) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_login_approval SET token_hash = ? WHERE account_id = ? AND network = ?`),
		tokenHash, accountID, network); err != nil {
		return fmt.Errorf("account: login approval token: %w", err)
	}
	return nil
}

// LoginApprovalByToken returns the live request a mailed link is for, and
// its account, or ErrNotFound.
func (s *Store) LoginApprovalByToken(ctx context.Context, tokenHash string, now time.Time) (int64, *LoginApproval, error) {
	var (
		accountID int64
		a         LoginApproval
	)
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id, network, address, character_name, created_at, last_attempt_at, expires_at
		 FROM portal_login_approval WHERE token_hash = ? AND expires_at > ?`), tokenHash, now).
		Scan(&accountID, &a.Network, &a.Address, &a.Character, &a.CreatedAt, &a.LastAttemptAt, &a.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	if err != nil {
		return 0, nil, fmt.Errorf("account: login approval by token: %w", err)
	}
	return accountID, &a, nil
}
