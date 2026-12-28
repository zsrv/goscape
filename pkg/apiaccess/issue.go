package apiaccess

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// Token is what an app is given for one of its secrets.
type Token struct {
	Raw   string
	Scope string // the permissions, separated by spaces
	TTL   time.Duration
}

var (
	// ErrClient is a client ID and a secret that do not belong together, or
	// do not exist. Which of the two is not said.
	ErrClient = errors.New("apiaccess: no such client and secret")
	// ErrOff is an app that is stopped.
	ErrOff = errors.New("apiaccess: the app is stopped")
)

// ScopeError is a permission that was asked for and that the app does not
// have.
type ScopeError struct {
	Permission string // "" when it asked for none and has none
}

func (e *ScopeError) Error() string {
	switch {
	case e.Permission == "":
		return "the app has no access in production yet; ask for it in the developer portal"
	case !Known(e.Permission):
		return "there is no such scope as the one asked for"
	}
	return "the app has no access to " + e.Permission + " in production; ask for it in the developer portal"
}

// Issue gives out a token for a client's secret. scope is what the app asks
// for; nothing means all it may have.
func Issue(ctx context.Context, db *gamedb.DB, now time.Time, clientID, secret, scope string) (*Token, error) {
	now = now.UTC()
	var (
		secretID, appID int64
		env             Environment
		stopped         bool
	)
	err := db.QueryRowContext(ctx, db.Rebind(`SELECT s.id, a.id, c.environment, `+off+`
		FROM developer_secret s JOIN developer_client c ON c.client_id = s.client_id JOIN developer_app a ON a.id = c.app_id
		WHERE s.client_id = ? AND s.secret_hash = ?`), clientID, Hash(secret)).Scan(&secretID, &appID, &env, &stopped)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrClient
	case err != nil:
		return nil, fmt.Errorf("apiaccess: look up secret: %w", err)
	case stopped:
		return nil, ErrOff
	}
	has := permissions
	if env != Test {
		if has, err = granted(ctx, db, appID); err != nil {
			return nil, err
		}
	}
	scope, err = grantedScope(scope, has)
	if err != nil {
		return nil, err
	}
	t := &Token{Raw: "goscape_token_" + rand.Text(), Scope: scope, TTL: TokenTTL}
	_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO developer_token (token_hash, secret_id, scope, expires_at) VALUES (?, ?, ?, ?)`),
		Hash(t.Raw), secretID, t.Scope, now.Add(t.TTL))
	if gamedb.IsForeignKeyViolation(err) { // the secret was deleted just now
		return nil, ErrClient
	}
	if err != nil {
		return nil, fmt.Errorf("apiaccess: store token: %w", err)
	}
	// To the minute is as much as people need to tell which of two secrets is
	// not in use any more.
	if _, err := db.ExecContext(ctx, db.Rebind(`UPDATE developer_secret SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`),
		now, secretID, now.Add(-time.Minute)); err != nil {
		return nil, fmt.Errorf("apiaccess: note use of secret: %w", err)
	}
	return t, nil
}

func granted(ctx context.Context, db *gamedb.DB, appID int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT permission FROM developer_grant WHERE app_id = ? ORDER BY permission`), appID)
	if err != nil {
		return nil, fmt.Errorf("apiaccess: grants: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("apiaccess: grants: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: grants: %w", err)
	}
	return out, nil
}

// grantedScope is the scope of the token for what is asked for and what the
// app has. Asking for more than it has is an error and not a smaller token:
// otherwise the first that is heard of it is an API saying no.
func grantedScope(asked string, has []string) (string, error) {
	want := strings.Fields(asked)
	if len(want) == 0 {
		if len(has) == 0 {
			return "", &ScopeError{}
		}
		return strings.Join(has, " "), nil
	}
	for _, w := range want {
		if !slices.Contains(has, w) {
			return "", &ScopeError{Permission: w}
		}
	}
	slices.Sort(want)
	return strings.Join(slices.Compact(want), " "), nil
}
