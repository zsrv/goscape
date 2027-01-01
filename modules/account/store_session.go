package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Email-token purposes (portal_token.purpose).
const (
	TokenPurposeVerifyEmail   = "verify_email"
	TokenPurposeResetPassword = "reset_password"
	// TokenPurposeLogin2FA is a login that has passed the password and
	// waits for the second factor. The raw token travels in a cookie.
	TokenPurposeLogin2FA = "login_2fa"
)

// NewRawToken returns 32 random bytes base64url-encoded — the value
// that travels in a cookie or email link. Only its hash is stored.
func NewRawToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("account: token entropy: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken is the storage form of a raw token: hex(sha256(raw)). A DB
// leak therefore does not leak usable session/reset tokens.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// maxUserAgent bounds what is kept of a browser's description of itself: the
// header can be as long as the server lets headers be, and none that says
// anything is longer.
const maxUserAgent = 512

func (s *Store) CreateSession(ctx context.Context, accountID int64, tokenHash, ip, userAgent string, cfg SessionConfig) error {
	now := time.Now().UTC()
	// PostgreSQL refuses text that is not UTF-8, and the header can be
	// anything: a login must not fail over it.
	userAgent = strings.ToValidUTF8(userAgent[:min(len(userAgent), maxUserAgent)], "")
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_session (token_hash, account_id, created_at, expires_at, last_used_at, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`),
		tokenHash, accountID, now, now.Add(cfg.IdleTTL), now, ip, userAgent); err != nil {
		return fmt.Errorf("account: create session: %w", err)
	}
	return nil
}

// sessionTouch is how old the last use that is written down for a session may
// get before a request writes it anew. Every page of the website and of the
// developer portal asks whose the session is, and a write for each would make
// everybody else who writes wait for reading.
const sessionTouch = time.Minute

// SessionAccount validates a session token hash and returns the owning
// account. A hit slides the idle expiry forward, clamped to the
// absolute expiry (created_at + AbsoluteTTL), once in a sessionTouch.
func (s *Store) SessionAccount(ctx context.Context, tokenHash string, cfg SessionConfig) (*PortalAccount, error) {
	var (
		accountID int64
		createdAt time.Time
		expiresAt time.Time
		lastUsed  time.Time
	)
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id, created_at, expires_at, last_used_at FROM portal_session WHERE token_hash = ?`), tokenHash).
		Scan(&accountID, &createdAt, &expiresAt, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account: session lookup: %w", err)
	}
	now := time.Now().UTC()
	absolute := createdAt.Add(cfg.AbsoluteTTL)
	if now.After(expiresAt) || now.After(absolute) {
		// Expired: clean up eagerly and report missing.
		_, _ = s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM portal_session WHERE token_hash = ?`), tokenHash)
		return nil, ErrNotFound
	}
	if now.Sub(lastUsed) < min(sessionTouch, cfg.IdleTTL/10) {
		return s.AccountByID(ctx, accountID)
	}
	newExpiry := now.Add(cfg.IdleTTL)
	if newExpiry.After(absolute) {
		newExpiry = absolute
	}
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_session SET expires_at = ?, last_used_at = ? WHERE token_hash = ?`), newExpiry, now, tokenHash); err != nil {
		return nil, fmt.Errorf("account: session touch: %w", err)
	}
	return s.AccountByID(ctx, accountID)
}

// WebSession is one browser an account is logged in to the website with.
type WebSession struct {
	ID         int64
	IP         string // where it logged in from
	UserAgent  string
	CreatedAt  time.Time
	LastUsedAt time.Time
	Current    bool // the session that is asking
}

// maxSessionsShown bounds the list; ending all others ends the rest too.
const maxSessionsShown = 50

// Sessions lists the account's live sessions, the last used first.
// currentHash is the token hash of the one asking.
func (s *Store) Sessions(ctx context.Context, accountID int64, currentHash string, cfg SessionConfig) ([]WebSession, error) {
	now := time.Now().UTC()
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT id, token_hash, ip, user_agent, created_at, last_used_at FROM portal_session
		 WHERE account_id = ? AND expires_at > ? AND created_at > ?
		 ORDER BY COALESCE(last_used_at, created_at) DESC, id DESC LIMIT ?`),
		accountID, now, now.Add(-cfg.AbsoluteTTL), maxSessionsShown)
	if err != nil {
		return nil, fmt.Errorf("account: sessions: %w", err)
	}
	defer rows.Close()
	var out []WebSession
	for rows.Next() {
		var (
			ws   WebSession
			hash string
			used sql.NullTime
		)
		if err := rows.Scan(&ws.ID, &hash, &ws.IP, &ws.UserAgent, &ws.CreatedAt, &used); err != nil {
			return nil, fmt.Errorf("account: sessions: %w", err)
		}
		ws.LastUsedAt = ws.CreatedAt
		if used.Valid {
			ws.LastUsedAt = used.Time
		}
		ws.Current = hash == currentHash
		out = append(out, ws)
	}
	return out, rows.Err()
}

// DeleteSessionByID ends one session of the account. It reports whether
// there was one: another account's session is not.
func (s *Store) DeleteSessionByID(ctx context.Context, accountID, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_session WHERE account_id = ? AND id = ?`), accountID, id)
	if err != nil {
		return false, fmt.Errorf("account: delete session by id: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_session WHERE token_hash = ?`), tokenHash); err != nil {
		return fmt.Errorf("account: delete session: %w", err)
	}
	return nil
}

// DeleteAccountSessions implements "log out everywhere" (used by
// password reset and admin disable). What other software was given on those
// logins goes with them (oidc.go).
func (s *Store) DeleteAccountSessions(ctx context.Context, accountID int64) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_session WHERE account_id = ?`), accountID); err != nil {
		return fmt.Errorf("account: delete account sessions: %w", err)
	}
	return s.deleteOIDCTokens(ctx, accountID)
}

func (s *Store) CreateToken(ctx context.Context, accountID int64, purpose, tokenHash string, ttl time.Duration) error {
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_token (account_id, purpose, token_hash, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?)`), accountID, purpose, tokenHash, now.Add(ttl), now); err != nil {
		return fmt.Errorf("account: create token: %w", err)
	}
	return nil
}

// ConsumeToken atomically marks a live token used and returns its
// account. The UPDATE's WHERE clause is the single-use guarantee — a
// second consume matches zero rows.
func (s *Store) ConsumeToken(ctx context.Context, purpose, tokenHash string) (int64, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`UPDATE portal_token SET used_at = ?
		 WHERE purpose = ? AND token_hash = ? AND used_at IS NULL AND expires_at > ?`),
		now, purpose, tokenHash, now)
	if err != nil {
		return 0, fmt.Errorf("account: consume token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	var accountID int64
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id FROM portal_token WHERE purpose = ? AND token_hash = ?`),
		purpose, tokenHash).Scan(&accountID); err != nil {
		return 0, fmt.Errorf("account: consumed token lookup: %w", err)
	}
	return accountID, nil
}

// PeekToken returns the account of a live token without using it up.
// The two-factor step reads its pending login this way on every attempt
// and consumes it only when a code is accepted.
func (s *Store) PeekToken(ctx context.Context, purpose, tokenHash string) (int64, error) {
	var accountID int64
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id FROM portal_token
		 WHERE purpose = ? AND token_hash = ? AND used_at IS NULL AND expires_at > ?`),
		purpose, tokenHash, time.Now().UTC()).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("account: peek token: %w", err)
	}
	return accountID, nil
}

// DeleteAccountSessionsExcept drops every session of the account but the
// one given: turning two-factor login on ends the sessions that were
// opened with the password alone, and keeps the one doing it. The owner can
// ask for the same under Settings.
func (s *Store) DeleteAccountSessionsExcept(ctx context.Context, accountID int64, keepTokenHash string) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_session WHERE account_id = ? AND token_hash <> ?`), accountID, keepTokenHash); err != nil {
		return fmt.Errorf("account: delete other sessions: %w", err)
	}
	return s.deleteOIDCTokens(ctx, accountID)
}
