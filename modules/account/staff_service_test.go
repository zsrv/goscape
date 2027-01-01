package account

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/staffpb"
	"github.com/zsrv/goscape/pkg/telemetry"
	util "github.com/zsrv/goscape/pkg/util/jstring"
)

const (
	testStaffToken    = "staff-token-staff-token-staff-token"
	testAdminToken    = "admin-token"
	testInternalToken = "internal-token-internal-token-internal"
)

// fakeFriends is a friends service with worlds, which records what they were
// told.
type fakeFriends struct {
	mu     sync.Mutex
	worlds []worldKey
	down   bool
	said   []string
}

func (f *fakeFriends) say(profile string, world int32, format string, args ...any) (*friendspb.RelayResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return nil, status.Error(codes.Unavailable, "down")
	}
	f.said = append(f.said, fmt.Sprintf("%s/%d ", profile, world)+fmt.Sprintf(format, args...))
	return &friendspb.RelayResponse{Sent: true}, nil
}

// heard is what the worlds were told since the last time.
func (f *fakeFriends) heard() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(f.said, "; ")
	f.said = nil
	return s
}

func (f *fakeFriends) RelayKick(_ context.Context, in *friendspb.RelayKickRequest, _ ...grpc.CallOption) (*friendspb.RelayResponse, error) {
	return f.say(in.Profile, in.TargetWorldId, "kick %s", util.FromBase37(in.Username37))
}

func (f *fakeFriends) RelayMute(_ context.Context, in *friendspb.RelayMuteRequest, _ ...grpc.CallOption) (*friendspb.RelayResponse, error) {
	return f.say(in.Profile, in.TargetWorldId, "mute %s %d", util.FromBase37(in.Username37), in.MutedUntilMs)
}

func (f *fakeFriends) RelayBroadcast(_ context.Context, in *friendspb.RelayBroadcastRequest, _ ...grpc.CallOption) (*friendspb.RelayResponse, error) {
	return f.say(in.Profile, in.TargetWorldId, "say %s", in.Message)
}

func (f *fakeFriends) RelayShutdown(_ context.Context, in *friendspb.RelayShutdownRequest, _ ...grpc.CallOption) (*friendspb.RelayResponse, error) {
	return f.say(in.Profile, in.TargetWorldId, "stop %d", in.DurationTicks)
}

func (f *fakeFriends) ListWorlds(context.Context, *friendspb.ListWorldsRequest, ...grpc.CallOption) (*friendspb.ListWorldsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return nil, status.Error(codes.Unavailable, "down")
	}
	resp := &friendspb.ListWorldsResponse{}
	for _, w := range f.worlds {
		resp.Worlds = append(resp.Worlds, &friendspb.ListWorldsResponse_World{WorldId: w.World, Profile: w.Profile})
	}
	return resp, nil
}

type recordedEvents struct {
	mu   sync.Mutex
	auth []*eventspb.AuthEnvelope
}

func (e *recordedEvents) EmitAuth(env *eventspb.AuthEnvelope) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.auth = append(e.auth, env)
}
func (*recordedEvents) EmitWorld(*eventspb.WorldEnvelope)             {}
func (*recordedEvents) EmitPlayerInput(*eventspb.PlayerInputEnvelope) {}
func (*recordedEvents) EmitWealth(*eventspb.WealthEnvelope)           {}

// staffWorld is an account service with people on it, as staff software sees
// it.
type staffWorld struct {
	t       *testing.T
	p       *portal
	s       *Store
	conn    *grpc.ClientConn
	staff   staffpb.StaffServiceClient // with the staff key
	friends *fakeFriends
	events  *recordedEvents
	mail    *recordingMailer

	bob, boss, mod int64 // accounts: a player, an administrator, a moderator
	by             *staffpb.By
}

func newStaffWorld(t *testing.T) *staffWorld {
	t.Helper()
	p, s := newTestPortal(t)
	p.cfg.StaffToken, p.cfg.AdminToken, p.cfg.InternalToken = testStaffToken, testAdminToken, testInternalToken
	p.cfg.SMTP.Host = "smtp.test"
	w := &staffWorld{t: t, p: p, s: s, friends: &fakeFriends{worlds: []worldKey{{"main", 10}, {"main", 11}}}, events: &recordedEvents{}, mail: p.mailer.(*recordingMailer)}
	t.Cleanup(p.mailWG.Wait)
	p.games = newTestGameSessions(t, s, w.friends)
	telemetry.Set(w.events)
	t.Cleanup(telemetry.Reset)

	lis := bufconn.Listen(1 << 20)
	srv := newGRPCServer(p.cfg, s, testLogger(t), withGameSessions(p.games), withStaff(p))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	w.conn, w.staff = conn, staffpb.NewStaffServiceClient(conn)

	w.bob = seedVerifiedAccountWithCharacter(t, s, "bob@example.com", "bob")
	w.boss = seedVerifiedAccountWithCharacter(t, s, "boss@example.com", "boss")
	if err := s.AddGroupMember(t.Context(), GroupAdmin, w.boss, 0); err != nil {
		t.Fatal(err)
	}
	w.mod = seedVerifiedAccountWithCharacter(t, s, "mod@example.com", "mod")
	w.exec(`UPDATE account SET staff_mod_level = 1 WHERE username = 'mod'`)
	w.by = &staffpb.By{Name: "Robin", AccountId: w.boss, Reason: "said rude things"}
	return w
}

func withKey(ctx context.Context, key string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+key)
}

func (w *staffWorld) ctx() context.Context { return withKey(w.t.Context(), testStaffToken) }

func (w *staffWorld) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.s.db.ExecContext(w.t.Context(), w.s.db.Rebind(q), args...); err != nil {
		w.t.Fatalf("%s: %v", q, err)
	}
}

func (w *staffWorld) character(name string) (id int64) {
	w.t.Helper()
	if err := w.s.db.QueryRowContext(w.t.Context(), w.s.db.Rebind(`SELECT id FROM account WHERE username = ?`), name).Scan(&id); err != nil {
		w.t.Fatal(name, err)
	}
	return id
}

// done fails the test on an error, and returns the reply.
func done[T any](t *testing.T) func(resp T, err error) T {
	return func(resp T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
}

// refused fails the test unless the error has the code and says this.
func refused(t *testing.T, err error, code codes.Code, says string) {
	t.Helper()
	if status.Code(err) != code || !strings.Contains(status.Convert(err).Message(), says) {
		t.Errorf("error = %v, want %s: ...%s...", err, code, says)
	}
}

// lastAudit is the newest entry of the audit log: actor, action, target, details.
func (w *staffWorld) lastAudit() string {
	w.t.Helper()
	entries, err := w.s.RecentAudit(w.t.Context(), 1)
	if err != nil || len(entries) == 0 {
		w.t.Fatal(entries, err)
	}
	e := entries[0]
	return fmt.Sprintf("%d %s %s %s", e.Actor.Int64, e.Action, e.Target, e.Details)
}

func (w *staffWorld) wantAudit(want string) {
	w.t.Helper()
	if got := w.lastAudit(); got != want {
		w.t.Errorf("audit log: %s\nwant       %s", got, want)
	}
}

// heard waits until the worlds were told this.
func (w *staffWorld) heard(want string) {
	w.t.Helper()
	var got string
	for range 100 {
		if got = w.friends.heard(); got != "" || want == "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got != want {
		w.t.Errorf("the worlds were told %q, want %q", got, want)
	}
}

// secondPass waits for the passes that come after a ban or a mute.
func (w *staffWorld) secondPass() {
	w.t.Helper()
	w.p.games.wg.Wait()
}

// methods calls do for each method of StaffService, with an empty request.
func methods(t *testing.T, do func(name string, full string, req, resp proto.Message)) {
	t.Helper()
	sd := staffpb.File_staff_staff_proto.Services().ByName("StaffService")
	for i := range sd.Methods().Len() {
		m := sd.Methods().Get(i)
		message := func(d protoreflect.MessageDescriptor) proto.Message {
			mt, err := protoregistry.GlobalTypes.FindMessageByName(d.FullName())
			if err != nil {
				t.Fatal(err)
			}
			return mt.New().Interface()
		}
		do(string(m.Name()), "/"+string(sd.FullName())+"/"+string(m.Name()), message(m.Input()), message(m.Output()))
	}
}

func field(m proto.Message, name string) protoreflect.FieldDescriptor {
	return m.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(name))
}

// The service has a key of its own, which opens nothing else, and which
// nothing else can stand in for.
func TestStaffService_Key(t *testing.T) {
	w := newStaffWorld(t)
	methods(t, func(name, full string, req, resp proto.Message) {
		for _, key := range []string{"", testAdminToken, testInternalToken, testStaffToken + "x"} {
			ctx := t.Context()
			if key != "" {
				ctx = withKey(ctx, key)
			}
			if err := w.conn.Invoke(ctx, full, req, resp); status.Code(err) != codes.Unauthenticated {
				t.Errorf("%s with the key %q: %v", name, key, err)
			}
		}
	})
	accounts := accountpb.NewAccountServiceClient(w.conn)
	if _, err := accounts.GetAccount(w.ctx(), &accountpb.GetAccountRequest{Id: w.bob}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("the staff key opens AccountService: %v", err)
	}
	if _, err := accounts.VerifyGameLogin(w.ctx(), &accountpb.VerifyGameLoginRequest{CharacterName: "bob"}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("the staff key opens VerifyGameLogin: %v", err)
	}
	if _, err := accounts.GetAccount(withKey(t.Context(), testAdminToken), &accountpb.GetAccountRequest{Id: w.bob}); err != nil {
		t.Errorf("the admin key does not open AccountService: %v", err)
	}

	// Without a key set there is no service.
	refuse := adminAuthInterceptor(testAdminToken, "", "")
	_, err := refuse(withKeyIn(t.Context(), ""), nil, &grpc.UnaryServerInfo{FullMethod: staffMethodPrefix + "GetAccount"}, nil)
	refused(t, err, codes.PermissionDenied, "account.staff_token not configured")
}

func withKeyIn(ctx context.Context, key string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+key))
}

// What each method may do is held by its shape: one that changes something
// says who does it, and none about an administrator or staff is carried out.
func TestStaffService_EveryMethod(t *testing.T) {
	w := newStaffWorld(t)
	robin := w.by
	putInGame(t, w.s, "boss", "main", 10)
	putInGame(t, w.s, "mod", "main", 11)
	before := w.lastAuditID()
	methods(t, func(name, full string, req, resp proto.Message) {
		for i := range resp.ProtoReflect().Descriptor().Fields().Len() {
			f := string(resp.ProtoReflect().Descriptor().Fields().Get(i).Name())
			if f != "next_page_token" && (strings.Contains(f, "token") || strings.Contains(f, "url") || strings.Contains(f, "password") || strings.Contains(f, "link")) {
				t.Errorf("%s answers with %s: the key must not get at secrets", name, f)
			}
		}
		by := field(req, "by")
		if by == nil {
			if !strings.HasPrefix(name, "Get") && !strings.HasPrefix(name, "List") && !strings.HasPrefix(name, "Search") {
				t.Errorf("%s changes something and does not say who does it", name)
			}
			return
		}
		m := req.ProtoReflect()
		set := func(name string, id int64) bool {
			f := field(req, name)
			if f != nil {
				m.Set(f, protoreflect.ValueOfInt64(id))
			}
			return f != nil
		}
		refused(t, w.conn.Invoke(w.ctx(), full, req, resp), codes.InvalidArgument, "by.name")

		m.Set(by, protoreflect.ValueOfMessage(proto.Clone(robin).ProtoReflect()))
		if f := field(req, "kind"); f != nil {
			m.Set(f, protoreflect.ValueOfEnum(staffpb.Restriction_RESTRICTION_BAN.Number()))
			m.Set(field(req, "until"), protoreflect.ValueOfMessage(timestamppb.New(time.Now().Add(time.Hour)).ProtoReflect()))
		}
		if f := field(req, "status"); f != nil {
			m.Set(f, protoreflect.ValueOfString(StatusDisabled))
		}
		for who, account := range map[string]int64{"boss": w.boss, "mod": w.mod} {
			if set("character_id", w.character(who)) || set("account_id", account) {
				refused(t, w.conn.Invoke(w.ctx(), full, req, resp), codes.PermissionDenied, "use the account portal's admin pages")
			}
		}
		if set("character_id", 9999) || set("account_id", 9999) {
			refused(t, w.conn.Invoke(w.ctx(), full, req, resp), codes.NotFound, "there is no such")
		}
	})
	// A staff character that no account has (login.auth_mode: local).
	w.exec(`INSERT INTO account (username, password, staff_mod_level) VALUES ('jagex', 'x', 3)`)
	_, err := w.staff.KickCharacter(w.ctx(), &staffpb.KickCharacterRequest{CharacterId: w.character("jagex"), By: w.by})
	refused(t, err, codes.PermissionDenied, "use the account portal's admin pages")
	w.secondPass()
	w.heard("")
	if after := w.lastAuditID(); after != before {
		t.Errorf("something was put on record that did not happen: %s", w.lastAudit())
	}
}

func (w *staffWorld) lastAuditID() (id int64) {
	w.t.Helper()
	if err := w.s.db.QueryRowContext(w.t.Context(), `SELECT COALESCE(MAX(id), 0) FROM portal_audit_log`).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestStaffService_By(t *testing.T) {
	w := newStaffWorld(t)
	w.exec(`UPDATE portal_account SET status = 'disabled' WHERE id = ?`, w.mod)
	for _, tt := range []struct {
		by   *staffpb.By
		code codes.Code
		says string
	}{
		{nil, codes.InvalidArgument, "by.name is missing"},
		{&staffpb.By{Name: "  "}, codes.InvalidArgument, "by.name is missing"},
		{&staffpb.By{Name: strings.Repeat("x", 65)}, codes.InvalidArgument, "at most 64"},
		{&staffpb.By{Name: "x until=never"}, codes.InvalidArgument, "without ="},
		{&staffpb.By{Name: "x\nstaff"}, codes.InvalidArgument, "printable"},
		{&staffpb.By{Name: "x", Reason: "one\ntwo"}, codes.InvalidArgument, "one line"},
		{&staffpb.By{Name: "x", Reason: strings.Repeat("x", 501)}, codes.InvalidArgument, "at most 500"},
		{&staffpb.By{Name: "x", AccountId: w.mod}, codes.PermissionDenied, "your own account"},
		{&staffpb.By{Name: "x", AccountId: 9999}, codes.PermissionDenied, "your own account"},
	} {
		_, err := w.staff.SetAccountStatus(w.ctx(), &staffpb.SetAccountStatusRequest{AccountId: w.bob, Status: StatusDisabled, By: tt.by})
		refused(t, err, tt.code, tt.says)
	}
	// Somebody without an account of their own here, and no reason.
	done[*emptypb.Empty](t)(w.staff.SetAccountStatus(w.ctx(), &staffpb.SetAccountStatusRequest{AccountId: w.bob, Status: StatusDisabled, By: &staffpb.By{Name: " Zoë "}}))
	w.wantAudit(fmt.Sprintf("0 account.status account:%d by the staff portal, staff=Zoë status=disabled", w.bob))
}

func TestStaffService_Restrict(t *testing.T) {
	w := newStaffWorld(t)
	bob := w.character("bob")
	until := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	restrict := func(kind staffpb.Restriction, until time.Time) (*staffpb.RestrictCharacterResponse, error) {
		req := &staffpb.RestrictCharacterRequest{CharacterId: bob, Kind: kind, By: w.by}
		if !until.IsZero() {
			req.Until = timestamppb.New(until)
		}
		return w.staff.RestrictCharacter(w.ctx(), req)
	}
	ok := done[*staffpb.RestrictCharacterResponse](t)
	const ban, mute = staffpb.Restriction_RESTRICTION_BAN, staffpb.Restriction_RESTRICTION_MUTE

	_, err := restrict(staffpb.Restriction_RESTRICTION_UNSPECIFIED, until)
	refused(t, err, codes.InvalidArgument, "a ban or a mute")
	_, err = restrict(ban, time.Now().Add(-time.Second))
	refused(t, err, codes.InvalidArgument, "in the future")
	_, err = restrict(ban, time.Time{})
	refused(t, err, codes.FailedPrecondition, "not banned")
	_, err = restrict(mute, time.Time{})
	refused(t, err, codes.FailedPrecondition, "not muted")

	// Not in the game: on record, and nobody to tell.
	resp := ok(restrict(mute, until))
	if !resp.Character.MutedUntil.AsTime().Equal(until) || resp.Character.BannedUntil != nil || len(resp.Told) != 0 {
		t.Errorf("muted: %v", resp)
	}
	w.wantAudit(fmt.Sprintf("%d character.mute character:bob by the staff portal, staff=Robin until=%s reason=said rude things", w.boss, until.Format(time.RFC3339)))
	w.secondPass()
	w.heard("")

	// In the game: the world it is on is told, and told again when a login
	// that was on its way has arrived.
	putInGame(t, w.s, "bob", "main", 11)
	resp = ok(restrict(mute, until.Add(time.Hour)))
	if len(resp.Told) != 1 || resp.Told[0].WorldId != 11 || resp.Told[0].Profile != "main" {
		t.Errorf("told = %v", resp.Told)
	}
	w.secondPass()
	said := fmt.Sprintf("main/11 mute bob %d", until.Add(time.Hour).UnixMilli())
	w.heard(said + "; " + said)

	resp = ok(restrict(ban, until))
	if len(resp.Told) != 1 || !resp.Character.BannedUntil.AsTime().Equal(until) {
		t.Errorf("banned: %v", resp)
	}
	w.secondPass()
	w.heard("main/11 kick bob; main/11 kick bob")

	// The event is the one that a ban in the game makes.
	ev := w.events.auth[len(w.events.auth)-1]
	if r := ev.GetRestriction(); r.GetKind() != eventspb.RestrictionEvent_KIND_BAN || r.GetLifted() || r.GetUntilUnixMs() != until.UnixMilli() || r.GetStaffAccountId() != 0 ||
		ev.AccountId != bob || ev.PortalAccountId != w.bob {
		t.Errorf("event = %v", ev)
	}

	// Taken back before the second pass: the world must not get the old one.
	w.p.games.again = 100 * time.Millisecond
	ok(restrict(mute, until))
	resp = ok(restrict(mute, time.Time{}))
	if resp.Character.MutedUntil != nil {
		t.Errorf("still muted: %v", resp)
	}
	w.secondPass()
	w.heard(fmt.Sprintf("main/11 mute bob %d; main/11 mute bob 0; main/11 mute bob 0; main/11 mute bob 0", until.UnixMilli()))
	ok(restrict(ban, until))
	resp = ok(restrict(ban, time.Time{}))
	if resp.Character.BannedUntil != nil {
		t.Errorf("still banned: %v", resp)
	}
	w.secondPass()
	w.heard("main/11 kick bob") // once: by the second pass it was not banned any more
	if got := w.lastAudit(); !strings.Contains(got, "character.unban character:bob") {
		t.Errorf("audit log: %s", got)
	}

	// The friends service is down: the ban holds all the same.
	w.friends.down = true
	resp = ok(restrict(ban, until))
	if len(resp.Told) != 0 || resp.Character.BannedUntil == nil || len(resp.Character.Online) != 1 {
		t.Errorf("banned with nobody to tell: %v", resp)
	}
}

func TestStaffService_Kick(t *testing.T) {
	w := newStaffWorld(t)
	kick := func() (*staffpb.KickCharacterResponse, error) {
		return w.staff.KickCharacter(w.ctx(), &staffpb.KickCharacterRequest{CharacterId: w.character("bob"), By: w.by})
	}
	_, err := kick()
	refused(t, err, codes.FailedPrecondition, "not in the game")
	putInGame(t, w.s, "bob", "main", 10)
	if resp := done[*staffpb.KickCharacterResponse](t)(kick()); len(resp.Told) != 1 || resp.Told[0].WorldId != 10 {
		t.Errorf("told = %v", resp.Told)
	}
	w.heard("main/10 kick bob")
	w.wantAudit(fmt.Sprintf("%d character.kick character:bob by the staff portal, staff=Robin reason=said rude things", w.boss))

	before := w.lastAuditID()
	w.friends.worlds = nil
	_, err = kick()
	refused(t, err, codes.FailedPrecondition, "is not connected")
	w.friends.down = true
	_, err = kick()
	refused(t, err, codes.Unavailable, "does not answer")
	w.p.games.relays = nil
	_, err = kick()
	refused(t, err, codes.FailedPrecondition, "account.friends_server_addresses")
	if w.lastAuditID() != before {
		t.Errorf("a kick that did not happen is on record: %s", w.lastAudit())
	}
}

func names(cs []*staffpb.Character) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return strings.Join(out, " ")
}

func TestStaffService_FindCharacters(t *testing.T) {
	w := newStaffWorld(t)
	for _, name := range []string{"big_bob", "bigxbob", "bobby"} {
		if _, err := w.s.CreateCharacter(t.Context(), w.bob, name, 9); err != nil {
			t.Fatal(err)
		}
	}
	// A character of the days before accounts, or of login.auth_mode: local.
	w.exec(`INSERT INTO account (username, password) VALUES ('old_bob', 'x')`)
	search := func(q string) string {
		t.Helper()
		return names(done[*staffpb.SearchCharactersResponse](t)(w.staff.SearchCharacters(w.ctx(), &staffpb.SearchCharactersRequest{Query: q})).Characters)
	}
	for q, want := range map[string]string{
		"bob":      "bob big_bob bigxbob bobby old_bob",
		" Big Bob": "big_bob", // _ is not "any letter"
		"100%":     "",
		"zz":       "",
	} {
		if got := search(q); got != want {
			t.Errorf("search %q: %s, want %s", q, got, want)
		}
	}
	_, err := w.staff.SearchCharacters(w.ctx(), &staffpb.SearchCharactersRequest{Query: " b "})
	refused(t, err, codes.InvalidArgument, "at least 2")

	// Renamed: found by the old name, which the history goes by too.
	bob := w.character("bob")
	until := time.Now().Add(time.Hour)
	ok := done[*staffpb.RestrictCharacterResponse](t)
	ban := func(reason string) {
		t.Helper()
		ok(w.staff.RestrictCharacter(w.ctx(), &staffpb.RestrictCharacterRequest{CharacterId: bob, Kind: staffpb.Restriction_RESTRICTION_BAN, Until: timestamppb.New(until),
			By: &staffpb.By{Name: "Robin", AccountId: w.boss, Reason: reason}}))
	}
	ban("the first time")
	ban("said rude things")
	r := done[*staffpb.RenameCharacterResponse](t)(w.staff.RenameCharacter(w.ctx(), &staffpb.RenameCharacterRequest{CharacterId: bob, Name: "Nice Person", By: w.by}))
	if r.OldName != "bob" {
		t.Errorf("old name = %q", r.OldName)
	}
	w.wantAudit(fmt.Sprintf("%d character.rename account:%d by the staff portal, staff=Robin bob to nice_person reason=said rude things", w.boss, w.bob))
	if got := search("bob"); got != "big_bob bigxbob bobby nice_person old_bob" {
		t.Errorf("search: %s", got)
	}
	get := func(req *staffpb.GetCharacterRequest) *staffpb.GetCharacterResponse {
		t.Helper()
		return done[*staffpb.GetCharacterResponse](t)(w.staff.GetCharacter(w.ctx(), req))
	}
	c := get(&staffpb.GetCharacterRequest{Character: &staffpb.GetCharacterRequest_Name{Name: "Bob"}})
	if c.Character.Id != bob || c.Character.Name != "nice_person" || c.Character.AccountId != w.bob || c.Character.PublicId == "" || c.Character.BannedUntil == nil ||
		len(c.FormerNames) != 1 || c.FormerNames[0].Name != "bob" || c.FormerNames[0].HeldUntil == nil ||
		len(c.History) != 2 || c.History[0].Action != "character.ban" || c.History[0].ActorAccountId != w.boss {
		t.Errorf("nice_person: %v", c)
	}

	// Somebody else gets the name, and is not taken for the one before.
	w.exec(`UPDATE former_name SET held_until = given_up_at`)
	carol := seedVerifiedAccountWithCharacter(t, w.s, "carol@example.com", "bob")
	other := get(&staffpb.GetCharacterRequest{Character: &staffpb.GetCharacterRequest_Id{Id: w.character("bob")}})
	if other.Character.AccountId != carol || len(other.History) != 0 {
		t.Errorf("the new bob: %v", other)
	}
	list := done[*staffpb.ListRestrictedResponse](t)(w.staff.ListRestricted(w.ctx(), &staffpb.ListRestrictedRequest{Kind: staffpb.Restriction_RESTRICTION_BAN}))
	if len(list.Characters) != 1 || list.Characters[0].Character.Name != "nice_person" || !strings.Contains(list.Characters[0].Given.GetDetails(), "reason=said rude things") {
		t.Errorf("banned: %v", list)
	}
	if h := done[*staffpb.GetAccountResponse](t)(w.staff.GetAccount(w.ctx(), &staffpb.GetAccountRequest{Id: w.bob})).History; len(h) != 3 || h[0].Action != "character.rename" || h[1].Action != "character.ban" {
		t.Errorf("history of the account: %v", h)
	}

	_, err = w.staff.GetCharacter(w.ctx(), &staffpb.GetCharacterRequest{Character: &staffpb.GetCharacterRequest_Name{Name: "nobody"}})
	refused(t, err, codes.NotFound, "no such character")
	_, err = w.staff.GetCharacter(w.ctx(), &staffpb.GetCharacterRequest{})
	refused(t, err, codes.NotFound, "no such character")
	// Taken by somebody, and not in the game when it is renamed.
	rename := func(name string, block bool) error {
		_, err := w.staff.RenameCharacter(w.ctx(), &staffpb.RenameCharacterRequest{CharacterId: bob, Name: name, BlockOldName: block, By: w.by})
		return err
	}
	refused(t, rename("mod", false), codes.FailedPrecondition, "")
	refused(t, rename("much_too_long_a_name", false), codes.FailedPrecondition, "1-12 characters")
	putInGame(t, w.s, "nice_person", "main", 10)
	refused(t, rename("bobert", false), codes.FailedPrecondition, "")
	w.exec(`DELETE FROM account_login`)
	if err := rename("bobert", true); err != nil {
		t.Error(err)
	}
	if got := w.lastAudit(); !strings.Contains(got, "nice_person to bobert, the old name blocked") {
		t.Errorf("audit log: %s", got)
	}
	_, err = w.staff.RenameCharacter(w.ctx(), &staffpb.RenameCharacterRequest{CharacterId: w.character("old_bob"), Name: "new_bob", By: w.by})
	refused(t, err, codes.FailedPrecondition, "belongs to no account")
	w.p.mailWG.Wait()
	if n := w.mail.count(); n != 2 {
		t.Errorf("%d mails to the owner about two new names", n)
	}
}

func TestStaffService_Lists(t *testing.T) {
	w := newStaffWorld(t)
	until := time.Now().Add(time.Hour).UTC()
	for i := range staffPage + 5 {
		name := fmt.Sprintf("p%03d", i)
		w.exec(`INSERT INTO account (username, password, muted_until, banned_until) VALUES (?, 'x', ?, ?)`, name, until, time.Now().Add(-time.Hour).UTC())
		w.exec(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', ?, 1)`, w.character(name), 10+i%2)
	}
	w.exec(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', 10, 0)`, w.character("bob"))

	var muted, online []string
	for page := ""; ; {
		r := done[*staffpb.ListRestrictedResponse](t)(w.staff.ListRestricted(w.ctx(), &staffpb.ListRestrictedRequest{Kind: staffpb.Restriction_RESTRICTION_MUTE, PageToken: page}))
		for _, c := range r.Characters {
			muted = append(muted, c.Character.Name)
			if c.Given != nil {
				t.Errorf("%s: nobody is on record for it, and %v", c.Character.Name, c.Given)
			}
		}
		if page = r.NextPageToken; page == "" {
			break
		}
	}
	for page := ""; ; {
		r := done[*staffpb.ListOnlineResponse](t)(w.staff.ListOnline(w.ctx(), &staffpb.ListOnlineRequest{PageToken: page}))
		if r.Total != staffPage+5 {
			t.Errorf("total = %d", r.Total)
		}
		for _, c := range r.Characters {
			online = append(online, c.Name)
			if len(c.Online) != 1 || c.Online[0].Profile != "main" {
				t.Errorf("%s is on %v", c.Name, c.Online)
			}
		}
		if page = r.NextPageToken; page == "" {
			break
		}
	}
	for what, got := range map[string][]string{"muted": muted, "online": online} {
		if len(got) != staffPage+5 || !slices.IsSorted(got) || len(slices.Compact(got)) != staffPage+5 {
			t.Errorf("%s: %d characters, or not in order", what, len(got))
		}
	}
	if r := done[*staffpb.ListRestrictedResponse](t)(w.staff.ListRestricted(w.ctx(), &staffpb.ListRestrictedRequest{Kind: staffpb.Restriction_RESTRICTION_BAN})); len(r.Characters) != 0 {
		t.Errorf("a ban that is over is listed: %v", r)
	}
	_, err := w.staff.ListRestricted(w.ctx(), &staffpb.ListRestrictedRequest{})
	refused(t, err, codes.InvalidArgument, "a ban or a mute")
}

func TestStaffService_Worlds(t *testing.T) {
	w := newStaffWorld(t)
	putInGame(t, w.s, "bob", "main", 10)
	putInGame(t, w.s, "mod", "beta", 12) // went down without saying so
	r := done[*staffpb.ListWorldsResponse](t)(w.staff.ListWorlds(w.ctx(), &staffpb.ListWorldsRequest{}))
	var got []string
	for _, x := range r.Worlds {
		got = append(got, fmt.Sprintf("%s/%d %t %d", x.Profile, x.WorldId, x.Connected, x.Players))
	}
	if want := "beta/12 false 1, main/10 true 1, main/11 true 0"; strings.Join(got, ", ") != want {
		t.Errorf("worlds = %s, want %s", strings.Join(got, ", "), want)
	}

	say := func(msg string, worlds ...*staffpb.WorldId) error {
		_, err := w.staff.Broadcast(w.ctx(), &staffpb.BroadcastRequest{Message: msg, Worlds: worlds, By: &staffpb.By{Name: "Robin"}})
		return err
	}
	for _, bad := range []string{"", "  ", "two\nlines", "café", strings.Repeat("x", 201)} {
		refused(t, say(bad), codes.InvalidArgument, "on one line")
	}
	if err := say("Hello, everybody!"); err != nil {
		t.Error(err)
	}
	w.heard("main/10 say Hello, everybody!; main/11 say Hello, everybody!")
	w.wantAudit(`0 world.broadcast world:main/11 by the staff portal, staff=Robin message="Hello, everybody!"`)
	if err := say("Hi", &staffpb.WorldId{Profile: "main", WorldId: 11}, &staffpb.WorldId{Profile: "main", WorldId: 11}); err != nil {
		t.Error(err)
	}
	w.heard("main/11 say Hi")
	refused(t, say("Hi", &staffpb.WorldId{Profile: "beta", WorldId: 12}), codes.FailedPrecondition, `world 12 of profile "beta" is not connected`)

	stop := func(seconds int32, worlds ...*staffpb.WorldId) error {
		_, err := w.staff.ScheduleShutdown(w.ctx(), &staffpb.ScheduleShutdownRequest{Seconds: seconds, Worlds: worlds, By: w.by})
		return err
	}
	ten := &staffpb.WorldId{Profile: "main", WorldId: 10}
	refused(t, stop(60), codes.InvalidArgument, "name the worlds")
	refused(t, stop(-1, ten), codes.InvalidArgument, "0 to 3600")
	refused(t, stop(3601, ten), codes.InvalidArgument, "0 to 3600")
	for seconds, ticks := range map[int32]int{0: 0, 1: 2, 60: 100, 3600: 6000} {
		if err := stop(seconds, ten); err != nil {
			t.Error(err)
		}
		w.heard("main/10 stop " + strconv.Itoa(ticks))
	}
	w.friends.down = true
	refused(t, say("Hi"), codes.Unavailable, "does not answer")
	w.friends.down, w.friends.worlds = false, nil
	refused(t, say("Hi"), codes.FailedPrecondition, "no world is connected")
	w.p.games.relays = nil
	refused(t, say("Hi"), codes.FailedPrecondition, "account.friends_server_addresses")
}

func TestStaffService_Account(t *testing.T) {
	w := newStaffWorld(t)
	ctx := w.ctx()
	empty := done[*emptypb.Empty](t)
	get := func() *staffpb.GetAccountResponse {
		t.Helper()
		return done[*staffpb.GetAccountResponse](t)(w.staff.GetAccount(ctx, &staffpb.GetAccountRequest{Id: w.bob}))
	}
	session := func() {
		t.Helper()
		if err := w.s.CreateSession(t.Context(), w.bob, "hash", "203.0.113.9", "test", w.p.cfg.Session); err != nil {
			t.Fatal(err)
		}
	}
	sessions := func() (n int) {
		t.Helper()
		if err := w.s.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM portal_session`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	mailed := func(about string) {
		t.Helper()
		w.p.mailWG.Wait()
		w.mail.mu.Lock()
		defer w.mail.mu.Unlock()
		if len(w.mail.sent) != 1 || w.mail.sent[0].To != "bob@example.com" || !strings.Contains(w.mail.sent[0].Body, about) {
			t.Errorf("mail = %v, want one to bob about %q", w.mail.sent, about)
		}
		w.mail.sent = nil
	}

	found := done[*staffpb.SearchAccountsResponse](t)(w.staff.SearchAccounts(ctx, &staffpb.SearchAccountsRequest{Query: "example.com"}))
	if len(found.Accounts) != 3 {
		t.Fatalf("found %v", found)
	}
	for _, a := range found.Accounts {
		if a.Protected != (a.Id != w.bob) {
			t.Errorf("%s: protected = %t", a.Email, a.Protected)
		}
	}
	if err := w.s.LinkIdentity(t.Context(), w.bob, "discord", "42", "BobOnDiscord"); err != nil {
		t.Fatal(err)
	}
	if a := get(); a.Account.Email != "bob@example.com" || !a.Account.EmailVerified || a.TwoFactor != staffpb.TwoFactor_TWO_FACTOR_OFF || names(a.Characters) != "bob" ||
		len(a.Identities) != 1 || a.Identities[0].UserId != "42" || a.DeletionDue != nil {
		t.Errorf("bob's account: %v", a)
	}
	if a := done[*staffpb.GetAccountResponse](t)(w.staff.GetAccount(ctx, &staffpb.GetAccountRequest{Id: w.boss})); !slices.Equal(a.Groups, []string{GroupAdmin}) || !a.Account.Protected {
		t.Errorf("the administrator's: %v", a)
	}

	// Disabled: sessions end, and so does the game.
	putInGame(t, w.s, "bob", "main", 10)
	session()
	status := func(to string) error {
		_, err := w.staff.SetAccountStatus(ctx, &staffpb.SetAccountStatusRequest{AccountId: w.bob, Status: to, By: w.by})
		return err
	}
	refused(t, status("banned"), codes.InvalidArgument, "active or disabled")
	refused(t, status(StatusActive), codes.FailedPrecondition, "active already")
	if err := status(StatusDisabled); err != nil {
		t.Fatal(err)
	}
	w.secondPass()
	w.heard("main/10 kick bob; main/10 kick bob")
	if sessions() != 0 || get().Account.Status != StatusDisabled {
		t.Errorf("%d sessions, %v", sessions(), get().Account)
	}
	if err := status(StatusActive); err != nil {
		t.Fatal(err)
	}
	w.wantAudit(fmt.Sprintf("%d account.status account:%d by the staff portal, staff=Robin status=active reason=said rude things", w.boss, w.bob))

	// Two-factor login.
	reset := func() (*emptypb.Empty, error) {
		return w.staff.ResetTwoFactor(ctx, &staffpb.ResetTwoFactorRequest{AccountId: w.bob, By: w.by})
	}
	_, err := reset()
	refused(t, err, codes.FailedPrecondition, "no two-factor login")
	if err := w.s.EnableMailStep(t.Context(), w.bob, time.Now()); err != nil {
		t.Fatal(err)
	}
	if a := get(); a.TwoFactor != staffpb.TwoFactor_TWO_FACTOR_MAIL {
		t.Errorf("two-factor = %v", a.TwoFactor)
	}
	session()
	empty(reset())
	if a := get(); a.TwoFactor != staffpb.TwoFactor_TWO_FACTOR_OFF || sessions() != 0 {
		t.Errorf("two-factor = %v, %d sessions", a.TwoFactor, sessions())
	}
	mailed("An administrator of this server did it")

	// Mails with a link, which only the owner sees.
	empty(w.staff.SendPasswordReset(ctx, &staffpb.SendPasswordResetRequest{AccountId: w.bob, By: w.by}))
	mailed("/reset-password?token=")
	if got := w.lastAudit(); strings.Contains(got, "http") || !strings.Contains(got, "account.reset_password") {
		t.Errorf("audit log: %s", got)
	}
	verify := func() error {
		_, err := w.staff.SendVerification(ctx, &staffpb.SendVerificationRequest{AccountId: w.bob, By: w.by})
		return err
	}
	refused(t, verify(), codes.FailedPrecondition, "confirmed already")
	w.exec(`UPDATE portal_account SET email_verified = 0 WHERE id = ?`, w.bob)
	if err := verify(); err != nil {
		t.Error(err)
	}
	mailed("/verify-email?token=")
	if err := verify(); err != nil {
		t.Error(err)
	}
	mailed("/verify-email?token=")
	refused(t, verify(), codes.ResourceExhausted, "enough mail")
	w.p.cfg.SMTP.Host = ""
	refused(t, verify(), codes.FailedPrecondition, "sends no mail")

	// Deletion, with the owner's waiting time.
	cancel := func() error {
		_, err := w.staff.CancelAccountDeletion(ctx, &staffpb.CancelAccountDeletionRequest{AccountId: w.bob, By: w.by})
		return err
	}
	remove := func() (*staffpb.RequestAccountDeletionResponse, error) {
		return w.staff.RequestAccountDeletion(ctx, &staffpb.RequestAccountDeletionRequest{AccountId: w.bob, By: w.by})
	}
	refused(t, cancel(), codes.FailedPrecondition, "nobody has asked")
	due := done[*staffpb.RequestAccountDeletionResponse](t)(remove()).Due.AsTime()
	if wait := time.Until(due); wait < w.p.cfg.Deletion.Wait-time.Minute || wait > w.p.cfg.Deletion.Wait+time.Minute || !get().DeletionDue.AsTime().Equal(due) {
		t.Errorf("due %v", due)
	}
	mailed("")
	_, err = remove()
	refused(t, err, codes.FailedPrecondition, "already")
	if err := cancel(); err != nil || get().DeletionDue != nil {
		t.Errorf("cancelled: %v, due %v", err, get().DeletionDue)
	}
	w.p.cfg.Deletion.Wait = 0
	_, err = remove()
	refused(t, err, codes.FailedPrecondition, "account.deletion.wait")
}

// What staff wrote about somebody goes with their account; that there was a
// ban stays.
func TestStaffService_ReasonsAreForgotten(t *testing.T) {
	w := newStaffWorld(t)
	ban := func(name, reason string) {
		t.Helper()
		done[*staffpb.RestrictCharacterResponse](t)(w.staff.RestrictCharacter(w.ctx(), &staffpb.RestrictCharacterRequest{
			CharacterId: w.character(name), Kind: staffpb.Restriction_RESTRICTION_BAN, Until: timestamppb.New(time.Now().Add(time.Hour)),
			By: &staffpb.By{Name: "Robin", Reason: reason}}))
	}
	ban("bob", "bob's own words")
	done[*staffpb.RenameCharacterResponse](t)(w.staff.RenameCharacter(w.ctx(), &staffpb.RenameCharacterRequest{CharacterId: w.character("bob"), Name: "robert", By: w.by}))
	ban("robert", "more of bob's words")
	seedVerifiedAccountWithCharacter(t, w.s, "carol@example.com", "carol")
	ban("carol", "carol's words")

	if err := w.s.RequestDeletion(t.Context(), w.bob, time.Now(), time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.s.DeleteAccount(t.Context(), w.bob, time.Now().Add(time.Minute)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	entries, err := w.s.RecentAudit(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	bans := 0
	for _, e := range entries {
		if strings.Contains(e.Details, "bob") {
			t.Errorf("still there: %s %s %s", e.Action, e.Target, e.Details)
		}
		if e.Action == "character.ban" && strings.Contains(e.Details, "staff=Robin until=") {
			bans++
		}
	}
	if bans != 3 || !strings.Contains(entries[slices.IndexFunc(entries, func(e AuditEntry) bool { return e.Target == "character:carol" })].Details, "carol's words") {
		t.Errorf("%d bans on record: %v", bans, entries)
	}

	// The character's row is left, and cannot be acted on.
	_, err = w.staff.KickCharacter(w.ctx(), &staffpb.KickCharacterRequest{CharacterId: w.character("robert"), By: w.by})
	refused(t, err, codes.FailedPrecondition, "its account was deleted")
}

func TestConfig_StaffToken(t *testing.T) {
	cfg := defaultConfig(t)
	cfg.Enable, cfg.PublicURL = true, "http://portal.test"
	cfg.AdminToken = strings.Repeat("a", 40)
	cfg.InternalToken = strings.Repeat("i", 40)
	for token, says := range map[string]string{
		"": "", testStaffToken: "",
		"short":                    "at least 32 characters",
		strings.Repeat("x y ", 10): "without spaces",
		cfg.AdminToken:             "same as admin_token",
		cfg.InternalToken:          "same as internal_grpc.token",
	} {
		cfg.StaffToken = token
		err := cfg.Validate()
		if (says == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), says) {
			t.Errorf("staff_token %q: %v, want %q", token, err, says)
		}
	}
}
