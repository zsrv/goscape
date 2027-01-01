package account

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/accountpb"
)

var mailCodeRE = regexp.MustCompile(`(?m)^    ([0-9]{6})\r?$`)

// mailedCode is the code in the last mail.
func mailedCode(t *testing.T, p *portal) string {
	t.Helper()
	p.mailWG.Wait()
	m := mailCodeRE.FindStringSubmatch(p.mailer.(*recordingMailer).last(t).Body)
	if m == nil {
		t.Fatalf("no code in the last mail: %+v", p.mailer.(*recordingMailer).last(t))
	}
	return m[1]
}

func enableMailStep(t *testing.T, p *portal, id int64) {
	t.Helper()
	if err := p.store.EnableMailStep(t.Context(), id, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// subjects lists the subjects of the mails sent, once they are.
func subjects(p *portal) []string {
	p.mailWG.Wait()
	var out []string
	for _, m := range p.mailer.(*recordingMailer).all() {
		out = append(out, m.Subject)
	}
	return out
}

func TestMailStep_SetUpAndLogin(t *testing.T) {
	p, s, srv, c, id, raw := authedPortal(t)
	clock := time.Now()
	p.now = func() time.Time { return clock }
	csrf := func(more url.Values) url.Values { return deletionForm(raw, more) }
	step := func() secondStep {
		t.Helper()
		st, err := s.SecondStep(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	other := otherSession(t, p, s, id, "198.51.100.4", "x")

	// Turning it on takes the password and the code from the mail.
	resp := postForm(t, c, srv.URL+"/settings/2fa/mail/code", csrf(nil))
	if to := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.HasPrefix(to, "/settings/2fa?msg=We+mailed") {
		t.Fatalf("asking for a code: %d %q", resp.StatusCode, to)
	}
	code := mailedCode(t, p)
	for name, form := range map[string]url.Values{
		"wrong password": {"current": {"wrong-one"}, "code": {code}},
		"wrong code":     {"current": {"hunter22!"}, "code": {wrongCode(code)}},
	} {
		readBody(t, postForm(t, c, srv.URL+"/settings/2fa/mail/enable", csrf(form)))
		if step() != stepNone {
			t.Fatalf("%s turned it on", name)
		}
	}
	resp = postForm(t, c, srv.URL+"/settings/2fa/mail/enable", csrf(url.Values{"current": {"hunter22!"}, "code": {code}}))
	if resp.StatusCode != http.StatusFound || step() != stepMail {
		t.Fatalf("turning it on: %d, step %d", resp.StatusCode, step())
	}
	if alive(t, p, s, other) {
		t.Error("a session opened with the password alone goes on")
	}
	if got := subjects(p); got[len(got)-1] != noticeSubject {
		t.Errorf("the owner was not told: %q", got)
	}
	resp, _ = c.Get(srv.URL + "/settings/2fa")
	if body := readBody(t, resp); !strings.Contains(body, "with a code we mail to a@example.com") {
		t.Errorf("the page does not say it is on: %q", body)
	}

	// Logging in: the password leads to the code page and a mail.
	_, c2 := portalClient(t, p)
	passwordStep(t, c2, srv.URL, "a@example.com")
	first := mailedCode(t, p)
	resp, _ = c2.Get(srv.URL + "/login/2fa")
	if body := readBody(t, resp); !strings.Contains(body, "We mailed a 6-digit code") || strings.Contains(body, "recovery code") {
		t.Errorf("code page: %q", body)
	}
	resp = postForm(t, c2, srv.URL+"/login/2fa/resend", nil)
	if to := resp.Header.Get("Location"); !strings.HasPrefix(to, "/login/2fa?msg=") {
		t.Fatalf("resend: %d %q", resp.StatusCode, to)
	}
	second := mailedCode(t, p)
	if first != second { // the same one in a million is no failure
		readBody(t, postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {first}}))
		if hasCookie(c2, srv.URL, sessionCookieName) {
			t.Fatal("the code before the last one still works")
		}
	}
	mails := len(subjects(p))
	resp = postForm(t, c2, srv.URL+"/login/2fa", url.Values{"code": {second}})
	if resp.StatusCode != http.StatusFound || !hasCookie(c2, srv.URL, sessionCookieName) {
		t.Fatalf("the right code: %d", resp.StatusCode)
	}
	if n := len(subjects(p)); n != mails {
		t.Errorf("%d more mails after a login the owner was mailed the code of", n-mails)
	}
	// Once, and not for ever.
	_, c3 := portalClient(t, p)
	passwordStep(t, c3, srv.URL, "a@example.com")
	late := mailedCode(t, p)
	clock = clock.Add(mailCodeTTL)
	for _, code := range []string{second, late} {
		readBody(t, postForm(t, c3, srv.URL+"/login/2fa", url.Values{"code": {code}}))
		if hasCookie(c3, srv.URL, sessionCookieName) {
			t.Fatalf("a used or stale code was accepted")
		}
	}

	// The other forms ask for a mailed code too.
	resp = postForm(t, c, srv.URL+"/settings/delete", csrf(url.Values{"current": {"hunter22!"}}))
	readBody(t, resp)
	if due, _ := s.DeletionDue(t.Context(), id); !due.IsZero() {
		t.Fatal("the password alone scheduled a deletion")
	}
	resp = postForm(t, c, srv.URL+"/settings/code", csrf(nil))
	resp, _ = c.Get(srv.URL + resp.Header.Get("Location"))
	if body := readBody(t, resp); !strings.Contains(body, "We mailed you a code") || !strings.Contains(body, "Code we mailed you") {
		t.Errorf("settings after asking for a code: %q", body)
	}
	readBody(t, postForm(t, c, srv.URL+"/settings/delete", csrf(url.Values{"current": {"hunter22!"}, "code": {mailedCode(t, p)}})))
	if due, _ := s.DeletionDue(t.Context(), id); due.IsZero() {
		t.Fatal("password and mailed code did not")
	}

	// Off again, with a code.
	postForm(t, c, srv.URL+"/settings/2fa/mail/code", csrf(nil)).Body.Close()
	readBody(t, postForm(t, c, srv.URL+"/settings/2fa/disable", csrf(url.Values{"current": {"hunter22!"}, "code": {mailedCode(t, p)}})))
	if step() != stepNone {
		t.Fatal("still on")
	}
}

// An account has one kind or the other, and the app is the one that counts.
func TestMailStep_AndTheApp(t *testing.T) {
	p, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	enableMailStep(t, p, id)
	enableTwoFactor(t, p, s, id)
	if step, _ := s.SecondStep(t.Context(), id); step != stepApp {
		t.Fatalf("step %d after setting up the app", step)
	}
	if err := s.EnableMailStep(t.Context(), id, time.Now()); err != ErrTwoFactorEnabled {
		t.Errorf("mail step beside the app: %v", err)
	}
	// Turning the app off leaves nothing behind that comes back.
	if err := s.DeleteTwoFactor(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if step, _ := s.SecondStep(t.Context(), id); step != stepNone {
		t.Errorf("step %d after turning the app off", step)
	}
	// Another account's code is no good.
	id2 := verifiedAccount(t, s, "b@example.com")
	if err := s.PutMailCode(t.Context(), id, "123456", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ConsumeMailCode(t.Context(), id2, "123456", time.Now()); ok || err != nil {
		t.Errorf("another account's code: %v %v", ok, err)
	}
}

func TestMailStep_CodesAreLimited(t *testing.T) {
	p, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	enableMailStep(t, p, id)
	srv, c := portalClient(t, p)
	for range mailCodeLimit {
		passwordStep(t, c, srv.URL, "a@example.com")
	}
	resp := postForm(t, c, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("one more code: %d", resp.StatusCode)
	}
	if n := len(subjects(p)); n != mailCodeLimit {
		t.Errorf("%d mails, want %d", n, mailCodeLimit)
	}
}

// Neither a staff character nor the admin pages take a mailed code for a
// second factor.
func TestMailStep_IsNotEnoughForStaff(t *testing.T) {
	p, s, _, base, client, id := staffPortal(t)
	cfg := p.cfg
	cfg.GameLogin.ConfirmNewAddress = ConfirmOff
	game := startBufconnServer(t, cfg, s)
	enableMailStep(t, p, id)
	if got := tryGameLogin(t, game, "mod_ash", "hunter22!", awayAddr); got != accountpb.VerifyResult_VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR {
		t.Errorf("staff with codes by mail: %v", got)
	}
	if got := tryGameLogin(t, game, "ash", "hunter22!", awayAddr); got != gameOK {
		t.Errorf("the account's own character: %v", got)
	}
	resp, _ := client.Get(base + "/dashboard")
	if body := readBody(t, resp); !strings.Contains(body, "authenticator app") {
		t.Errorf("the dashboard does not say what is missing: %q", body)
	}

	p, s, srv, c, _ := adminPortal(t)
	p.cfg.TwoFactor.AdminRequired = true
	admin, _ := s.AccountByEmail(t.Context(), "admin@example.com")
	enableMailStep(t, p, admin.ID)
	if resp, _ := c.Get(srv.URL + "/admin"); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("admin pages with codes by mail: %d", resp.StatusCode)
	}
}

// With codes by mail the mailbox is the second factor, so the mailed link
// approves a place for game logins, and so does logging in to the website.
func TestMailStep_ApprovesPlacesForTheGame(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmTwoFactor)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	enableMailStep(t, p, id)
	srv, c := portalClient(t, p)

	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("from a new place: %v", got)
	}
	p.mailWG.Wait()
	link := extractLink(t, p.mailer.(*recordingMailer).last(t).Body, "http://portal.test/approve-login?token=")
	readBody(t, postForm(t, c, srv.URL+"/approve-login", url.Values{"token": {strings.SplitN(link, "token=", 2)[1]}}))
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameOK {
		t.Errorf("after the link: %v", got)
	}

	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameRefused {
		t.Fatalf("from the browser's place, not logged in there yet: %v", got)
	}
	// The mail about it is out before the one with the code is asked for.
	p.mailWG.Wait()
	passwordStep(t, c, srv.URL, "a@example.com")
	if n := trustedNetworks(t, s, id); n[browserNet] != "" {
		t.Fatal("the password alone approved the place")
	}
	postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {mailedCode(t, p)}}).Body.Close()
	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameOK {
		t.Errorf("after logging in to the website there: %v", got)
	}
}

// The owner hears of a login from a place the account was not used from
// before: once, not for the first login of all, and not when they approved the
// place themselves.
func TestNotices_NewPlace(t *testing.T) {
	const subject = "A login to your goscape account from a new place"
	p, s, _ := gamePortal(t, ConfirmTwoFactor)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	game := startGuardedServer(t, p.cfg, s, withApprovalNotice(p.notifyLoginApproval), withNewPlaceNotice(p.notifyNewPlace))
	told := func() (n int) {
		for _, s := range subjects(p) {
			if s == subject {
				n++
			}
		}
		return n
	}
	login := func(addr string) {
		t.Helper()
		if got := tryGameLogin(t, game, "zezima", "hunter22!", addr); got != gameOK {
			t.Fatalf("login from %s: %v", addr, got)
		}
	}
	login(homeAddr)
	login(homeAddr)
	if n := told(); n != 0 {
		t.Fatalf("%d mails about the first place", n)
	}
	login(awayAddr)
	login(awayAddr)
	if n := told(); n != 1 {
		t.Fatalf("%d mails about the second place, want 1", n)
	}
	m := p.mailer.(*recordingMailer).last(t)
	if m.To != "a@example.com" || !strings.Contains(m.Body, "the game") || !strings.Contains(m.Body, "203.0.113.9") || !strings.Contains(m.Body, "/forgot-password") {
		t.Errorf("mail: %+v", m)
	}
	srv, c := portalClient(t, p)
	postForm(t, c, srv.URL+"/login", url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}}).Body.Close()
	if n := told(); n != 2 || !strings.Contains(p.mailer.(*recordingMailer).last(t).Body, "the website") {
		t.Errorf("a website login from a third place: %d mails", n)
	}
	enableMailStep(t, p, id)
	if err := s.TrustNetwork(t.Context(), id, "192.0.2.0/24", trustViaEmail, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	login("192.0.2.5:1000")
	if n := told(); n != 2 {
		t.Errorf("told about a place the owner approved")
	}
}

func TestNotices_ChangesToTheAccount(t *testing.T) {
	p, _, srv, c, _, raw := authedPortal(t)
	readBody(t, postForm(t, c, srv.URL+"/settings/password", deletionForm(raw, url.Values{
		"current": {"hunter22!"}, "password": {"plinth-otter-9"}, "password2": {"plinth-otter-9"}})))
	if got := subjects(p); !slices.Equal(got, []string{noticeSubject}) {
		t.Fatalf("a changed password: %q", got)
	}
	m := p.mailer.(*recordingMailer).last(t)
	if m.To != "a@example.com" || !strings.Contains(m.Body, "Your password was changed.") || !strings.Contains(m.Body, "127.0.0.1") {
		t.Errorf("mail: %+v", m)
	}

	// An admin's change says that it was one, and nothing about where from.
	p, s, srv, c, raw := adminPortal(t)
	id := verifiedAccount(t, s, "player@example.com")
	enableTwoFactor(t, p, s, id)
	postForm(t, c, srv.URL+"/admin/accounts/"+itoa(id)+"/reset-2fa", deletionForm(raw, nil)).Body.Close()
	p.mailWG.Wait()
	if m := p.mailer.(*recordingMailer).last(t); m.To != "player@example.com" || !strings.Contains(m.Body, "An administrator") || strings.Contains(m.Body, "127.0.0.1") {
		t.Errorf("mail: %+v", m)
	}
}

func TestSessions_EndEverywhere(t *testing.T) {
	p, s, srv, c, id, raw := authedPortal(t)
	relay := &fakeRelay{}
	p.games = newTestGameSessions(t, s, relay)
	if _, err := s.CreateCharacter(t.Context(), id, "zezima", 5); err != nil {
		t.Fatal(err)
	}
	putInGame(t, s, "zezima", "main", 3)
	other := otherSession(t, p, s, id, "198.51.100.4", "x")

	page := func() string {
		resp, _ := c.Get(srv.URL + "/settings/password")
		return readBody(t, resp)
	}
	const button = `action="/settings/sessions/end-all"`
	if strings.Contains(page(), button) {
		t.Error("offered where the game cannot be reached")
	}
	p.cfg.FriendsServerAddresses = []string{"127.0.0.1:2005"}
	if !strings.Contains(page(), button) {
		t.Error("not offered")
	}
	resp := postForm(t, c, srv.URL+"/settings/sessions/end-all", deletionForm(raw, nil))
	readBody(t, resp)
	p.games.wg.Wait()
	if alive(t, p, s, other) || !alive(t, p, s, HashToken(raw)) {
		t.Error("the other browser goes on, or this one does not")
	}
	if got := relay.kicked(); !slices.Contains(got, "3:zezima") {
		t.Errorf("kicked %v", got)
	}
}
