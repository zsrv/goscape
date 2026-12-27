package account

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/zsrv/goscape/pkg/accountpb"
)

// testThrottle is the shipped schedule: waits from the 5th wrong password,
// 30s doubling to 15m.
func testThrottle() LoginThrottleConfig {
	return LoginThrottleConfig{Threshold: 5, BaseDelay: 30 * time.Second, MaxDelay: 15 * time.Minute, ResetAfter: 24 * time.Hour}
}

// fakeClock is a clock tests move by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// startGuardedServer is startBufconnServer with the handler's options in
// the caller's hands (the clock, the notice).
func startGuardedServer(t *testing.T, cfg Config, store *Store, opts ...grpcOption) accountpb.AccountServiceClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := newGRPCServer(cfg, store, testLogger(t), opts...)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return accountpb.NewAccountServiceClient(conn)
}

func withGuardClock(now func() time.Time) grpcOption {
	return func(h *grpcHandler) { h.guard.now = now }
}

func TestLoginThrottle_DelaySchedule(t *testing.T) {
	c := testThrottle()
	for _, tc := range []struct {
		failures int
		want     time.Duration
	}{
		{0, 0}, {1, 0}, {4, 0},
		{5, 30 * time.Second}, {6, time.Minute}, {7, 2 * time.Minute}, {8, 4 * time.Minute}, {9, 8 * time.Minute},
		{10, 15 * time.Minute}, {11, 15 * time.Minute}, {500, 15 * time.Minute}, {1 << 30, 15 * time.Minute},
	} {
		if got := c.delay(tc.failures); got != tc.want {
			t.Errorf("delay(%d) = %v, want %v", tc.failures, got, tc.want)
		}
	}
	off := LoginThrottleConfig{}
	if off.enabled() || off.delay(100) != 0 {
		t.Error("threshold 0 must turn the limit off")
	}
}

func TestLoginThrottle_Validate(t *testing.T) {
	ok := testThrottle()
	if err := ok.validate(); err != nil {
		t.Fatalf("shipped schedule: %v", err)
	}
	if err := (LoginThrottleConfig{}).validate(); err != nil {
		t.Errorf("off must validate whatever the delays are: %v", err)
	}
	for name, mutate := range map[string]func(*LoginThrottleConfig){
		"negative threshold":      func(c *LoginThrottleConfig) { c.Threshold = -1 },
		"no base delay":           func(c *LoginThrottleConfig) { c.BaseDelay = 0 },
		"base above max":          func(c *LoginThrottleConfig) { c.BaseDelay = time.Hour },
		"reset shorter than max":  func(c *LoginThrottleConfig) { c.ResetAfter = time.Minute },
		"no max delay":            func(c *LoginThrottleConfig) { c.MaxDelay = 0 },
		"no reset after":          func(c *LoginThrottleConfig) { c.ResetAfter = 0 },
		"negative reset":          func(c *LoginThrottleConfig) { c.ResetAfter = -time.Hour },
		"negative base":           func(c *LoginThrottleConfig) { c.BaseDelay = -time.Second },
		"negative max":            func(c *LoginThrottleConfig) { c.MaxDelay = -time.Second },
		"reset just under max":    func(c *LoginThrottleConfig) { c.ResetAfter = c.MaxDelay - 1 },
		"base just above max":     func(c *LoginThrottleConfig) { c.BaseDelay = c.MaxDelay + 1 },
		"threshold way negative":  func(c *LoginThrottleConfig) { c.Threshold = -100 },
		"zero everything but one": func(c *LoginThrottleConfig) { *c = LoginThrottleConfig{Threshold: 1} },
	} {
		c := testThrottle()
		mutate(&c)
		if err := c.validate(); err == nil {
			t.Errorf("%s: validated", name)
		}
	}
	if err := (NetworkConfig{IPv4Prefix: 24, IPv6Prefix: 64}).validate(); err != nil {
		t.Errorf("shipped prefixes: %v", err)
	}
	for _, bad := range []NetworkConfig{{0, 64}, {33, 64}, {24, 0}, {24, 129}, {7, 64}, {24, 15}} {
		if err := bad.validate(); err == nil {
			t.Errorf("%+v validated", bad)
		}
	}
}

func TestConfig_LoginThrottleDefaults(t *testing.T) {
	c := defaultConfig(t)
	if c.LoginThrottle != testThrottle() {
		t.Errorf("login_throttle defaults = %+v, want %+v", c.LoginThrottle, testThrottle())
	}
	if c.Network != (NetworkConfig{IPv4Prefix: 24, IPv6Prefix: 64}) {
		t.Errorf("network defaults = %+v", c.Network)
	}
	c.Enable = true
	c.PublicURL = "http://127.0.0.1:8081"
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	c.LoginThrottle.BaseDelay = 0
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "login_throttle") {
		t.Errorf("a broken schedule must fail Validate, got %v", err)
	}
	c = defaultConfig(t)
	c.Enable, c.PublicURL = true, "http://127.0.0.1:8081"
	c.Network.IPv4Prefix = 99
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "ipv4_prefix") {
		t.Errorf("a broken prefix must fail Validate, got %v", err)
	}
}

func TestNetworkOf(t *testing.T) {
	n := NetworkConfig{IPv4Prefix: 24, IPv6Prefix: 64}
	for in, want := range map[string]string{
		"203.0.113.9":               "203.0.113.0/24",
		"203.0.113.200:4312":        "203.0.113.0/24",
		" 203.0.113.9 ":             "203.0.113.0/24",
		"::ffff:203.0.113.9":        "203.0.113.0/24", // an IPv4 address in IPv6 clothes
		"[::ffff:203.0.113.9]:43":   "203.0.113.0/24",
		"2001:db8:1:2:aaaa::1":      "2001:db8:1:2::/64",
		"[2001:db8:1:2:bbbb::9]:80": "2001:db8:1:2::/64",
		"":                          "",
		"portal":                    "",
		"not an address:1":          "",
	} {
		if got := n.networkOf(in); got != want {
			t.Errorf("networkOf(%q) = %q, want %q", in, got, want)
		}
	}
	exact := NetworkConfig{IPv4Prefix: 32, IPv6Prefix: 128}
	if got := exact.networkOf("203.0.113.9:1"); got != "203.0.113.9/32" {
		t.Errorf("a /32 network = %q", got)
	}
	// Two addresses of one network are one key; a neighbour is another.
	if n.networkOf("203.0.113.1") != n.networkOf("203.0.113.254") || n.networkOf("203.0.113.1") == n.networkOf("203.0.114.1") {
		t.Error("the /24 boundary is in the wrong place")
	}
}

// The counter, statement by statement: attempts below the threshold are
// let through and counted; the one that reaches it is let through and sets
// the wait; in the wait nothing is counted; after it the run goes on.
func TestStore_ReserveLoginAttempt(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	ctx := t.Context()
	cfg := testThrottle()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	for want := 1; want <= 5; want++ {
		n, ok, err := s.ReserveLoginAttempt(ctx, id, "", cfg, now)
		if err != nil || !ok || n != want {
			t.Fatalf("attempt %d: n=%d ok=%v err=%v", want, n, ok, err)
		}
		_, until, _ := s.LoginThrottleState(ctx, id, "")
		if want < 5 && !until.IsZero() {
			t.Fatalf("attempt %d set a wait (%v) below the threshold", want, until)
		}
		if want == 5 && !until.Equal(now.Add(30*time.Second)) {
			t.Fatalf("the threshold attempt set the wait to %v, want now+30s", until)
		}
	}
	// In the wait: refused, and not counted.
	for range 3 {
		if n, ok, err := s.ReserveLoginAttempt(ctx, id, "", cfg, now.Add(10*time.Second)); err != nil || ok || n != 0 {
			t.Fatalf("an attempt in the wait: n=%d ok=%v err=%v", n, ok, err)
		}
	}
	if n, _, _ := s.LoginThrottleState(ctx, id, ""); n != 5 {
		t.Fatalf("refused attempts were counted: failures=%d", n)
	}
	// Extending only ever lengthens.
	if err := s.ExtendLoginLock(ctx, id, "", now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.ExtendLoginLock(ctx, id, "", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, until, _ := s.LoginThrottleState(ctx, id, ""); !until.Equal(now.Add(2 * time.Minute)) {
		t.Fatalf("wait = %v, want now+2m (an earlier time must not shorten it)", until)
	}
	if _, ok, _ := s.ReserveLoginAttempt(ctx, id, "", cfg, now.Add(119*time.Second)); ok {
		t.Fatal("let through one second before the wait ends")
	}
	// The wait is over: the run goes on at 6, and sets the next wait at once.
	n, ok, err := s.ReserveLoginAttempt(ctx, id, "", cfg, now.Add(2*time.Minute))
	if err != nil || !ok || n != 6 {
		t.Fatalf("after the wait: n=%d ok=%v err=%v", n, ok, err)
	}
	if _, ok, _ := s.ReserveLoginAttempt(ctx, id, "", cfg, now.Add(2*time.Minute+time.Second)); ok {
		t.Fatal("the attempt after the wait did not set a new one")
	}

	// Another scope of the same account, and another account, are untouched.
	if n, ok, _ := s.ReserveLoginAttempt(ctx, id, "203.0.113.0/24", cfg, now); !ok || n != 1 {
		t.Fatalf("a known network shares the counter: n=%d ok=%v", n, ok)
	}
	other := seedVerifiedAccountWithCharacter(t, s, "b@example.com", "durial")
	if n, ok, _ := s.ReserveLoginAttempt(ctx, other, "", cfg, now); !ok || n != 1 {
		t.Fatalf("another account shares the counter: n=%d ok=%v", n, ok)
	}

	// Clearing one scope leaves the other; clearing all leaves none.
	if err := s.ClearLoginThrottle(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := s.LoginThrottleState(ctx, id, ""); n != 0 {
		t.Fatalf("cleared scope still counts %d", n)
	}
	if n, _, _ := s.LoginThrottleState(ctx, id, "203.0.113.0/24"); n != 1 {
		t.Fatalf("clearing one scope touched another: %d", n)
	}
	if err := s.ClearAllLoginThrottles(ctx, id); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := s.LoginThrottleState(ctx, id, "203.0.113.0/24"); n != 0 {
		t.Fatalf("ClearAllLoginThrottles left %d", n)
	}
	if n, _, _ := s.LoginThrottleState(ctx, other, ""); n != 1 {
		t.Fatalf("ClearAllLoginThrottles touched another account: %d", n)
	}
}

// A run nobody adds to for ResetAfter is over; one that is still in its
// wait is not, however old.
func TestStore_ReserveLoginAttempt_ForgetsAQuietRun(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	ctx := t.Context()
	cfg := testThrottle()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for range 3 {
		if _, ok, err := s.ReserveLoginAttempt(ctx, id, "", cfg, now); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	if n, ok, _ := s.ReserveLoginAttempt(ctx, id, "", cfg, now.Add(23*time.Hour)); !ok || n != 4 {
		t.Fatalf("23h later the run should go on: n=%d ok=%v", n, ok)
	}
	if n, ok, _ := s.ReserveLoginAttempt(ctx, id, "", cfg, now.Add(23*time.Hour+24*time.Hour)); !ok || n != 1 {
		t.Fatalf("24h after the last attempt the run should start again: n=%d ok=%v", n, ok)
	}
}

// Requests sent side by side must not all get in ahead of the wait: with
// the run one short of the threshold, exactly one of many is let through.
func TestStore_ReserveLoginAttempt_OneOfABurstGetsThrough(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	ctx := t.Context()
	cfg := testThrottle()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for range cfg.Threshold - 1 {
		if _, ok, err := s.ReserveLoginAttempt(ctx, id, "", cfg, now); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	var through, failed atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			_, ok, err := s.ReserveLoginAttempt(ctx, id, "", cfg, now)
			if err != nil {
				failed.Add(1)
				return
			}
			if ok {
				through.Add(1)
			}
		})
	}
	wg.Wait()
	if failed.Load() != 0 {
		t.Fatalf("%d of the burst failed outright", failed.Load())
	}
	if through.Load() != 1 {
		t.Fatalf("%d of a burst of 40 were let through, want exactly 1", through.Load())
	}
	if n, _, _ := s.LoginThrottleState(ctx, id, ""); n != cfg.Threshold {
		t.Fatalf("failures = %d after the burst, want %d", n, cfg.Threshold)
	}
}

func TestStore_KnownNetworks(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	other := seedVerifiedAccountWithCharacter(t, s, "b@example.com", "durial")
	ctx := t.Context()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	if known, err := s.KnownNetwork(ctx, id, "203.0.113.0/24"); err != nil || known {
		t.Fatalf("before any login: known=%v err=%v", known, err)
	}
	if _, err := s.TouchKnownNetwork(ctx, id, "203.0.113.0/24", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchKnownNetwork(ctx, id, "203.0.113.0/24", now.Add(time.Hour)); err != nil {
		t.Fatalf("a second login from the same network: %v", err)
	}
	if known, _ := s.KnownNetwork(ctx, id, "203.0.113.0/24"); !known {
		t.Fatal("the network is not known after a login")
	}
	if known, _ := s.KnownNetwork(ctx, other, "203.0.113.0/24"); known {
		t.Fatal("one account's network is known for another")
	}
	// The list is bounded: the networks logged in from longest ago go.
	for i := range maxKnownNetworks + 5 {
		network := (&NetworkConfig{IPv4Prefix: 24, IPv6Prefix: 64}).networkOf("198.51." + strconv.Itoa(i) + ".1")
		if _, err := s.TouchKnownNetwork(ctx, id, network, now.Add(time.Duration(2+i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT COUNT(*) FROM portal_known_network WHERE account_id = ?`), id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != maxKnownNetworks {
		t.Fatalf("%d networks kept, want %d", n, maxKnownNetworks)
	}
	if known, _ := s.KnownNetwork(ctx, id, "203.0.113.0/24"); known {
		t.Fatal("the oldest network was kept")
	}
	if known, _ := s.KnownNetwork(ctx, id, "198.51.36.0/24"); !known {
		t.Fatal("the newest network was dropped")
	}
}

func verify(t *testing.T, c accountpb.AccountServiceClient, name, password, addr string) accountpb.VerifyResult {
	t.Helper()
	resp, err := c.VerifyGameLogin(t.Context(), &accountpb.VerifyGameLoginRequest{
		CharacterName: name, Password: password, RemoteAddress: addr,
	})
	if err != nil {
		t.Fatalf("VerifyGameLogin: %v", err)
	}
	return resp.Result
}

const (
	vOK        = accountpb.VerifyResult_VERIFY_RESULT_OK
	vInvalid   = accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS
	vThrottled = accountpb.VerifyResult_VERIFY_RESULT_THROTTLED
)

// The game login: after the threshold of wrong passwords even the right one
// is refused, unlooked at, until the wait is over; then it is accepted and
// the run is forgotten.
func TestVerifyGameLogin_GuessingIsHeldBack(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	cfg := defaultConfig(t)
	cfg.Argon2 = testArgon2()
	clock := newFakeClock()
	var notices []string
	c := startGuardedServer(t, cfg, s, withGuardClock(clock.now),
		withLockNotice(func(accountID int64, via string) {
			if accountID != id {
				t.Errorf("notice for account %d, want %d", accountID, id)
			}
			notices = append(notices, via)
		}))

	for i := range 5 {
		if got := verify(t, c, "zezima", "wrong-password", "198.51.100.7:1"); got != vInvalid {
			t.Fatalf("wrong password %d: %v", i+1, got)
		}
	}
	// The right password, and from another address: both are refused.
	if got := verify(t, c, "zezima", "hunter22!", "198.51.100.7:1"); got != vThrottled {
		t.Fatalf("the right password in the wait: %v, want THROTTLED", got)
	}
	if got := verify(t, c, "zezima", "hunter22!", "192.0.2.50:9"); got != vThrottled {
		t.Fatalf("the right password from another address in the wait: %v, want THROTTLED", got)
	}
	clock.advance(29 * time.Second)
	if got := verify(t, c, "zezima", "hunter22!", "198.51.100.7:1"); got != vThrottled {
		t.Fatalf("29s into a 30s wait: %v, want THROTTLED", got)
	}
	// A character that does not exist is answered as before.
	if got := verify(t, c, "nobody", "x", "198.51.100.7:1"); got != vInvalid {
		t.Fatalf("unknown character: %v", got)
	}
	clock.advance(2 * time.Second)
	if got := verify(t, c, "zezima", "hunter22!", "198.51.100.7:1"); got != vOK {
		t.Fatalf("the right password after the wait: %v, want OK", got)
	}
	if n, until, _ := s.LoginThrottleState(t.Context(), id, ""); n != 0 || !until.IsZero() {
		t.Fatalf("the run was not forgotten after the right password: failures=%d until=%v", n, until)
	}

	// One audit row and one notice for the run, however long it got.
	entries, err := s.RecentAudit(t.Context(), 50)
	if err != nil {
		t.Fatal(err)
	}
	var rows int
	for _, e := range entries {
		if e.Action == "login.throttled" {
			rows++
			if e.Target != accountTarget(id) || !strings.Contains(e.Details, "via=game") || !strings.Contains(e.Details, "5 wrong passwords") {
				t.Errorf("audit row: %+v", e)
			}
		}
	}
	if rows != 1 || len(notices) != 1 || notices[0] != viaGame {
		t.Fatalf("audit rows = %d, notices = %v; want one of each, via the game", rows, notices)
	}
}

// Waits grow: each wrong password after the threshold doubles the wait.
func TestVerifyGameLogin_WaitsGrow(t *testing.T) {
	s := openTestStore(t)
	seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	cfg := defaultConfig(t)
	cfg.Argon2 = testArgon2()
	clock := newFakeClock()
	var notices atomic.Int32
	c := startGuardedServer(t, cfg, s, withGuardClock(clock.now),
		withLockNotice(func(int64, string) { notices.Add(1) }))

	for range 5 {
		verify(t, c, "zezima", "wrong-password", "198.51.100.7:1")
	}
	for _, wait := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		clock.advance(wait - time.Second)
		if got := verify(t, c, "zezima", "wrong-password", "198.51.100.7:1"); got != vThrottled {
			t.Fatalf("one second before a %v wait ends: %v, want THROTTLED", wait, got)
		}
		clock.advance(time.Second)
		if got := verify(t, c, "zezima", "wrong-password", "198.51.100.7:1"); got != vInvalid {
			t.Fatalf("after a %v wait: %v, want the password to be checked", wait, got)
		}
	}
	// Twelve wrong passwords, one run: the owner is told once, and the
	// audit log has one row, not one per wrong password.
	if n := notices.Load(); n != 1 {
		t.Errorf("%d notices for one run, want 1", n)
	}
	entries, err := s.RecentAudit(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, e := range entries {
		if e.Action == "login.throttled" {
			rows++
		}
	}
	if rows != 1 {
		t.Errorf("%d audit rows for one run, want 1", rows)
	}
}

// Guessing from elsewhere must not keep the owner out where they usually
// log in: a network the account has logged in from has a counter of its own.
func TestVerifyGameLogin_OwnersNetworkIsCountedApart(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	cfg := defaultConfig(t)
	cfg.Argon2 = testArgon2()
	clock := newFakeClock()
	c := startGuardedServer(t, cfg, s, withGuardClock(clock.now))

	// The owner logs in at home once.
	if got := verify(t, c, "zezima", "hunter22!", "203.0.113.9:1000"); got != vOK {
		t.Fatalf("owner's first login: %v", got)
	}
	if known, _ := s.KnownNetwork(t.Context(), id, "203.0.113.0/24"); !known {
		t.Fatal("a game login did not make the network known")
	}
	// Somebody guesses from two other places until the account is in a wait.
	for i := range 5 {
		addr := "198.51.100.7:1"
		if i%2 == 1 {
			addr = "192.0.2.50:1"
		}
		if got := verify(t, c, "zezima", "guess", addr); got != vInvalid {
			t.Fatalf("guess %d: %v", i+1, got)
		}
	}
	if got := verify(t, c, "zezima", "hunter22!", "192.0.2.99:1"); got != vThrottled {
		t.Fatalf("the right password from a new place in the wait: %v, want THROTTLED", got)
	}
	// The owner, at another address of the home network, is not affected.
	if got := verify(t, c, "zezima", "hunter22!", "203.0.113.77:2000"); got != vOK {
		t.Fatalf("the owner at home during the wait: %v, want OK", got)
	}
	// The owner's login did not lift the wait for everyone else.
	if got := verify(t, c, "zezima", "hunter22!", "192.0.2.99:1"); got != vThrottled {
		t.Fatalf("the owner's login lifted the wait for other networks: %v", got)
	}
	// Wrong passwords from the home network are limited too, on their own
	// counter: being a known network is not a way around the limit.
	for i := range 5 {
		if got := verify(t, c, "zezima", "guess", "203.0.113.200:1"); got != vInvalid {
			t.Fatalf("guess %d from the home network: %v", i+1, got)
		}
	}
	if got := verify(t, c, "zezima", "hunter22!", "203.0.113.9:1000"); got != vThrottled {
		t.Fatalf("the home network after five wrong passwords from it: %v, want THROTTLED", got)
	}
}

// A password that is right for an account that may not log in (disabled,
// unverified) still ends the run of wrong ones, and does not make the
// network known: nobody logged in.
func TestVerifyGameLogin_RightPasswordOnADisabledAccount(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	cfg := defaultConfig(t)
	cfg.Argon2 = testArgon2()
	c := startGuardedServer(t, cfg, s)
	for range 3 {
		verify(t, c, "zezima", "guess", "198.51.100.7:1")
	}
	if err := s.SetAccountStatus(t.Context(), id, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if got := verify(t, c, "zezima", "hunter22!", "198.51.100.7:1"); got != accountpb.VerifyResult_VERIFY_RESULT_ACCOUNT_DISABLED {
		t.Fatalf("disabled account: %v", got)
	}
	if n, _, _ := s.LoginThrottleState(t.Context(), id, ""); n != 0 {
		t.Fatalf("the run was kept after the right password: %d", n)
	}
	if known, _ := s.KnownNetwork(t.Context(), id, "198.51.100.0/24"); known {
		t.Fatal("a refused login made the network known")
	}
}

// threshold: 0 is the limit off: nothing is counted and nothing waits.
func TestVerifyGameLogin_LimitOff(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	cfg := defaultConfig(t)
	cfg.Argon2 = testArgon2()
	cfg.LoginThrottle.Threshold = 0
	c := startGuardedServer(t, cfg, s)
	for i := range 12 {
		if got := verify(t, c, "zezima", "guess", "198.51.100.7:1"); got != vInvalid {
			t.Fatalf("guess %d with the limit off: %v", i+1, got)
		}
	}
	if got := verify(t, c, "zezima", "hunter22!", "198.51.100.7:1"); got != vOK {
		t.Fatalf("the right password with the limit off: %v", got)
	}
	if n, _, _ := s.LoginThrottleState(t.Context(), id, ""); n != 0 {
		t.Fatalf("the limit is off and counted %d", n)
	}
}

func loginForm(t *testing.T, client *http.Client, base, email, password string) *http.Response {
	t.Helper()
	return postForm(t, client, base+"/login", url.Values{"email": {email}, "password": {password}})
}

// The website's login shares the counter with the game: wrong passwords in
// either add up, and the form answers 429 without looking at the password.
// An address with no account gets the same answer at the same point.
func TestPortalLogin_GuessingIsHeldBack(t *testing.T) {
	p, s := newTestPortal(t)
	clock := newFakeClock()
	p.guard.now = clock.now
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")

	// Three wrong passwords in the game, counted by the same guard.
	for range 3 {
		att, err := p.guard.begin(t.Context(), id, "127.0.0.1:5", viaGame)
		if err != nil {
			t.Fatal(err)
		}
		att.failed(t.Context())
	}
	// Two more on the website reach the threshold.
	for i := range 2 {
		resp := loginForm(t, client, srv.URL, "a@example.com", "wrong-password")
		if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "unknown email or wrong password") {
			t.Fatalf("wrong password %d: %d %q", i+1, resp.StatusCode, body)
		}
	}
	resp := loginForm(t, client, srv.URL, "a@example.com", "hunter22!")
	if body := readBody(t, resp); resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "too many login attempts") {
		t.Fatalf("the right password in the wait: %d %q, want 429", resp.StatusCode, body)
	}

	// The owner is told once, by mail, and where the last one came from.
	p.mailWG.Wait()
	mail := mailer.last(t)
	if mail.To != "a@example.com" || !strings.Contains(mail.Subject, "Wrong passwords") ||
		!strings.Contains(mail.Body, "5 times in a row") || !strings.Contains(mail.Body, "on the website") ||
		!strings.Contains(mail.Body, "http://portal.test/forgot-password") {
		t.Fatalf("notice: %+v", mail)
	}
	sentBefore := mailer.count()

	// An address that has no account: four are answered like a wrong
	// password, the fifth too, the sixth is refused — the same as above.
	for i := range 5 {
		resp := loginForm(t, client, srv.URL, "nobody@example.com", "x")
		if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "unknown email or wrong password") {
			t.Fatalf("unknown address, attempt %d: %d %q", i+1, resp.StatusCode, body)
		}
	}
	resp = loginForm(t, client, srv.URL, "nobody@example.com", "x")
	if body := readBody(t, resp); resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "too many login attempts") {
		t.Fatalf("unknown address, attempt 6: %d %q, want 429", resp.StatusCode, body)
	}

	// After the wait the right password logs in, and the run is forgotten.
	clock.advance(31 * time.Second)
	resp = loginForm(t, client, srv.URL, "a@example.com", "hunter22!")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/dashboard" {
		t.Fatalf("login after the wait: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp.Body.Close()
	if n, _, _ := s.LoginThrottleState(t.Context(), id, ""); n != 0 {
		t.Fatalf("the run was kept after a login: %d", n)
	}
	if known, _ := s.KnownNetwork(t.Context(), id, "127.0.0.0/24"); !known {
		t.Fatal("a completed website login did not make the network known")
	}
	p.mailWG.Wait()
	if mailer.count() != sentBefore {
		t.Fatalf("%d more mails after the notice", mailer.count()-sentBefore)
	}
}

// A password reset is the owner's way out of a wait somebody else's
// guessing caused: the new password works at once, from where the link was
// opened.
func TestPasswordReset_EndsTheWait(t *testing.T) {
	p, s := newTestPortal(t)
	clock := newFakeClock()
	p.guard.now = clock.now
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")

	for range 5 {
		att, err := p.guard.begin(t.Context(), id, "198.51.100.7:1", viaGame)
		if err != nil {
			t.Fatal(err)
		}
		att.failed(t.Context())
	}
	if _, err := p.guard.begin(t.Context(), id, "127.0.0.1:1", viaWeb); !errors.Is(err, errLoginThrottled) {
		t.Fatalf("before the reset: %v, want the wait", err)
	}

	resp := postForm(t, client, srv.URL+"/forgot-password", url.Values{"email": {"a@example.com"}})
	resp.Body.Close()
	p.mailWG.Wait()
	var token string
	for _, m := range mailer.all() {
		if i := strings.Index(m.Body, "/reset-password?token="); i >= 0 {
			token = strings.Fields(m.Body[i+len("/reset-password?token="):])[0]
		}
	}
	if token == "" {
		t.Fatal("no reset link was mailed")
	}
	resp = postForm(t, client, srv.URL+"/reset-password", url.Values{
		"token": {token}, "password": {"newpass99!"}, "password2": {"newpass99!"},
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("reset: %d %s", resp.StatusCode, readBody(t, resp))
	}
	resp.Body.Close()

	if n, until, _ := s.LoginThrottleState(t.Context(), id, ""); n != 0 || !until.IsZero() {
		t.Fatalf("the reset left the wait in place: failures=%d until=%v", n, until)
	}
	if known, _ := s.KnownNetwork(t.Context(), id, "127.0.0.0/24"); !known {
		t.Fatal("the network the link was opened from is not known")
	}
	resp = loginForm(t, client, srv.URL, "a@example.com", "newpass99!")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login with the new password: %d %s", resp.StatusCode, readBody(t, resp))
	}
	resp.Body.Close()
}

// The forms that ask a logged-in visitor for the current password are
// guesses at it too: a session somebody else got hold of must not buy
// unlimited tries. They share the account's counter with the login form.
func TestCurrentPasswordForms_GuessingIsHeldBack(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	clock := newFakeClock()
	p.guard.now = clock.now
	change := func(current string) *http.Response {
		return postForm(t, client, srv.URL+"/settings/password", url.Values{
			"csrf": {csrfToken(raw)}, "current": {current},
			"password": {"newpass33!"}, "password2": {"newpass33!"},
		})
	}
	// Three wrong ones on the password form, two on the two-factor form.
	for i := range 3 {
		resp := change("guess")
		if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, currentPasswordWrongMsg) {
			t.Fatalf("wrong current password %d: %d %q", i+1, resp.StatusCode, body)
		}
	}
	for i := range 2 {
		resp := postForm(t, client, srv.URL+"/settings/2fa/enable", url.Values{
			"csrf": {csrfToken(raw)}, "current": {"guess"}, "code": {"000000"},
		})
		if body := readBody(t, resp); !strings.Contains(body, currentPasswordWrongMsg) {
			t.Fatalf("wrong current password on the two-factor form, %d: %d %q", i+1, resp.StatusCode, body)
		}
	}
	// The sixth is refused unlooked at, even though it is right, and the
	// password is not changed.
	resp := change("hunter22!")
	if body := readBody(t, resp); !strings.Contains(body, "too many wrong passwords") {
		t.Fatalf("the right password in the wait: %d %q", resp.StatusCode, body)
	}
	acct, _ := s.AccountByID(t.Context(), id)
	if ok, _ := VerifyPassword("hunter22!", acct.PasswordHash); !ok {
		t.Fatal("the password was changed during the wait")
	}
	// After the wait it works, and the run is over.
	clock.advance(31 * time.Second)
	resp = change("hunter22!")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("after the wait: %d %s", resp.StatusCode, readBody(t, resp))
	}
	resp.Body.Close()
	if n, _, _ := s.LoginThrottleState(t.Context(), id, ""); n != 0 {
		t.Fatalf("the run was kept: %d", n)
	}
}

func TestGhostThrottle(t *testing.T) {
	g := newGhostThrottle()
	cfg := testThrottle()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for i := range 5 {
		if !g.attempt("x@example.com", cfg, now) {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	if g.attempt("x@example.com", cfg, now.Add(29*time.Second)) {
		t.Fatal("attempt 6 let through inside the 30s wait")
	}
	if !g.attempt("y@example.com", cfg, now) {
		t.Fatal("another address shares the counter")
	}
	if !g.attempt("x@example.com", cfg, now.Add(30*time.Second)) {
		t.Fatal("refused after the wait")
	}
	if g.attempt("x@example.com", cfg, now.Add(89*time.Second)) {
		t.Fatal("the second wait is not longer than the first")
	}
	if !g.attempt("x@example.com", cfg, now.Add(30*time.Second+time.Minute)) {
		t.Fatal("refused after the second wait")
	}
	// A quiet day forgets the run.
	if !g.attempt("y@example.com", cfg, now.Add(25*time.Hour)) {
		t.Fatal("refused a day later")
	}
	g.mu.Lock()
	n := g.entries["y@example.com"].failures
	g.mu.Unlock()
	if n != 1 {
		t.Fatalf("a day later the run should start again, failures=%d", n)
	}
	// The map cannot grow without end.
	for i := range ghostEvictionThreshold + 100 {
		g.attempt("flood"+strconv.Itoa(i)+"@example.com", cfg, now.Add(26*time.Hour))
	}
	g.mu.Lock()
	size := len(g.entries)
	g.mu.Unlock()
	if size > ghostEvictionThreshold {
		t.Fatalf("%d entries kept, more than the bound %d", size, ghostEvictionThreshold)
	}
	// Off means off.
	off := newGhostThrottle()
	for range 50 {
		if !off.attempt("x@example.com", LoginThrottleConfig{}, now) {
			t.Fatal("the limit is off and refused")
		}
	}
}
