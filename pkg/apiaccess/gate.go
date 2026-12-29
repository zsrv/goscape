package apiaccess

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/problem"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

const (
	// lookAgain is how long a gate goes by what it last read about a token.
	// It is also how long an app that was paused, or whose secret was
	// deleted, can go on.
	lookAgain = 10 * time.Second
	// maxSeen bounds the tokens a gate remembers.
	maxSeen = 10_000
	window  = time.Minute
)

// The codes a gate refuses with (problem.Details.Code). They are part of the
// contract of every API that has a gate.
const (
	CodeTokenRequired     = "TokenRequired"
	CodeInvalidToken      = "InvalidToken"
	CodeAppPaused         = "AppPaused"
	CodeWrongEnvironment  = "WrongEnvironment"
	CodePermissionMissing = "PermissionMissing"
	CodeRateLimited       = "RateLimited"
	// CodeConsentMissing is a token of an app's own where a player's is
	// needed.
	CodeConsentMissing = "ConsentMissing"
)

// App is the software a request comes from, in one environment.
type App struct {
	ID          string // developer_app.public_id
	ClientID    string
	Environment Environment
	PerMinute   int
	// Reviewed is whether somebody set the limit for this app. The others
	// share one more limit between them.
	Reviewed bool
	// Player is whose data the request is about, where that takes their
	// consent (Personal); the zero value everywhere else.
	Player Player
}

// Refusal is an answer that the caller is the reason for. Every other error
// of a gate is the server's.
type Refusal struct {
	Status       int
	Code, Detail string
	Challenge    string        // WWW-Authenticate, "" for none
	RetryAfter   time.Duration // 0 for no such advice
}

func (r *Refusal) Error() string { return "apiaccess: " + r.Code + ": " + r.Detail }

// Write answers a request with the refusal.
func (r *Refusal) Write(w http.ResponseWriter) error {
	if r.Challenge != "" {
		w.Header().Set("WWW-Authenticate", r.Challenge)
	}
	if r.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(r.RetryAfter.Seconds()))))
	}
	return problem.Write(w, problem.New(r.Status, r.Code, r.Detail))
}

// Bearer is the token a request carries. ok is false when it carries none,
// which includes an Authorization header of another kind: that is a gateway's
// business.
func Bearer(r *http.Request) (token string, ok bool) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.TrimSpace(token), strings.EqualFold(scheme, "Bearer")
}

// Gate stands in front of what one permission opens. It knows apps by their
// tokens, holds them to their limits and counts what they ask for. Limits are
// each process's own: behind a load balancer an app gets as many times its
// limit as there are processes. So are they each version's: an app that is
// moving over to the next one asks both for a while.
type Gate struct {
	db         *gamedb.DB
	version    Version
	permission string // the version's
	shared     int
	log        *slog.Logger
	now        func() time.Time

	mu      sync.Mutex
	seen    map[string]sighting // by the token's hash
	windows map[string]*tally   // by client ID; "" is what all share
	usage   map[usageKey]usage
	// ending is what was last read about it, good until endingUntil.
	ending      Ending
	endingUntil time.Time
}

// sighting is what was last read about a token.
type sighting struct {
	app     App
	refusal *Refusal // why it is not let in, nil when it is
	until   time.Time
	expires time.Time // of the token
}

type tally struct {
	start time.Time
	count int
}

// NewGate makes the gate of a version of an API. shared is how many requests a minute
// all production apps that nobody has reviewed may make together; 0 is no
// such limit. Run has to run for what it counts to be kept.
func NewGate(db *gamedb.DB, v Version, shared int, log *slog.Logger) *Gate {
	return &Gate{
		db: db, version: v, permission: v.Permission, shared: shared, log: log, now: time.Now,
		seen: map[string]sighting{}, windows: map[string]*tally{}, usage: map[usageKey]usage{},
	}
}

// Admit decides about a request that carries a token. The error is a
// *Refusal, or that the database did not answer.
//
// stranger is asked before a token that has not been seen here is looked up,
// and says whether that may be done for whoever sent it: anybody can make
// tokens up, and each costs a query. One that is known to have been given out
// is no stranger's when it is looked up again: an app that asks for many
// players has as many tokens.
//
// Once the version is over nobody is let in, and it is still counted which
// apps ask: that is how to tell that somebody has not noticed.
func (g *Gate) Admit(ctx context.Context, token string, env Environment, stranger func() bool) (*App, error) {
	app, err := g.know(ctx, token, env, stranger)
	if e := g.Ending(ctx); e.IsOver(g.now()) {
		if err == nil {
			g.turnAway(*app)
		}
		return nil, e.refusal(g.version)
	}
	if err != nil {
		return nil, err
	}
	if err := g.count(*app); err != nil {
		return nil, err
	}
	return app, nil
}

// Still is whether a token that was admitted would be again, now. It is for
// an answer that goes on for a long time, and counts nothing. The error is as
// Admit's.
func (g *Gate) Still(ctx context.Context, token string, env Environment) error {
	if e := g.Ending(ctx); e.IsOver(g.now()) {
		return e.refusal(g.version)
	}
	_, err := g.know(ctx, token, env, func() bool { return true })
	return err
}

// Required is what to say to a request without a token, for an API that does
// not answer those.
func (g *Gate) Required() *Refusal {
	detail := "This needs a token. Register your app in the developer portal, get access to " + g.permission + " there, and send the app's token as Authorization: Bearer."
	if Personal(g.permission) {
		detail = "This needs a player's token. Register your app in the developer portal, get access to " + g.permission + " there, ask the player for it, and send the token you get for them as Authorization: Bearer."
	}
	return &Refusal{Status: http.StatusUnauthorized, Code: CodeTokenRequired, Challenge: fmt.Sprintf(`Bearer realm="goscape", scope=%q`, g.permission), Detail: detail}
}

// know finds out whose token it is, and whether it opens this in env.
func (g *Gate) know(ctx context.Context, token string, env Environment, stranger func() bool) (*App, error) {
	hash := Hash(token)
	g.mu.Lock()
	s, ok := g.seen[hash]
	g.mu.Unlock()
	if !ok || !g.now().Before(s.until) {
		if !ok && !stranger() {
			return nil, &Refusal{Status: http.StatusTooManyRequests, Code: CodeRateLimited, RetryAfter: window,
				Detail: "Too many requests with new or unknown tokens. Use one token until it runs out, and wait as many seconds as the Retry-After header says."}
		}
		var err error
		if s, err = g.look(ctx, hash); err != nil {
			return nil, err
		}
	}
	if s.refusal != nil {
		return nil, s.refusal
	}
	if s.app.Environment != env {
		return nil, &Refusal{Status: http.StatusForbidden, Code: CodeWrongEnvironment, Challenge: g.challenge("insufficient_scope"),
			Detail: fmt.Sprintf("This is the %s environment and the token is for the other one. Get a token with the client ID and secret for %[1]s.", env)}
	}
	return &s.app, nil
}

func (g *Gate) challenge(why string) string {
	return fmt.Sprintf(`Bearer realm="goscape", error=%q, scope=%q`, why, g.permission)
}

// look reads what there is to know about a token, and remembers it unless the
// token is unknown: remembering what somebody makes up is what they would
// want. A token whose player's consent is not in force is as good as unknown.
func (g *Gate) look(ctx context.Context, hash string) (s sighting, err error) {
	var (
		now       = g.now().UTC()
		scope     string
		expires   time.Time
		stopped   bool
		perMinute sql.NullInt64
		reviewed  sql.NullInt64
		player    sql.NullString // the consent's, nothing for a token of the app's own
		character sql.NullInt64
		name      sql.NullString
		good      bool // the consent; any token without one
		tooLate   bool // the access is from when the version was deprecated already
	)
	err = g.db.QueryRowContext(ctx, g.db.Rebind(`SELECT a.public_id, c.client_id, c.environment, t.scope, t.expires_at, `+off+`, g.per_minute, g.reviewed,
			k.player_id, ch.id, ch.username, (t.consent_token_id IS NULL OR `+inForce+`), COALESCE(`+late+`, FALSE)
		FROM developer_token t JOIN developer_secret s ON s.id = t.secret_id JOIN developer_client c ON c.client_id = s.client_id
		JOIN developer_app a ON a.id = c.app_id LEFT JOIN developer_grant g ON g.app_id = a.id AND g.permission = ?
		LEFT JOIN player_consent_token kt ON kt.id = t.consent_token_id LEFT JOIN player_consent k ON k.id = kt.consent_id
		LEFT JOIN account ch ON ch.public_id = k.player_id LEFT JOIN api_ending e ON e.api = ? AND e.version = ?
		WHERE t.token_hash = ?`), g.permission, g.version.API, g.version.Major, hash).
		Scan(&s.app.ID, &s.app.ClientID, &s.app.Environment, &scope, &expires, &stopped, &perMinute, &reviewed, &player, &character, &name, &good, &tooLate)
	unknown := errors.Is(err, sql.ErrNoRows)
	if err != nil && !unknown {
		return s, fmt.Errorf("apiaccess: look up token: %w", err)
	}
	if player.Valid {
		s.app.Player = Player{ID: player.String, Name: jstring.ToDisplayName(name.String), Account: character.Int64}
		if s.app.Environment == Test {
			s.app.Player, _ = testPlayer(player.String)
		}
	}
	if s.app.Environment == Test {
		s.app.PerMinute, s.app.Reviewed = TestPerMinute, true
	} else {
		s.app.PerMinute, s.app.Reviewed = int(perMinute.Int64), reviewed.Int64 != 0
	}
	switch {
	case unknown || !good || !now.Before(expires):
		detail := "The token is unknown or has run out. Get a new one with the app's client ID and secret."
		if Personal(g.permission) {
			detail = "The token is unknown or has run out. Get a new one with the refresh token. If that is refused too, the player has ended your app's access."
		}
		s.refusal = &Refusal{Status: http.StatusUnauthorized, Code: CodeInvalidToken, Challenge: g.challenge("invalid_token"), Detail: detail}
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.seen, hash)
		return s, nil
	case stopped:
		s.refusal = &Refusal{Status: http.StatusForbidden, Code: CodeAppPaused,
			Detail: "The app's access is paused. Its page in the developer portal says why."}
	case Personal(g.permission) && !player.Valid:
		s.refusal = &Refusal{Status: http.StatusForbidden, Code: CodeConsentMissing, Challenge: g.challenge("insufficient_scope"),
			Detail: "This is a player's own data and the token is the app's. Ask the player for it, and use the token you get for them."}
	case !Personal(g.permission) && player.Valid:
		s.refusal = &Refusal{Status: http.StatusForbidden, Code: CodePermissionMissing, Challenge: g.challenge("insufficient_scope"),
			Detail: "The token is a player's, and this takes the app's own. Get one with grant_type=client_credentials."}
	case !slices.Contains(strings.Fields(scope), g.permission):
		s.refusal = &Refusal{Status: http.StatusForbidden, Code: CodePermissionMissing, Challenge: g.challenge("insufficient_scope"),
			Detail: "The token was asked for without " + g.permission + ". Get one with it."}
	case s.app.PerMinute == 0:
		s.refusal = &Refusal{Status: http.StatusForbidden, Code: CodePermissionMissing, Challenge: g.challenge("insufficient_scope"),
			Detail: "The app has no access to " + g.permission + ". Ask for it in the developer portal."}
	case tooLate && s.app.Environment == Production:
		s.refusal = &Refusal{Status: http.StatusForbidden, Code: CodePermissionMissing, Challenge: g.challenge("insufficient_scope"),
			Detail: fmt.Sprintf("Version %d was deprecated already when the app got its access, which opens the other versions only. The page that the Link header names says what to use.", g.version.Major)}
	}
	s.until, s.expires = now.Add(lookAgain), expires
	if expires.Before(s.until) {
		s.until = expires
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.seen) >= maxSeen {
		g.forget(now)
		if len(g.seen) >= maxSeen {
			clear(g.seen)
		}
	}
	g.seen[hash] = s
	return s, nil
}

// forget drops what is over. g.mu is held.
func (g *Gate) forget(now time.Time) {
	for k, s := range g.seen {
		if !now.Before(s.expires) {
			delete(g.seen, k)
		}
	}
	for k, t := range g.windows {
		if now.Sub(t.start) >= window {
			delete(g.windows, k)
		}
	}
}

// count holds an app to its limit and counts the request either way.
func (g *Gate) count(app App) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	key := usageKey{app.ClientID, now.UTC().Format(time.DateOnly)}
	used := g.usage[key]
	defer func() { g.usage[key] = used }()

	own := g.tally(app.ClientID, now)
	if own.count >= app.PerMinute {
		used.refused++
		return &Refusal{Status: http.StatusTooManyRequests, Code: CodeRateLimited, RetryAfter: own.left(now),
			Detail: fmt.Sprintf("The app may make %d requests a minute. Wait as many seconds as the Retry-After header says.", app.PerMinute)}
	}
	if g.shared > 0 && !app.Reviewed {
		all := g.tally("", now)
		if all.count >= g.shared {
			used.refused++
			return &Refusal{Status: http.StatusTooManyRequests, Code: CodeRateLimited, RetryAfter: all.left(now),
				Detail: "All apps together are asking for more than there is room for. Wait as many seconds as the Retry-After header says."}
		}
		all.count++
	}
	own.count++
	used.requests++
	return nil
}

// turnAway counts a request that is refused whatever the app's limit is.
func (g *Gate) turnAway(app App) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := usageKey{app.ClientID, g.now().UTC().Format(time.DateOnly)}
	used := g.usage[key]
	used.refused++
	g.usage[key] = used
}

// tally is the count of key's current minute. g.mu is held.
func (g *Gate) tally(key string, now time.Time) *tally {
	t := g.windows[key]
	if t == nil || now.Sub(t.start) >= window {
		t = &tally{start: now}
		g.windows[key] = t
	}
	return t
}

func (t *tally) left(now time.Time) time.Duration { return max(window-now.Sub(t.start), time.Second) }
