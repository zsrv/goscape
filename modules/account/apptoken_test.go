package account

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// tokenAnswer is a reply of the token endpoint.
type tokenAnswer struct {
	status int
	header http.Header
	body   map[string]any
}

// askToken posts form to the token endpoint, with id and secret in the
// header unless id is "".
func askToken(t *testing.T, base, id, secret string, form url.Values) tokenAnswer {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/oidc/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if id != "" {
		req.SetBasicAuth(id, secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	a := tokenAnswer{status: resp.StatusCode, header: resp.Header}
	if err := json.NewDecoder(resp.Body).Decode(&a.body); err != nil {
		t.Fatalf("%d, not JSON: %v", a.status, err)
	}
	return a
}

// seedApp adds an app of somebody's team, with a client for each environment
// ("app-test", "app-production") and the secrets "secret-test" and
// "secret-production".
func seedApp(t *testing.T, s *Store, owner int64) {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(t.Context(), s.db.Rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	now := time.Now().UTC()
	exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('t', 'T', ?)`, now)
	exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m', 1, ?, 'lead', ?)`, owner, now)
	exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('a', 1, 'A', ?)`, now)
	for _, env := range apiaccess.Environments {
		exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES (?, 1, ?)`, "app-"+string(env), string(env))
		exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_at) VALUES (?, ?, 1, ?, 'x', ?)`,
			string(env), "app-"+string(env), apiaccess.Hash("secret-"+string(env)), now)
	}
}

// Apps get tokens whether or not the portal logs people in for others.
func TestAppToken(t *testing.T) {
	p, s, srv, _, id, _ := authedPortal(t)
	seedApp(t, s, id)
	grant := url.Values{"grant_type": {"client_credentials"}}
	body := url.Values{"grant_type": {"client_credentials"}, "client_id": {"app-test"}, "client_secret": {"secret-test"}, "scope": {apiaccess.HiscoresRead}}

	a := askToken(t, srv.URL, "app-test", "secret-test", grant)
	raw, _ := a.body["access_token"].(string)
	if a.status != 200 || raw == "" || a.body["token_type"] != "Bearer" || a.body["expires_in"] != 3600.0 || a.body["scope"] != apiaccess.FeedRead+" "+apiaccess.HiscoresRead || a.header.Get("Cache-Control") != "no-store" {
		t.Errorf("%d %v %v", a.status, a.header, a.body)
	}
	if a := askToken(t, srv.URL, "", "", body); a.status != 200 || a.body["access_token"] == raw {
		t.Errorf("credentials in the body: %d %v", a.status, a.body)
	}
	for name, c := range map[string]struct {
		id, secret string
		form       url.Values
		status     int
		code       string
	}{
		"wrong secret":        {"app-test", "secret-production", grant, 401, "invalid_client"},
		"unknown client":      {"nobody", "secret-test", grant, 401, "invalid_client"},
		"no credentials":      {"", "", grant, 401, "invalid_client"},
		"twice":               {"app-test", "secret-test", body, 400, "invalid_request"},
		"no access yet":       {"app-production", "secret-production", grant, 400, "invalid_scope"},
		"unknown scope":       {"app-test", "secret-test", url.Values{"grant_type": {"client_credentials"}, "scope": {"x"}}, 400, "invalid_scope"},
		"nobody to log in to": {"app-test", "secret-test", url.Values{"grant_type": {"authorization_code"}}, 400, "unsupported_grant_type"},
	} {
		a := askToken(t, srv.URL, c.id, c.secret, c.form)
		if a.status != c.status || a.body["error"] != c.code || a.body["error_description"] == "" {
			t.Errorf("%s: %d %v", name, a.status, a.body)
		}
		if (a.status == 401) != (a.header.Get("WWW-Authenticate") != "") {
			t.Errorf("%s: %d with WWW-Authenticate %q", name, a.status, a.header.Get("WWW-Authenticate"))
		}
	}

	// Disabling the only person who looks after an app stops it.
	if err := s.SetAccountStatus(t.Context(), id, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if a := askToken(t, srv.URL, "app-test", "secret-test", grant); a.status != 400 || a.body["error"] != "unauthorized_client" {
		t.Errorf("disabled: %d %v", a.status, a.body)
	}

	for range appTokenLimit {
		p.rl.Allow("apptoken:127.0.0.1", appTokenLimit, appTokenWindow)
	}
	if a := askToken(t, srv.URL, "app-test", "secret-test", grant); a.status != 429 || a.header.Get("Retry-After") == "" || a.body["error"] != "temporarily_unavailable" {
		t.Errorf("over the limit: %d %v %v", a.status, a.header, a.body)
	}
}

// With clients that log people in, both kinds use the one endpoint, and
// neither gets in as the other.
func TestAppToken_BesideOIDC(t *testing.T) {
	w := newOIDCWorld(t)
	seedApp(t, w.s, w.id)
	grant := url.Values{"grant_type": {"client_credentials"}}
	a := askToken(t, w.base, "app-test", "secret-test", grant)
	if a.status != 200 {
		t.Fatalf("an app: %d %v", a.status, a.body)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, w.base+"/oidc/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+a.body["access_token"].(string))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an app's token says who a person is: %d", resp.StatusCode)
	}
	if a := askToken(t, w.base, "forum", forumSecret, grant); a.status != 401 {
		t.Errorf("a site that logs people in, as an app: %d %v", a.status, a.body)
	}
	if a := askToken(t, w.base, "app-test", "secret-test", url.Values{"grant_type": {"authorization_code"}, "code": {"x"}}); a.status != 401 {
		t.Errorf("an app, as a site that logs people in: %d %v", a.status, a.body)
	}
}
