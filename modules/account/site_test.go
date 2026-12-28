package account

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const siteOrigin = "https://www.portal.test"

// sitePortal is a portal that shares its login with a website at siteOrigin.
func sitePortal(t *testing.T, edit func(*Config)) (*portal, *Store, *httptest.Server, *http.Client) {
	t.Helper()
	s := openTestStore(t)
	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.PublicURL = "http://portal.test"
	cfg.Argon2 = testArgon2()
	cfg.Website.Origins = []string{siteOrigin}
	if edit != nil {
		edit(&cfg)
	}
	p, err := newPortal(cfg, s, &recordingMailer{}, testLogger(t))
	if err != nil {
		t.Fatalf("newPortal: %v", err)
	}
	srv, client := portalClient(t, p)
	return p, s, srv, client
}

func getSession(t *testing.T, c *http.Client, base string, header http.Header) (*http.Response, apiSession, []byte) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/api/v1/session", nil)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out apiSession
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("session reply is not JSON: %v; %s", err, body)
		}
	}
	return resp, out, body
}

func TestSharedLoginConfig(t *testing.T) {
	c := defaultConfig(t)
	if c.Session.CookieDomain != "" || len(c.Website.Origins) != 0 {
		t.Fatalf("sharing is on by default: %q %v", c.Session.CookieDomain, c.Website.Origins)
	}
	for name, tc := range map[string]struct {
		public  string
		domain  string
		origins []string
		want    string // "" = valid
	}{
		"nothing set, whatever public_url is": {"not a url at all", "", nil, ""},
		"parent domain":                       {"https://account.example.com", "example.com", nil, ""},
		"the portal's own host":               {"https://account.example.com", "account.example.com", nil, ""},
		"a sibling's origin":                  {"https://account.example.com", "example.com", []string{"https://www.example.com"}, ""},
		"an international name as sent":       {"https://account.example.com", "", []string{"https://xn--exmple-cua.com"}, ""},
		"origin with a port":                  {"http://localhost:8081", "", []string{"http://localhost:3000"}, ""},
		"http origin beside an http portal":   {"http://account.example.com", "", []string{"http://www.example.com"}, ""},

		"domain of another site":         {"https://account.example.com", "example.org", nil, "not the portal's own host"},
		"domain that only ends the same": {"https://account.badexample.com", "example.com", nil, "not the portal's own host"},
		"a child of the portal's host":   {"https://example.com", "account.example.com", nil, "not the portal's own host"},
		"leading dot":                    {"https://account.example.com", ".example.com", nil, "bare lower-case domain"},
		"with a scheme":                  {"https://account.example.com", "https://example.com", nil, "bare lower-case domain"},
		"upper case":                     {"https://account.example.com", "Example.com", nil, "bare lower-case domain"},
		"a single label":                 {"http://localhost:8081", "localhost", nil, "at least two labels"},
		"an address":                     {"http://192.0.2.10:8081", "192.0.2.10", nil, "at least two labels"},
		"public_url that is no url":      {"nonsense", "example.com", nil, "public_url"},

		"origin with a path":                    {"https://account.example.com", "", []string{"https://www.example.com/"}, "nothing more"},
		"origin with a query":                   {"https://account.example.com", "", []string{"https://www.example.com?x=1"}, "nothing more"},
		"origin in upper case":                  {"https://account.example.com", "", []string{"https://WWW.example.com"}, "nothing more"},
		"origin without a scheme":               {"https://account.example.com", "", []string{"www.example.com"}, "must be an origin"},
		"origin of another scheme":              {"https://account.example.com", "", []string{"ftp://www.example.com"}, "must be an origin"},
		"origin with the default port":          {"https://account.example.com", "", []string{"https://www.example.com:443"}, "default port"},
		"http origin, https portal":             {"https://account.example.com", "", []string{"http://www.example.com"}, "must be https"},
		"an international name as text":         {"https://account.example.com", "", []string{"https://www.exämple.com"}, "xn--"},
		"origin that ends a header's directive": {"https://account.example.com", "", []string{"https://a;script-src"}, "no browser sends"},
	} {
		c := defaultConfig(t)
		c.Enable, c.PublicURL = true, tc.public
		c.Session.CookieDomain, c.Website.Origins = tc.domain, tc.origins
		err := c.validateSharedLogin()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want an error saying %q", name, err, tc.want)
		}
	}
	// The module's Validate runs it.
	c = defaultConfig(t)
	c.Enable, c.PublicURL = true, "https://account.example.com"
	c.Session.CookieDomain = "example.org"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "cookie_domain") {
		t.Fatalf("Validate: %v", err)
	}
}

// Where the portal lets itself be told to send people: its own paths and the
// website's origins, and nowhere else.
func TestReturnTarget(t *testing.T) {
	p, _, _, _ := sitePortal(t, nil)
	for raw, want := range map[string]string{
		siteOrigin:       siteOrigin,
		siteOrigin + "/": siteOrigin + "/",
		siteOrigin + "/hiscores?skill=overall&page=2": siteOrigin + "/hiscores?skill=overall&page=2",
		siteOrigin + "/news#latest":                   siteOrigin + "/news",
		"HTTPS://WWW.PORTAL.TEST/x":                   "https://WWW.PORTAL.TEST/x",
		"/dashboard":                                  "/dashboard",
		"/settings/2fa?x=1":                           "/settings/2fa?x=1",

		"":                                 "",
		"https://evil.test/":               "",
		"http://www.portal.test/":          "", // the scheme is part of an origin
		"https://www.portal.test:8443/":    "", // so is the port
		"https://www.portal.test.evil.io/": "",
		"https://evil.io/https://www.portal.test/": "",
		"https://www.portal.test@evil.io/":         "",
		"https://user@www.portal.test/":            "",
		"//evil.io/":                               "",
		// More slashes parse as a path with no host, and a browser reads
		// them as a host all the same.
		"///evil.io/":                       "",
		"////evil.io/":                      "",
		`/\evil.io/`:                        "",
		`https://www.portal.test\@evil.io/`: "",
		"javascript:alert(1)":               "",
		"data:text/html,x":                  "",
		"dashboard":                         "",
		"https:www.portal.test":             "",
		siteOrigin + "/" + strings.Repeat("a", maxReturnTo): "",
	} {
		if got := p.returnTarget(raw); got != want {
			t.Errorf("returnTarget(%q) = %q, want %q", raw, got, want)
		}
	}
	// With no website configured only the portal's own paths are left.
	bare, _ := newTestPortal(t)
	if got := bare.returnTarget(siteOrigin + "/"); got != "" {
		t.Errorf("no website configured: %q", got)
	}
	if got := bare.returnTarget("/dashboard"); got != "/dashboard" {
		t.Errorf("own path with no website configured: %q", got)
	}
}

func TestAPISession(t *testing.T) {
	p, s, srv, c := sitePortal(t, nil)

	// Nobody.
	resp, out, body := getSession(t, c, srv.URL, nil)
	if resp.StatusCode != http.StatusOK || out.Authenticated || out.Account != nil || out.CSRFToken != "" ||
		!strings.Contains(string(body), `"characters":[]`) || !strings.Contains(string(body), `"account":null`) {
		t.Fatalf("anonymous: %d %s", resp.StatusCode, body)
	}
	if cc, ct := resp.Header.Get("Cache-Control"), resp.Header.Get("Content-Type"); cc != "no-store" || !strings.HasPrefix(ct, "application/json") {
		t.Errorf("headers: Cache-Control %q, Content-Type %q", cc, ct)
	}
	want := apiURLs{
		Login: "http://portal.test/login", Logout: "http://portal.test/logout", Register: "http://portal.test/register",
		Dashboard: "http://portal.test/dashboard", Settings: "http://portal.test/settings/password",
	}
	if out.URLs != want {
		t.Errorf("urls: %+v", out.URLs)
	}

	// Somebody, with two characters.
	id, cookie := loginTestAccount(t, p, s, "a@example.com")
	if err := s.SetEmailVerified(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zezima", "second_one"} {
		if _, err := s.CreateCharacter(t.Context(), id, name, 5); err != nil {
			t.Fatal(err)
		}
	}
	u, _ := url.Parse(srv.URL)
	c.Jar.SetCookies(u, []*http.Cookie{cookie})
	resp, out, body = getSession(t, c, srv.URL, nil)
	if !out.Authenticated || out.Account == nil {
		t.Fatalf("logged in: %d %s", resp.StatusCode, body)
	}
	if a := out.Account; a.ID != id || a.Email != "a@example.com" || !a.EmailVerified || a.TwoFactor || a.TwoFactorMethod != "None" || a.Admin || a.CreatedAt == "" {
		t.Errorf("account: %+v", a)
	}
	if len(out.Characters) != 2 || out.Characters[0].Name != "zezima" || out.Characters[1].Name != "second_one" {
		t.Errorf("characters: %+v", out.Characters)
	}
	// A character's id is its public one, the one the hiscores give it.
	for _, ch := range out.Characters {
		var want string
		if err := s.db.QueryRowContext(t.Context(), s.db.Rebind(`SELECT public_id FROM account WHERE username = ?`), ch.Name).Scan(&want); err != nil || ch.ID != want || want == "" {
			t.Errorf("%s: id %q, want %q (%v)", ch.Name, ch.ID, want, err)
		}
	}
	if out.CSRFToken != csrfToken(cookie.Value) {
		t.Errorf("csrfToken is not the session's")
	}
	// Nothing of the session itself or of the password is in the reply.
	if strings.Contains(string(body), cookie.Value) || strings.Contains(string(body), "argon2") {
		t.Errorf("the reply carries a secret: %s", body)
	}

	// Two-factor login, with its kind, and the admin group show, each as
	// itself.
	if err := s.EnableMailStep(t.Context(), id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := getSession(t, c, srv.URL, nil); !out.Account.TwoFactor || out.Account.TwoFactorMethod != "Mail" {
		t.Errorf("with codes by mail: %+v", out.Account)
	}
	enableTwoFactor(t, p, s, id)
	if _, out, _ := getSession(t, c, srv.URL, nil); !out.Account.TwoFactor || out.Account.TwoFactorMethod != "App" || out.Account.Admin {
		t.Errorf("with two-factor login on: %+v", out.Account)
	}
	if err := s.AddGroupMember(t.Context(), GroupAdmin, id, 0); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := getSession(t, c, srv.URL, nil); !out.Account.TwoFactor || !out.Account.Admin {
		t.Errorf("with the admin group as well: %+v", out.Account)
	}

	// The reply's csrfToken logs the session out, as the document says.
	resp, err := c.PostForm(srv.URL+"/logout", url.Values{"csrf": {out.CSRFToken}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("logout with the reply's csrfToken: %d", resp.StatusCode)
	}
	if _, out, _ := getSession(t, c, srv.URL, nil); out.Authenticated {
		t.Fatal("still logged in after the logout")
	}
}

// A disabled account's session is nobody's, here as on every page.
func TestAPISession_DisabledAccount(t *testing.T) {
	p, s, srv, c := sitePortal(t, nil)
	id, cookie := loginTestAccount(t, p, s, "a@example.com")
	u, _ := url.Parse(srv.URL)
	c.Jar.SetCookies(u, []*http.Cookie{cookie})
	if _, out, _ := getSession(t, c, srv.URL, nil); !out.Authenticated {
		t.Fatal("not logged in to begin with")
	}
	if err := s.SetAccountStatus(t.Context(), id, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if _, out, body := getSession(t, c, srv.URL, nil); out.Authenticated || out.Account != nil || out.CSRFToken != "" {
		t.Fatalf("disabled account: %s", body)
	}
}

// Only the website's origins may read the reply from a browser.
func TestAPISession_CORS(t *testing.T) {
	_, _, srv, c := sitePortal(t, nil)
	for origin, allowed := range map[string]bool{
		siteOrigin:                      true,
		"https://evil.test":             false,
		"http://www.portal.test":        false,
		"https://www.portal.test.evil":  false,
		"https://www.portal.test:8443":  false,
		"null":                          false,
		"https://www.portal.test/":      false,
		"https://sub.www.portal.test":   false,
		"https://www.portal.test evil":  false,
		"https://WWW.PORTAL.TEST":       false, // browsers send it lower case
		"https://portal.test":           false,
		"https://www.portal.test\u0000": false,
	} {
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			req, _ := http.NewRequestWithContext(t.Context(), method, srv.URL+"/api/v1/session", nil)
			req.Header["Origin"] = []string{origin}
			resp, err := c.Do(req)
			if err != nil {
				// A header the client refuses to send is not an origin a
				// browser sends either.
				continue
			}
			resp.Body.Close()
			acao, acac := resp.Header.Get("Access-Control-Allow-Origin"), resp.Header.Get("Access-Control-Allow-Credentials")
			if allowed && (acao != origin || acac != "true") {
				t.Errorf("%s from %q: Allow-Origin %q, Allow-Credentials %q", method, origin, acao, acac)
			}
			if !allowed && (acao != "" || acac != "" || resp.Header.Get("Access-Control-Allow-Methods") != "") {
				t.Errorf("%s from %q is let in: Allow-Origin %q", method, origin, acao)
			}
			if !strings.Contains(strings.Join(resp.Header.Values("Vary"), ","), "Origin") {
				t.Errorf("%s from %q: no Vary: Origin", method, origin)
			}
			if method == http.MethodOptions {
				if resp.StatusCode != http.StatusNoContent {
					t.Errorf("preflight from %q: %d", origin, resp.StatusCode)
				}
				if allowed && resp.Header.Get("Access-Control-Allow-Methods") != "GET" {
					t.Errorf("preflight from %q: Allow-Methods %q", origin, resp.Header.Get("Access-Control-Allow-Methods"))
				}
			}
		}
	}
	// No Origin at all (a server, or the portal's own pages): no CORS
	// headers, and never a wildcard.
	resp, _, _ := getSession(t, c, srv.URL, nil)
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("Allow-Origin without an Origin: %q", resp.Header.Get("Access-Control-Allow-Origin"))
	}
}

// returnTo takes a person back to the website after a login, and only to
// the website.
// formMayEndAt is what a Chromium-based browser asks before it follows the
// redirect after a form: is the target in the form-action of the page the
// form was on? Go's client asks nothing of the kind, so a login that goes
// nowhere in a browser passes a test that only looks at the redirect.
func formMayEndAt(t *testing.T, page *http.Response, location string) bool {
	t.Helper()
	target, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	for directive := range strings.SplitSeq(page.Header.Get("Content-Security-Policy"), ";") {
		if sources, ok := strings.CutPrefix(strings.TrimSpace(directive), "form-action "); ok {
			if target.Host == "" { // on the portal
				return slices.Contains(strings.Fields(sources), "'self'")
			}
			return slices.Contains(strings.Fields(sources), target.Scheme+"://"+target.Host)
		}
	}
	return true // no form-action, no limit
}

// The portal names the website's origins in form-action, and nothing when
// there are none.
func TestContentSecurityPolicy_FormAction(t *testing.T) {
	for _, tc := range []struct {
		origins []string
		want    string
	}{
		{nil, "form-action 'self';"},
		{[]string{siteOrigin, "https://play.portal.test"}, "form-action 'self' " + siteOrigin + " https://play.portal.test;"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			_, _, srv, c := sitePortal(t, func(cfg *Config) { cfg.Website.Origins = tc.origins })
			resp, err := c.Get(srv.URL + "/login")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, tc.want) {
				t.Errorf("policy %q does not hold %q", got, tc.want)
			}
			if formMayEndAt(t, resp, "https://evil.test/") {
				t.Error("a form may end up anywhere")
			}
		})
	}
}

func TestLogin_ReturnsToTheWebsite(t *testing.T) {
	p, s, srv, c := sitePortal(t, nil)
	verifiedAccount(t, s, "a@example.com")
	back := siteOrigin + "/hiscores?skill=overall"

	// The form carries an address it may return to, and never one it may
	// not: what is not echoed cannot be used to dress a phishing link up.
	resp, _ := c.Get(srv.URL + "/login?returnTo=" + url.QueryEscape(back))
	if body := readBody(t, resp); !strings.Contains(body, `name="returnTo" value="https://www.portal.test/hiscores?skill=overall"`) {
		t.Fatalf("the login form does not carry returnTo: %q", body)
	}
	if !formMayEndAt(t, resp, back) {
		t.Fatalf("a browser would log in and then refuse to go back to the website: %q", resp.Header.Get("Content-Security-Policy"))
	}
	resp, _ = c.Get(srv.URL + "/login?returnTo=" + url.QueryEscape("https://evil.test/"))
	if body := readBody(t, resp); strings.Contains(body, "returnTo") || strings.Contains(body, "evil.test") {
		t.Fatalf("the login form echoes a returnTo it will not use: %q", body)
	}

	for to, want := range map[string]string{
		back:                 back,
		"":                   "/dashboard",
		"https://evil.test/": "/dashboard",
		"//evil.test/":       "/dashboard",
		"/settings/2fa":      "/settings/2fa",
	} {
		_, fresh := portalClient(t, p)
		resp := postForm(t, fresh, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}, "returnTo": {to}})
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
			t.Errorf("login with returnTo %q: %d → %q, want %q", to, resp.StatusCode, resp.Header.Get("Location"), want)
		}
		if !hasCookie(fresh, srv.URL, sessionCookieName) {
			t.Errorf("login with returnTo %q gave no session", to)
		}
	}

	// A wrong password shows the form again, still carrying it.
	_, fresh := portalClient(t, p)
	resp = postForm(t, fresh, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"wrong"}, "returnTo": {back}})
	if body := readBody(t, resp); !strings.Contains(body, `name="returnTo" value="https://www.portal.test/hiscores?skill=overall"`) {
		t.Fatalf("returnTo is lost after a wrong password: %q", body)
	}

	// Already logged in: straight back, without the form. Not for an
	// address it would not return to.
	resp, _ = c.Get(srv.URL + "/login?returnTo=" + url.QueryEscape(back))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("not logged in, and no form: %d", resp.StatusCode)
	}
	loggedIn := postForm(t, c, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}})
	loggedIn.Body.Close()
	resp, _ = c.Get(srv.URL + "/login?returnTo=" + url.QueryEscape(back))
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != back {
		t.Fatalf("logged in already: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = c.Get(srv.URL + "/login?returnTo=" + url.QueryEscape("https://evil.test/"))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logged in already, returnTo elsewhere: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// returnTo survives the second step of a two-factor login.
func TestLogin_ReturnsToTheWebsite_TwoFactor(t *testing.T) {
	p, s, srv, c := sitePortal(t, nil)
	id := verifiedAccount(t, s, "a@example.com")
	f := enableTwoFactor(t, p, s, id)
	back := siteOrigin + "/news"

	resp := postForm(t, c, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}, "returnTo": {back}})
	resp.Body.Close()
	step := "/login/2fa?returnTo=" + url.QueryEscape(back)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != step {
		t.Fatalf("password step: %d → %q, want %q", resp.StatusCode, resp.Header.Get("Location"), step)
	}
	resp, _ = c.Get(srv.URL + step)
	if body := readBody(t, resp); !strings.Contains(body, `name="returnTo" value="https://www.portal.test/news"`) {
		t.Fatalf("the code form does not carry returnTo: %q", body)
	}
	if !formMayEndAt(t, resp, back) {
		t.Fatalf("a browser would log in and then refuse to go back to the website: %q", resp.Header.Get("Content-Security-Policy"))
	}
	resp = postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {f.code()}, "returnTo": {back}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != back {
		t.Fatalf("code step: %d → %q, want %q", resp.StatusCode, resp.Header.Get("Location"), back)
	}

	// Elsewhere is dropped at the first step already.
	f.nextStep()
	_, fresh := portalClient(t, p)
	resp = postForm(t, fresh, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}, "returnTo": {"https://evil.test/"}})
	resp.Body.Close()
	if resp.Header.Get("Location") != "/login/2fa" {
		t.Fatalf("password step with returnTo elsewhere: → %q", resp.Header.Get("Location"))
	}
	resp = postForm(t, fresh, srv.URL+"/login/2fa", url.Values{"code": {f.code()}, "returnTo": {"https://evil.test/"}})
	resp.Body.Close()
	if resp.Header.Get("Location") != "/dashboard" {
		t.Fatalf("code step with returnTo elsewhere: → %q", resp.Header.Get("Location"))
	}
}

func TestLogout_ReturnsToTheWebsite(t *testing.T) {
	for to, want := range map[string]string{
		siteOrigin + "/":     siteOrigin + "/",
		"":                   "/?msg=Logged+out",
		"https://evil.test/": "/?msg=Logged+out",
	} {
		t.Run(to, func(t *testing.T) {
			p, s, srv, c := sitePortal(t, nil)
			_, cookie := loginTestAccount(t, p, s, "a@example.com")
			u, _ := url.Parse(srv.URL)
			c.Jar.SetCookies(u, []*http.Cookie{cookie})
			resp := postForm(t, c, srv.URL+"/logout", url.Values{"returnTo": {to}})
			resp.Body.Close()
			if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
				t.Errorf("%d → %q, want %q", resp.StatusCode, resp.Header.Get("Location"), want)
			}
			if _, err := s.SessionAccount(t.Context(), HashToken(cookie.Value), p.cfg.Session); err == nil {
				t.Error("the session is still there")
			}
		})
	}
}

func sessionCookies(resp *http.Response) (out []*http.Cookie) {
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName {
			out = append(out, c)
		}
	}
	return out
}

// session.cookie_domain puts the session cookie on the parent domain, and
// deals with the host-only cookie a browser may still hold from before.
func TestSessionCookieDomain(t *testing.T) {
	login := func(t *testing.T, domain string) (*http.Response, *http.Response) {
		p, s, srv, c := sitePortal(t, func(cfg *Config) { cfg.Session.CookieDomain = domain })
		verifiedAccount(t, s, "a@example.com")
		in := postForm(t, c, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}})
		in.Body.Close()
		if in.StatusCode != http.StatusFound {
			t.Fatalf("login: %d", in.StatusCode)
		}
		// The jar of a client that talks to 127.0.0.1 does not keep a
		// cookie for another domain, so log out with a session of our own.
		_, cookie := loginTestAccount(t, p, s, "b@example.com")
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/logout",
			strings.NewReader(url.Values{"csrf": {csrfToken(cookie.Value)}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		out, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		out.Body.Close()
		if out.StatusCode != http.StatusFound {
			t.Fatalf("logout: %d", out.StatusCode)
		}
		return in, out
	}

	t.Run("unset", func(t *testing.T) {
		in, out := login(t, "")
		if cs := sessionCookies(in); len(cs) != 1 || cs[0].Domain != "" || cs[0].Value == "" || cs[0].MaxAge <= 0 || !cs[0].HttpOnly {
			t.Fatalf("login cookies: %+v", cs)
		}
		if cs := sessionCookies(out); len(cs) != 1 || cs[0].Domain != "" || cs[0].MaxAge >= 0 {
			t.Fatalf("logout cookies: %+v", cs)
		}
	})
	t.Run("parent domain", func(t *testing.T) {
		in, out := login(t, "portal.test")
		cs := sessionCookies(in)
		if len(cs) != 2 {
			t.Fatalf("login cookies: %+v", cs)
		}
		// First the host-only cookie from before the setting is removed,
		// then the session is set for the domain.
		if cs[0].Domain != "" || cs[0].MaxAge >= 0 || cs[0].Value != "" {
			t.Errorf("the host-only cookie is not removed: %+v", cs[0])
		}
		if cs[1].Domain != "portal.test" || cs[1].Value == "" || cs[1].MaxAge <= 0 || !cs[1].HttpOnly || cs[1].SameSite != http.SameSiteLaxMode || cs[1].Path != "/" {
			t.Errorf("the session cookie: %+v", cs[1])
		}
		cs = sessionCookies(out)
		if len(cs) != 2 || cs[0].MaxAge >= 0 || cs[1].MaxAge >= 0 || cs[0].Domain == cs[1].Domain || (cs[0].Domain != "portal.test" && cs[1].Domain != "portal.test") {
			t.Fatalf("logout must clear both cookies: %+v", cs)
		}
	})
}
