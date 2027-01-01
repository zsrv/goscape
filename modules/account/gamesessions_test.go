package account

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/grpcauth"
	util "github.com/zsrv/goscape/pkg/util/jstring"
)

// fakeRelay records the kicks it is asked to relay.
type fakeRelay struct {
	gameRelay // for the calls that these tests do not make

	mu   sync.Mutex
	reqs []*friendspb.RelayKickRequest
	err  error
	deaf bool // the world is not connected to it
}

func (f *fakeRelay) RelayKick(_ context.Context, in *friendspb.RelayKickRequest, _ ...grpc.CallOption) (*friendspb.RelayResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, in)
	return &friendspb.RelayResponse{Sent: !f.deaf}, f.err
}

// kicked is the (world, name) pairs relayed so far, in order.
func (f *fakeRelay) kicked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.reqs))
	for _, r := range f.reqs {
		out = append(out, strconv.Itoa(int(r.TargetWorldId))+":"+util.FromBase37(r.Username37))
	}
	return out
}

// newTestGameSessions is a gameSessions over the given relays, with a second
// sweep that follows the first almost at once.
func newTestGameSessions(t *testing.T, s *Store, relays ...gameRelay) *gameSessions {
	t.Helper()
	g := &gameSessions{store: s, log: testLogger(t), relays: relays, again: 10 * time.Millisecond, closing: make(chan struct{})}
	t.Cleanup(g.close)
	return g
}

// putInGame marks a character logged in on a world, the way the login
// service does (account_login is its table).
func putInGame(t *testing.T, s *Store, name, profile string, world int) {
	t.Helper()
	var gameID int64
	if err := s.db.QueryRowContext(t.Context(), s.db.Rebind(
		`SELECT game_account_id FROM portal_character WHERE username = ?`), name).Scan(&gameID); err != nil {
		t.Fatalf("character %s: %v", name, err)
	}
	if _, err := s.db.ExecContext(t.Context(), s.db.Rebind(
		`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, ?, ?, 1)`),
		gameID, profile, world); err != nil {
		t.Fatalf("log %s in: %v", name, err)
	}
}

func gameLogoutAudits(t *testing.T, s *Store) []AuditEntry {
	t.Helper()
	entries, err := s.RecentAudit(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []AuditEntry
	for _, e := range entries {
		if e.Action == "account.game_logout" {
			out = append(out, e)
		}
	}
	return out
}

func TestStore_LiveGameLogins(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	if _, err := s.CreateCharacter(t.Context(), id, "zezima_alt", 5); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCharacter(t.Context(), id, "zezima_bank", 5); err != nil {
		t.Fatal(err)
	}
	other := seedVerifiedAccountWithCharacter(t, s, "b@example.com", "durial")

	if got, err := s.LiveGameLogins(t.Context(), id); err != nil || len(got) != 0 {
		t.Fatalf("nobody is in the game: %v %v", got, err)
	}
	putInGame(t, s, "zezima", "main", 3)
	putInGame(t, s, "zezima", "beta", 7) // the same character under another profile
	putInGame(t, s, "zezima_alt", "main", 4)
	putInGame(t, s, "durial", "main", 3) // somebody else's
	// zezima_bank was in the game and has left.
	putInGame(t, s, "zezima_bank", "main", 3)
	if _, err := s.db.ExecContext(t.Context(), s.db.Rebind(
		`UPDATE account_login SET logged_in = 0 WHERE account_id =
		 (SELECT game_account_id FROM portal_character WHERE username = ?)`), "zezima_bank"); err != nil {
		t.Fatal(err)
	}

	got, err := s.LiveGameLogins(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := []gameLogin{{"zezima", "beta", 7}, {"zezima", "main", 3}, {"zezima_alt", "main", 4}}
	if !slices.Equal(got, want) {
		t.Fatalf("live logins = %v, want %v", got, want)
	}
	if got, _ := s.LiveGameLogins(t.Context(), other); len(got) != 1 || got[0].Username != "durial" {
		t.Fatalf("the other account's logins = %v", got)
	}
}

// Every character of the account that is in the game is kicked, through the
// friends service that its world is connected to, and nobody else's; the audit
// log says who.
func TestGameSessions_EndKicksTheAccountsCharacters(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	if _, err := s.CreateCharacter(t.Context(), id, "zezima_alt", 5); err != nil {
		t.Fatal(err)
	}
	seedVerifiedAccountWithCharacter(t, s, "b@example.com", "durial")
	putInGame(t, s, "zezima", "main", 3)
	putInGame(t, s, "zezima_alt", "main", 4)
	putInGame(t, s, "durial", "main", 3)

	down, deaf, good := &fakeRelay{err: errors.New("that friends service is down")}, &fakeRelay{deaf: true}, &fakeRelay{}
	g := newTestGameSessions(t, s, down, deaf, good)
	var log bytes.Buffer
	g.log = slog.New(slog.NewTextHandler(&log, nil))
	g.end(id, "account disabled")
	g.wg.Wait()

	// Both sweeps ran; each asked until a world had taken the kick.
	want := []string{"3:zezima", "3:zezima", "4:zezima_alt", "4:zezima_alt"}
	for i, r := range []*fakeRelay{down, deaf, good} {
		if got := slices.Sorted(slices.Values(r.kicked())); !slices.Equal(got, want) {
			t.Errorf("relay %d kicked %v, want %v", i+1, got, want)
		}
	}
	if strings.Contains(log.String(), "WARN") {
		t.Errorf("the log complains though everybody was kicked: %s", &log)
	}
	// One audit row, though there were two sweeps.
	audits := gameLogoutAudits(t, s)
	if len(audits) != 1 {
		t.Fatalf("%d audit rows, want 1: %+v", len(audits), audits)
	}
	if a := audits[0]; a.Target != accountTarget(id) || a.Details != "account disabled; characters=zezima,zezima_alt" {
		t.Errorf("audit row: %+v", a)
	}
}

// When no world takes the kick, the log says who is still there.
func TestGameSessions_NobodyTakesTheKick(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	putInGame(t, s, "zezima", "main", 3)
	g := newTestGameSessions(t, s, &fakeRelay{deaf: true})
	var log bytes.Buffer
	g.log = slog.New(slog.NewTextHandler(&log, nil))
	g.end(id, "account disabled")
	g.wg.Wait()
	if got := log.String(); strings.Count(got, "still in its world") != 2 || !strings.Contains(got, "character=zezima profile=main world=3") {
		t.Errorf("log: %s", got)
	}
}

// A login that had passed the password check when the account was disabled
// lands in the world a moment later. The second sweep is for it.
func TestGameSessions_SecondSweepCatchesALoginInFlight(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	if _, err := s.CreateCharacter(t.Context(), id, "zezima_alt", 5); err != nil {
		t.Fatal(err)
	}
	putInGame(t, s, "zezima", "main", 3)

	relay := &fakeRelay{}
	g := newTestGameSessions(t, s, relay)
	g.again = 300 * time.Millisecond
	g.end(id, "password changed")
	// Wait for the first sweep, then let the alt arrive.
	deadline := time.Now().Add(5 * time.Second)
	for len(relay.kicked()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the first sweep never ran")
		}
		time.Sleep(2 * time.Millisecond)
	}
	putInGame(t, s, "zezima_alt", "main", 9)
	g.wg.Wait()

	if got := relay.kicked(); !slices.Contains(got, "9:zezima_alt") {
		t.Fatalf("the login in flight was not kicked: %v", got)
	}
	audits := gameLogoutAudits(t, s)
	if len(audits) != 2 {
		t.Fatalf("%d audit rows, want one per sweep that found somebody new: %+v", len(audits), audits)
	}
	var details []string
	for _, a := range audits {
		details = append(details, a.Details)
	}
	slices.Sort(details)
	if want := []string{"password changed; characters=zezima", "password changed; characters=zezima_alt"}; !slices.Equal(details, want) {
		t.Errorf("audit details = %v, want %v", details, want)
	}
}

// Nobody in the game: nothing is relayed and nothing is written. And with
// no friends service configured the whole thing is inert, nil included.
func TestGameSessions_NothingToDo(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	relay := &fakeRelay{}
	g := newTestGameSessions(t, s, relay)
	g.end(id, "account disabled")
	g.wg.Wait()
	if got := relay.kicked(); len(got) != 0 {
		t.Errorf("kicked %v with nobody in the game", got)
	}
	if a := gameLogoutAudits(t, s); len(a) != 0 {
		t.Errorf("audit rows with nobody in the game: %+v", a)
	}

	var none *gameSessions
	none.end(id, "account disabled") // must not panic
	none.close()
	putInGame(t, s, "zezima", "main", 3)
	unwired, err := newGameSessions(defaultConfig(t), s, testLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	unwired.end(id, "account disabled")
	unwired.close()
	if a := gameLogoutAudits(t, s); len(a) != 0 {
		t.Errorf("no friends service is configured, yet: %+v", a)
	}
}

// The relay request names the login's profile wherever the friends
// protocol of this revision has a field for it.
func TestKickRequest(t *testing.T) {
	req := kickRequest(gameLogin{Username: "zezima", Profile: "beta", World: 7})
	if req.TargetWorldId != 7 || req.Username37 != util.ToBase37("zezima") {
		t.Fatalf("request: %v", req)
	}
	m := req.ProtoReflect()
	if fd := m.Descriptor().Fields().ByName("profile"); fd != nil {
		if got := m.Get(fd).String(); got != "beta" {
			t.Errorf("profile = %q, want beta", got)
		}
	}
}

// kickServer is a friends service that knows one call.
type kickServer struct {
	friendspb.UnimplementedFriendsServiceServer
	mu    sync.Mutex
	reqs  []*friendspb.RelayKickRequest
	auths []string
}

func (k *kickServer) RelayKick(ctx context.Context, in *friendspb.RelayKickRequest) (*friendspb.RelayResponse, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reqs = append(k.reqs, in)
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		k.auths = append(k.auths, strings.Join(md.Get("authorization"), ","))
	}
	return &friendspb.RelayResponse{Sent: true}, nil
}

func (k *kickServer) count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.reqs)
}

func startKickServer(t *testing.T, token string) (*kickServer, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ks := &kickServer{}
	srv := grpc.NewServer(grpcauth.ServerOptions(token, testLogger(t))...)
	friendspb.RegisterFriendsServiceServer(srv, ks)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return ks, lis.Addr().String()
}

// Over the wire: the module dials the configured friends services and
// presents the shared secret, which the friends service asks every caller
// for. Without the right one the kick is refused there.
func TestGameSessions_DialsTheFriendsServiceWithTheInternalToken(t *testing.T) {
	s := openTestStore(t)
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	putInGame(t, s, "zezima", "main", 3)
	ks, addr := startKickServer(t, "s3cret")

	cfg := defaultConfig(t)
	cfg.FriendsServerAddresses = []string{addr}
	cfg.InternalToken = "s3cret"
	g, err := newGameSessions(cfg, s, testLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	g.again = 5 * time.Millisecond
	g.end(id, "account disabled")
	g.close()
	if ks.count() == 0 {
		t.Fatal("the kick did not reach the friends service")
	}
	ks.mu.Lock()
	req, auth := ks.reqs[0], ks.auths[0]
	ks.mu.Unlock()
	if req.TargetWorldId != 3 || req.Username37 != util.ToBase37("zezima") {
		t.Errorf("request: %v", req)
	}
	if auth != "Bearer s3cret" {
		t.Errorf("authorization = %q, want the shared secret", auth)
	}

	// The wrong secret: refused by the friends service, and logged here.
	before := ks.count()
	cfg.InternalToken = "wrong"
	g2, err := newGameSessions(cfg, s, testLogger(t))
	if err != nil {
		t.Fatal(err)
	}
	g2.again = 5 * time.Millisecond
	g2.end(id, "account disabled")
	g2.close()
	if ks.count() != before {
		t.Error("a kick with the wrong secret was accepted")
	}
}

func TestConfig_FriendsServerAddresses(t *testing.T) {
	c := defaultConfig(t)
	if len(c.FriendsServerAddresses) != 0 {
		t.Fatalf("default = %v, want none", c.FriendsServerAddresses)
	}
	c.Enable, c.PublicURL = true, "http://127.0.0.1:8081"
	c.FriendsServerAddresses = []string{"friends:2004", "[::1]:2004"}
	if err := c.Validate(); err != nil {
		t.Fatalf("good addresses: %v", err)
	}
	for _, bad := range []string{"", "friends", "friends:2004:9"} {
		c.FriendsServerAddresses = []string{"friends:2004", bad}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "friends_server_addresses") {
			t.Errorf("%q validated: %v", bad, err)
		}
	}
}

// The four places an account's password stops being the way in each log
// its characters out of the game.

func TestSetAccountStatus_DisablingLogsTheCharactersOut(t *testing.T) {
	s := openTestStore(t)
	cfg := defaultConfig(t)
	cfg.AdminToken = "sekrit"
	relay := &fakeRelay{}
	g := newTestGameSessions(t, s, relay)
	client := startGuardedServer(t, cfg, s, withGameSessions(g))
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer sekrit")
	id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	putInGame(t, s, "zezima", "main", 3)

	// Enabling an account kicks nobody.
	if _, err := client.SetAccountStatus(ctx, &accountpb.SetAccountStatusRequest{AccountId: id, Status: StatusActive}); err != nil {
		t.Fatal(err)
	}
	g.wg.Wait()
	if got := relay.kicked(); len(got) != 0 {
		t.Fatalf("setting an account active kicked %v", got)
	}
	if _, err := client.SetAccountStatus(ctx, &accountpb.SetAccountStatusRequest{AccountId: id, Status: StatusDisabled}); err != nil {
		t.Fatal(err)
	}
	g.wg.Wait()
	if got := relay.kicked(); !slices.Contains(got, "3:zezima") {
		t.Fatalf("disabling the account kicked %v, want zezima on world 3", got)
	}
	if a := gameLogoutAudits(t, s); len(a) != 1 || !strings.HasPrefix(a[0].Details, "account disabled;") {
		t.Errorf("audit: %+v", a)
	}
}

func TestAdminPage_DisablingLogsTheCharactersOut(t *testing.T) {
	p, s, srv, client, raw := adminPortal(t)
	relay := &fakeRelay{}
	p.games = newTestGameSessions(t, s, relay)
	target := seedVerifiedAccountWithCharacter(t, s, "player@example.com", "zezima")
	putInGame(t, s, "zezima", "main", 3)

	resp := postForm(t, client, srv.URL+"/admin/accounts/"+strconv.FormatInt(target, 10)+"/status",
		url.Values{"status": {StatusDisabled}, "csrf": {csrfToken(raw)}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("disable: %d", resp.StatusCode)
	}
	p.games.wg.Wait()
	if got := relay.kicked(); !slices.Contains(got, "3:zezima") {
		t.Fatalf("kicked %v, want zezima on world 3", got)
	}
}

func TestPasswordChange_LogsTheCharactersOut(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	relay := &fakeRelay{}
	p.games = newTestGameSessions(t, s, relay)
	if _, err := s.CreateCharacter(t.Context(), id, "zezima", 5); err != nil {
		t.Fatal(err)
	}
	putInGame(t, s, "zezima", "main", 3)

	// A wrong current password changes nothing and kicks nobody.
	resp := postForm(t, client, srv.URL+"/settings/password", url.Values{
		"csrf": {csrfToken(raw)}, "current": {"wrong"}, "password": {"newpass33!"}, "password2": {"newpass33!"},
	})
	resp.Body.Close()
	p.games.wg.Wait()
	if got := relay.kicked(); len(got) != 0 {
		t.Fatalf("a refused password change kicked %v", got)
	}
	resp = postForm(t, client, srv.URL+"/settings/password", url.Values{
		"csrf": {csrfToken(raw)}, "current": {"hunter22!"}, "password": {"newpass33!"}, "password2": {"newpass33!"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("change password: %d", resp.StatusCode)
	}
	p.games.wg.Wait()
	if got := relay.kicked(); !slices.Contains(got, "3:zezima") {
		t.Fatalf("kicked %v, want zezima on world 3", got)
	}
	if a := gameLogoutAudits(t, s); len(a) != 1 || !strings.HasPrefix(a[0].Details, "password changed;") {
		t.Errorf("audit: %+v", a)
	}
}

func TestPasswordReset_LogsTheCharactersOut(t *testing.T) {
	p, s := newTestPortal(t)
	relay := &fakeRelay{}
	p.games = newTestGameSessions(t, s, relay)
	mailer := p.mailer.(*recordingMailer)
	srv, client := portalClient(t, p)
	seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	putInGame(t, s, "zezima", "main", 3)

	resp := postForm(t, client, srv.URL+"/forgot-password", url.Values{"email": {"a@example.com"}})
	resp.Body.Close()
	p.mailWG.Wait()
	link := extractLink(t, mailer.last(t).Body, "http://portal.test/reset-password?token=")
	p.games.wg.Wait()
	if got := relay.kicked(); len(got) != 0 {
		t.Fatalf("asking for a reset link kicked %v: only using it may", got)
	}
	resp = postForm(t, client, srv.URL+"/reset-password", url.Values{
		"token": {strings.SplitN(link, "token=", 2)[1]}, "password": {"newpass22!"}, "password2": {"newpass22!"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("reset: %d", resp.StatusCode)
	}
	p.games.wg.Wait()
	if got := relay.kicked(); !slices.Contains(got, "3:zezima") {
		t.Fatalf("kicked %v, want zezima on world 3", got)
	}
	if a := gameLogoutAudits(t, s); len(a) != 1 || !strings.HasPrefix(a[0].Details, "password reset;") {
		t.Errorf("audit: %+v", a)
	}
}
