package apiaccess

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// What is a player's own is given out by that player, by OAuth 2.0's
// authorization code grant with PKCE:
//
//  1. The app sends the player to the account portal, which asks them
//     (Apply, Applicant.Scope, Players).
//  2. The player picks one character and says yes, and the portal sends them
//     back with a code (Agree).
//  3. The app exchanges the code for a token, and for what gets it the next
//     one (Redeem, Refresh).
//
// A consent is about one character. An app that has two of one person's was
// asked for each, and is never told by goscape that they are the same
// person's. It lasts until the player ends it (EndConsent), the app does
// (Revoke), the account is deleted, or the app has not used it for
// ConsentLapses. Then every token that came of it is gone with it.
//
// In the test environment the characters are made up (MadeUpPlayers). Everything
// else is as in production, so that an app can be tried out whole.

const (
	// ConsentLapses is how long a consent lasts that the app makes no use of.
	ConsentLapses = 90 * 24 * time.Hour
	// CodeTTL is how long a code is good for.
	CodeTTL = time.Minute
	// maxRefresh is how many refresh tokens one consent has. An app that asks
	// a player again gets a new one, and the oldest goes: a copy of the app
	// that was forgotten about does not keep one for good.
	maxRefresh = 10
	// maxRedirect bounds an address people are sent back to.
	maxRedirect = 300
)

// Player is a character as the app that it agreed to is told about it.
type Player struct {
	ID   string // account.public_id
	Name string
	// Account is the character's row in the game's account table, 0 for a
	// made-up one. It is for looking things up and never for the app.
	Account int64
}

// MadeUpPlayers are the characters that anybody can agree for in the test
// environment. They are among the made-up players of the hiscores' and the
// feed's (modules/hiscore, madeup.go).
var MadeUpPlayers = []Player{
	{ID: "00000000-0000-4000-8000-000000000001", Name: "Tester 001"},
	{ID: "00000000-0000-4000-8000-000000000060", Name: "Tester 060"},
	{ID: "00000000-0000-4000-8000-000000000120", Name: "Tester 120"},
}

func testPlayer(id string) (Player, bool) {
	i := slices.IndexFunc(MadeUpPlayers, func(p Player) bool { return p.ID == id })
	if i < 0 {
		return Player{}, false
	}
	return MadeUpPlayers[i], true
}

var (
	// ErrRedirect is an address that is not registered for the client.
	ErrRedirect = errors.New("apiaccess: people may not be sent to that address")
	// ErrPlayer is a character that is not the account's to agree for.
	ErrPlayer = errors.New("apiaccess: not a character of that account")
)

// GrantError is a code or a refresh token that is no good. Why is for the log:
// the app is told the same each time.
type GrantError struct{ Why string }

func (e *GrantError) Error() string { return "apiaccess: " + e.Why }

// CheckRedirect says what is wrong with an address that people are to be sent
// back to in env, in words for whoever typed it; "" when nothing is. What it
// is sent opens a player's data, so it has to go where only the app can read
// it.
func CheckRedirect(env Environment, raw string) string {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return "It must be a complete address, such as https://app.example.com/callback."
	case len(raw) > maxRedirect:
		return fmt.Sprintf("It can have %d characters.", maxRedirect)
	case strings.Contains(raw, "#") || u.User != nil:
		return "It must have neither a #fragment nor a user name in it."
	case strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r >= 0x7f || strings.ContainsRune("\"'<>\\*", r) }):
		return "It has characters that do not belong in an address. Write it out whole, without wildcards."
	case u.Scheme == "https":
		return ""
	case env == Test && thisMachine(u.Hostname()):
		return ""
	case env == Test:
		return "It must begin with https://. Only an address on your own machine, such as http://localhost:3000/callback, can do without."
	}
	return "It must begin with https://: over http, anybody on the way could read it."
}

func thisMachine(host string) bool {
	a, err := netip.ParseAddr(host)
	return host == "localhost" || (err == nil && a.IsLoopback())
}

// Applicant is an app that sends a player to be asked.
type Applicant struct {
	ClientID    string
	Environment Environment
	Name        string // of the app
	Homepage    string // "" for none
	RedirectURI string // where the player goes back to

	stopped bool
	may     []string
}

// Apply finds the app that a player was sent by. ErrClient and ErrRedirect are
// not to be answered by sending the player on: whoever made the request up
// would be choosing where to.
func Apply(ctx context.Context, db *gamedb.DB, now time.Time, clientID, redirectURI string) (*Applicant, error) {
	a := &Applicant{ClientID: clientID, RedirectURI: redirectURI}
	var app int64
	err := db.QueryRowContext(ctx, db.Rebind(`SELECT a.id, c.environment, a.name, a.homepage, `+off+`
		FROM developer_client c JOIN developer_app a ON a.id = c.app_id WHERE c.client_id = ?`), clientID).
		Scan(&app, &a.Environment, &a.Name, &a.Homepage, &a.stopped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrClient
	}
	if err != nil {
		return nil, fmt.Errorf("apiaccess: look up client: %w", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM developer_redirect WHERE client_id = ? AND uri = ?`), clientID, redirectURI).Scan(&n); err != nil {
		return nil, fmt.Errorf("apiaccess: look up address: %w", err)
	}
	if n == 0 {
		return a, ErrRedirect
	}
	if _, a.may, err = allowed(ctx, db, app, a.Environment); err != nil {
		return a, err
	}
	// Nobody is asked for what no app can get any more.
	endings, err := Endings(ctx, db)
	a.may = slices.DeleteFunc(a.may, func(p string) bool {
		return !slices.ContainsFunc(versions, func(v Version) bool { return v.Permission == p && !endings[v].IsOver(now) })
	})
	return a, err
}

// Scope checks what the app asks a player for, and returns it with each
// permission once. The error is ErrOff or a *ScopeError.
func (a *Applicant) Scope(asked string) (string, error) {
	if a.stopped {
		return "", ErrOff
	}
	return playerScope(asked, a.may)
}

// playerScope is grantedScope for what is asked of a player. Nothing asked
// for is an error: the player has to be told what it is about.
func playerScope(asked string, has []string) (string, error) {
	if strings.TrimSpace(asked) == "" {
		return "", &ScopeError{Player: true}
	}
	scope, err := grantedScope(asked, has)
	if e, ok := errors.AsType[*ScopeError](err); ok {
		e.Player = true
	}
	return scope, err
}

// character is what a consent in production has to be about for as long as it
// is good: a character that is there, belongs to whoever agreed, and is not
// staff, about whom goscape tells other people's software nothing. The query
// it is part of has portal_character as pc and account as g.
const character = `(g.id = pc.game_account_id AND g.deleted_at IS NULL AND g.staff_mod_level <= 1)`

// inForce is whether a consent is good: whoever gave it has an account that is
// in use, and the character still is one that it can be about. The query it is
// part of has player_consent as k and developer_client as c.
const inForce = `(EXISTS (SELECT 1 FROM portal_account o WHERE o.id = k.account_id AND o.status = 'active')
	AND (c.environment = 'test' OR EXISTS (SELECT 1 FROM portal_character pc JOIN account g ON ` + character + `
		WHERE pc.account_id = k.account_id AND g.public_id = k.player_id)))`

// Players lists the characters that whoever has the account can agree for.
func Players(ctx context.Context, db *gamedb.DB, env Environment, accountID int64) ([]Player, error) {
	if env == Test {
		return slices.Clone(MadeUpPlayers), nil
	}
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT g.id, g.public_id, g.username FROM portal_character pc JOIN account g ON `+character+`
		WHERE pc.account_id = ? ORDER BY pc.id`), accountID)
	if err != nil {
		return nil, fmt.Errorf("apiaccess: characters: %w", err)
	}
	defer rows.Close()
	var out []Player
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.Account, &p.ID, &p.Name); err != nil {
			return nil, fmt.Errorf("apiaccess: characters: %w", err)
		}
		p.Name = jstring.ToDisplayName(p.Name)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: characters: %w", err)
	}
	return out, nil
}

func inTx(ctx context.Context, db *gamedb.DB, do func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("apiaccess: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("apiaccess: commit: %w", err)
	}
	return nil
}

func exec(ctx context.Context, db *gamedb.DB, q execer, what, query string, args ...any) (int64, error) {
	res, err := q.ExecContext(ctx, db.Rebind(query), args...)
	if err != nil {
		return 0, fmt.Errorf("apiaccess: %s: %w", what, err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// Agree notes that whoever has the account lets the app see scope of one of
// their characters, and returns the code to send them back with. scope is what
// Applicant.Scope returned, challenge the app's PKCE challenge (S256). isNew
// is whether the app gets something here that it did not have.
func Agree(ctx context.Context, db *gamedb.DB, now time.Time, a *Applicant, accountID int64, playerID, scope, challenge string) (code string, isNew bool, err error) {
	now = now.UTC()
	players, err := Players(ctx, db, a.Environment, accountID)
	if err != nil {
		return "", false, err
	}
	if !slices.ContainsFunc(players, func(p Player) bool { return p.ID == playerID }) {
		return "", false, ErrPlayer
	}
	code = "goscape_code_" + rand.Text()
	err = inTx(ctx, db, func(tx *sql.Tx) error {
		// A consent that has lapsed is not one to go on with.
		if _, err := exec(ctx, db, tx, "drop lapsed consent", `DELETE FROM player_consent WHERE client_id = ? AND account_id = ? AND player_id = ? AND last_used_at <= ?`,
			a.ClientID, accountID, playerID, now.Add(-ConsentLapses)); err != nil {
			return err
		}
		if _, err := exec(ctx, db, tx, "store consent", `INSERT INTO player_consent (client_id, account_id, player_id, scope, granted_at, last_used_at) VALUES (?, ?, ?, '', ?, ?)
			ON CONFLICT (client_id, account_id, player_id) DO UPDATE SET last_used_at = excluded.last_used_at`,
			a.ClientID, accountID, playerID, now, now); err != nil {
			return err
		}
		var id int64
		var had string
		if err := tx.QueryRowContext(ctx, db.Rebind(`SELECT id, scope FROM player_consent WHERE client_id = ? AND account_id = ? AND player_id = ?`),
			a.ClientID, accountID, playerID).Scan(&id, &had); err != nil {
			return fmt.Errorf("apiaccess: store consent: %w", err)
		}
		all := append(strings.Fields(had), strings.Fields(scope)...)
		slices.Sort(all)
		if union := strings.Join(slices.Compact(all), " "); union != had {
			isNew = true
			if _, err := exec(ctx, db, tx, "store consent", `UPDATE player_consent SET scope = ? WHERE id = ?`, union, id); err != nil {
				return err
			}
		}
		_, err := exec(ctx, db, tx, "store code", `INSERT INTO player_consent_code (code_hash, consent_id, redirect_uri, scope, code_challenge, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
			Hash(code), id, a.RedirectURI, scope, challenge, now.Add(CodeTTL))
		return err
	})
	if err != nil {
		return "", false, err
	}
	return code, isNew, nil
}

// Challenge is the PKCE challenge (S256) that belongs to a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Redeem exchanges a code for tokens. The error is ErrClient, ErrOff, a
// *ScopeError, a *GrantError, or that the database did not answer.
func Redeem(ctx context.Context, db *gamedb.DB, now time.Time, clientID, secret, code, redirectURI, verifier string) (*Token, error) {
	now = now.UTC()
	c, err := identify(ctx, db, clientID, secret)
	if err != nil {
		return nil, err
	}
	if c.stopped {
		return nil, ErrOff
	}
	var (
		hash                     = Hash(code)
		consent                  int64
		redirect, scope, matches string
		expires                  time.Time
		used                     sql.NullTime
		good                     bool
	)
	err = db.QueryRowContext(ctx, db.Rebind(`SELECT q.consent_id, q.redirect_uri, q.scope, q.code_challenge, q.expires_at, q.used_at, `+inForce+`
		FROM player_consent_code q JOIN player_consent k ON k.id = q.consent_id JOIN developer_client c ON c.client_id = k.client_id
		WHERE q.code_hash = ? AND k.client_id = ?`), hash, clientID).Scan(&consent, &redirect, &scope, &matches, &expires, &used, &good)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, &GrantError{"no such code, or another client's"}
	case err != nil:
		return nil, fmt.Errorf("apiaccess: look up code: %w", err)
	case used.Valid:
		return nil, takeBack(ctx, db, hash, "the code was used before; what it gave out is taken back")
	case !now.Before(expires):
		return nil, &GrantError{"the code has run out"}
	case redirect != redirectURI:
		return nil, &GrantError{"redirect_uri is not the one the code was asked for with"}
	case subtle.ConstantTimeCompare([]byte(Challenge(verifier)), []byte(matches)) != 1:
		return nil, &GrantError{"code_verifier does not fit"}
	case !good:
		return nil, &GrantError{"the consent is not in force"}
	}
	if _, err := playerScope(scope, c.mayAsk); err != nil {
		return nil, err
	}
	refresh := "goscape_refresh_" + rand.Text()
	var t *Token
	err = inTx(ctx, db, func(tx *sql.Tx) error {
		if err := touch(ctx, db, tx, now, consent); err != nil {
			return err
		}
		n, err := exec(ctx, db, tx, "use code", `UPDATE player_consent_code SET used_at = ? WHERE code_hash = ? AND used_at IS NULL`, now, hash)
		if err != nil || n == 0 {
			return err
		}
		if _, err := exec(ctx, db, tx, "store refresh token", `INSERT INTO player_consent_token (token_hash, consent_id, code_hash, scope, created_at) VALUES (?, ?, ?, ?, ?)`,
			Hash(refresh), consent, hash, scope, now); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRowContext(ctx, db.Rebind(`SELECT id FROM player_consent_token WHERE token_hash = ?`), Hash(refresh)).Scan(&id); err != nil {
			return fmt.Errorf("apiaccess: store refresh token: %w", err)
		}
		if _, err := exec(ctx, db, tx, "drop old refresh tokens", `DELETE FROM player_consent_token WHERE consent_id = ? AND id NOT IN (
			SELECT id FROM player_consent_token WHERE consent_id = ? ORDER BY id DESC LIMIT ?)`, consent, consent, maxRefresh); err != nil {
			return err
		}
		t, err = c.tokenFor(ctx, db, tx, now, id, scope)
		return err
	})
	if err != nil {
		return nil, err
	}
	if t == nil { // another request with the same code was faster
		return nil, takeBack(ctx, db, hash, "the code was used at the same moment; what it gave out is taken back")
	}
	t.Refresh = refresh
	return t, c.used(ctx, db, now)
}

// takeBack deletes what came of a code, and says why.
func takeBack(ctx context.Context, db *gamedb.DB, codeHash, why string) error {
	if _, err := exec(ctx, db, db, "take back tokens", `DELETE FROM player_consent_token WHERE code_hash = ?`, codeHash); err != nil {
		return err
	}
	return &GrantError{why}
}

// touch notes that a consent is in use now. It comes before everything else
// that is done about one, so that whoever ends the consent at the same moment
// waits, or this does and finds it gone.
func touch(ctx context.Context, db *gamedb.DB, tx *sql.Tx, now time.Time, consent int64) error {
	n, err := exec(ctx, db, tx, "note use of consent", `UPDATE player_consent SET last_used_at = ? WHERE id = ?`, now, consent)
	if err == nil && n == 0 {
		return &GrantError{"the consent was ended just now"}
	}
	return err
}

// tokenFor stores a token that is got with the refresh token of that row.
func (c client) tokenFor(ctx context.Context, db *gamedb.DB, tx *sql.Tx, now time.Time, row int64, scope string) (*Token, error) {
	t, err := newToken(ctx, db, tx, now, c, scope, sql.NullInt64{Int64: row, Valid: true})
	if errors.Is(err, ErrClient) {
		return nil, &GrantError{"the refresh token or the app's secret was deleted just now"}
	}
	return t, err
}

// Refresh gets another token for the same player. The refresh token stays
// good: only the app's own secret makes anything of it, so changing it each
// time would protect nobody, and would cut an app off that did not get the
// answer. Errors are as Redeem's.
func Refresh(ctx context.Context, db *gamedb.DB, now time.Time, clientID, secret, refresh, scope string) (*Token, error) {
	now = now.UTC()
	c, err := identify(ctx, db, clientID, secret)
	if err != nil {
		return nil, err
	}
	if c.stopped {
		return nil, ErrOff
	}
	var (
		id, consent int64
		has         string
		lastUsed    time.Time
		good        bool
	)
	err = db.QueryRowContext(ctx, db.Rebind(`SELECT kt.id, k.id, kt.scope, k.last_used_at, `+inForce+`
		FROM player_consent_token kt JOIN player_consent k ON k.id = kt.consent_id JOIN developer_client c ON c.client_id = k.client_id
		WHERE kt.token_hash = ? AND k.client_id = ?`), Hash(refresh), clientID).Scan(&id, &consent, &has, &lastUsed, &good)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, &GrantError{"no such refresh token, or another client's"}
	case err != nil:
		return nil, fmt.Errorf("apiaccess: look up refresh token: %w", err)
	case !now.Before(lastUsed.Add(ConsentLapses)):
		return nil, &GrantError{"the consent has lapsed"}
	case !good:
		return nil, &GrantError{"the consent is not in force"}
	}
	if strings.TrimSpace(scope) == "" {
		scope = has
	}
	// What the player gave, as far as the app may still ask for it.
	if scope, err = playerScope(scope, both(strings.Fields(has), c.mayAsk)); err != nil {
		return nil, err
	}
	var t *Token
	err = inTx(ctx, db, func(tx *sql.Tx) error {
		if err := touch(ctx, db, tx, now, consent); err != nil {
			return err
		}
		var err error
		t, err = c.tokenFor(ctx, db, tx, now, id, scope)
		return err
	})
	if err != nil {
		return nil, err
	}
	return t, c.used(ctx, db, now)
}

func both(a, b []string) (out []string) {
	for _, x := range a {
		if slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

// Revoke is what an app does with a token it has no more use for. One for a
// player ends that player's consent, as if they had done it themselves: that
// is what the button in the app says. One of the app's own is deleted. A token
// that is not this client's is left alone, without a word.
func Revoke(ctx context.Context, db *gamedb.DB, clientID, secret, token string) (endedConsent bool, err error) {
	if _, err := identify(ctx, db, clientID, secret); err != nil {
		return false, err
	}
	hash := Hash(token)
	n, err := exec(ctx, db, db, "end consent", `DELETE FROM player_consent WHERE client_id = ? AND id IN (
		SELECT kt.consent_id FROM player_consent_token kt LEFT JOIN developer_token t ON t.consent_token_id = kt.id WHERE kt.token_hash = ? OR t.token_hash = ?)`,
		clientID, hash, hash)
	if err != nil || n > 0 {
		return n > 0, err
	}
	_, err = exec(ctx, db, db, "delete token", `DELETE FROM developer_token WHERE token_hash = ? AND consent_token_id IS NULL
		AND secret_id IN (SELECT id FROM developer_secret WHERE client_id = ?)`, hash, clientID)
	return false, err
}

// Consent is what a player let an app see, as they are shown it.
type Consent struct {
	ID          int64
	App         string // its name
	Homepage    string
	Environment Environment
	Player      string // the character's name
	Scope       []string
	Since       time.Time
	LastUsed    time.Time
}

// Consents lists what whoever has the account has agreed to, the newest first.
func Consents(ctx context.Context, db *gamedb.DB, now time.Time, accountID int64) ([]Consent, error) {
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT k.id, a.name, a.homepage, c.environment, k.player_id, g.username, k.scope, k.granted_at, k.last_used_at
		FROM player_consent k JOIN developer_client c ON c.client_id = k.client_id JOIN developer_app a ON a.id = c.app_id
		LEFT JOIN account g ON g.public_id = k.player_id
		WHERE k.account_id = ? AND k.last_used_at > ? ORDER BY k.id DESC`), accountID, now.UTC().Add(-ConsentLapses))
	if err != nil {
		return nil, fmt.Errorf("apiaccess: consents: %w", err)
	}
	defer rows.Close()
	var out []Consent
	for rows.Next() {
		var (
			k     Consent
			id    string
			name  sql.NullString
			scope string
		)
		if err := rows.Scan(&k.ID, &k.App, &k.Homepage, &k.Environment, &id, &name, &scope, &k.Since, &k.LastUsed); err != nil {
			return nil, fmt.Errorf("apiaccess: consents: %w", err)
		}
		k.Player, k.Scope = jstring.ToDisplayName(name.String), strings.Fields(scope)
		if k.Environment == Test {
			p, _ := testPlayer(id)
			k.Player = p.Name
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: consents: %w", err)
	}
	return out, nil
}

// Agreed is how many characters a client sees something of, by permission.
func Agreed(ctx context.Context, db *gamedb.DB, now time.Time, clientID string) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT k.scope, COUNT(*) FROM player_consent k JOIN developer_client c ON c.client_id = k.client_id
		WHERE k.client_id = ? AND k.last_used_at > ? AND `+inForce+` GROUP BY k.scope`), clientID, now.UTC().Add(-ConsentLapses))
	if err != nil {
		return nil, fmt.Errorf("apiaccess: count consents: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var scope string
		var n int
		if err := rows.Scan(&scope, &n); err != nil {
			return nil, fmt.Errorf("apiaccess: count consents: %w", err)
		}
		for permission := range strings.FieldsSeq(scope) {
			out[permission] += n
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: count consents: %w", err)
	}
	return out, nil
}

// EndConsent takes back what whoever has the account agreed to, and every
// token that came of it. It reports whether there was such a consent.
func EndConsent(ctx context.Context, db *gamedb.DB, accountID, id int64) (bool, error) {
	n, err := exec(ctx, db, db, "end consent", `DELETE FROM player_consent WHERE id = ? AND account_id = ?`, id, accountID)
	return n > 0, err
}
