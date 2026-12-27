package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// oidcGrant is an owner's agreement that a client may be told who they are.
type oidcGrant struct {
	ClientID   string
	Scope      string
	GrantedAt  time.Time
	LastUsedAt time.Time
}

// oidcCode is what an authorization code stands for.
type oidcCode struct {
	AccountID   int64
	ClientID    string
	RedirectURI string
	Scope       string
	Nonce       string
	Challenge   string // of PKCE, S256; "" when the client sent none
	AuthTime    time.Time
	ExpiresAt   time.Time
	Used        bool
}

// OIDCGrants lists what the account's owner agreed to, the last used first.
func (s *Store) OIDCGrants(ctx context.Context, accountID int64) ([]oidcGrant, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT client_id, scope, granted_at, last_used_at FROM portal_oidc_grant
		 WHERE account_id = ? ORDER BY last_used_at DESC, client_id`), accountID)
	if err != nil {
		return nil, fmt.Errorf("account: oidc grants: %w", err)
	}
	defer rows.Close()
	var out []oidcGrant
	for rows.Next() {
		var g oidcGrant
		if err := rows.Scan(&g.ClientID, &g.Scope, &g.GrantedAt, &g.LastUsedAt); err != nil {
			return nil, fmt.Errorf("account: oidc grants: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// OIDCGrantScope returns what the owner agreed to for one client, "" when
// they were never asked.
func (s *Store) OIDCGrantScope(ctx context.Context, accountID int64, clientID string) (string, error) {
	var scope string
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT scope FROM portal_oidc_grant WHERE account_id = ? AND client_id = ?`), accountID, clientID).Scan(&scope)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("account: oidc grant: %w", err)
	}
	return scope, nil
}

// PutOIDCGrant records that the owner agreed to scope for the client.
func (s *Store) PutOIDCGrant(ctx context.Context, accountID int64, clientID, scope string, now time.Time) error {
	now = now.UTC()
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_oidc_grant (account_id, client_id, scope, granted_at, last_used_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (account_id, client_id) DO UPDATE SET scope = excluded.scope`),
		accountID, clientID, scope, now, now); err != nil {
		return fmt.Errorf("account: store oidc grant: %w", err)
	}
	return nil
}

// DeleteOIDCGrant takes the agreement back, and with it what was given out on
// it. It reports whether there was one.
func (s *Store) DeleteOIDCGrant(ctx context.Context, accountID int64, clientID string) (found bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"portal_oidc_code", "portal_oidc_token", "portal_oidc_grant"} {
			res, err := tx.ExecContext(ctx, s.db.Rebind(
				`DELETE FROM `+table+` WHERE account_id = ? AND client_id = ?`), accountID, clientID)
			if err != nil {
				return fmt.Errorf("account: delete oidc grant: %w", err)
			}
			n, _ := res.RowsAffected()
			found = n > 0
		}
		return nil
	})
	return found && err == nil, err
}

// CreateOIDCCode stores an authorization code by its hash, and notes that the
// owner used the client now.
func (s *Store) CreateOIDCCode(ctx context.Context, codeHash string, c oidcCode, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_oidc_code
			   (code_hash, account_id, client_id, redirect_uri, scope, nonce, code_challenge, auth_time, expires_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			codeHash, c.AccountID, c.ClientID, c.RedirectURI, c.Scope, c.Nonce, c.Challenge, c.AuthTime.UTC(), c.ExpiresAt.UTC()); err != nil {
			return fmt.Errorf("account: store oidc code: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_oidc_grant SET last_used_at = ? WHERE account_id = ? AND client_id = ?`),
			now.UTC(), c.AccountID, c.ClientID); err != nil {
			return fmt.Errorf("account: touch oidc grant: %w", err)
		}
		return nil
	})
}

// OIDCCode returns what a code stands for, used up and run out ones as well:
// the caller has to look. ErrNotFound when there is none.
func (s *Store) OIDCCode(ctx context.Context, codeHash string) (*oidcCode, error) {
	var (
		c    oidcCode
		used sql.NullTime
	)
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id, client_id, redirect_uri, scope, nonce, code_challenge, auth_time, expires_at, used_at
		 FROM portal_oidc_code WHERE code_hash = ?`), codeHash).
		Scan(&c.AccountID, &c.ClientID, &c.RedirectURI, &c.Scope, &c.Nonce, &c.Challenge, &c.AuthTime, &c.ExpiresAt, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account: oidc code: %w", err)
	}
	c.Used = used.Valid
	return &c, nil
}

// RedeemOIDCCode uses the code up and stores the access token given out for
// it, in one step. It reports false when the code was used or had run out:
// the WHERE clause is what makes a code single-use when two requests carry it
// at once.
func (s *Store) RedeemOIDCCode(ctx context.Context, codeHash string, c *oidcCode, tokenHash string, now, tokenExpires time.Time) (ok bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			`UPDATE portal_oidc_code SET used_at = ? WHERE code_hash = ? AND used_at IS NULL AND expires_at > ?`),
			now.UTC(), codeHash, now.UTC())
		if err != nil {
			return fmt.Errorf("account: redeem oidc code: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_oidc_token (token_hash, account_id, client_id, scope, code_hash, expires_at) VALUES (?, ?, ?, ?, ?, ?)`),
			tokenHash, c.AccountID, c.ClientID, c.Scope, codeHash, tokenExpires.UTC()); err != nil {
			return fmt.Errorf("account: store oidc token: %w", err)
		}
		ok = true
		return nil
	})
	return ok && err == nil, err
}

// RevokeOIDCCode takes back the access tokens given out for a code.
func (s *Store) RevokeOIDCCode(ctx context.Context, codeHash string) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_oidc_token WHERE code_hash = ?`), codeHash); err != nil {
		return fmt.Errorf("account: revoke oidc code: %w", err)
	}
	return nil
}

// OIDCToken returns whose account a live access token speaks for, which
// client it was given to and for what. ErrNotFound when there is none.
func (s *Store) OIDCToken(ctx context.Context, tokenHash string, now time.Time) (accountID int64, clientID, scope string, err error) {
	err = s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id, client_id, scope FROM portal_oidc_token WHERE token_hash = ? AND expires_at > ?`),
		tokenHash, now.UTC()).Scan(&accountID, &clientID, &scope)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", "", ErrNotFound
	}
	if err != nil {
		return 0, "", "", fmt.Errorf("account: oidc token: %w", err)
	}
	return accountID, clientID, scope, nil
}

// deleteOIDCTokens takes back every code and access token of the account. It
// goes with ending the account's sessions: they were given out on one.
func (s *Store) deleteOIDCTokens(ctx context.Context, accountID int64) error {
	for _, table := range []string{"portal_oidc_code", "portal_oidc_token"} {
		if _, err := s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM `+table+` WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: delete oidc tokens: %w", err)
		}
	}
	return nil
}

// SessionCreatedAt is when the login of a live session happened.
func (s *Store) SessionCreatedAt(ctx context.Context, tokenHash string) (time.Time, error) {
	var at time.Time
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT created_at FROM portal_session WHERE token_hash = ?`), tokenHash).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return at, ErrNotFound
	}
	if err != nil {
		return at, fmt.Errorf("account: session time: %w", err)
	}
	return at, nil
}

// StaffLevel is the game's staff level of a character.
func (s *Store) StaffLevel(ctx context.Context, gameAccountID int64) (int, error) {
	var level int
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT staff_mod_level FROM account WHERE id = ?`), gameAccountID).Scan(&level); err != nil {
		return 0, fmt.Errorf("account: staff level: %w", err)
	}
	return level, nil
}
