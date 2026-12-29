package apiaccess

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	callback = "https://app.example.com/callback"
	verifier = "a-verifier-of-at-least-forty-three-characters-0123"
)

func playerID(n int) string { return fmt.Sprintf("00000000-0000-4000-a000-%012d", n) }

// newPlayers is newWorld with an app that may ask players in both
// environments, and with characters: 1 "Zezima" and 2 "Second One" are of
// account 1, 3 "Mod Ash" is too and is staff, 4 "Other" is of account 2.
func newPlayers(t *testing.T) *world {
	w := newWorld(t)
	w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('b@example.com', 1, 'x', 'active', ?, ?)`, start, start)
	for i, c := range []struct {
		name         string
		owner, staff int
	}{{"zezima", 1, 0}, {"second_one", 1, 1}, {"mod_ash", 1, 2}, {"other", 2, 0}} {
		w.exec(`INSERT INTO account (username, password, staff_mod_level, public_id) VALUES (?, 'x', ?, ?)`, c.name, c.staff, playerID(i+1))
		w.exec(`INSERT INTO portal_character (account_id, username, game_account_id, created_at) VALUES (?, ?, ?, ?)`, c.owner, c.name, i+1, start)
	}
	w.mayAsk("app")
	return w
}

// mayAsk gives an app the permission to ask players, and the address they go
// back to.
func (w *world) mayAsk(app string) {
	w.t.Helper()
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES ((SELECT id FROM developer_app WHERE public_id = ?), ?, 100, 1, ?)`, app, ExperienceRead, start)
	for _, env := range Environments {
		w.exec(`INSERT INTO developer_redirect (public_id, client_id, uri, created_at) VALUES (?, ?, ?, ?)`, app+string(env), app+"-"+string(env), callback, start)
	}
}

// agree has the owner of account say yes, and returns the code.
func (w *world) agree(client string, account int64, player string) string {
	w.t.Helper()
	a, err := Apply(w.t.Context(), w.db, w.now, client, callback)
	if err != nil {
		w.t.Fatal(err)
	}
	scope, err := a.Scope(ExperienceRead)
	if err != nil {
		w.t.Fatal(err)
	}
	code, _, err := Agree(w.t.Context(), w.db, w.now, a, account, player, scope, Challenge(verifier))
	if err != nil {
		w.t.Fatal(err)
	}
	return code
}

func (w *world) redeem(client, code string) (*Token, error) {
	return Redeem(w.t.Context(), w.db, w.now, client, "s-"+client, code, callback, verifier)
}

func (w *world) refresh(client, token string) (*Token, error) {
	return Refresh(w.t.Context(), w.db, w.now, client, "s-"+client, token, "")
}

// connect is all of it: the owner says yes and the app has its tokens.
func (w *world) connect(client string, account int64, player string) *Token {
	w.t.Helper()
	tok, err := w.redeem(client, w.agree(client, account, player))
	if err != nil {
		w.t.Fatal(err)
	}
	return tok
}

func (w *world) playersGate() *Gate {
	g := NewGate(w.db, PlayerDataV1, 0, slog.New(slog.DiscardHandler))
	g.now = func() time.Time { return w.now }
	return g
}

func (w *world) count(query string, args ...any) (n int) {
	w.t.Helper()
	if err := w.db.QueryRowContext(w.t.Context(), w.db.Rebind(query), args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	return n
}

// isGrant is whether err is that a code or a refresh token is no good.
func isGrant(err error) bool { _, ok := errors.AsType[*GrantError](err); return ok }

// What a player agreed to is that player's, for the app that asked, there.
func TestConsent(t *testing.T) {
	w := newPlayers(t)
	g := w.playersGate()
	tok := w.connect("app-production", 1, playerID(2))
	if tok.Scope != ExperienceRead || tok.TTL != TokenTTL || tok.Refresh == "" || tok.Refresh == tok.Raw {
		t.Fatalf("%+v", tok)
	}
	app, err := g.Admit(t.Context(), tok.Raw, Production, welcome)
	want := App{ID: "app", ClientID: "app-production", Environment: Production, PerMinute: 100, Reviewed: true, Player: Player{ID: playerID(2), Name: "Second One", Account: 2}}
	if err != nil || *app != want {
		t.Errorf("%+v %v", app, err)
	}
	again, err := w.refresh("app-production", tok.Refresh)
	if err != nil || again.Raw == tok.Raw || again.Refresh != "" || again.Scope != ExperienceRead {
		t.Fatalf("%+v %v", again, err)
	}
	for name, raw := range map[string]string{"the first token": tok.Raw, "the next": again.Raw} {
		if got := code(t, g, raw, Production); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := code(t, g, tok.Raw, Test); got != CodeWrongEnvironment {
		t.Errorf("in the test environment: %q", got)
	}
	if got := code(t, g, tok.Refresh, Production); got != CodeInvalidToken {
		t.Errorf("a refresh token as a token: %q", got)
	}

	test := w.connect("app-test", 1, MadeUpPlayers[1].ID)
	if app, err := g.Admit(t.Context(), test.Raw, Test, welcome); err != nil || app.Player != MadeUpPlayers[1] || app.PerMinute != TestPerMinute {
		t.Errorf("test: %+v %v", app, err)
	}
	if n := w.count(`SELECT COUNT(*) FROM player_consent_token WHERE token_hash LIKE 'goscape%'`) + w.count(`SELECT COUNT(*) FROM player_consent_code WHERE code_hash LIKE 'goscape%'`); n != 0 {
		t.Errorf("%d stored in the clear", n)
	}
}

// The operator's yes and the player's are two things, and neither does for the
// other.
func TestConsent_TakesBoth(t *testing.T) {
	w := newPlayers(t)
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES (1, ?, 100, 1, ?)`, HiscoresRead, start)
	g := w.playersGate()

	// The app's own token, in either environment, is not a player's.
	for _, env := range Environments {
		own := w.token("app-" + string(env))
		if got := code(t, g, own, env); got != CodeConsentMissing {
			t.Errorf("%s, the app's own token: %q", env, got)
		}
		_, err := w.issue("app-"+string(env), ExperienceRead)
		if e, ok := errors.AsType[*ScopeError](err); !ok || !strings.Contains(e.Error(), "send the player") {
			t.Errorf("%s, asked for by the app itself: %v", env, err)
		}
	}
	if tok, err := w.issue("app-test", ""); err != nil || tok.Scope != FeedRead+" "+HiscoresRead || tok.Refresh != "" {
		t.Errorf("all it may have for itself: %+v %v", tok, err)
	}
	// Were such a token to say otherwise, it would still be nobody's.
	own := w.token("app-production")
	w.exec(`UPDATE developer_token SET scope = ? WHERE token_hash = ?`, ExperienceRead, Hash(own))
	if got := code(t, w.playersGate(), own, Production); got != CodeConsentMissing {
		t.Errorf("a token that claims it: %q", got)
	}

	// A player's token opens nothing that is the app's.
	tok := w.connect("app-production", 1, playerID(1))
	if got := code(t, w.gate(0), tok.Raw, Production); got != CodePermissionMissing {
		t.Errorf("a player's token at the hiscores: %q", got)
	}

	// The operator takes the access back: the consent alone is not enough.
	w.exec(`DELETE FROM developer_grant WHERE permission = ?`, ExperienceRead)
	w.now = w.now.Add(lookAgain)
	if got := code(t, g, tok.Raw, Production); got != CodePermissionMissing {
		t.Errorf("without the operator's yes: %q", got)
	}
	if _, err := w.refresh("app-production", tok.Refresh); err == nil {
		t.Error("a new token without the operator's yes")
	} else if e, ok := errors.AsType[*ScopeError](err); !ok || e.Permission != ExperienceRead {
		t.Errorf("a new token without the operator's yes: %v", err)
	}
	a, err := Apply(t.Context(), w.db, w.now, "app-production", callback)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Scope(ExperienceRead); err == nil || !strings.Contains(err.Error(), "ask for it in the developer portal") {
		t.Errorf("asking a player without the operator's yes: %v", err)
	}
	w.mayAsk2()
	if _, err := w.refresh("app-production", tok.Refresh); err != nil {
		t.Errorf("given back: %v", err)
	}
}

// mayAsk2 gives the app back what mayAsk gave it.
func (w *world) mayAsk2() {
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES (1, ?, 100, 1, ?)`, ExperienceRead, start)
}

func TestApply(t *testing.T) {
	w := newPlayers(t)
	w.exec(`UPDATE developer_app SET homepage = 'https://app.example.com'`)
	a, err := Apply(t.Context(), w.db, w.now, "app-test", callback)
	if err != nil || a.Name != "app" || a.Environment != Test || a.Homepage != "https://app.example.com" || a.RedirectURI != callback {
		t.Fatalf("%+v %v", a, err)
	}
	for name, c := range map[string]struct {
		client, redirect string
		want             error
	}{
		"unknown client":        {"nobody", callback, ErrClient},
		"another address":       {"app-test", "https://evil.example.com/", ErrRedirect},
		"one that begins alike": {"app-test", callback + "/x", ErrRedirect},
		"none":                  {"app-test", "", ErrRedirect},
	} {
		if _, err := Apply(t.Context(), w.db, w.now, c.client, c.redirect); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.exec(`DELETE FROM developer_redirect WHERE client_id = 'app-production'`)
	if _, err := Apply(t.Context(), w.db, w.now, "app-production", callback); !errors.Is(err, ErrRedirect) {
		t.Errorf("the address of the other environment: %v", err)
	}

	for asked, want := range map[string]string{
		"": "say what the player is asked for", HiscoresRead: "is not a player's to give", "bank:read": "no such scope",
		ExperienceRead + " " + FeedRead: "is not a player's to give",
	} {
		if _, err := a.Scope(asked); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("asked for %q: %v", asked, err)
		}
	}
	if scope, err := a.Scope(" " + ExperienceRead + " " + ExperienceRead); err != nil || scope != ExperienceRead {
		t.Errorf("%q %v", scope, err)
	}
	w.exec(`UPDATE developer_app SET paused_at = ?`, start)
	if a, err = Apply(t.Context(), w.db, w.now, "app-test", callback); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Scope(ExperienceRead); !errors.Is(err, ErrOff) {
		t.Errorf("a paused app: %v", err)
	}
}

// Whoever has the account can agree for its characters and for no others, and
// not for staff.
func TestPlayers(t *testing.T) {
	w := newPlayers(t)
	names := func(env Environment, account int64) (out string) {
		t.Helper()
		list, err := Players(t.Context(), w.db, env, account)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			out += p.Name + "; "
		}
		return out
	}
	if got := names(Production, 1); got != "Zezima; Second One; " {
		t.Errorf("%q", got)
	}
	if got := names(Test, 1); got != "Tester 001; Tester 060; Tester 120; " {
		t.Errorf("test: %q", got)
	}
	a, err := Apply(t.Context(), w.db, w.now, "app-production", callback)
	if err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"staff": playerID(3), "somebody else's": playerID(4), "made up": MadeUpPlayers[0].ID, "none": ""} {
		if _, _, err := Agree(t.Context(), w.db, w.now, a, 1, id, ExperienceRead, Challenge(verifier)); !errors.Is(err, ErrPlayer) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.exec(`UPDATE account SET deleted_at = ? WHERE id = 1`, start)
	if got := names(Production, 1); got != "Second One; " {
		t.Errorf("after one was deleted: %q", got)
	}
	if n := w.count(`SELECT COUNT(*) FROM player_consent`); n != 0 {
		t.Errorf("%d consents", n)
	}
}

func TestRedeem_Refuses(t *testing.T) {
	w := newPlayers(t)
	w.addApp("second")
	w.mayAsk("second")
	try := func(name string, want func(error) bool, client, secret, code, redirect, verifier string) {
		t.Helper()
		if tok, err := Redeem(t.Context(), w.db, w.now, client, secret, code, redirect, verifier); err == nil || !want(err) {
			t.Errorf("%s: %+v %v", name, tok, err)
		}
	}
	const me, mine = "app-production", "s-app-production"
	wrongClient := func(err error) bool { return errors.Is(err, ErrClient) }
	c := w.agree(me, 1, playerID(1))
	try("wrong secret", wrongClient, me, "s-app-test", c, callback, verifier)
	try("another client", isGrant, "second-production", "s-second-production", c, callback, verifier)
	try("the other environment", isGrant, "app-test", "s-app-test", c, callback, verifier)
	try("another address", isGrant, me, mine, c, callback+"/x", verifier)
	try("another verifier", isGrant, me, mine, c, callback, verifier+"x")
	try("no verifier", isGrant, me, mine, c, callback, "")
	try("the challenge itself", isGrant, me, mine, c, callback, Challenge(verifier))
	try("made up", isGrant, me, mine, "goscape_code_X", callback, verifier)
	try("the hash that is stored", isGrant, me, mine, Hash(c), callback, verifier)
	// None of these used it up.
	if _, err := w.redeem(me, c); err != nil {
		t.Errorf("the code after all that: %v", err)
	}

	c = w.agree(me, 1, playerID(1))
	w.now = w.now.Add(CodeTTL)
	try("a minute later", isGrant, me, mine, c, callback, verifier)
	c = w.agree(me, 1, playerID(1))
	w.exec(`UPDATE developer_app SET paused_at = ? WHERE public_id = 'app'`, start)
	try("paused", func(err error) bool { return errors.Is(err, ErrOff) }, me, mine, c, callback, verifier)
	w.exec(`UPDATE developer_app SET paused_at = NULL`)
	w.exec(`UPDATE portal_account SET status = 'disabled' WHERE id = 2`)
	c = w.agree(me, 2, playerID(4))
	try("of a disabled account", isGrant, me, mine, c, callback, verifier)
	w.exec(`DELETE FROM developer_grant WHERE app_id = 1`)
	c = w.agree2(me, 1, playerID(1))
	try("without the operator's yes", func(err error) bool { _, ok := errors.AsType[*ScopeError](err); return ok }, me, mine, c, callback, verifier)
}

// agree2 is agree for an app that was let ask and is not any more.
func (w *world) agree2(client string, account int64, player string) string {
	w.t.Helper()
	code, _, err := Agree(w.t.Context(), w.db, w.now, &Applicant{ClientID: client, Environment: Production, RedirectURI: callback}, account, player, ExperienceRead, Challenge(verifier))
	if err != nil {
		w.t.Fatal(err)
	}
	return code
}

// A code is good once. One that comes twice takes back what it gave out, and
// nothing else.
func TestRedeem_Once(t *testing.T) {
	w := newPlayers(t)
	g := w.playersGate()
	before := w.connect("app-production", 1, playerID(1))
	c := w.agree("app-production", 1, playerID(1))
	first, err := w.redeem("app-production", c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.redeem("app-production", c); !isGrant(err) {
		t.Errorf("a second time: %v", err)
	}
	if got := code(t, g, first.Raw, Production); got != CodeInvalidToken {
		t.Errorf("the token it gave out: %q", got)
	}
	if _, err := w.refresh("app-production", first.Refresh); !isGrant(err) {
		t.Errorf("the refresh token it gave out: %v", err)
	}
	if got := code(t, g, before.Raw, Production); got != "" {
		t.Errorf("a token of the same consent from before: %q", got)
	}
	if _, err := w.refresh("app-production", before.Refresh); err != nil {
		t.Errorf("a refresh token from before: %v", err)
	}
}

// Of several who come with the same code at the same moment one is first, and
// as with a code that comes back later, it is left with nothing.
func TestRedeem_AtOnce(t *testing.T) {
	w := newPlayers(t)
	for range 5 {
		c := w.agree("app-production", 1, playerID(1))
		var given atomic.Int32
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				switch _, err := w.redeem("app-production", c); {
				case err == nil:
					given.Add(1)
				case !isGrant(err):
					t.Errorf("neither a token nor a refusal: %v", err)
				}
			})
		}
		wg.Wait()
		if given.Load() != 1 {
			t.Errorf("%d tokens for one code", given.Load())
		}
		if n := w.count(`SELECT COUNT(*) FROM player_consent_token`); n != 0 {
			t.Errorf("%d refresh tokens are still good", n)
		}
	}
}

func TestRefresh_Refuses(t *testing.T) {
	w := newPlayers(t)
	w.addApp("second")
	tok := w.connect("app-production", 1, playerID(1))
	refuse := func(name, client, secret, refresh string, want func(error) bool) {
		t.Helper()
		if _, err := Refresh(t.Context(), w.db, w.now, client, secret, refresh, ""); err == nil || !want(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	const me, mine = "app-production", "s-app-production"
	refuse("wrong secret", me, "x", tok.Refresh, func(err error) bool { return errors.Is(err, ErrClient) })
	refuse("another client", "second-production", "s-second-production", tok.Refresh, isGrant)
	refuse("an access token", me, mine, tok.Raw, isGrant)
	refuse("the hash that is stored", me, mine, Hash(tok.Refresh), isGrant)
	refuse("nothing", me, mine, "", isGrant)
	if _, err := Refresh(t.Context(), w.db, w.now, me, mine, tok.Refresh, HiscoresRead); err == nil {
		t.Error("for something the player was not asked for")
	}
	if got, err := Refresh(t.Context(), w.db, w.now, me, mine, tok.Refresh, ExperienceRead); err != nil || got.Scope != ExperienceRead {
		t.Errorf("for what they were: %+v %v", got, err)
	}
	w.exec(`UPDATE developer_app SET paused_at = ? WHERE public_id = 'app'`, start)
	refuse("paused", me, mine, tok.Refresh, func(err error) bool { return errors.Is(err, ErrOff) })
}

// A consent is over when the owner ends it, when the app does, when the
// account or the character is not what it was, and when nobody uses it.
func TestConsent_Ends(t *testing.T) {
	for name, c := range map[string]struct {
		end func(w *world, tok *Token)
		// back is whether it goes on once undo is run.
		undo func(w *world)
	}{
		"by the owner": {end: func(w *world, _ *Token) {
			list := w.consents(1)
			if len(list) != 2 || list[1].Player != "Zezima" {
				t.Fatalf("%+v", list)
			}
			if ok, err := EndConsent(w.t.Context(), w.db, 2, list[1].ID); err != nil || ok {
				t.Errorf("by somebody else: %v %v", ok, err)
			}
			if ok, err := EndConsent(w.t.Context(), w.db, 1, list[1].ID); err != nil || !ok {
				t.Errorf("%v %v", ok, err)
			}
		}},
		"by the app, with the refresh token": {end: func(w *world, tok *Token) { w.revoke(tok.Refresh, true) }},
		"by the app, with the token":         {end: func(w *world, tok *Token) { w.revoke(tok.Raw, true) }},
		"disabled": {end: func(w *world, _ *Token) { w.exec(`UPDATE portal_account SET status = 'disabled' WHERE id = 1`) },
			undo: func(w *world) { w.exec(`UPDATE portal_account SET status = 'active' WHERE id = 1`) }},
		"staff": {end: func(w *world, _ *Token) { w.exec(`UPDATE account SET staff_mod_level = 2 WHERE id = 1`) },
			undo: func(w *world) { w.exec(`UPDATE account SET staff_mod_level = 0 WHERE id = 1`) }},
		"the character is deleted":  {end: func(w *world, _ *Token) { w.exec(`UPDATE account SET deleted_at = ? WHERE id = 1`, start) }},
		"the character is not ours": {end: func(w *world, _ *Token) { w.exec(`UPDATE portal_character SET account_id = 2 WHERE id = 1`) }},
		"the account is deleted":    {end: func(w *world, _ *Token) { w.exec(`DELETE FROM portal_account WHERE id = 1`) }},
		"the app is deleted":        {end: func(w *world, _ *Token) { w.exec(`DELETE FROM developer_client WHERE client_id = 'app-production'`) }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPlayers(t)
			// Of somebody else's team, so that disabling the owner is not
			// disabling the app.
			w.exec(`UPDATE developer_member SET account_id = 2`)
			g := w.playersGate()
			tok, other := w.connect("app-production", 1, playerID(1)), w.connect("app-production", 1, playerID(2))
			if got := code(t, g, tok.Raw, Production); got != "" {
				t.Fatalf("before: %q", got)
			}
			c.end(w, tok)
			w.now = w.now.Add(lookAgain)
			if got := code(t, g, tok.Raw, Production); got != CodeInvalidToken {
				t.Errorf("its token: %q", got)
			}
			if _, err := w.refresh("app-production", tok.Refresh); !isGrant(err) && !errors.Is(err, ErrClient) {
				t.Errorf("its refresh token: %v", err)
			}
			if strings.HasPrefix(name, "by") || name == "staff" || strings.HasPrefix(name, "the character") {
				if got := code(t, g, other.Raw, Production); got != "" {
					t.Errorf("the other character's token: %q", got)
				}
			}
			if c.undo == nil {
				return
			}
			c.undo(w)
			w.now = w.now.Add(lookAgain)
			if got := code(t, g, tok.Raw, Production); got != "" {
				t.Errorf("after that is over: %q", got)
			}
		})
	}
}

func (w *world) consents(account int64) []Consent {
	w.t.Helper()
	list, err := Consents(w.t.Context(), w.db, w.now, account)
	if err != nil {
		w.t.Fatal(err)
	}
	return list
}

func (w *world) revoke(token string, ends bool) {
	w.t.Helper()
	if got, err := Revoke(w.t.Context(), w.db, "app-production", "s-app-production", token); err != nil || got != ends {
		w.t.Errorf("revoke: %v %v", got, err)
	}
}

// Taking back works for a client's own tokens and nobody else's.
func TestRevoke(t *testing.T) {
	w := newPlayers(t)
	w.addApp("second")
	w.mayAsk("second")
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES (1, ?, 100, 1, ?), (2, ?, 100, 1, ?)`, HiscoresRead, start, HiscoresRead, start)
	theirs, theirOwn := w.connect("second-production", 1, playerID(1)), w.token("second-production")
	own := w.token("app-production")
	for _, raw := range []string{theirs.Raw, theirs.Refresh, theirOwn, "made up", "", own} {
		w.revoke(raw, false)
	}
	if got := code(t, w.playersGate(), theirs.Raw, Production); got != "" {
		t.Errorf("another app's: %q", got)
	}
	if got := code(t, w.gate(0), theirOwn, Production); got != "" {
		t.Errorf("another app's own: %q", got)
	}
	if got := code(t, w.gate(0), own, Production); got != CodeInvalidToken {
		t.Errorf("its own: %q", got)
	}
	if _, err := Revoke(t.Context(), w.db, "app-production", "x", theirs.Raw); !errors.Is(err, ErrClient) {
		t.Errorf("wrong secret: %v", err)
	}
	// An app that is stopped can still let go.
	tok := w.connect("app-production", 1, playerID(1))
	w.exec(`UPDATE developer_app SET paused_at = ?`, start)
	w.revoke(tok.Refresh, true)
}

func TestConsent_Lapses(t *testing.T) {
	w := newPlayers(t)
	tok := w.connect("app-production", 1, playerID(1))
	for range 3 { // each use counts from the start again
		w.now = w.now.Add(ConsentLapses - time.Second)
		if _, err := w.refresh("app-production", tok.Refresh); err != nil {
			t.Fatalf("in use: %v", err)
		}
	}
	since := w.consents(1)[0].Since
	w.now = w.now.Add(ConsentLapses)
	if _, err := w.refresh("app-production", tok.Refresh); !isGrant(err) {
		t.Errorf("not used for so long: %v", err)
	}
	if list := w.consents(1); len(list) != 0 {
		t.Errorf("still shown: %+v", list)
	}
	// Agreeing once more does not wake up what the app had before.
	w.connect("app-production", 1, playerID(1))
	if _, err := w.refresh("app-production", tok.Refresh); !isGrant(err) {
		t.Errorf("a refresh token of the consent before: %v", err)
	}
	if list := w.consents(1); len(list) != 1 || !list[0].Since.After(since) {
		t.Errorf("%+v, before that since %v", list, since)
	}
}

func TestConsents(t *testing.T) {
	w := newPlayers(t)
	if list := w.consents(1); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
	first := w.connect("app-production", 1, playerID(2))
	w.now = w.now.Add(time.Hour)
	w.connect("app-test", 1, MadeUpPlayers[2].ID)
	w.connect("app-production", 2, playerID(4))
	w.now = w.now.Add(time.Hour)
	if _, err := w.refresh("app-production", first.Refresh); err != nil {
		t.Fatal(err)
	}
	list := w.consents(1)
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
	if k := list[0]; k.App != "app" || k.Environment != Test || k.Player != "Tester 120" || !k.Since.Equal(start.Add(time.Hour)) {
		t.Errorf("%+v", k)
	}
	if k := list[1]; k.Environment != Production || k.Player != "Second One" || !k.Since.Equal(start) || !k.LastUsed.Equal(w.now) || strings.Join(k.Scope, " ") != ExperienceRead {
		t.Errorf("%+v", k)
	}

	// Asked again, it is the same consent, and says that nothing is new.
	a, err := Apply(t.Context(), w.db, w.now, "app-production", callback)
	if err != nil {
		t.Fatal(err)
	}
	for player, want := range map[string]bool{playerID(2): false, playerID(1): true} {
		if _, isNew, err := Agree(t.Context(), w.db, w.now, a, 1, player, ExperienceRead, Challenge(verifier)); err != nil || isNew != want {
			t.Errorf("%s: %v %v", player, isNew, err)
		}
	}
	if list := w.consents(1); len(list) != 3 || !list[2].Since.Equal(start) {
		t.Errorf("%+v", list)
	}
}

// An app that asks again and again keeps its latest refresh tokens.
func TestRefresh_Most(t *testing.T) {
	w := newPlayers(t)
	other := w.connect("app-production", 2, playerID(4))
	var all []*Token
	for range maxRefresh + 2 {
		all = append(all, w.connect("app-production", 1, playerID(1)))
	}
	for i, tok := range all {
		if _, err := w.refresh("app-production", tok.Refresh); (err == nil) != (i >= 2) {
			t.Errorf("number %d: %v", i, err)
		}
	}
	if _, err := w.refresh("app-production", other.Refresh); err != nil {
		t.Errorf("another player's: %v", err)
	}
}

func TestCheckRedirect(t *testing.T) {
	for raw, want := range map[string][2]string{ // what is said in production and in test
		"https://app.example.com/callback":      {"", ""},
		"https://app.example.com:8443/cb?x=1":   {"", ""},
		"http://localhost:3000/callback":        {"over http", ""},
		"http://127.0.0.1/callback":             {"over http", ""},
		"http://[::1]:3000/callback":            {"over http", ""},
		"http://app.example.com/callback":       {"over http", "must begin with https"},
		"http://localhost.example.com/":         {"over http", "must begin with https"},
		"http://192.0.2.1/":                     {"over http", "must begin with https"},
		"/callback":                             {"complete", "complete"},
		"":                                      {"complete", "complete"},
		"https://":                              {"complete", "complete"},
		"https://:443/":                         {"complete", "complete"},
		"myapp://callback":                      {"complete", "complete"},
		"javascript:alert(1)//https://x/":       {"complete", "complete"},
		"https://app.example.com/#x":            {"fragment", "fragment"},
		"https://app.example.com/#":             {"fragment", "fragment"},
		"https://a:b@app.example.com/":          {"user name", "user name"},
		"https://*.example.com/":                {"wildcards", "wildcards"},
		"https://app.example.com/ x":            {"wildcards", "wildcards"},
		"https://app.example.com/\u00e4":        {"wildcards", "wildcards"},
		"https://x/" + strings.Repeat("a", 300): {"300", "300"},
	} {
		for i, env := range []Environment{Production, Test} {
			if got := CheckRedirect(env, raw); (got == "") != (want[i] == "") || !strings.Contains(got, want[i]) {
				t.Errorf("%s in %s: %q, want %q", raw, env, got, want[i])
			}
		}
	}
}

// A player's token says so when a gate has nothing of a player's behind it,
// and what to do about each refusal is about players.
func TestGate_PlayersWords(t *testing.T) {
	w := newPlayers(t)
	if d := w.playersGate().Required().Detail; !strings.Contains(d, "ask the player") {
		t.Errorf("without a token: %s", d)
	}
	_, err := w.playersGate().Admit(t.Context(), "x", Production, welcome)
	if err == nil || !strings.Contains(err.Error(), "refresh token") {
		t.Errorf("unknown: %v", err)
	}
	if _, err := w.gate(0).Admit(t.Context(), "x", Production, welcome); err == nil || strings.Contains(err.Error(), "refresh token") {
		t.Errorf("unknown at the hiscores: %v", err)
	}
	tok := w.connect("app-production", 1, playerID(1))
	if _, err := w.gate(0).Admit(t.Context(), tok.Raw, Production, welcome); err == nil || !strings.Contains(err.Error(), "The token is a player's") {
		t.Errorf("a player's at the hiscores: %v", err)
	}
}

// An app is told how many characters it sees, and that is those it sees.
func TestAgreed(t *testing.T) {
	w := newPlayers(t)
	agreed := func(client string) int {
		t.Helper()
		n, err := Agreed(t.Context(), w.db, w.now, client)
		if err != nil {
			t.Fatal(err)
		}
		return n[ExperienceRead]
	}
	w.connect("app-production", 2, playerID(4))
	w.now = w.now.Add(time.Hour)
	w.connect("app-production", 1, playerID(1))
	w.connect("app-production", 1, playerID(2))
	w.connect("app-test", 1, MadeUpPlayers[0].ID)
	if p, test := agreed("app-production"), agreed("app-test"); p != 3 || test != 1 {
		t.Errorf("%d and %d in test", p, test)
	}
	w.exec(`UPDATE account SET staff_mod_level = 2 WHERE public_id = ?`, playerID(2))
	if n := agreed("app-production"); n != 2 {
		t.Errorf("one is staff now: %d", n)
	}
	w.now = w.now.Add(ConsentLapses - time.Minute)
	if n := agreed("app-production"); n != 1 {
		t.Errorf("one has lapsed: %d", n)
	}
}
