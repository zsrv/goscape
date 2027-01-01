package account

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// portalClient wraps httptest with a cookie jar and no-redirect policy.
func portalClient(t *testing.T, p *portal) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(p.routes())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return srv, &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// postForm posts a form, attaching the right CSRF token automatically
// (session-derived when the jar holds a session cookie, otherwise the
// anonymous double-submit cookie, seeding it with a GET when absent).
// Tests that deliberately omit/forge the token build their own request.
func postForm(t *testing.T, c *http.Client, u string, form url.Values) *http.Response {
	t.Helper()
	if form.Get("csrf") == "" {
		form = cloneValues(form)
		form.Set("csrf", csrfFor(t, c, u))
	}
	resp, err := c.PostForm(u, form)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

func csrfFor(t *testing.T, c *http.Client, u string) string {
	t.Helper()
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	lookup := func() (string, bool) {
		var anon string
		for _, ck := range c.Jar.Cookies(parsed) {
			switch ck.Name {
			case sessionCookieName:
				return csrfToken(ck.Value), true
			case csrfCookieName:
				anon = ck.Value
			}
		}
		return anon, anon != ""
	}
	if tok, ok := lookup(); ok {
		return tok
	}
	resp, err := c.Get(u) // any rendered page seeds the anonymous cookie
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	tok, ok := lookup()
	if !ok {
		t.Fatalf("no csrf cookie after GET %s", u)
	}
	return tok
}

func TestRegisterFlow(t *testing.T) {
	p, s := newTestPortal(t)
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)

	// GET form renders.
	resp, _ := client.Get(srv.URL + "/register")
	if body := readBody(t, resp); !strings.Contains(body, `name="password2"`) {
		t.Fatalf("register form: %q", body)
	}

	// Successful registration creates the account and sends a
	// verification mail.
	resp = postForm(t, client, srv.URL+"/register", url.Values{
		"email": {"new@example.com"}, "password": {"goodpass33!"}, "password2": {"goodpass33!"},
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("register: %d", resp.StatusCode)
	}
	p.mailWG.Wait() // the mail is sent off the request path
	acct, err := s.AccountByEmail(t.Context(), "new@example.com")
	if err != nil || acct.EmailVerified {
		t.Fatalf("created account: %+v err=%v", acct, err)
	}
	mail := mailer.last(t)
	if mail.To != "new@example.com" || !strings.Contains(mail.Body, "http://portal.test/verify-email?token=") {
		t.Fatalf("verification mail: %+v", mail)
	}

	// Password mismatch / policy violations re-render with an error.
	for _, form := range []url.Values{
		{"email": {"x@example.com"}, "password": {"goodpass33!"}, "password2": {"different1!"}},
		{"email": {"x@example.com"}, "password": {"short"}, "password2": {"short"}},
		{"email": {"not-an-email"}, "password": {"goodpass33!"}, "password2": {"goodpass33!"}},
	} {
		resp = postForm(t, client, srv.URL+"/register", form)
		if resp.StatusCode != http.StatusOK || !strings.Contains(readBody(t, resp), "error") {
			t.Fatalf("bad form %v must re-render with error, got %d", form, resp.StatusCode)
		}
	}

}

// TestRegister_DoesNotRevealARegisteredEmail: the form answers an address
// that already has an account exactly as it answers a new one, and tells
// the address's owner by mail. It used to say "that email is already
// registered".
func TestRegister_DoesNotRevealARegisteredEmail(t *testing.T) {
	p, s := newTestPortal(t)
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)
	phc, _ := HashPassword("hunter22!", testArgon2())
	verified, _ := s.CreateAccount(t.Context(), "verified@example.com", phc)
	if err := s.SetEmailVerified(t.Context(), verified); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAccount(t.Context(), "waiting@example.com", phc); err != nil {
		t.Fatal(err)
	}

	register := func(email string) (int, string, string) {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/register", url.Values{
			"email": {email}, "password": {"another33!"}, "password2": {"another33!"},
		})
		code, loc, body := resp.StatusCode, resp.Header.Get("Location"), readBody(t, resp)
		p.mailWG.Wait()
		return code, loc, body
	}
	newCode, newLoc, newBody := register("fresh@example.com")
	if newCode != http.StatusFound || !strings.HasPrefix(newLoc, "/login?msg=") {
		t.Fatalf("a new address: %d → %s", newCode, newLoc)
	}
	if mail := mailer.last(t); mail.To != "fresh@example.com" || !strings.Contains(mail.Body, "/verify-email?token=") {
		t.Fatalf("a new address is mailed a verification link, got %+v", mail)
	}

	// An address with a verified account: the same reply, a note to the owner.
	code, loc, body := register("verified@example.com")
	if code != newCode || loc != newLoc || body != newBody {
		t.Errorf("a registered address is answered differently:\n new  %d %s %q\n taken %d %s %q", newCode, newLoc, newBody, code, loc, body)
	}
	mail := mailer.last(t)
	if mail.To != "verified@example.com" || !strings.Contains(mail.Body, "already has one") || strings.Contains(mail.Body, "token=") {
		t.Errorf("the owner of a verified address gets a note and no link, got %+v", mail)
	}

	// An address whose account is still waiting: the same reply, and a link to
	// choose a password with, since this one is not the one before.
	code, loc, body = register("waiting@example.com")
	if code != newCode || loc != newLoc || body != newBody {
		t.Errorf("an unverified registered address is answered differently: %d %s", code, loc)
	}
	if mail := mailer.last(t); mail.To != "waiting@example.com" || !strings.Contains(mail.Body, "/reset-password?token=") {
		t.Errorf("an account that is waiting gets a link to choose its password, got %+v", mail)
	}

	// The password typed into the second form is never applied.
	for _, email := range []string{"verified@example.com", "waiting@example.com"} {
		acct, err := s.AccountByEmail(t.Context(), email)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _ := VerifyPassword("another33!", acct.PasswordHash); ok {
			t.Errorf("%s: the second registration replaced the password", email)
		}
	}
}

// Somebody registers an address that is not theirs, and then its owner does.
// The owner reads the mails, and whichever link they open, the account is not
// one that the other person knows the password of.
func TestRegister_AfterSomebodyElse(t *testing.T) {
	p, _ := newTestPortal(t)
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)
	register := func(pw string) string {
		t.Helper()
		postForm(t, client, srv.URL+"/register", url.Values{"email": {"owner@example.com"}, "password": {pw}, "password2": {pw}}).Body.Close()
		p.mailWG.Wait()
		return mailer.last(t).Body
	}
	token := func(mail, path string) string {
		t.Helper()
		return strings.TrimPrefix(extractLink(t, mail, "http://portal.test"+path+"?token="), "http://portal.test"+path+"?token=")
	}
	works := func(pw string) bool {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/login", url.Values{"email": {"owner@example.com"}, "password": {pw}})
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusFound
	}

	first := token(register("walrus-teapot-4"), "/verify-email")
	// The same password again is the same person, who lost the mail.
	again := token(register("walrus-teapot-4"), "/verify-email")
	// The owner, who is asked again when they ask for another mail.
	choose := token(register("plinth-otter-9"), "/reset-password")
	postForm(t, client, srv.URL+"/verify-email/resend", url.Values{"email": {"owner@example.com"}}).Body.Close()
	p.mailWG.Wait()
	token(mailer.last(t).Body, "/reset-password")

	for _, old := range []string{first, again} {
		if body := readBody(t, postForm(t, client, srv.URL+"/verify-email", url.Values{"token": {old}})); !strings.Contains(body, "invalid or expired") {
			t.Errorf("a link from before verifies the account: %q", body)
		}
	}
	readBody(t, postForm(t, client, srv.URL+"/reset-password", url.Values{"token": {choose}, "password": {"marble-heron-7"}, "password2": {"marble-heron-7"}}))
	for pw, want := range map[string]bool{"walrus-teapot-4": false, "plinth-otter-9": false, "marble-heron-7": true} {
		if works(pw) != want {
			t.Errorf("logged in with %s: %v, want %v", pw, !want, want)
		}
	}
	// Now that it is verified, a registration changes nothing any more.
	if register("walrus-teapot-4"); !works("marble-heron-7") {
		t.Error("a registration for a verified address changed its password")
	}
}

// TestLogin_UnverifiedIsAnsweredLikeAWrongPassword closes the other half of
// the same leak: registering and then logging in with the password just
// typed would tell a new address (the login works) from a registered one
// (wrong password). An unverified address gets no session, and the reply
// is the wrong-password reply.
func TestLogin_UnverifiedIsAnsweredLikeAWrongPassword(t *testing.T) {
	p, s := newTestPortal(t)
	srv, client := portalClient(t, p)
	phc, _ := HashPassword("hunter22!", testArgon2())
	id, _ := s.CreateAccount(t.Context(), "waiting@example.com", phc)

	login := func(email, password string) (int, string) {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/login", url.Values{"email": {email}, "password": {password}})
		return resp.StatusCode, readBody(t, resp)
	}
	wrongCode, wrongBody := login("waiting@example.com", "not-the-password")
	unknownCode, unknownBody := login("nobody@example.com", "hunter22!")
	code, body := login("waiting@example.com", "hunter22!")
	if code != http.StatusOK || code != wrongCode || body != wrongBody {
		t.Errorf("right password, unverified address: %d, and the page differs from the wrong-password page: %v", code, body != wrongBody)
	}
	if unknownCode != wrongCode || unknownBody != wrongBody {
		t.Error("an unknown address is answered differently from a wrong password")
	}
	u, _ := url.Parse(srv.URL)
	for _, c := range client.Jar.Cookies(u) {
		if c.Name == sessionCookieName {
			t.Error("an unverified address was given a session")
		}
	}

	if err := s.SetEmailVerified(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	resp := postForm(t, client, srv.URL+"/login", url.Values{"email": {"waiting@example.com"}, "password": {"hunter22!"}})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/dashboard" {
		t.Errorf("once verified: %d → %s, want the dashboard", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// TestResendVerification_Public: the form a visitor uses who cannot log in
// yet. One reply whatever the address is; a link only for an account that
// is waiting for one.
func TestResendVerification_Public(t *testing.T) {
	p, s := newTestPortal(t)
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)
	phc, _ := HashPassword("hunter22!", testArgon2())
	verified, _ := s.CreateAccount(t.Context(), "verified@example.com", phc)
	_ = s.SetEmailVerified(t.Context(), verified)
	_, _ = s.CreateAccount(t.Context(), "waiting@example.com", phc)

	resp, _ := client.Get(srv.URL + "/verify-email/resend")
	if !strings.Contains(readBody(t, resp), `action="/verify-email/resend"`) {
		t.Fatal("the resend form does not render")
	}
	send := func(email string) string {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/verify-email/resend", url.Values{"email": {email}})
		body := readBody(t, resp)
		p.mailWG.Wait()
		return body
	}
	waitingBody := send("waiting@example.com")
	if len(mailer.sent) != 1 || mailer.sent[0].To != "waiting@example.com" || !strings.Contains(mailer.sent[0].Body, "/verify-email?token=") {
		t.Fatalf("an account that is waiting gets a link, got %+v", mailer.sent)
	}
	if send("verified@example.com") != waitingBody || send("nobody@example.com") != waitingBody {
		t.Error("the reply depends on the address")
	}
	if len(mailer.sent) != 1 {
		t.Errorf("a verified or unknown address was mailed: %d mails", len(mailer.sent))
	}
}

func TestLoginLogoutFlow(t *testing.T) {
	p, s := newTestPortal(t)
	srv, client := portalClient(t, p)
	phc, _ := HashPassword("hunter22!", testArgon2())
	id, _ := s.CreateAccount(t.Context(), "a@example.com", phc)
	_ = s.SetEmailVerified(t.Context(), id)

	// Wrong password.
	resp := postForm(t, client, srv.URL+"/login", url.Values{
		"email": {"a@example.com"}, "password": {"wrong"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(readBody(t, resp), "error") {
		t.Fatalf("wrong password: %d", resp.StatusCode)
	}

	// Correct password: session cookie set, redirect to /dashboard.
	resp = postForm(t, client, srv.URL+"/login", url.Values{
		"email": {"a@example.com"}, "password": {"hunter22!"},
	})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/dashboard" {
		t.Fatalf("login: %d → %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Session works: home shows the logged-in nav.
	resp, _ = client.Get(srv.URL + "/")
	if !strings.Contains(readBody(t, resp), "/dashboard") {
		t.Fatal("nav must show dashboard when logged in")
	}

	// Disabled accounts cannot log in.
	if err := s.SetAccountStatus(t.Context(), id, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	resp = postForm(t, client, srv.URL+"/login", url.Values{
		"email": {"a@example.com"}, "password": {"hunter22!"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(readBody(t, resp), "disabled") {
		t.Fatal("disabled login must be rejected")
	}
	_ = s.SetAccountStatus(t.Context(), id, StatusActive)

	// The disabled-account attempt above already cleared the stale
	// session cookie (public() drops sessions for non-active accounts),
	// so re-authenticate before exercising logout.
	resp = postForm(t, client, srv.URL+"/login", url.Values{
		"email": {"a@example.com"}, "password": {"hunter22!"},
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("re-login: %d", resp.StatusCode)
	}

	// Logout: needs CSRF, clears the session.
	var raw string
	u, _ := url.Parse(srv.URL)
	for _, c := range client.Jar.Cookies(u) {
		if c.Name == sessionCookieName {
			raw = c.Value
		}
	}
	if raw == "" {
		t.Fatal("no session cookie after re-login")
	}
	resp = postForm(t, client, srv.URL+"/logout", url.Values{"csrf": {csrfToken(raw)}})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	resp, _ = client.Get(srv.URL + "/")
	if strings.Contains(readBody(t, resp), "/dashboard") {
		t.Fatal("logout must drop the session")
	}
}

func TestLoginRateLimit(t *testing.T) {
	p, _ := newTestPortal(t)
	srv, client := portalClient(t, p)
	form := url.Values{"email": {"rl@example.com"}, "password": {"wrong"}}
	var last *http.Response
	for range 11 {
		last = postForm(t, client, srv.URL+"/login", form)
	}
	if last.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("11th attempt: %d, want 429", last.StatusCode)
	}
}
