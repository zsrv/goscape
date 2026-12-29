package account

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

const appCallback = "https://app.test/callback?via=goscape"

// consentWorld is a portal without clients that log people in, an app that
// may ask players in both environments, and a browser that is logged in as the
// owner of three characters, one of them staff.
type consentWorld struct {
	*oidcWorld
	ids map[string]string // public ids by name
}

func newConsentWorld(t *testing.T) *consentWorld {
	t.Helper()
	p, s, srv, client, id, raw := authedPortal(t)
	w := &consentWorld{oidcWorld: &oidcWorld{T: t, p: p, s: s, base: srv.URL, browser: client, id: id, raw: raw}, ids: map[string]string{}}
	owner := seedVerifiedAccountWithCharacter(t, s, "maker@example.com", "maker")
	seedApp(t, s, owner)
	seedMayAsk(t, s)
	for _, name := range []string{"zezima", "second_one", "mod_ash"} {
		if _, err := s.CreateCharacter(t.Context(), id, name, 5); err != nil {
			t.Fatal(err)
		}
	}
	w.exec(`UPDATE account SET staff_mod_level = 2 WHERE username = 'mod_ash'`)
	for _, name := range []string{"zezima", "second_one", "mod_ash", "maker"} {
		var public string
		if err := s.db.QueryRowContext(t.Context(), s.db.Rebind(`SELECT public_id FROM account WHERE username = ?`), name).Scan(&public); err != nil {
			t.Fatal(err)
		}
		w.ids[name] = public
	}
	return w
}

// seedMayAsk lets the app of seedApp ask players, and says where they go back
// to.
func seedMayAsk(t *testing.T, s *Store) {
	t.Helper()
	now := time.Now().UTC()
	for _, env := range apiaccess.Environments {
		if _, err := s.db.ExecContext(t.Context(), s.db.Rebind(`INSERT INTO developer_redirect (public_id, client_id, uri, created_at) VALUES (?, ?, ?, ?)`),
			"r-"+string(env), "app-"+string(env), appCallback, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(t.Context(), s.db.Rebind(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES (1, ?, 60, 1, ?)`), apiaccess.ExperienceRead, now); err != nil {
		t.Fatal(err)
	}
}

func (w *consentWorld) exec(q string, args ...any) {
	w.Helper()
	if _, err := w.s.db.ExecContext(w.Context(), w.s.db.Rebind(q), args...); err != nil {
		w.Fatalf("%s: %v", q, err)
	}
}

func (w *consentWorld) request(more url.Values) url.Values {
	q := url.Values{"client_id": {"app-production"}, "redirect_uri": {appCallback}, "response_type": {"code"},
		"scope": {apiaccess.ExperienceRead}, "state": {"st&te"}, "code_challenge": {apiaccess.Challenge(verifier)}, "code_challenge_method": {"S256"}}
	for k, v := range more {
		if v == nil {
			q.Del(k)
			continue
		}
		q[k] = v
	}
	return q
}

// say posts an answer and returns where it leads, nil when nowhere.
func (w *consentWorld) say(q url.Values, answer, character string) (*url.URL, string) {
	w.Helper()
	resp, body := w.post("/oidc/authorize/character", url.Values{"request": {q.Encode()}, "answer": {answer}, "character": {character}})
	return w.sentTo(resp, body), body
}

// connect says yes for a character, and returns the app's first tokens.
func (w *consentWorld) connect(env apiaccess.Environment, character string) tokenAnswer {
	w.Helper()
	q := w.request(url.Values{"client_id": {"app-" + string(env)}})
	to, body := w.say(q, "yes", character)
	if to == nil || to.Query().Get("code") == "" {
		w.Fatalf("no code: %v %s", to, body)
	}
	a := w.askToken(env, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {appCallback}, "code_verifier": {verifier}})
	if a.status != http.StatusOK {
		w.Fatalf("no token: %d %v", a.status, a.body)
	}
	return a
}

func (w *consentWorld) askToken(env apiaccess.Environment, form url.Values) tokenAnswer {
	w.Helper()
	return askToken(w.T, w.base, "app-"+string(env), "secret-"+string(env), form)
}

func (w *consentWorld) refresh(refresh string) tokenAnswer {
	w.Helper()
	return w.askToken(apiaccess.Production, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
}

// admit is what an API with a player's data says to a token: whose it is, or
// the code of the refusal.
func (w *consentWorld) admit(env apiaccess.Environment, token string) string {
	w.Helper()
	app, err := apiaccess.NewGate(w.s.db, apiaccess.ExperienceRead, 0, testLogger(w.T)).Admit(w.Context(), token, env, func() bool { return true })
	if err != nil {
		return err.(*apiaccess.Refusal).Code
	}
	return app.Player.Name
}

func str(a tokenAnswer, key string) string { s, _ := a.body[key].(string); return s }

// The whole way: the app sends the player, the player picks a character and
// says yes, and the app reads that character's data until it is disconnected.
func TestConsent_Flow(t *testing.T) {
	w := newConsentWorld(t)
	w.exec(`UPDATE developer_app SET name = 'Skill <Planner>', homepage = 'https://planner.test/'`)
	q := w.request(nil)
	resp, body := w.get("/oidc/authorize?" + q.Encode())
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || w.sentTo(resp, body) != nil {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"Skill &lt;Planner&gt; asks to see", "not made by us", `href="https://planner.test/"`, "app.test", "experience history", "when you were playing",
		">Zezima<", ">Second One<", w.ids["zezima"], "You are logged in as a@example.com"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	for _, no := range []string{"Mod Ash", w.ids["mod_ash"], "Maker", "trial run", "Tester"} {
		if strings.Contains(body, no) {
			t.Errorf("the page says %q", no)
		}
	}

	to, _ := w.say(q, "yes", w.ids["second_one"])
	if to == nil || to.Host != "app.test" || to.Path != "/callback" {
		t.Fatalf("sent to %v", to)
	}
	back := to.Query()
	if back.Get("via") != "goscape" || back.Get("state") != "st&te" || back.Get("iss") != w.p.cfg.PublicURL || back.Get("code") == "" || len(back) != 4 {
		t.Errorf("sent back with %v", back)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {back.Get("code")}, "redirect_uri": {appCallback}, "code_verifier": {verifier}}
	a := w.askToken(apiaccess.Production, form)
	if a.status != 200 || str(a, "access_token") == "" || str(a, "refresh_token") == "" || a.body["token_type"] != "Bearer" || a.body["expires_in"] != 3600.0 ||
		a.body["scope"] != apiaccess.ExperienceRead || len(a.body) != 5 || a.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", a.status, a.body)
	}
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != "Second One" {
		t.Errorf("the token is for %q", got)
	}
	next := w.refresh(str(a, "refresh_token"))
	if next.status != 200 || str(next, "access_token") == "" || next.body["refresh_token"] != nil {
		t.Errorf("another: %d %v", next.status, next.body)
	}

	// The owner is told by mail, once, and on the settings page.
	w.p.mailWG.Wait()
	mails := w.p.mailer.(*recordingMailer).all()
	if len(mails) != 1 || mails[0].To != "a@example.com" || !strings.Contains(mails[0].Body, "Skill <Planner>") || !strings.Contains(mails[0].Body, "Second One") || !strings.Contains(mails[0].Body, "/settings/password") {
		t.Errorf("mails: %+v", mails)
	}
	if to, _ := w.say(q, "yes", w.ids["second_one"]); to == nil {
		t.Error("agreeing a second time leads nowhere")
	}
	w.p.mailWG.Wait()
	if n := w.p.mailer.(*recordingMailer).count(); n != 1 {
		t.Errorf("%d mails after agreeing to the same again", n)
	}
	if got := auditActions(t, w.s, "app.connect"); len(got) != 1 || got[0].Target != accountTarget(w.id) || !strings.Contains(got[0].Details, "client=app-production") || !strings.Contains(got[0].Details, w.ids["second_one"]) {
		t.Errorf("audit: %+v", got)
	}
	_, body = w.get("/settings/password")
	for _, want := range []string{"Apps that see your characters", "Skill &lt;Planner&gt;", "Second One", "experience history"} {
		if !strings.Contains(body, want) {
			t.Errorf("the settings do not say %q", want)
		}
	}

	// Disconnecting.
	m := regexp.MustCompile(`(?s)action="/settings/apps/disconnect">.*?name="id" value="(\d+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no button to disconnect")
	}
	if resp, _ := w.post("/settings/apps/disconnect", url.Values{"id": {m[1]}, "csrf": {"wrong"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("without the form: %d", resp.StatusCode)
	}
	if resp, _ := w.post("/settings/apps/disconnect", url.Values{"id": {"x"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("no number: %d", resp.StatusCode)
	}
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != "Second One" {
		t.Errorf("before disconnecting: %q", got)
	}
	if resp, _ := w.post("/settings/apps/disconnect", url.Values{"id": {m[1]}}); resp.StatusCode >= 400 {
		t.Errorf("disconnect: %d", resp.StatusCode)
	}
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != apiaccess.CodeInvalidToken {
		t.Errorf("after disconnecting: %q", got)
	}
	if a := w.refresh(str(a, "refresh_token")); a.status != 400 || a.body["error"] != "invalid_grant" {
		t.Errorf("a new token after disconnecting: %d %v", a.status, a.body)
	}
	if _, body = w.get("/settings/password"); strings.Contains(body, "Apps that see your characters") {
		t.Error("still in the settings")
	}
	if got := auditActions(t, w.s, "app.disconnect"); len(got) != 1 {
		t.Errorf("audit: %+v", got)
	}
}

// Somebody else's consent is not theirs to end.
func TestConsent_DisconnectOnlyOnesOwn(t *testing.T) {
	w := newConsentWorld(t)
	a := w.connect(apiaccess.Production, w.ids["zezima"])
	w.exec(`UPDATE player_consent SET account_id = 2`)
	w.exec(`UPDATE portal_character SET account_id = 2 WHERE username = 'zezima'`)
	w.post("/settings/apps/disconnect", url.Values{"id": {"1"}})
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != "Zezima" {
		t.Errorf("ended by somebody else: %q", got)
	}
	if got := auditActions(t, w.s, "app.disconnect"); len(got) != 0 {
		t.Errorf("audit: %+v", got)
	}
}

func TestConsent_TestEnvironment(t *testing.T) {
	w := newConsentWorld(t)
	_, body := w.get("/oidc/authorize?" + w.request(url.Values{"client_id": {"app-test"}}).Encode())
	for _, want := range []string{"trial run", "Tester 001", "Tester 120"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(body, "Zezima") {
		t.Error("the page offers a real character")
	}
	a := w.connect(apiaccess.Test, apiaccess.MadeUpPlayers[0].ID)
	if got := w.admit(apiaccess.Test, str(a, "access_token")); got != "Tester 001" {
		t.Errorf("the token is for %q", got)
	}
	w.p.mailWG.Wait()
	if n := w.p.mailer.(*recordingMailer).count(); n != 0 {
		t.Errorf("%d mails about a trial run", n)
	}
	if _, body = w.get("/settings/password"); !strings.Contains(body, "(a trial run)") {
		t.Error("the settings do not list it")
	}
}

// Whoever made up a request without a client, or with an address that is not
// that client's, must not choose where people are sent.
func TestConsent_NotSentOn(t *testing.T) {
	w := newConsentWorld(t)
	for name, more := range map[string]url.Values{
		"no client":              {"client_id": nil},
		"unknown client":         {"client_id": {"nobody"}},
		"two clients":            {"client_id": {"app-production", "app-test"}},
		"no address":             {"redirect_uri": nil},
		"another address":        {"redirect_uri": {"https://evil.test/"}},
		"another query":          {"redirect_uri": {"https://app.test/callback"}},
		"a longer one":           {"redirect_uri": {appCallback + "&x=1"}},
		"two addresses":          {"redirect_uri": {appCallback, "https://evil.test/"}},
		"markup for a client id": {"client_id": {`"><script>`}},
	} {
		q := w.request(more)
		resp, body := w.get("/oidc/authorize?" + q.Encode())
		if to := w.sentTo(resp, body); resp.StatusCode != http.StatusBadRequest || to != nil || strings.Contains(body, "evil.test") || strings.Contains(body, "<script>") {
			t.Errorf("%s: %d, sent to %v", name, resp.StatusCode, to)
		}
		if to, body := w.say(q, "yes", w.ids["zezima"]); to != nil {
			t.Errorf("%s, in the form: sent to %v %s", name, to, body)
		}
	}
	if resp, _ := w.post("/oidc/authorize/character", url.Values{"request": {"%zz"}, "answer": {"yes"}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a request that is none: %d", resp.StatusCode)
	}
}

// Everything else that is wrong is told the app.
func TestConsent_ToldTheApp(t *testing.T) {
	w := newConsentWorld(t)
	for name, c := range map[string]struct {
		more  url.Values
		error string
	}{
		"no response_type":       {url.Values{"response_type": nil}, "invalid_request"},
		"another response_type":  {url.Values{"response_type": {"token"}}, "unsupported_response_type"},
		"another response_mode":  {url.Values{"response_mode": {"fragment"}}, "invalid_request"},
		"no challenge":           {url.Values{"code_challenge": nil}, "invalid_request"},
		"a plain challenge":      {url.Values{"code_challenge_method": {"plain"}}, "invalid_request"},
		"no challenge method":    {url.Values{"code_challenge_method": nil}, "invalid_request"},
		"a challenge that isn't": {url.Values{"code_challenge": {"abc"}}, "invalid_request"},
		"a parameter twice":      {url.Values{"scope": {apiaccess.ExperienceRead, "x"}}, "invalid_request"},
		"too long":               {url.Values{"nonce": {strings.Repeat("x", maxOIDCQuery)}}, "invalid_request"},
		"no scope":               {url.Values{"scope": nil}, "invalid_scope"},
		"unknown scope":          {url.Values{"scope": {"openid"}}, "invalid_scope"},
		"the app's own":          {url.Values{"scope": {apiaccess.HiscoresRead}}, "invalid_scope"},
		"silently":               {url.Values{"prompt": {"none"}}, "consent_required"},
	} {
		resp, body := w.get("/oidc/authorize?" + w.request(c.more).Encode())
		to := w.sentTo(resp, body)
		if to == nil || to.Host != "app.test" || to.Query().Get("error") != c.error || to.Query().Get("error_description") == "" || to.Query().Get("state") != "st&te" || to.Query().Get("iss") == "" {
			t.Errorf("%s: sent to %v", name, to)
		}
	}
	q := w.request(nil)
	if to, _ := w.say(q, "no", w.ids["zezima"]); to == nil || to.Query().Get("error") != "access_denied" {
		t.Errorf("a no: sent to %v", to)
	}
	if to, _ := w.say(q, "", w.ids["zezima"]); to == nil || to.Query().Get("error") != "access_denied" {
		t.Errorf("no answer: sent to %v", to)
	}
	w.exec(`DELETE FROM developer_grant`)
	if to, _ := w.say(q, "yes", w.ids["zezima"]); to == nil || to.Query().Get("error") != "invalid_scope" {
		t.Errorf("access taken away while the player was reading: sent to %v", to)
	}
	w.exec(`UPDATE developer_app SET paused_at = ?`, time.Now().UTC())
	resp, body := w.get("/oidc/authorize?" + q.Encode())
	if to := w.sentTo(resp, body); to == nil || to.Query().Get("error") != "unauthorized_client" {
		t.Errorf("a paused app: sent to %v", to)
	}
}

// Only for a character that was offered, and only with the form.
func TestConsent_Answer(t *testing.T) {
	w := newConsentWorld(t)
	q := w.request(nil)
	for name, id := range map[string]string{"staff": w.ids["mod_ash"], "somebody else's": w.ids["maker"], "none": "", "made up": apiaccess.MadeUpPlayers[0].ID, "by name": "zezima"} {
		if to, body := w.say(q, "yes", id); to != nil || !strings.Contains(body, "pick one of the characters") {
			t.Errorf("%s: sent to %v", name, to)
		}
	}
	resp, body := w.post("/oidc/authorize/character", url.Values{"request": {q.Encode()}, "answer": {"yes"}, "character": {w.ids["zezima"]}, "csrf": {"wrong"}})
	if resp.StatusCode != http.StatusForbidden || w.sentTo(resp, body) != nil {
		t.Errorf("without the form: %d", resp.StatusCode)
	}
	var n int
	if err := w.s.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM player_consent`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d consents (%v)", n, err)
	}

	// Without a character there is a way to make one and come back.
	w.exec(`DELETE FROM portal_character WHERE account_id = ?`, w.id)
	_, body = w.get("/oidc/authorize?" + q.Encode())
	if !strings.Contains(body, "/characters/new?returnTo=%2foidc%2fauthorize%3f") || strings.Contains(body, "<select") {
		t.Errorf("no character: %s", body)
	}
}

// Somebody who is not logged in logs in first and comes back to the question.
func TestConsent_LogsInFirst(t *testing.T) {
	w := newConsentWorld(t)
	q := w.request(nil)
	w.exec(`DELETE FROM portal_session`)
	if to, _ := w.say(q, "yes", w.ids["zezima"]); to == nil || to.Path != oidcAuthorizePath || to.Query().Get("client_id") != "app-production" {
		t.Errorf("logged out before answering: sent to %v", to)
	}
	resp, body := w.get("/oidc/authorize?" + q.Encode())
	to := w.sentTo(resp, body)
	if to == nil || to.Path != "/login" || !strings.Contains(to.Query().Get("msg"), "Log in to go on to A.") {
		t.Fatalf("sent to %v", to)
	}
	resp, body = w.browserPost("/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}, "returnTo": {to.Query().Get("returnTo")}})
	to = w.sentTo(resp, body)
	if to == nil || to.Path != oidcAuthorizePath {
		t.Fatalf("after the login: %d, sent to %v", resp.StatusCode, to)
	}
	if _, body = w.get(to.String()); !strings.Contains(body, "asks to see one of your characters") {
		t.Errorf("no question: %s", body)
	}
}

// browserPost posts with whatever cookies the browser has now.
func (w *consentWorld) browserPost(path string, form url.Values) (*http.Response, string) {
	w.Helper()
	resp := postForm(w.T, w.browser, w.base+path, form)
	return resp, readBody(w.T, resp)
}

func TestConsent_TokenEndpoint(t *testing.T) {
	w := newConsentWorld(t)
	code := func() string {
		to, _ := w.say(w.request(nil), "yes", w.ids["zezima"])
		return to.Query().Get("code")
	}
	good := func() url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {code()}, "redirect_uri": {appCallback}, "code_verifier": {verifier}}
	}
	without := func(name string) url.Values { f := good(); f.Del(name); return f }
	with := func(name, value string) url.Values { f := good(); f.Set(name, value); return f }
	for name, c := range map[string]struct {
		id, secret string
		form       url.Values
		status     int
		code       string
	}{
		"wrong secret":     {"app-production", "secret-test", good(), 401, "invalid_client"},
		"no client":        {"", "", good(), 401, "invalid_client"},
		"another client":   {"app-test", "secret-test", good(), 400, "invalid_grant"},
		"no code":          {"app-production", "secret-production", without("code"), 400, "invalid_request"},
		"no verifier":      {"app-production", "secret-production", without("code_verifier"), 400, "invalid_request"},
		"no address":       {"app-production", "secret-production", without("redirect_uri"), 400, "invalid_request"},
		"another verifier": {"app-production", "secret-production", with("code_verifier", verifier+"x"), 400, "invalid_grant"},
		"made up":          {"app-production", "secret-production", with("code", "x"), 400, "invalid_grant"},
		"no refresh token": {"app-production", "secret-production", url.Values{"grant_type": {"refresh_token"}}, 400, "invalid_request"},
		"bad refresh":      {"app-production", "secret-production", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"x"}}, 400, "invalid_grant"},
		"for itself": {"app-production", "secret-production", url.Values{"grant_type": {"client_credentials"}, "scope": {apiaccess.ExperienceRead}},
			400, "invalid_scope"},
		"no grant type": {"app-production", "secret-production", url.Values{}, 400, "unsupported_grant_type"},
	} {
		a := askToken(t, w.base, c.id, c.secret, c.form)
		if a.status != c.status || a.body["error"] != c.code || a.body["error_description"] == "" || a.body["access_token"] != nil {
			t.Errorf("%s: %d %v", name, a.status, a.body)
		}
	}
	form := good()
	a := w.askToken(apiaccess.Production, form)
	if b := w.askToken(apiaccess.Production, form); a.status != 200 || b.status != 400 || b.body["error"] != "invalid_grant" {
		t.Errorf("a code twice: %d %d %v", a.status, b.status, b.body)
	}
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != apiaccess.CodeInvalidToken {
		t.Errorf("what it gave out the first time: %q", got)
	}
	for range playerTokenLimit {
		w.p.rl.Allow("playertoken:127.0.0.1", playerTokenLimit, appTokenWindow)
	}
	if a := w.askToken(apiaccess.Production, good()); a.status != 429 || a.header.Get("Retry-After") == "" {
		t.Errorf("over the limit: %d %v", a.status, a.body)
	}
	if resp := w.revoke("app-production", "secret-production", "x"); resp.StatusCode != 429 {
		t.Errorf("revoking over the limit: %d", resp.StatusCode)
	}
}

func (w *consentWorld) revoke(id, secret, token string) *http.Response {
	w.Helper()
	req, _ := http.NewRequestWithContext(w.Context(), http.MethodPost, w.base+"/oidc/revoke", strings.NewReader(url.Values{"token": {token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(id, secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.Fatal(err)
	}
	w.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestConsent_Revoke(t *testing.T) {
	w := newConsentWorld(t)
	a, other := w.connect(apiaccess.Production, w.ids["zezima"]), w.connect(apiaccess.Production, w.ids["second_one"])
	for name, c := range map[string]struct {
		id, secret, token string
		status            int
		code              string
	}{
		"wrong secret": {"app-production", "x", str(a, "refresh_token"), 401, "invalid_client"},
		"no token":     {"app-production", "secret-production", "", 400, "invalid_request"},
		"unknown":      {"app-production", "secret-production", "x", 200, ""},
		"not its own":  {"app-test", "secret-test", str(a, "refresh_token"), 200, ""},
	} {
		resp := w.revoke(c.id, c.secret, c.token)
		var body struct{ Error string }
		if raw, _ := io.ReadAll(resp.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if resp.StatusCode != c.status || body.Error != c.code || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %q", name, resp.StatusCode, body.Error)
		}
	}
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != "Zezima" {
		t.Errorf("after all that: %q", got)
	}
	if resp := w.revoke("app-production", "secret-production", str(a, "refresh_token")); resp.StatusCode != 200 {
		t.Errorf("%d", resp.StatusCode)
	}
	if got := w.admit(apiaccess.Production, str(a, "access_token")); got != apiaccess.CodeInvalidToken {
		t.Errorf("revoked: %q", got)
	}
	if got := w.admit(apiaccess.Production, str(other, "access_token")); got != "Second One" {
		t.Errorf("the other character's: %q", got)
	}
}

// The document that OAuth libraries configure themselves with is true.
func TestOAuthMetadata(t *testing.T) {
	w := newConsentWorld(t)
	resp, body := w.get("/.well-known/oauth-authorization-server")
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil || resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("%d %v %v", resp.StatusCode, resp.Header, err)
	}
	if doc["issuer"] != w.p.cfg.PublicURL {
		t.Errorf("issuer %v", doc["issuer"])
	}
	for _, scope := range doc["scopes_supported"].([]any) {
		if !apiaccess.Known(scope.(string)) {
			t.Errorf("scope %v", scope)
		}
	}
	for _, name := range []string{"authorization_endpoint", "token_endpoint", "revocation_endpoint"} {
		path, ok := strings.CutPrefix(doc[name].(string), w.p.cfg.PublicURL)
		if !ok {
			t.Errorf("%s: %v", name, doc[name])
		}
		r := httptest.NewRequest(http.MethodPost, path, nil)
		if name == "authorization_endpoint" {
			r = httptest.NewRequest(http.MethodGet, path, nil)
		}
		rec := httptest.NewRecorder()
		w.p.routes().ServeHTTP(rec, r)
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
}

// Sites that log people in and apps ask at one address, and each is answered
// as what it is.
func TestConsent_BesideOIDC(t *testing.T) {
	w := newOIDCWorld(t, "zezima")
	owner := seedVerifiedAccountWithCharacter(t, w.s, "maker@example.com", "maker")
	seedApp(t, w.s, owner)
	seedMayAsk(t, w.s)
	c := &consentWorld{oidcWorld: w}
	if _, body := w.get("/oidc/authorize?" + c.request(nil).Encode()); !strings.Contains(body, "asks to see one of your characters") {
		t.Errorf("an app: %s", body)
	}
	q := w.request(nil)
	if _, body := w.get("/oidc/authorize?" + q.Encode()); !strings.Contains(body, "The Forum") || strings.Contains(body, "asks to see one of your characters") {
		t.Errorf("a site: %s", body)
	}
	// An answer to the one question is none to the other.
	if to, _ := c.say(q, "yes", "x"); to != nil {
		t.Errorf("a site's request, answered as an app's: sent to %v", to)
	}
	resp, body := w.answer(c.request(nil), "yes")
	if to := w.sentTo(resp, body); to != nil {
		t.Errorf("an app's request, answered as a site's: sent to %v", to)
	}
	code := w.authorize(q).Get("code")
	if a := askToken(t, w.base, "app-production", "secret-production", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {forumBack}, "code_verifier": {verifier}}); a.status != 400 || a.body["error"] != "invalid_grant" {
		t.Errorf("a site's code, redeemed by an app: %d %v", a.status, a.body)
	}
	if got := w.exchange(code, nil); got.Status != 200 {
		t.Errorf("by the site: %+v", got)
	}
	resp, body = w.get("/.well-known/openid-configuration")
	var doc struct {
		Grants []string `json:"grant_types_supported"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil || resp.StatusCode != 200 || slices.Contains(doc.Grants, "refresh_token") {
		t.Errorf("what is said to sites: %d %v %v", resp.StatusCode, doc, err)
	}
}
