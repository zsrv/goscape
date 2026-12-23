package account

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func auditActions(t *testing.T, s *Store, action string) []AuditEntry {
	t.Helper()
	entries, err := s.RecentAudit(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []AuditEntry
	for _, e := range entries {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

func requestEmailChange(t *testing.T, client *http.Client, base, raw string, form url.Values) (*http.Response, string) {
	t.Helper()
	form = cloneValues(form)
	form.Set("csrf", csrfToken(raw))
	resp := postForm(t, client, base+"/settings/email", form)
	return resp, readBody(t, resp)
}

// The whole change: asked for with the password, told to the old address,
// carried out by the link sent to the new one, told to the old address
// again; every session ends, and the new address is the login from then on.
func TestEmailChange_Flow(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	mailer := p.mailer.(*recordingMailer)

	// The settings page shows the address and the form.
	resp, _ := client.Get(srv.URL + "/settings/password")
	if body := readBody(t, resp); !strings.Contains(body, "a@example.com") || !strings.Contains(body, `action="/settings/email"`) {
		t.Fatalf("settings page: %q", body)
	}

	resp, body := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {" New@Example.com "}, "current": {"hunter22!"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "We sent a confirmation link to new@example.com") {
		t.Fatalf("request: %d %q", resp.StatusCode, body)
	}
	if !strings.Contains(body, "waiting to be confirmed") {
		t.Fatal("the settings page does not show the pending change")
	}
	// Nothing has changed yet.
	if acct, _ := s.AccountByID(t.Context(), id); acct.Email != "a@example.com" {
		t.Fatalf("the address changed before it was confirmed: %s", acct.Email)
	}
	p.mailWG.Wait()
	mails := mailer.all()
	if len(mails) != 2 {
		t.Fatalf("%d mails, want the notice and the link: %+v", len(mails), mails)
	}
	notice, confirm := mails[0], mails[1]
	if notice.To != "a@example.com" || !strings.Contains(notice.Body, "new@example.com") ||
		!strings.Contains(notice.Body, "http://portal.test/forgot-password") || strings.Contains(notice.Body, "confirm-email") {
		t.Errorf("notice to the old address: %+v", notice)
	}
	if confirm.To != "new@example.com" || strings.Contains(confirm.Body, "a@example.com") {
		t.Errorf("mail to the new address: %+v", confirm)
	}
	link := extractLink(t, confirm.Body, "http://portal.test/confirm-email?token=")
	token := strings.SplitN(link, "token=", 2)[1]
	if a := auditActions(t, s, "account.email_change_request"); len(a) != 1 || !strings.Contains(a[0].Details, "new=new@example.com") {
		t.Errorf("request audit: %+v", a)
	}

	// Opening the link shows a button and changes nothing (mail scanners
	// open links).
	resp, _ = client.Get(strings.Replace(link, "http://portal.test", srv.URL, 1))
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/confirm-email"`) {
		t.Fatalf("confirm page: %d %q", resp.StatusCode, body)
	}
	if acct, _ := s.AccountByID(t.Context(), id); acct.Email != "a@example.com" {
		t.Fatal("opening the link changed the address")
	}

	// The button does. Sent from a browser that is not logged in: the link
	// is the proof.
	_, anon := portalClient(t, p)
	resp = postForm(t, anon, srv.URL+"/confirm-email", url.Values{"token": {token}})
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Your email address is now new@example.com") {
		t.Fatalf("confirm: %d %q", resp.StatusCode, body)
	}
	acct, _ := s.AccountByID(t.Context(), id)
	if acct.Email != "new@example.com" || !acct.EmailVerified {
		t.Fatalf("after the change: %+v", acct)
	}
	if _, err := s.SessionAccount(t.Context(), HashToken(raw), p.cfg.Session); err == nil {
		t.Fatal("the account's sessions were not ended")
	}
	p.mailWG.Wait()
	if last := mailer.last(t); last.To != "a@example.com" || !strings.Contains(last.Subject, "was changed") || !strings.Contains(last.Body, "new@example.com") {
		t.Errorf("the old address was not told: %+v", last)
	}
	if a := auditActions(t, s, "account.email_change"); len(a) != 1 || !strings.Contains(a[0].Details, "old=a@example.com; new=new@example.com") {
		t.Errorf("change audit: %+v", a)
	}

	// The link works once.
	resp = postForm(t, anon, srv.URL+"/confirm-email", url.Values{"token": {token}})
	if body := readBody(t, resp); !strings.Contains(body, confirmEmailInvalidMsg) {
		t.Fatalf("the link worked twice: %q", body)
	}

	// The new address logs in; the old one does not.
	_, fresh := portalClient(t, p)
	resp = loginForm(t, fresh, srv.URL, "new@example.com", "hunter22!")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login with the new address: %d %s", resp.StatusCode, readBody(t, resp))
	}
	resp.Body.Close()
	resp = loginForm(t, fresh, srv.URL, "a@example.com", "hunter22!")
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "unknown email or wrong password") {
		t.Fatalf("login with the old address: %d %q", resp.StatusCode, body)
	}
}

// The request needs the current password, and wrong ones count against the
// account like any other guess at it.
func TestEmailChange_NeedsThePassword(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	mailer := p.mailer.(*recordingMailer)
	resp, body := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"guess"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, currentPasswordWrongMsg) {
		t.Fatalf("wrong password: %d %q", resp.StatusCode, body)
	}
	if pending, _ := s.PendingEmailChange(t.Context(), id); pending != "" {
		t.Fatalf("a refused request left a pending change to %s", pending)
	}
	p.mailWG.Wait()
	if mailer.count() != 0 {
		t.Fatalf("a refused request sent mail: %+v", mailer.all())
	}
	if n, _, _ := s.LoginThrottleState(t.Context(), id, ""); n != 1 {
		t.Fatalf("the wrong password was not counted: %d", n)
	}
	// No session at all: to the login page.
	_, anon := portalClient(t, p)
	resp = postForm(t, anon, srv.URL+"/settings/email", url.Values{
		"csrf": {csrfFor(t, anon, srv.URL+"/login")}, "email": {"new@example.com"}, "current": {"hunter22!"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous request: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// An account with two-factor login proves the second factor as well.
func TestEmailChange_NeedsTheSecondFactor(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	tf := enableTwoFactor(t, p, s, id)

	resp, _ := client.Get(srv.URL + "/settings/password")
	if body := readBody(t, resp); !strings.Contains(body, `name="code"`) {
		t.Fatal("the form does not ask for a code")
	}
	_, body := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}})
	if !strings.Contains(body, "that code is not right") {
		t.Fatalf("no code: %q", body)
	}
	_, body = requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}, "code": {wrongCode(tf.code())}})
	if !strings.Contains(body, "that code is not right") {
		t.Fatalf("wrong code: %q", body)
	}
	if pending, _ := s.PendingEmailChange(t.Context(), id); pending != "" {
		t.Fatalf("a request without the second factor left a pending change to %s", pending)
	}
	_, body = requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}, "code": {tf.code()}})
	if !strings.Contains(body, "We sent a confirmation link") {
		t.Fatalf("right code: %q", body)
	}
	if pending, _ := s.PendingEmailChange(t.Context(), id); pending != "new@example.com" {
		t.Fatalf("pending = %q", pending)
	}
}

func TestEmailChange_RefusesBadAddresses(t *testing.T) {
	_, s, srv, client, id, raw := authedPortal(t)
	for addr, want := range map[string]string{
		"not-an-address": "look valid",
		"A@Example.com":  "already your email address",
	} {
		_, body := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {addr}, "current": {"hunter22!"}})
		if !strings.Contains(body, want) {
			t.Errorf("%q: %q", addr, body)
		}
	}
	if pending, _ := s.PendingEmailChange(t.Context(), id); pending != "" {
		t.Fatalf("pending = %q", pending)
	}
}

// An address that already has an account: the form answers exactly as for
// a free one, and no link is sent. Whether an address is registered is not
// something this form tells.
func TestEmailChange_AddressOfAnotherAccount(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	mailer := p.mailer.(*recordingMailer)
	phc, _ := HashPassword("otherpass1!", testArgon2())
	if _, err := s.CreateAccount(t.Context(), "taken@example.com", phc); err != nil {
		t.Fatal(err)
	}
	_, bodyTaken := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"taken@example.com"}, "current": {"hunter22!"}})
	p.mailWG.Wait()
	for _, m := range mailer.all() {
		if m.To == "taken@example.com" {
			t.Fatalf("a mail went to the other account's address: %+v", m)
		}
	}
	if mailer.count() != 1 || mailer.last(t).To != "a@example.com" {
		t.Fatalf("mails: %+v, want the notice to the old address alone", mailer.all())
	}
	_, bodyFree := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"free@example.com"}, "current": {"hunter22!"}})
	if strings.ReplaceAll(bodyTaken, "taken@example.com", "X") != strings.ReplaceAll(bodyFree, "free@example.com", "X") {
		t.Fatal("the reply differs for an address that is registered")
	}
	if acct, _ := s.AccountByID(t.Context(), id); acct.Email != "a@example.com" {
		t.Fatalf("address: %s", acct.Email)
	}
}

// A new password cancels a change that has not been confirmed: it is what
// the old address is told to do when it did not ask for the change.
func TestEmailChange_ANewPasswordCancelsIt(t *testing.T) {
	for _, how := range []string{"changed", "reset"} {
		t.Run(how, func(t *testing.T) {
			p, s, srv, client, id, raw := authedPortal(t)
			mailer := p.mailer.(*recordingMailer)
			requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}})
			p.mailWG.Wait()
			token := strings.SplitN(extractLink(t, mailer.last(t).Body, "http://portal.test/confirm-email?token="), "token=", 2)[1]

			if how == "changed" {
				resp := postForm(t, client, srv.URL+"/settings/password", url.Values{
					"csrf": {csrfToken(raw)}, "current": {"hunter22!"}, "password": {"newpass33!"}, "password2": {"newpass33!"},
				})
				resp.Body.Close()
			} else {
				_, anon := portalClient(t, p)
				resp := postForm(t, anon, srv.URL+"/forgot-password", url.Values{"email": {"a@example.com"}})
				resp.Body.Close()
				p.mailWG.Wait()
				reset := strings.SplitN(extractLink(t, mailer.last(t).Body, "http://portal.test/reset-password?token="), "token=", 2)[1]
				resp = postForm(t, anon, srv.URL+"/reset-password", url.Values{"token": {reset}, "password": {"newpass33!"}, "password2": {"newpass33!"}})
				resp.Body.Close()
			}
			if pending, _ := s.PendingEmailChange(t.Context(), id); pending != "" {
				t.Fatalf("the change is still pending (%s)", pending)
			}
			_, anon := portalClient(t, p)
			resp := postForm(t, anon, srv.URL+"/confirm-email", url.Values{"token": {token}})
			if body := readBody(t, resp); !strings.Contains(body, confirmEmailInvalidMsg) {
				t.Fatalf("the cancelled link still worked: %q", body)
			}
			if acct, _ := s.AccountByID(t.Context(), id); acct.Email != "a@example.com" {
				t.Fatalf("address: %s", acct.Email)
			}
		})
	}
}

func TestEmailChange_Cancel(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}})
	p.mailWG.Wait()
	resp := postForm(t, client, srv.URL+"/settings/email/cancel", url.Values{"csrf": {csrfToken(raw)}})
	if body := readBody(t, resp); !strings.Contains(body, "The address change was cancelled") || strings.Contains(body, "waiting to be confirmed") {
		t.Fatalf("cancel: %q", body)
	}
	if pending, _ := s.PendingEmailChange(t.Context(), id); pending != "" {
		t.Fatalf("pending = %q", pending)
	}
}

// Asking is limited per account: each request mails two addresses.
func TestEmailChange_RequestsAreLimited(t *testing.T) {
	_, _, srv, client, _, raw := authedPortal(t)
	for i := range emailChangeLimit {
		resp, body := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: %d %q", i+1, resp.StatusCode, body)
		}
	}
	resp, _ := requestEmailChange(t, client, srv.URL, raw, url.Values{"email": {"new@example.com"}, "current": {"hunter22!"}})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("request %d: %d, want 429", emailChangeLimit+1, resp.StatusCode)
	}
}

func TestStore_EmailChange(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	phc, _ := HashPassword("hunter22!", testArgon2())
	id, _ := s.CreateAccount(ctx, "a@example.com", phc)
	other, _ := s.CreateAccount(ctx, "b@example.com", phc)

	if _, _, _, err := s.ApplyEmailChange(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	// A second request replaces the first: the first link is dead.
	if err := s.SetPendingEmailChange(ctx, id, "one@example.com", "hash1", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPendingEmailChange(ctx, id, " Two@Example.com ", "hash2", time.Hour); err != nil {
		t.Fatal(err)
	}
	if pending, _ := s.PendingEmailChange(ctx, id); pending != "two@example.com" {
		t.Fatalf("pending = %q", pending)
	}
	if _, _, _, err := s.ApplyEmailChange(ctx, "hash1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the replaced request still applies: %v", err)
	}
	// Another account's request is its own.
	if err := s.SetPendingEmailChange(ctx, other, "three@example.com", "hash3", time.Hour); err != nil {
		t.Fatal(err)
	}
	gotID, oldEmail, newEmail, err := s.ApplyEmailChange(ctx, "hash2")
	if err != nil || gotID != id || oldEmail != "a@example.com" || newEmail != "two@example.com" {
		t.Fatalf("apply: %d %q %q %v", gotID, oldEmail, newEmail, err)
	}
	acct, _ := s.AccountByID(ctx, id)
	if acct.Email != "two@example.com" || !acct.EmailVerified {
		t.Fatalf("account: %+v", acct)
	}
	if pending, _ := s.PendingEmailChange(ctx, other); pending != "three@example.com" {
		t.Fatalf("the other account's request was touched: %q", pending)
	}

	// Expired: as if it were not there.
	if err := s.SetPendingEmailChange(ctx, id, "late@example.com", "hash4", -time.Second); err != nil {
		t.Fatal(err)
	}
	if pending, _ := s.PendingEmailChange(ctx, id); pending != "" {
		t.Fatalf("an expired request is shown as pending: %q", pending)
	}
	if _, _, _, err := s.ApplyEmailChange(ctx, "hash4"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired request applied: %v", err)
	}

	// The address was registered by somebody else in the meantime: nothing
	// changes, and the request is used up.
	if err := s.SetPendingEmailChange(ctx, id, "b@example.com", "hash5", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ApplyEmailChange(ctx, "hash5"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("an address that is taken: %v, want ErrEmailTaken", err)
	}
	if acct, _ := s.AccountByID(ctx, id); acct.Email != "two@example.com" {
		t.Fatalf("address after a refused change: %s", acct.Email)
	}
	if _, _, _, err := s.ApplyEmailChange(ctx, "hash5"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the refused request was not used up: %v", err)
	}
}
