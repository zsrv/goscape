package account

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// twoFactorFixture turns two-factor login on for an account, straight in
// the store, and puts the portal on a clock the test moves: a code is
// good once a step, so a test that logs in twice has to let a step pass.
type twoFactorFixture struct {
	p      *portal
	key    []byte
	clock  time.Time
	codes  []string // recovery codes, as their owner saw them
	secret string
}

func enableTwoFactor(t *testing.T, p *portal, s *Store, accountID int64) *twoFactorFixture {
	t.Helper()
	f := &twoFactorFixture{p: p, clock: time.Unix(1_700_000_000, 0), secret: newTOTPSecret()}
	p.now = func() time.Time { return f.clock }
	f.key, _ = totpBase32.DecodeString(f.secret)
	if err := s.SetPendingTwoFactor(t.Context(), accountID, p.box.seal(accountID, f.secret)); err != nil {
		t.Fatal(err)
	}
	codes, hashes := newRecoveryCodes()
	f.codes = codes
	if err := s.EnableTwoFactor(t.Context(), accountID, 0, hashes); err != nil {
		t.Fatal(err)
	}
	return f
}

// TwoFactorEnabled is SecondStep for the tests of two-factor login with an app.
func (s *Store) TwoFactorEnabled(ctx context.Context, accountID int64) (bool, error) {
	step, err := s.SecondStep(ctx, accountID)
	return step == stepApp, err
}

// code is what the authenticator shows now.
func (f *twoFactorFixture) code() string { return hotp(f.key, uint64(totpStep(f.clock))) }

// nextStep lets 30 seconds pass.
func (f *twoFactorFixture) nextStep() { f.clock = f.clock.Add(totpPeriod * time.Second) }

func wrongCode(right string) string {
	if right == "000000" {
		return "000001"
	}
	return "000000"
}

func hasCookie(c *http.Client, base, name string) bool {
	u, _ := url.Parse(base)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == name {
			return true
		}
	}
	return false
}

func verifiedAccount(t *testing.T, s *Store, email string) int64 {
	t.Helper()
	phc, _ := HashPassword("hunter22!", testArgon2())
	id, err := s.CreateAccount(t.Context(), email, phc)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetEmailVerified(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

// passwordStep posts the login form and checks that it led to the code
// page and not to a session.
func passwordStep(t *testing.T, c *http.Client, base, email string) {
	t.Helper()
	resp := postForm(t, c, base+"/login", url.Values{"email": {email}, "password": {"hunter22!"}})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/login/2fa" {
		t.Fatalf("password step: %d → %q, want a redirect to /login/2fa", resp.StatusCode, resp.Header.Get("Location"))
	}
	if hasCookie(c, base, sessionCookieName) {
		t.Fatal("the password alone gave a session")
	}
}

func TestLogin_TwoFactor(t *testing.T) {
	p, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	f := enableTwoFactor(t, p, s, id)
	srv, c := portalClient(t, p)

	passwordStep(t, c, srv.URL, "a@example.com")
	// Nothing that needs a session is reachable between the two steps.
	if resp, _ := c.Get(srv.URL + "/dashboard"); resp.StatusCode == http.StatusOK {
		t.Fatal("the dashboard opened before the second factor")
	}
	resp, _ := c.Get(srv.URL + "/login/2fa")
	if !strings.Contains(readBody(t, resp), `action="/login/2fa"`) {
		t.Fatal("the code page does not render")
	}

	// A wrong code: the form again, no session, the login still pending.
	resp = postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {wrongCode(f.code())}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(readBody(t, resp), "not right") {
		t.Fatalf("wrong code: %d", resp.StatusCode)
	}
	if hasCookie(c, srv.URL, sessionCookieName) {
		t.Fatal("a wrong code gave a session")
	}

	// The right code, typed with a space as apps show it.
	code := f.code()
	resp = postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {code[:3] + " " + code[3:]}})
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/dashboard" {
		t.Fatalf("right code: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if !hasCookie(c, srv.URL, sessionCookieName) {
		t.Fatal("no session after the second factor")
	}
	if hasCookie(c, srv.URL+"/login/2fa", twoFactorCookieName) {
		t.Error("the pending-login cookie is still there after the login")
	}
	if resp, _ := c.Get(srv.URL + "/dashboard"); resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard after login: %d", resp.StatusCode)
	}

	// The same code does not log a second browser in (it was watched, say).
	_, c2 := portalClient(t, p)
	passwordStep(t, c2, srv.URL, "a@example.com")
	resp = postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {code}})
	if resp.StatusCode != http.StatusOK || hasCookie(c2, srv.URL, sessionCookieName) {
		t.Fatalf("a code was accepted twice: %d", resp.StatusCode)
	}
	// The next one does.
	f.nextStep()
	resp = postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {f.code()}})
	if resp.StatusCode != http.StatusFound || !hasCookie(c2, srv.URL, sessionCookieName) {
		t.Fatalf("the next code: %d", resp.StatusCode)
	}
}

// Whoever gives the right password and a wrong code may be somebody else: it is
// in the audit log, and the owner is told, at once of a place they have not
// logged in from and only after the last attempt of one they have.
func TestLogin_TwoFactor_WrongCodesAreTold(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(fmt.Sprintf("known network %v", known), func(t *testing.T) {
			p, s := newTestPortal(t)
			mailer := p.mailer.(*recordingMailer)
			id := verifiedAccount(t, s, "a@example.com")
			f := enableTwoFactor(t, p, s, id)
			srv, c := portalClient(t, p)
			if known {
				p.guard.seen(t.Context(), id, "127.0.0.1", "")
			}
			passwordStep(t, c, srv.URL, "a@example.com")
			p.mailWG.Wait()
			before := mailer.count()
			var told []int
			for range twoFactorLimit + 1 {
				postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {wrongCode(f.code())}}).Body.Close()
				p.mailWG.Wait()
				told = append(told, mailer.count()-before)
			}
			want := []int{1, 1, 1, 1, 1, 1}
			if known {
				want = []int{0, 0, 0, 0, 1, 1}
			}
			if !slices.Equal(told, want) {
				t.Errorf("mails after each code: %v, want %v", told, want)
			}
			if m := mailer.last(t); m.To != "a@example.com" || !strings.Contains(m.Subject, "Somebody has the password") || !strings.Contains(m.Body, "127.0.0.1") {
				t.Errorf("the mail is %+v", m)
			}
			if got := len(auditActions(t, s, "login.2fa_failed")); got != twoFactorLimit {
				t.Errorf("%d in the audit log, want %d", got, twoFactorLimit)
			}
		})
	}
}

// TestLogin_TwoFactor_PendingLoginIsSingleUse: the pending login is used
// up with the code that completes it, so a copy of the cookie is worth
// nothing afterwards, and a browser with no pending login is sent back.
func TestLogin_TwoFactor_PendingLoginIsSingleUse(t *testing.T) {
	p, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	f := enableTwoFactor(t, p, s, id)
	srv, c := portalClient(t, p)

	// No pending login at all.
	if resp, _ := c.Get(srv.URL + "/login/2fa"); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/login" {
		t.Errorf("code page with no pending login: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp := postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {f.code()}, "csrf": {csrfFor(t, c, srv.URL+"/login")}})
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/login?msg=") || hasCookie(c, srv.URL, sessionCookieName) {
		t.Errorf("code with no pending login: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	passwordStep(t, c, srv.URL, "a@example.com")
	u, _ := url.Parse(srv.URL + "/login/2fa")
	var pending *http.Cookie
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == twoFactorCookieName {
			pending = ck
		}
	}
	if pending == nil {
		t.Fatal("no pending-login cookie")
	}
	if resp := postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {f.code()}}); resp.StatusCode != http.StatusFound {
		t.Fatalf("login: %d", resp.StatusCode)
	}

	// A second browser replays the cookie with a fresh, valid code.
	f.nextStep()
	_, thief := portalClient(t, p)
	thief.Jar.SetCookies(u, []*http.Cookie{{Name: twoFactorCookieName, Value: pending.Value, Path: "/login/2fa"}})
	resp = postForm(t, thief, srv.URL+"/login/2fa", url.Values{"code": {f.code()}, "csrf": {csrfFor(t, thief, srv.URL+"/login")}})
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/login?msg=") || hasCookie(thief, srv.URL, sessionCookieName) {
		t.Errorf("a used pending login: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestLogin_TwoFactor_RecoveryCode(t *testing.T) {
	p, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	f := enableTwoFactor(t, p, s, id)
	srv, c := portalClient(t, p)

	// Typed in capitals and without the dash.
	typed := strings.ToUpper(strings.ReplaceAll(f.codes[0], "-", ""))
	passwordStep(t, c, srv.URL, "a@example.com")
	resp := postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {typed}})
	if resp.StatusCode != http.StatusFound || !hasCookie(c, srv.URL, sessionCookieName) {
		t.Fatalf("recovery code: %d", resp.StatusCode)
	}
	if n, _ := s.RecoveryCodesLeft(t.Context(), id); n != recoveryCodeCount-1 {
		t.Errorf("codes left: %d", n)
	}
	audit, _ := s.RecentAudit(t.Context(), 5, "")
	if len(audit) == 0 || audit[0].Action != "account.2fa_recovery_used" {
		t.Errorf("the use of a recovery code is not in the audit log: %+v", audit)
	}

	// Once only.
	_, c2 := portalClient(t, p)
	passwordStep(t, c2, srv.URL, "a@example.com")
	resp = postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {f.codes[0]}})
	if resp.StatusCode != http.StatusOK || hasCookie(c2, srv.URL, sessionCookieName) {
		t.Fatalf("a recovery code was accepted twice: %d", resp.StatusCode)
	}
}

// TestLogin_TwoFactor_WrongCodesAreLimited: after five wrong codes the
// account's next one is refused, the right one too, from any browser.
func TestLogin_TwoFactor_WrongCodesAreLimited(t *testing.T) {
	p, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	f := enableTwoFactor(t, p, s, id)
	srv, c := portalClient(t, p)

	passwordStep(t, c, srv.URL, "a@example.com")
	for i := range twoFactorLimit {
		resp := postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {wrongCode(f.code())}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("wrong code %d: %d", i+1, resp.StatusCode)
		}
	}
	_, c2 := portalClient(t, p)
	passwordStep(t, c2, srv.URL, "a@example.com")
	resp := postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {f.code()}})
	if resp.StatusCode != http.StatusTooManyRequests || hasCookie(c2, srv.URL, sessionCookieName) {
		t.Fatalf("after %d wrong codes: %d, want 429", twoFactorLimit, resp.StatusCode)
	}

	// A right code clears the count: four wrong, one right, four wrong
	// again is not a lockout.
	p.rl.Forget(twoFactorLimitKey(id))
	for round := range 2 {
		_, c3 := portalClient(t, p)
		passwordStep(t, c3, srv.URL, "a@example.com")
		for range twoFactorLimit - 1 {
			postForm(t, c3, srv.URL+"/login/2fa", url.Values{"code": {wrongCode(f.code())}})
		}
		resp = postForm(t, c3, srv.URL+"/login/2fa", url.Values{"code": {f.code()}})
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("round %d: the right code after %d wrong ones: %d", round, twoFactorLimit-1, resp.StatusCode)
		}
		f.nextStep()
	}
}

var (
	setupKeyRE      = regexp.MustCompile(`<pre>([A-Z2-7 ]+)</pre>`)
	recoveryBlockRE = regexp.MustCompile(`(?s)<h2>Your recovery codes</h2>.*?<pre>(.*?)</pre>`)
)

// shownRecoveryCodes reads the recovery codes a settings page shows.
func shownRecoveryCodes(body string) []string {
	m := recoveryBlockRE.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	return recoveryCodeRE.FindAllString(m[1], -1)
}

func TestTwoFactor_SetupFlow(t *testing.T) {
	p, s, srv, c, id, raw := authedPortal(t)
	clock := time.Unix(1_700_000_000, 0)
	p.now = func() time.Time { return clock }
	// A second device that is logged in with the password alone.
	if err := s.CreateSession(t.Context(), id, HashToken("other-device"), "", "", p.cfg.Session); err != nil {
		t.Fatal(err)
	}

	resp, _ := c.Get(srv.URL + "/settings/2fa")
	if body := readBody(t, resp); !strings.Contains(body, "is <b>off</b>") || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("settings page before setup (Cache-Control %q): %q", resp.Header.Get("Cache-Control"), body)
	}

	// Starting a setup changes nothing about the login.
	if resp := postForm(t, c, srv.URL+"/settings/2fa/setup", url.Values{}); resp.StatusCode != http.StatusFound {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	if on, _ := s.TwoFactorEnabled(t.Context(), id); on {
		t.Fatal("two-factor login is on before it was confirmed")
	}
	resp, _ = c.Get(srv.URL + "/settings/2fa")
	body := readBody(t, resp)
	m := setupKeyRE.FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, `href="otpauth://totp/goscape:a@example.com?`) {
		t.Fatalf("the setup page shows no key or no link: %q", body)
	}
	secret := strings.ReplaceAll(m[1], " ", "")
	key, err := totpBase32.DecodeString(secret)
	if err != nil {
		t.Fatalf("the key on the page is not base32: %q", secret)
	}
	code := hotp(key, uint64(totpStep(clock)))

	// Confirming needs the password and a code of the new key.
	for name, form := range map[string]url.Values{
		"wrong password": {"current": {"not-the-password"}, "code": {code}},
		"wrong code":     {"current": {"hunter22!"}, "code": {wrongCode(code)}},
	} {
		resp := postForm(t, c, srv.URL+"/settings/2fa/enable", form)
		if resp.StatusCode != http.StatusOK || !strings.Contains(readBody(t, resp), "flash error") {
			t.Fatalf("%s: %d, want the page with an error", name, resp.StatusCode)
		}
		if on, _ := s.TwoFactorEnabled(t.Context(), id); on {
			t.Fatalf("%s turned two-factor login on", name)
		}
	}

	resp = postForm(t, c, srv.URL+"/settings/2fa/enable", url.Values{"current": {"hunter22!"}, "code": {code}})
	body = readBody(t, resp)
	shown := shownRecoveryCodes(body)
	if resp.StatusCode != http.StatusOK || len(shown) != recoveryCodeCount || !strings.Contains(body, "is <b>on</b>") {
		t.Fatalf("enable: %d, %d recovery codes on the page", resp.StatusCode, len(shown))
	}
	if strings.Contains(body, m[1]) {
		t.Error("the key is still shown after two-factor login is on")
	}
	if on, _ := s.TwoFactorEnabled(t.Context(), id); !on {
		t.Fatal("two-factor login is not on")
	}
	if n, _ := s.RecoveryCodesLeft(t.Context(), id); n != recoveryCodeCount {
		t.Errorf("recovery codes stored: %d", n)
	}
	// The codes are shown once.
	resp, _ = c.Get(srv.URL + "/settings/2fa")
	if again := shownRecoveryCodes(readBody(t, resp)); len(again) != 0 {
		t.Errorf("the recovery codes are shown a second time: %v", again)
	}

	// The device doing it stays logged in; the other one does not.
	if _, err := s.SessionAccount(t.Context(), HashToken(raw), p.cfg.Session); err != nil {
		t.Errorf("the session that turned it on is gone: %v", err)
	}
	if _, err := s.SessionAccount(t.Context(), HashToken("other-device"), p.cfg.Session); err == nil {
		t.Error("a session opened with the password alone survived")
	}
	audit, _ := s.RecentAudit(t.Context(), 5, "")
	if len(audit) == 0 || audit[0].Action != "account.2fa_enable" {
		t.Errorf("audit: %+v", audit)
	}

	// The code that confirmed the setup is used up, and the login now
	// asks for one.
	_, c2 := portalClient(t, p)
	passwordStep(t, c2, srv.URL, "a@example.com")
	if resp := postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {code}}); resp.StatusCode != http.StatusOK {
		t.Errorf("the confirming code logged in again: %d", resp.StatusCode)
	}
	clock = clock.Add(totpPeriod * time.Second)
	if resp := postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {hotp(key, uint64(totpStep(clock)))}}); resp.StatusCode != http.StatusFound {
		t.Errorf("login with the next code: %d", resp.StatusCode)
	}
	// A new setup does not touch a key that is in use.
	postForm(t, c, srv.URL+"/settings/2fa/setup", url.Values{})
	if tf, _ := s.TwoFactor(t.Context(), id); !tf.Enabled || tf.Secret != secret {
		t.Error("a setup request replaced the key that is in use")
	}
}

func TestTwoFactor_RecoveryCodesAndDisable(t *testing.T) {
	p, s, srv, c, id, _ := authedPortal(t)
	f := enableTwoFactor(t, p, s, id)

	// New recovery codes take the authenticator: a recovery code must not
	// be able to mint ten more.
	resp := postForm(t, c, srv.URL+"/settings/2fa/recovery-codes", url.Values{"current": {"hunter22!"}, "code": {f.codes[0]}})
	if resp.StatusCode != http.StatusOK || len(shownRecoveryCodes(readBody(t, resp))) != 0 {
		t.Fatalf("a recovery code made new recovery codes: %d", resp.StatusCode)
	}
	resp = postForm(t, c, srv.URL+"/settings/2fa/recovery-codes", url.Values{"current": {"wrong"}, "code": {f.code()}})
	if len(shownRecoveryCodes(readBody(t, resp))) != 0 {
		t.Fatal("new recovery codes without the password")
	}
	resp = postForm(t, c, srv.URL+"/settings/2fa/recovery-codes", url.Values{"current": {"hunter22!"}, "code": {f.code()}})
	fresh := shownRecoveryCodes(readBody(t, resp))
	if len(fresh) != recoveryCodeCount {
		t.Fatalf("new recovery codes: %d on the page", len(fresh))
	}
	if ok, _ := s.ConsumeRecoveryCode(t.Context(), id, hashRecoveryCode(f.codes[1])); ok {
		t.Error("an old recovery code still works")
	}

	// Turning it off: the password and a code, and a recovery code will do
	// (the owner may have lost the authenticator).
	f.nextStep()
	for name, form := range map[string]url.Values{
		"wrong password": {"current": {"wrong"}, "code": {f.code()}},
		"wrong code":     {"current": {"hunter22!"}, "code": {wrongCode(f.code())}},
	} {
		postForm(t, c, srv.URL+"/settings/2fa/disable", form)
		if on, _ := s.TwoFactorEnabled(t.Context(), id); !on {
			t.Fatalf("%s turned two-factor login off", name)
		}
	}
	resp = postForm(t, c, srv.URL+"/settings/2fa/disable", url.Values{"current": {"hunter22!"}, "code": {fresh[0]}})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("disable: %d", resp.StatusCode)
	}
	if on, _ := s.TwoFactorEnabled(t.Context(), id); on {
		t.Fatal("two-factor login is still on")
	}
	if n, _ := s.RecoveryCodesLeft(t.Context(), id); n != 0 {
		t.Errorf("recovery codes left behind: %d", n)
	}
	// The login is the password alone again.
	_, c2 := portalClient(t, p)
	resp = postForm(t, c2, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}})
	if resp.Header.Get("Location") != "/dashboard" {
		t.Errorf("login after turning it off: → %q", resp.Header.Get("Location"))
	}
}

// TestTwoFactor_EncryptedAtRest: with a key configured the database holds
// no usable secret, and the login works all the same.
func TestTwoFactor_EncryptedAtRest(t *testing.T) {
	p, s := newTestPortal(t)
	box, err := newSecretBox(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	p.box = box
	id := verifiedAccount(t, s, "a@example.com")
	f := enableTwoFactor(t, p, s, id)
	tf, _ := s.TwoFactor(t.Context(), id)
	if !strings.HasPrefix(tf.Secret, sealedPrefix) || strings.Contains(tf.Secret, f.secret) {
		t.Fatalf("stored secret: %q", tf.Secret)
	}
	srv, c := portalClient(t, p)
	passwordStep(t, c, srv.URL, "a@example.com")
	if resp := postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {f.code()}}); resp.StatusCode != http.StatusFound {
		t.Fatalf("login with an encrypted secret: %d", resp.StatusCode)
	}
}

func TestAdmin_ResetTwoFactor(t *testing.T) {
	p, s, srv, c, raw := adminPortal(t)
	target := verifiedAccount(t, s, "player@example.com")
	enableTwoFactor(t, p, s, target)
	if err := s.CreateSession(t.Context(), target, HashToken("players-session"), "", "", p.cfg.Session); err != nil {
		t.Fatal(err)
	}
	detail := srv.URL + "/admin/accounts/" + itoa(target)

	resp, _ := c.Get(detail)
	if body := readBody(t, resp); !strings.Contains(body, "Two-factor: on") || !strings.Contains(body, "/reset-2fa") {
		t.Fatalf("the admin page does not show two-factor login: %q", body)
	}
	resp = postForm(t, c, detail+"/reset-2fa", url.Values{"csrf": {csrfToken(raw)}})
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), "msg=Done") {
		t.Fatalf("reset: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if on, _ := s.TwoFactorEnabled(t.Context(), target); on {
		t.Fatal("two-factor login is still on")
	}
	if _, err := s.SessionAccount(t.Context(), HashToken("players-session"), p.cfg.Session); err == nil {
		t.Error("the player's sessions survived the reset")
	}
	audit, _ := s.RecentAudit(t.Context(), 5, "account:"+itoa(target))
	if len(audit) == 0 || audit[0].Action != "account.2fa_reset" {
		t.Errorf("audit: %+v", audit)
	}
	resp, _ = c.Get(detail)
	if body := readBody(t, resp); !strings.Contains(body, "Two-factor: off") || strings.Contains(body, "/reset-2fa") {
		t.Error("the admin page still offers the reset")
	}
}

// TestAdmin_TwoFactorRequired: with account.two_factor.admin_required an
// admin without two-factor login is sent to turn it on; everybody else
// still gets the 404 that hides the admin pages.
func TestAdmin_TwoFactorRequired(t *testing.T) {
	p, s, srv, c, raw := adminPortal(t)
	p.cfg.TwoFactor.AdminRequired = true
	admin, _ := s.AccountByEmail(t.Context(), "admin@example.com")

	resp, _ := c.Get(srv.URL + "/admin")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/settings/2fa?msg=") {
		t.Fatalf("admin page without two-factor login: %d → %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	target := verifiedAccount(t, s, "player@example.com")
	resp = postForm(t, c, srv.URL+"/admin/accounts/"+itoa(target)+"/status", url.Values{"status": {StatusDisabled}, "csrf": {csrfToken(raw)}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("admin action without two-factor login: %d", resp.StatusCode)
	}
	if acct, _ := s.AccountByID(t.Context(), target); acct.Status != StatusActive {
		t.Fatal("the admin action ran")
	}

	enableTwoFactor(t, p, s, admin.ID)
	if resp, _ := c.Get(srv.URL + "/admin"); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin page with two-factor login: %d", resp.StatusCode)
	}

	// Not an admin: 404, as before, whatever the setting.
	_, plain := portalClient(t, p)
	_, cookie := loginTestAccount(t, p, s, "nobody@example.com")
	u, _ := url.Parse(srv.URL)
	plain.Jar.SetCookies(u, []*http.Cookie{cookie})
	if resp, _ := plain.Get(srv.URL + "/admin"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a non-admin: %d, want 404", resp.StatusCode)
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
