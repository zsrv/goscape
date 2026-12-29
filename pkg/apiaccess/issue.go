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
	// Refresh is what gets another token for the same player; "" for a token
	// that an app has for itself, which it can always ask for again.
	Refresh string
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
	Player     bool   // whether it was a player who was to give it
}

func (e *ScopeError) Error() string {
	switch {
	case e.Permission == "" && e.Player:
		return "say what the player is asked for: " + strings.Join(personal, " ")
	case e.Permission == "":
		return "the app has no access in production yet that it can use for itself; ask for it in the developer portal"
	case !Known(e.Permission):
		return "there is no such scope as the one asked for"
	case Personal(e.Permission) && !e.Player:
		return e.Permission + " is each player's own to give: send the player to the authorization endpoint"
	case !Personal(e.Permission) && e.Player:
		return e.Permission + " is not a player's to give: the app gets it for itself, with grant_type=client_credentials"
	}
	return "the app has no access to " + e.Permission + " in production; ask for it in the developer portal"
}

// client is who shows a client ID and a secret that belong together.
type client struct {
	id      string
	env     Environment
	app     int64
	secret  int64 // developer_secret.id
	stopped bool
	may     []string // what the app may use for itself in env
	mayAsk  []string // and what it may ask players for
}

// identify finds out who shows a client ID and a secret.
func identify(ctx context.Context, db *gamedb.DB, clientID, secret string) (client, error) {
	c := client{id: clientID}
	err := db.QueryRowContext(ctx, db.Rebind(`SELECT s.id, a.id, c.environment, `+off+`
		FROM developer_secret s JOIN developer_client c ON c.client_id = s.client_id JOIN developer_app a ON a.id = c.app_id
		WHERE s.client_id = ? AND s.secret_hash = ?`), clientID, Hash(secret)).Scan(&c.secret, &c.app, &c.env, &c.stopped)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrClient
	}
	if err != nil {
		return c, fmt.Errorf("apiaccess: look up secret: %w", err)
	}
	c.may, c.mayAsk, err = allowed(ctx, db, c.app, c.env)
	return c, err
}

// allowed is what an app may use in an environment.
func allowed(ctx context.Context, db *gamedb.DB, app int64, env Environment) (own, players []string, err error) {
	has := permissions
	if env != Test {
		if has, err = granted(ctx, db, app); err != nil {
			return nil, nil, err
		}
	}
	own, players = split(has)
	return own, players, nil
}

// Issue gives out a token for a client's secret, for the app itself. scope is
// what it asks for; nothing means all it may have.
func Issue(ctx context.Context, db *gamedb.DB, now time.Time, clientID, secret, scope string) (*Token, error) {
	c, err := identify(ctx, db, clientID, secret)
	if err != nil {
		return nil, err
	}
	if c.stopped {
		return nil, ErrOff
	}
	if scope, err = grantedScope(scope, c.may); err != nil {
		return nil, err
	}
	t, err := newToken(ctx, db, db, now.UTC(), c, scope, sql.NullInt64{})
	if err != nil {
		return nil, err
	}
	return t, c.used(ctx, db, now.UTC())
}

// execer is the database, or a transaction in it.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// newToken stores a token for c. forPlayer is the player_consent_token it was
// got with, if it is for a player.
func newToken(ctx context.Context, db *gamedb.DB, q execer, now time.Time, c client, scope string, forPlayer sql.NullInt64) (*Token, error) {
	t := &Token{Raw: "goscape_token_" + rand.Text(), Scope: scope, TTL: TokenTTL}
	_, err := q.ExecContext(ctx, db.Rebind(`INSERT INTO developer_token (token_hash, secret_id, scope, expires_at, consent_token_id) VALUES (?, ?, ?, ?, ?)`),
		Hash(t.Raw), c.secret, t.Scope, now.Add(t.TTL), forPlayer)
	if gamedb.IsForeignKeyViolation(err) { // the secret was deleted just now
		return nil, ErrClient
	}
	if err != nil {
		return nil, fmt.Errorf("apiaccess: store token: %w", err)
	}
	return t, nil
}

// used notes that the client's secret is in use. To the minute is as much as
// people need to tell which of two secrets is not in use any more.
func (c client) used(ctx context.Context, db *gamedb.DB, now time.Time) error {
	if _, err := db.ExecContext(ctx, db.Rebind(`UPDATE developer_secret SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`),
		now, c.secret, now.Add(-time.Minute)); err != nil {
		return fmt.Errorf("apiaccess: note use of secret: %w", err)
	}
	return nil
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
