package account

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/ratelimit"
)

// Where the game logins of these tests come from. The portal's test clients
// come from 127.0.0.1, whose network is browserNet.
const (
	homeAddr   = "198.51.100.7:40000"
	homeNet    = "198.51.100.0/24"
	awayAddr   = "203.0.113.9:4312"
	awayNet    = "203.0.113.0/24"
	browserNet = "127.0.0.0/24"
	sameAsWeb  = "127.0.0.1:51000"
)

func withGateClock(now func() time.Time) grpcOption {
	return func(h *grpcHandler) { h.gate.now = now }
}

// gamePortal is a portal that holds game logins by mode, its store, and the
// account service of the same module (its notices go to the portal's mailer).
func gamePortal(t *testing.T, mode string, opts ...grpcOption) (*portal, *Store, accountpb.AccountServiceClient) {
	t.Helper()
	s := openTestStore(t)
	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.PublicURL = "http://portal.test"
	cfg.Argon2 = testArgon2()
	cfg.GameLogin.ConfirmNewAddress = mode
	p, err := newPortal(cfg, s, &recordingMailer{}, testLogger(t))
	if err != nil {
		t.Fatalf("newPortal: %v", err)
	}
	game := startGuardedServer(t, cfg, s, append([]grpcOption{withApprovalNotice(p.notifyLoginApproval)}, opts...)...)
	return p, s, game
}

// gamePortalAuthed adds a verified account that owns the character "zezima"
// and a browser logged in as it.
func gamePortalAuthed(t *testing.T, mode string) (*portal, *Store, accountpb.AccountServiceClient, *httptest.Server, *http.Client, int64, string) {
	t.Helper()
	p, s, game := gamePortal(t, mode)
	srv, client := portalClient(t, p)
	id, cookie := loginTestAccount(t, p, s, "a@example.com")
	if err := s.SetEmailVerified(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCharacter(t.Context(), id, "zezima", 5); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.URL)
	client.Jar.SetCookies(u, []*http.Cookie{cookie})
	return p, s, game, srv, client, id, cookie.Value
}

func tryGameLogin(t *testing.T, game accountpb.AccountServiceClient, name, password, addr string) accountpb.VerifyResult {
	t.Helper()
	resp, err := game.VerifyGameLogin(t.Context(), &accountpb.VerifyGameLoginRequest{
		CharacterName: name, Password: password, RemoteAddress: addr,
	})
	if err != nil {
		t.Fatalf("VerifyGameLogin: %v", err)
	}
	return resp.Result
}

const (
	gameOK      = accountpb.VerifyResult_VERIFY_RESULT_OK
	gameRefused = accountpb.VerifyResult_VERIFY_RESULT_ADDRESS_UNCONFIRMED
)

func pendingNetworks(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	reqs, err := s.LoginApprovals(t.Context(), id, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range reqs {
		out = append(out, r.Network)
	}
	return out
}

func trustedNetworks(t *testing.T, s *Store, id int64) map[string]string {
	t.Helper()
	nets, err := s.TrustedNetworks(t.Context(), id, time.Now().UTC(), 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, n := range nets {
		out[n.Network] = n.ApprovedVia
	}
	return out
}

func TestGameLoginConfig(t *testing.T) {
	c := defaultConfig(t)
	if c.GameLogin.ConfirmNewAddress != ConfirmTwoFactor || c.GameLogin.TrustTTL != 90*24*time.Hour || c.GameLogin.ApprovalTTL != time.Hour {
		t.Fatalf("defaults: %+v", c.GameLogin)
	}
	ok := GameLoginConfig{ConfirmNewAddress: ConfirmTwoFactor, TrustTTL: time.Hour, ApprovalTTL: time.Hour}
	for name, tc := range map[string]struct {
		edit func(*GameLoginConfig)
		smtp string
		want string // "" = valid
	}{
		"two_factor":                {func(*GameLoginConfig) {}, "", ""},
		"trust never lapses":        {func(c *GameLoginConfig) { c.TrustTTL = 0 }, "", ""},
		"off checks nothing else":   {func(c *GameLoginConfig) { *c = GameLoginConfig{ConfirmNewAddress: ConfirmOff, TrustTTL: -1} }, "", ""},
		"all with a mail relay":     {func(c *GameLoginConfig) { c.ConfirmNewAddress = ConfirmAll }, "mail.test", ""},
		"all without a mail relay":  {func(c *GameLoginConfig) { c.ConfirmNewAddress = ConfirmAll }, "", "smtp.host"},
		"unknown mode":              {func(c *GameLoginConfig) { c.ConfirmNewAddress = "sometimes" }, "", "confirm_new_address"},
		"no mode":                   {func(c *GameLoginConfig) { c.ConfirmNewAddress = "" }, "", "confirm_new_address"},
		"negative trust":            {func(c *GameLoginConfig) { c.TrustTTL = -time.Second }, "", "trust_ttl"},
		"approval that never opens": {func(c *GameLoginConfig) { c.ApprovalTTL = 0 }, "", "approval_ttl"},
	} {
		c := ok
		tc.edit(&c)
		err := c.validate(tc.smtp)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want an error naming %s", name, err, tc.want)
		}
	}
	// The module's Validate runs it.
	full := defaultConfig(t)
	full.Enable, full.PublicURL = true, "http://portal.test"
	if err := full.Validate(); err != nil {
		t.Fatalf("defaults do not validate: %v", err)
	}
	full.GameLogin.ConfirmNewAddress = ConfirmAll
	if err := full.Validate(); err == nil || !strings.Contains(err.Error(), "smtp.host") {
		t.Fatalf("\"all\" without a mail relay: %v", err)
	}
}

func TestStore_TrustedNetworks(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	id := verifiedAccount(t, s, "a@example.com")
	other := verifiedAccount(t, s, "b@example.com")
	t0 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	const ttl = 24 * time.Hour

	if ok, err := s.UseTrustedNetwork(ctx, id, homeNet, t0, ttl); err != nil || ok {
		t.Fatalf("a network nobody approved: %v %v", ok, err)
	}
	if err := s.TrustNetwork(ctx, id, homeNet, trustViaDashboard, t0); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UseTrustedNetwork(ctx, other, homeNet, t0, ttl); ok {
		t.Fatal("one account's approval counts for another")
	}
	if ok, _ := s.UseTrustedNetwork(ctx, id, awayNet, t0, ttl); ok {
		t.Fatal("approving one network approved another")
	}
	// Each use keeps it alive: used every 20 hours it never lapses.
	now := t0
	for range 3 {
		now = now.Add(20 * time.Hour)
		if ok, _ := s.UseTrustedNetwork(ctx, id, homeNet, now, ttl); !ok {
			t.Fatalf("lapsed at %v though it was used within the ttl", now)
		}
	}
	nets, _ := s.TrustedNetworks(ctx, id, now, ttl)
	if len(nets) != 1 || nets[0].Network != homeNet || nets[0].ApprovedVia != trustViaDashboard || !nets[0].LastUsedAt.Equal(now) || !nets[0].ApprovedAt.Equal(t0) {
		t.Fatalf("list: %+v", nets)
	}
	// Left alone for the ttl, it lapses: not usable, not listed.
	late := now.Add(ttl)
	if ok, _ := s.UseTrustedNetwork(ctx, id, homeNet, late, ttl); ok {
		t.Fatal("a network not used for the ttl is still approved")
	}
	if nets, _ := s.TrustedNetworks(ctx, id, late, ttl); len(nets) != 0 {
		t.Fatalf("a lapsed network is listed: %+v", nets)
	}
	// ttl 0: it does not lapse.
	if ok, _ := s.UseTrustedNetwork(ctx, id, homeNet, late.Add(1000*time.Hour), 0); !ok {
		t.Fatal("with no ttl the network lapsed")
	}
	// Approving again renews it and says how.
	if err := s.TrustNetwork(ctx, id, homeNet, trustViaWebLogin, late); err != nil {
		t.Fatal(err)
	}
	if nets, _ := s.TrustedNetworks(ctx, id, late, ttl); len(nets) != 1 || nets[0].ApprovedVia != trustViaWebLogin {
		t.Fatalf("after approving again: %+v", nets)
	}
	if found, _ := s.ForgetTrustedNetwork(ctx, id, homeNet); !found {
		t.Fatal("forget found nothing")
	}
	if found, _ := s.ForgetTrustedNetwork(ctx, id, homeNet); found {
		t.Fatal("forget found it twice")
	}
	if ok, _ := s.UseTrustedNetwork(ctx, id, homeNet, late, ttl); ok {
		t.Fatal("a forgotten network is still approved")
	}

	// The list is bounded: the most recently used are kept.
	for i := range maxTrustedNetworks + 5 {
		if err := s.TrustNetwork(ctx, id, fmt.Sprintf("10.0.%d.0/24", i), trustViaDashboard, t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	nets, _ = s.TrustedNetworks(ctx, id, t0, 0)
	if len(nets) != maxTrustedNetworks || nets[0].Network != fmt.Sprintf("10.0.%d.0/24", maxTrustedNetworks+4) {
		t.Fatalf("%d networks kept, the newest %s", len(nets), nets[0].Network)
	}
	if ok, _ := s.UseTrustedNetwork(ctx, id, "10.0.0.0/24", t0, 0); ok {
		t.Fatal("the oldest network was not dropped")
	}
}

func TestStore_LoginApprovals(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	id := verifiedAccount(t, s, "a@example.com")
	other := verifiedAccount(t, s, "b@example.com")
	t0 := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	const ttl = time.Hour

	created, err := s.RecordLoginApproval(ctx, id, awayNet, "203.0.113.9", "zezima", t0, ttl)
	if err != nil || !created {
		t.Fatalf("first: %v %v", created, err)
	}
	// The same network again: the same request, brought up to date.
	created, err = s.RecordLoginApproval(ctx, id, awayNet, "203.0.113.77", "alt", t0.Add(time.Minute), ttl)
	if err != nil || created {
		t.Fatalf("second: %v %v", created, err)
	}
	reqs, _ := s.LoginApprovals(ctx, id, t0.Add(time.Minute))
	if len(reqs) != 1 || reqs[0].Address != "203.0.113.77" || reqs[0].Character != "alt" ||
		!reqs[0].CreatedAt.Equal(t0) || !reqs[0].LastAttemptAt.Equal(t0.Add(time.Minute)) || !reqs[0].ExpiresAt.Equal(t0.Add(ttl)) {
		t.Fatalf("request: %+v", reqs)
	}
	if reqs, _ := s.LoginApprovals(ctx, other, t0); len(reqs) != 0 {
		t.Fatalf("another account sees it: %+v", reqs)
	}
	if _, err := s.LoginApproval(ctx, other, awayNet, t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another account reads it: %v", err)
	}

	// The mailed link.
	if mailed, _ := s.LoginApprovalMailed(ctx, id, awayNet); mailed {
		t.Fatal("mailed before any link was stored")
	}
	if err := s.SetLoginApprovalToken(ctx, id, awayNet, "hash1"); err != nil {
		t.Fatal(err)
	}
	if mailed, _ := s.LoginApprovalMailed(ctx, id, awayNet); !mailed {
		t.Fatal("not mailed after a link was stored")
	}
	gotID, req, err := s.LoginApprovalByToken(ctx, "hash1", t0)
	if err != nil || gotID != id || req.Network != awayNet {
		t.Fatalf("by token: %d %+v %v", gotID, req, err)
	}
	if _, _, err := s.LoginApprovalByToken(ctx, "nope", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}

	// Past its hour it is gone: not listed, not approvable, and the next
	// login from there opens a new one (with no link yet).
	late := t0.Add(ttl)
	if reqs, _ := s.LoginApprovals(ctx, id, late); len(reqs) != 0 {
		t.Fatalf("a lapsed request is listed: %+v", reqs)
	}
	if _, err := s.LoginApproval(ctx, id, awayNet, late); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a lapsed request is readable: %v", err)
	}
	if _, _, err := s.LoginApprovalByToken(ctx, "hash1", late); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a lapsed link works: %v", err)
	}
	created, err = s.RecordLoginApproval(ctx, id, awayNet, "203.0.113.9", "zezima", late, ttl)
	if err != nil || !created {
		t.Fatalf("after the lapse: %v %v", created, err)
	}
	if mailed, _ := s.LoginApprovalMailed(ctx, id, awayNet); mailed {
		t.Fatal("the new request inherited the old link")
	}

	// Approving the network settles its request.
	if err := s.TrustNetwork(ctx, id, awayNet, trustViaEmail, late); err != nil {
		t.Fatal(err)
	}
	if reqs, _ := s.LoginApprovals(ctx, id, late); len(reqs) != 0 {
		t.Fatalf("the request outlived its approval: %+v", reqs)
	}

	// Bounded per account; DeleteLoginApproval and DeleteLoginApprovals.
	for i := range maxLoginApprovals + 3 {
		if _, err := s.RecordLoginApproval(ctx, id, fmt.Sprintf("10.1.%d.0/24", i), "10.1.0.1", "zezima", late.Add(time.Duration(i)*time.Second), ttl); err != nil {
			t.Fatal(err)
		}
	}
	reqs, _ = s.LoginApprovals(ctx, id, late.Add(time.Minute))
	if len(reqs) != maxLoginApprovals || reqs[0].Network != fmt.Sprintf("10.1.%d.0/24", maxLoginApprovals+2) {
		t.Fatalf("%d requests kept, the newest %s", len(reqs), reqs[0].Network)
	}
	if found, _ := s.DeleteLoginApproval(ctx, other, reqs[0].Network); found {
		t.Fatal("one account deleted another's request")
	}
	if found, _ := s.DeleteLoginApproval(ctx, id, reqs[0].Network); !found {
		t.Fatal("delete found nothing")
	}
	if _, err := s.RecordLoginApproval(ctx, other, awayNet, "203.0.113.9", "durial", late, ttl); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteLoginApprovals(ctx, id); err != nil {
		t.Fatal(err)
	}
	if reqs, _ := s.LoginApprovals(ctx, id, late.Add(time.Minute)); len(reqs) != 0 {
		t.Fatalf("after deleting all: %+v", reqs)
	}
	if reqs, _ := s.LoginApprovals(ctx, other, late.Add(time.Minute)); len(reqs) != 1 {
		t.Fatalf("deleting one account's requests touched another's: %+v", reqs)
	}
}

// The heart of it: an account with two-factor login is let in to the game
// only from a network its owner approved. A login from elsewhere with the
// right password is refused, kept on record, and the owner told once.
func TestVerifyGameLogin_TwoFactorAccountNeedsAnApprovedNetwork(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmTwoFactor)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	plain := seedVerifiedAccountWithCharacter(t, s, "b@example.com", "durial")
	enableTwoFactor(t, p, s, id)
	mailer := p.mailer.(*recordingMailer)

	// An account without two-factor login is not held in this mode.
	if got := tryGameLogin(t, game, "durial", "hunter22!", awayAddr); got != gameOK {
		t.Fatalf("account without two-factor login: %v", got)
	}
	if n := pendingNetworks(t, s, plain); len(n) != 0 {
		t.Fatalf("it left a request: %v", n)
	}

	for i := range 3 {
		if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
			t.Fatalf("login %d from a network nobody approved: %v", i+1, got)
		}
	}
	p.mailWG.Wait()
	reqs, _ := s.LoginApprovals(t.Context(), id, time.Now().UTC())
	if len(reqs) != 1 || reqs[0].Network != awayNet || reqs[0].Address != "203.0.113.9" || reqs[0].Character != "zezima" {
		t.Fatalf("requests: %+v", reqs)
	}
	if a := auditActions(t, s, "game_login.unconfirmed"); len(a) != 1 || !strings.Contains(a[0].Details, "address=203.0.113.9; network="+awayNet) || a[0].Target != accountTarget(id) {
		t.Fatalf("audit: %+v", a)
	}
	// Told once for the three logins, with no link in it: mail does not
	// approve for an account that has a second factor.
	if mailer.count() != 1 {
		t.Fatalf("%d mails for one request", mailer.count())
	}
	m := mailer.last(t)
	if m.To != "a@example.com" || !strings.Contains(m.Body, "zezima") || !strings.Contains(m.Body, "203.0.113.9") ||
		!strings.Contains(m.Body, "http://portal.test/login") || !strings.Contains(m.Body, "http://portal.test/forgot-password") ||
		strings.Contains(m.Body, "approve-login") {
		t.Fatalf("notice: %+v", m)
	}
	// A refused login is not a login: the network does not become one the
	// guessing limit counts as the owner's.
	if known, _ := s.KnownNetwork(t.Context(), id, awayNet); known {
		t.Fatal("a refused login made its network a known one")
	}

	// Approved, that network is let in; another still is not.
	if err := s.TrustNetwork(t.Context(), id, awayNet, trustViaDashboard, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", "203.0.113.200:999"); got != gameOK {
		t.Fatalf("another address of the approved network: %v", got)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", homeAddr); got != gameRefused {
		t.Fatalf("a different network: %v", got)
	}
}

func TestVerifyGameLogin_AddressGateModes(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		twoFactor bool
		want      accountpb.VerifyResult
	}{
		{ConfirmOff, false, gameOK},
		{ConfirmOff, true, gameOK},
		{ConfirmTwoFactor, false, gameOK},
		{ConfirmTwoFactor, true, gameRefused},
		{ConfirmAll, false, gameRefused},
		{ConfirmAll, true, gameRefused},
	} {
		t.Run(fmt.Sprintf("%s/two-factor=%v", tc.mode, tc.twoFactor), func(t *testing.T) {
			p, s, game := gamePortal(t, tc.mode)
			id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
			if tc.twoFactor {
				enableTwoFactor(t, p, s, id)
			}
			if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			p.mailWG.Wait()
			if n := pendingNetworks(t, s, id); (len(n) == 1) != (tc.want == gameRefused) {
				t.Fatalf("requests: %v", n)
			}
		})
	}
}

// The place is asked about last. A wrong password, a disabled account and an
// unverified one get their own answers and leave no request: only somebody
// with the right password of a usable account can put one in front of the
// owner.
func TestVerifyGameLogin_AddressGateComesLast(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmAll)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	if got := tryGameLogin(t, game, "zezima", "wrong", awayAddr); got != accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS {
		t.Fatalf("wrong password: %v", got)
	}
	if err := s.SetAccountStatus(t.Context(), id, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != accountpb.VerifyResult_VERIFY_RESULT_ACCOUNT_DISABLED {
		t.Fatalf("disabled account: %v", got)
	}
	p.mailWG.Wait()
	if n := pendingNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("requests: %v", n)
	}
	if c := p.mailer.(*recordingMailer).count(); c != 0 {
		t.Fatalf("%d mails", c)
	}
}

// A held account whose login arrives without the player's address cannot be
// placed anywhere, so it cannot be let in — and there is nothing to approve.
func TestVerifyGameLogin_NoAddressNoLogin(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmTwoFactor)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	enableTwoFactor(t, p, s, id)
	for _, addr := range []string{"", "not-an-address"} {
		if got := tryGameLogin(t, game, "zezima", "hunter22!", addr); got != gameRefused {
			t.Fatalf("address %q: %v", addr, got)
		}
	}
	if n := pendingNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("requests: %v", n)
	}
}

// An approved network that sees no game login for trust_ttl has to be
// approved again; one that is used keeps going.
func TestVerifyGameLogin_TrustLapses(t *testing.T) {
	clock := newFakeClock()
	p, s, game := gamePortal(t, ConfirmTwoFactor, withGateClock(clock.now))
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	enableTwoFactor(t, p, s, id)
	if err := s.TrustNetwork(t.Context(), id, homeNet, trustViaDashboard, clock.now()); err != nil {
		t.Fatal(err)
	}
	ttl := p.cfg.GameLogin.TrustTTL
	for range 3 {
		clock.advance(ttl - time.Hour)
		if got := tryGameLogin(t, game, "zezima", "hunter22!", homeAddr); got != gameOK {
			t.Fatalf("used within the ttl: %v", got)
		}
	}
	clock.advance(ttl)
	if got := tryGameLogin(t, game, "zezima", "hunter22!", homeAddr); got != gameRefused {
		t.Fatalf("not used for the ttl: %v", got)
	}
}

// Completing a website login, second factor included, approves the place it
// was done from: the game then takes the password there.
func TestGameLogin_WebsiteLoginWithSecondFactorApprovesThePlace(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmTwoFactor)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	f := enableTwoFactor(t, p, s, id)
	srv, c := portalClient(t, p)

	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameRefused {
		t.Fatalf("before any website login: %v", got)
	}
	// The password step alone approves nothing.
	passwordStep(t, c, srv.URL, "a@example.com")
	if n := trustedNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("the password step approved %v", n)
	}
	resp := postForm(t, c, srv.URL+"/login/2fa", url.Values{"code": {f.code()}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("second factor: %d", resp.StatusCode)
	}
	if n := trustedNetworks(t, s, id); len(n) != 1 || n[browserNet] != trustViaWebLogin {
		t.Fatalf("approved after the login: %v", n)
	}
	// The request that was waiting for that network is settled with it.
	if n := pendingNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("still waiting: %v", n)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameOK {
		t.Fatalf("after the website login: %v", got)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("from elsewhere: %v", got)
	}
}

// For an account without two-factor login nothing a password can do on the
// website approves a place: not logging in, not the dashboard's button.
func TestGameLogin_ThePasswordApprovesNothing(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmAll)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	srv, c := portalClient(t, p)
	resp := loginForm(t, c, srv.URL, "a@example.com", "hunter22!")
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || !hasCookie(c, srv.URL, sessionCookieName) {
		t.Fatalf("website login: %d", resp.StatusCode)
	}
	if n := trustedNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("a password-only website login approved %v", n)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameRefused {
		t.Fatalf("game login: %v", got)
	}
	p.mailWG.Wait()
	// The dashboard shows it, with no approve button.
	resp, _ = c.Get(srv.URL + "/dashboard")
	body := readBody(t, resp)
	if !strings.Contains(body, "waiting for your approval") || !strings.Contains(body, "127.0.0.1") || strings.Contains(body, `action="/game-logins/approve"`) {
		t.Fatalf("dashboard: %q", body)
	}
	resp = postForm(t, c, srv.URL+"/game-logins/approve", url.Values{"network": {browserNet}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("approve with a password-only session: %d, want 403", resp.StatusCode)
	}
	if n := trustedNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("approved: %v", n)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameRefused {
		t.Fatalf("game login after the attempt: %v", got)
	}
}

// Turning two-factor login on starts the holding of game logins for the
// account, and approves the place it was turned on from.
func TestGameLogin_TurningTwoFactorOnApprovesThePlace(t *testing.T) {
	p, s, game, srv, c, id, _ := gamePortalAuthed(t, ConfirmTwoFactor)
	clock := time.Unix(1_700_000_000, 0)
	p.now = func() time.Time { return clock }
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameOK {
		t.Fatalf("before two-factor login: %v", got)
	}
	postForm(t, c, srv.URL+"/settings/2fa/setup", url.Values{}).Body.Close()
	resp, _ := c.Get(srv.URL + "/settings/2fa")
	m := setupKeyRE.FindStringSubmatch(readBody(t, resp))
	if m == nil {
		t.Fatal("no setup key on the page")
	}
	key, _ := totpBase32.DecodeString(strings.ReplaceAll(m[1], " ", ""))
	resp = postForm(t, c, srv.URL+"/settings/2fa/enable", url.Values{"current": {"hunter22!"}, "code": {hotp(key, uint64(totpStep(clock)))}})
	resp.Body.Close()
	if on, _ := s.TwoFactorEnabled(t.Context(), id); !on {
		t.Fatal("two-factor login is not on")
	}
	if n := trustedNetworks(t, s, id); len(n) != 1 || n[browserNet] != trustViaTwoFactorSetup {
		t.Fatalf("approved: %v", n)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", sameAsWeb); got != gameOK {
		t.Fatalf("from where it was turned on: %v", got)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("from elsewhere, now: %v", got)
	}
}

func gameLoginButton(t *testing.T, c *http.Client, base, raw, action, network string) *http.Response {
	t.Helper()
	return postForm(t, c, base+"/game-logins/"+action, url.Values{"csrf": {csrfToken(raw)}, "network": {network}})
}

// An account with two-factor login approves, refuses and forgets on its
// dashboard.
func TestGameLogin_Dashboard(t *testing.T) {
	p, s, game, srv, c, id, raw := gamePortalAuthed(t, ConfirmTwoFactor)
	enableTwoFactor(t, p, s, id)

	resp, _ := c.Get(srv.URL + "/dashboard")
	if body := readBody(t, resp); !strings.Contains(body, "No place is approved for game logins yet") {
		t.Fatalf("dashboard with nothing approved: %q", body)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("first login: %v", got)
	}
	resp, _ = c.Get(srv.URL + "/dashboard")
	body := readBody(t, resp)
	if !strings.Contains(body, "waiting for your approval") || !strings.Contains(body, "203.0.113.9") ||
		!strings.Contains(body, `action="/game-logins/approve"`) || !strings.Contains(body, `value="`+awayNet+`"`) {
		t.Fatalf("dashboard with a login waiting: %q", body)
	}

	// Refusing drops it and approves nothing.
	resp = gameLoginButton(t, c, srv.URL, raw, "refuse", awayNet)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || len(pendingNetworks(t, s, id)) != 0 || len(trustedNetworks(t, s, id)) != 0 {
		t.Fatalf("refuse: %d, waiting %v, approved %v", resp.StatusCode, pendingNetworks(t, s, id), trustedNetworks(t, s, id))
	}
	if a := auditActions(t, s, "game_login.refuse"); len(a) != 1 {
		t.Fatalf("refuse audit: %+v", a)
	}
	// With nothing waiting, approving approves nothing: the button cannot
	// be used to let in a network no login ever came from.
	resp = gameLoginButton(t, c, srv.URL, raw, "approve", awayNet)
	resp.Body.Close()
	if n := trustedNetworks(t, s, id); resp.StatusCode != http.StatusFound || len(n) != 0 {
		t.Fatalf("approve with nothing waiting: %d, approved %v", resp.StatusCode, n)
	}

	// Approving lets the next login in.
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("second login: %v", got)
	}
	resp = gameLoginButton(t, c, srv.URL, raw, "approve", awayNet)
	resp.Body.Close()
	if n := trustedNetworks(t, s, id); resp.StatusCode != http.StatusFound || n[awayNet] != trustViaDashboard || len(pendingNetworks(t, s, id)) != 0 {
		t.Fatalf("approve: %d, approved %v, waiting %v", resp.StatusCode, n, pendingNetworks(t, s, id))
	}
	if a := auditActions(t, s, "game_login.approve"); len(a) != 1 || !strings.Contains(a[0].Details, "network="+awayNet) || !strings.Contains(a[0].Details, "via=dashboard") {
		t.Fatalf("approve audit: %+v", a)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameOK {
		t.Fatalf("after approving: %v", got)
	}
	resp, _ = c.Get(srv.URL + "/dashboard")
	if body := readBody(t, resp); !strings.Contains(body, awayNet) || !strings.Contains(body, `action="/game-logins/forget"`) || strings.Contains(body, "waiting for your approval") {
		t.Fatalf("dashboard with a network approved: %q", body)
	}

	// Forgetting asks again.
	resp = gameLoginButton(t, c, srv.URL, raw, "forget", awayNet)
	resp.Body.Close()
	if a := auditActions(t, s, "game_login.forget"); resp.StatusCode != http.StatusFound || len(a) != 1 {
		t.Fatalf("forget: %d, audit %+v", resp.StatusCode, a)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("after forgetting: %v", got)
	}
}

// One account's buttons do nothing to another's logins.
func TestGameLogin_ApprovalIsPerAccount(t *testing.T) {
	p, s, game, srv, c, id, raw := gamePortalAuthed(t, ConfirmTwoFactor)
	enableTwoFactor(t, p, s, id)
	victim := seedVerifiedAccountWithCharacter(t, s, "b@example.com", "durial")
	enableTwoFactor(t, p, s, victim)
	if got := tryGameLogin(t, game, "durial", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("victim's login: %v", got)
	}
	for _, action := range []string{"approve", "refuse"} {
		gameLoginButton(t, c, srv.URL, raw, action, awayNet).Body.Close()
	}
	if n := trustedNetworks(t, s, victim); len(n) != 0 {
		t.Fatalf("the victim's network was approved by somebody else: %v", n)
	}
	if n := pendingNetworks(t, s, victim); len(n) != 1 {
		t.Fatalf("the victim's request was dropped by somebody else: %v", n)
	}
	if n := trustedNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("approving another's request approved one's own: %v", n)
	}
	if got := tryGameLogin(t, game, "durial", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("victim's login afterwards: %v", got)
	}
}

// An account without two-factor login approves by the link in its mail.
func TestGameLogin_MailedLink(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmAll)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	mailer := p.mailer.(*recordingMailer)
	srv, anon := portalClient(t, p)

	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameRefused {
		t.Fatalf("first login: %v", got)
	}
	p.mailWG.Wait()
	m := mailer.last(t)
	if mailer.count() != 1 || m.To != "a@example.com" || !strings.Contains(m.Body, "zezima") || !strings.Contains(m.Body, "203.0.113.9") {
		t.Fatalf("mail: %+v", mailer.all())
	}
	link := extractLink(t, m.Body, "http://portal.test/approve-login?token=")
	token := strings.SplitN(link, "token=", 2)[1]

	// Opening the link shows what it is for and approves nothing.
	resp, _ := anon.Get(strings.Replace(link, "http://portal.test", srv.URL, 1))
	body := readBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "zezima") || !strings.Contains(body, "203.0.113.9") ||
		!strings.Contains(body, `action="/approve-login"`) || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("link page: %d %q", resp.StatusCode, body)
	}
	if n := trustedNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("opening the link approved %v", n)
	}
	// A wrong token approves nothing.
	resp = postForm(t, anon, srv.URL+"/approve-login", url.Values{"token": {"not-the-token"}})
	if body := readBody(t, resp); !strings.Contains(body, approveLoginInvalidMsg) || len(trustedNetworks(t, s, id)) != 0 {
		t.Fatalf("wrong token: %q", body)
	}
	// The button approves the network the login came from, whoever and
	// wherever presses it: the link is the proof.
	resp = postForm(t, anon, srv.URL+"/approve-login", url.Values{"token": {token}})
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "Approved") {
		t.Fatalf("approve: %d %q", resp.StatusCode, body)
	}
	if n := trustedNetworks(t, s, id); len(n) != 1 || n[awayNet] != trustViaEmail {
		t.Fatalf("approved: %v", n)
	}
	if a := auditActions(t, s, "game_login.approve"); len(a) != 1 || !strings.Contains(a[0].Details, "via=email") || a[0].Actor.Valid {
		t.Fatalf("audit: %+v", a)
	}
	if got := tryGameLogin(t, game, "zezima", "hunter22!", awayAddr); got != gameOK {
		t.Fatalf("after approving: %v", got)
	}
	// Once.
	resp = postForm(t, anon, srv.URL+"/approve-login", url.Values{"token": {token}})
	if body := readBody(t, resp); !strings.Contains(body, approveLoginInvalidMsg) {
		t.Fatalf("the link worked twice: %q", body)
	}
}

// A link mailed before the account turned two-factor login on no longer
// approves: from then on the mailbox is not enough.
func TestGameLogin_MailedLinkIsNoGoodWithTwoFactor(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmAll)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	_, anon := portalClient(t, p)
	srv, _ := portalClient(t, p)
	tryGameLogin(t, game, "zezima", "hunter22!", awayAddr)
	p.mailWG.Wait()
	link := extractLink(t, p.mailer.(*recordingMailer).last(t).Body, "http://portal.test/approve-login?token=")
	token := strings.SplitN(link, "token=", 2)[1]
	enableTwoFactor(t, p, s, id)

	resp, _ := anon.Get(strings.Replace(link, "http://portal.test", srv.URL, 1))
	if body := readBody(t, resp); !strings.Contains(body, approveLoginInvalidMsg) {
		t.Fatalf("link page: %q", body)
	}
	resp = postForm(t, anon, srv.URL+"/approve-login", url.Values{"token": {token}})
	if body := readBody(t, resp); !strings.Contains(body, approveLoginInvalidMsg) {
		t.Fatalf("approve: %q", body)
	}
	if n := trustedNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("approved: %v", n)
	}
}

// Without the link an account that approves by mail cannot approve at all,
// so a login whose mail was held back by the limit is mailed on a later try.
// An account that approves on the website is told once and no more.
func TestGameLogin_LinkIsMailedOnALaterTry(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmAll)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	mailer := p.mailer.(*recordingMailer)
	key := fmt.Sprintf("loginapproval:%d", id)
	for range mailLimit {
		p.rl.Allow(key, mailLimit, mailWindow)
	}
	tryGameLogin(t, game, "zezima", "hunter22!", awayAddr)
	p.mailWG.Wait()
	if mailer.count() != 0 {
		t.Fatalf("a mail got past the limit: %+v", mailer.all())
	}
	if mailed, _ := s.LoginApprovalMailed(t.Context(), id, awayNet); mailed {
		t.Fatal("marked as mailed though nothing went out")
	}
	p.rl = ratelimit.New()
	tryGameLogin(t, game, "zezima", "hunter22!", awayAddr)
	p.mailWG.Wait()
	if mailer.count() != 1 || !strings.Contains(mailer.last(t).Body, "approve-login?token=") {
		t.Fatalf("no link on the later try: %+v", mailer.all())
	}
	// Mailed now: further tries send nothing more.
	tryGameLogin(t, game, "zezima", "hunter22!", awayAddr)
	p.mailWG.Wait()
	if mailer.count() != 1 {
		t.Fatalf("%d mails for one request", mailer.count())
	}
	if a := auditActions(t, s, "game_login.unconfirmed"); len(a) != 1 {
		t.Fatalf("%d audit rows for one request", len(a))
	}
}

// The mail a login sends takes the password to send: the forgot-password
// form, which anybody can post, cannot use its budget up.
func TestGameLogin_MailHasItsOwnLimit(t *testing.T) {
	p, s, game := gamePortal(t, ConfirmAll)
	seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	mailer := p.mailer.(*recordingMailer)
	for range mailLimit {
		p.rl.Allow("mail:a@example.com", mailLimit, mailWindow)
	}
	tryGameLogin(t, game, "zezima", "hunter22!", awayAddr)
	p.mailWG.Wait()
	if mailer.count() != 1 {
		t.Fatalf("%d mails, want the link", mailer.count())
	}
}

// Verifying the account's address is the same proof as the mailed link, so
// it approves the place it is done from — for an account that approves by
// mail, and only where logins are held at all.
func TestGameLogin_VerifyingTheAddressApprovesThePlace(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		twoFactor bool
		want      int
	}{
		{ConfirmAll, false, 1},
		// A verification link can reach an account that already has
		// two-factor login (an admin can send one again). For such an
		// account the mailbox approves nothing.
		{ConfirmAll, true, 0},
		{ConfirmTwoFactor, false, 0},
		{ConfirmTwoFactor, true, 0},
		{ConfirmOff, false, 0},
	} {
		t.Run(fmt.Sprintf("%s/two-factor=%v", tc.mode, tc.twoFactor), func(t *testing.T) {
			p, s, _ := gamePortal(t, tc.mode)
			srv, anon := portalClient(t, p)
			phc, _ := HashPassword("hunter22!", testArgon2())
			id, err := s.CreateAccount(t.Context(), "new@example.com", phc)
			if err != nil {
				t.Fatal(err)
			}
			if tc.twoFactor {
				enableTwoFactor(t, p, s, id)
			}
			raw, _ := NewRawToken()
			if err := s.CreateToken(t.Context(), id, TokenPurposeVerifyEmail, HashToken(raw), time.Hour); err != nil {
				t.Fatal(err)
			}
			resp := postForm(t, anon, srv.URL+"/verify-email", url.Values{"token": {raw}})
			if body := readBody(t, resp); !strings.Contains(body, "Your email is verified") {
				t.Fatalf("verify: %q", body)
			}
			n := trustedNetworks(t, s, id)
			if len(n) != tc.want || (tc.want == 1 && n[browserNet] != trustViaEmailVerification) {
				t.Fatalf("approved: %v", n)
			}
		})
	}
}

// A login that waits was made with the password of the time. A new
// password drops it.
func TestGameLogin_ANewPasswordDropsWaitingLogins(t *testing.T) {
	p, s, game, srv, c, id, raw := gamePortalAuthed(t, ConfirmAll)
	tryGameLogin(t, game, "zezima", "hunter22!", awayAddr)
	p.mailWG.Wait()
	if n := pendingNetworks(t, s, id); len(n) != 1 {
		t.Fatalf("waiting: %v", n)
	}
	resp := postForm(t, c, srv.URL+"/settings/password", url.Values{
		"csrf": {csrfToken(raw)}, "current": {"hunter22!"}, "password": {"newpass33!"}, "password2": {"newpass33!"},
	})
	resp.Body.Close()
	if n := pendingNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("still waiting after the password change: %v", n)
	}

	tryGameLogin(t, game, "zezima", "newpass33!", awayAddr)
	p.mailWG.Wait()
	if n := pendingNetworks(t, s, id); len(n) != 1 {
		t.Fatalf("waiting: %v", n)
	}
	mailer := p.mailer.(*recordingMailer)
	_, anon := portalClient(t, p)
	postForm(t, anon, srv.URL+"/forgot-password", url.Values{"email": {"a@example.com"}}).Body.Close()
	p.mailWG.Wait()
	reset := strings.SplitN(extractLink(t, mailer.last(t).Body, "http://portal.test/reset-password?token="), "token=", 2)[1]
	postForm(t, anon, srv.URL+"/reset-password", url.Values{"token": {reset}, "password": {"another44!"}, "password2": {"another44!"}}).Body.Close()
	if n := pendingNetworks(t, s, id); len(n) != 0 {
		t.Fatalf("still waiting after the password reset: %v", n)
	}
}
