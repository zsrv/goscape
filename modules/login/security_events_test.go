package login

import (
	"database/sql"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// capture installs a recording emitter for the test.
func capture(t *testing.T) *captureEmitter {
	t.Helper()
	cap := &captureEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)
	return cap
}

// Every login result is classified on purpose. A result added to the enum
// later fails here until someone decides whether it is a refusal, instead of
// being reported as "unspecified" for ever.
func TestLoginFailedReason_CoversEveryResult(t *testing.T) {
	admitted := map[loginpb.LoginResult]bool{
		loginpb.LoginResult_LOGIN_RESULT_OK:           true,
		loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER:   true,
		loginpb.LoginResult_LOGIN_RESULT_RECONNECT_OK: true,
	}
	seen := map[eventspb.LoginFailedEvent_Reason]loginpb.LoginResult{}
	for n, name := range loginpb.LoginResult_name {
		result := loginpb.LoginResult(n)
		reason, refused := loginFailedReason(result)
		switch {
		case admitted[result]:
			if refused {
				t.Errorf("%s admits the player, and is reported as a refusal", name)
			}
		case result == loginpb.LoginResult_LOGIN_RESULT_UNSPECIFIED:
			if !refused || reason != eventspb.LoginFailedEvent_REASON_UNSPECIFIED {
				t.Errorf("%s: got (%v, %v), want an unspecified refusal", name, reason, refused)
			}
		default:
			if !refused || reason == eventspb.LoginFailedEvent_REASON_UNSPECIFIED {
				t.Errorf("%s has no reason of its own: got (%v, %v)", name, reason, refused)
			}
			if other, dup := seen[reason]; dup {
				t.Errorf("%s and %s share the reason %v", name, other, reason)
			}
			seen[reason] = result
		}
	}
	// A result this binary has never heard of is still reported.
	if reason, refused := loginFailedReason(loginpb.LoginResult(9999)); !refused || reason != eventspb.LoginFailedEvent_REASON_UNSPECIFIED {
		t.Errorf("unknown result: got (%v, %v), want an unspecified refusal", reason, refused)
	}
}

// A refused login leaves one event: who (when the service knows), from
// where, and why — with the originating world's origin, as for a login.
func TestPlayerLogin_RefusalEmitsLoginFailed(t *testing.T) {
	h, _ := newTestHandler(t)
	h.cfg.AutoRegister = false
	known := insertTestAccount(t, h.db, "creduser", "rightpw")
	if _, err := h.db.ExecContext(t.Context(),
		h.db.Rebind(`INSERT INTO ipban (ip, added_by, added_on) VALUES (?, ?, ?)`),
		"10.0.0.7", "admin", "2026-01-01 00:00:00"); err != nil {
		t.Fatalf("insert ipban: %v", err)
	}

	for _, tc := range []struct {
		name        string
		username    string
		remote      string
		wantResult  loginpb.LoginResult
		wantReason  eventspb.LoginFailedEvent_Reason
		wantAccount int64
		wantIP      string
	}{
		{"wrong password", "creduser", "192.168.1.1:12345",
			loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS, eventspb.LoginFailedEvent_REASON_INVALID_CREDENTIALS, known, "192.168.1.1"},
		{"no such account", "nobody", "192.168.1.2:12345",
			loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS, eventspb.LoginFailedEvent_REASON_INVALID_CREDENTIALS, 0, "192.168.1.2"},
		{"banned address", "creduser", "10.0.0.7:12345",
			loginpb.LoginResult_LOGIN_RESULT_IP_BANNED, eventspb.LoginFailedEvent_REASON_IP_BANNED, 0, "10.0.0.7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := capture(t)
			resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
				SessionUuid: uuid.New().String(),
				NodeId:      9, Profile: "beta", Revision: 254, NodeMembers: true,
				Username: tc.username, Password: "wrongpw", Uid: 42, RemoteAddress: tc.remote,
			})
			if err != nil {
				t.Fatalf("PlayerLogin: %v", err)
			}
			if resp.Result != tc.wantResult {
				t.Fatalf("result = %v, want %v", resp.Result, tc.wantResult)
			}
			if len(cap.envelopes) != 1 {
				t.Fatalf("%d envelopes, want 1", len(cap.envelopes))
			}
			env := cap.envelopes[0]
			ev := env.GetLoginFailed()
			if ev == nil {
				t.Fatalf("the envelope is not a failed login: %v", env)
			}
			if ev.Reason != tc.wantReason || ev.Ip != tc.wantIP || ev.Uid != 42 {
				t.Errorf("event = reason %v ip %q uid %d; want %v, %q, 42", ev.Reason, ev.Ip, ev.Uid, tc.wantReason, tc.wantIP)
			}
			if env.AccountId != tc.wantAccount {
				t.Errorf("account = %d, want %d", env.AccountId, tc.wantAccount)
			}
			if env.WorldId != 9 || env.Profile != "beta" || env.Revision != 254 {
				t.Errorf("origin = world %d profile %q revision %d; want 9, beta, 254", env.WorldId, env.Profile, env.Revision)
			}
			if env.EventId == "" || env.Ts == nil || env.SchemaVersion != 1 {
				t.Errorf("envelope is missing its id, time or schema version: %v", env)
			}
		})
	}
}

// A login that is admitted leaves its login event and nothing else, and a
// request the service could not answer at all is not a refused login.
func TestPlayerLogin_OnlyRefusalsEmitLoginFailed(t *testing.T) {
	h, _ := newTestHandler(t)
	cap := capture(t)
	if _, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(),
		NodeId:      1, Profile: "main", NodeMembers: true,
		Username: "fresh", Password: "pw", Uid: 1, RemoteAddress: "192.168.1.1:1",
	}); err != nil {
		t.Fatalf("PlayerLogin: %v", err)
	}
	if len(cap.envelopes) != 1 || cap.envelopes[0].GetLogin() == nil {
		t.Fatalf("an admitted login emitted %v, want its one login event", cap.envelopes)
	}

	cap.envelopes = nil
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(),
		NodeId:      1, Profile: "main", Username: "other", Password: "pw", RemoteAddress: "192.168.1.1:1",
	}); err == nil {
		t.Fatal("PlayerLogin answered with the database closed; the test needs it to fail")
	}
	if len(cap.envelopes) != 0 {
		t.Errorf("a failed RPC was reported as a refused login: %v", cap.envelopes)
	}
}

// A ban or mute from the game leaves an event about the account restricted,
// naming the staff member's account; lifting one says so; and a name that
// belongs to nobody leaves nothing, because then nothing happened.
func TestPlayerBanAndMute_EmitRestrictionEvents(t *testing.T) {
	h, _ := newTestHandler(t)
	target := insertTestAccount(t, h.db, "target", "pw")
	staff := insertTestAccount(t, h.db, "mod1", "pw")
	cap := capture(t)

	until := time.Now().Add(48 * time.Hour).Truncate(time.Millisecond)
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{NodeId: 9, Profile: "beta", Revision: 254,
		Staff: "mod1", Username: "target", Until: timestamppb.New(until),
	}); err != nil {
		t.Fatalf("PlayerBan: %v", err)
	}
	past := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	if _, err := h.PlayerMute(t.Context(), &loginpb.PlayerMuteRequest{NodeId: 9, Profile: "beta", Revision: 254,
		Staff: "not_an_account", Username: "target", Until: timestamppb.New(past),
	}); err != nil {
		t.Fatalf("PlayerMute: %v", err)
	}
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{NodeId: 9, Profile: "beta", Revision: 254,
		Staff: "mod1", Username: "nobody", Until: timestamppb.New(until),
	}); err != nil {
		t.Fatalf("PlayerBan (unknown name): %v", err)
	}

	if len(cap.envelopes) != 2 {
		t.Fatalf("%d envelopes, want 2 (the unknown name leaves none): %v", len(cap.envelopes), cap.envelopes)
	}
	ban, mute := cap.envelopes[0], cap.envelopes[1]

	b := ban.GetRestriction()
	if b == nil {
		t.Fatalf("first envelope is not a restriction: %v", ban)
	}
	if b.Kind != eventspb.RestrictionEvent_KIND_BAN || b.Lifted || b.UntilUnixMs != until.UnixMilli() || b.StaffAccountId != staff {
		t.Errorf("ban = kind %v lifted %v until %d staff %d; want a ban, in force, until %d, by %d",
			b.Kind, b.Lifted, b.UntilUnixMs, b.StaffAccountId, until.UnixMilli(), staff)
	}
	m := mute.GetRestriction()
	if m == nil {
		t.Fatalf("second envelope is not a restriction: %v", mute)
	}
	if m.Kind != eventspb.RestrictionEvent_KIND_MUTE || !m.Lifted || m.UntilUnixMs != past.UnixMilli() || m.StaffAccountId != 0 {
		t.Errorf("mute = kind %v lifted %v until %d staff %d; want a mute, lifted, until %d, by an unknown account (0)",
			m.Kind, m.Lifted, m.UntilUnixMs, m.StaffAccountId, past.UnixMilli())
	}
	for _, env := range cap.envelopes {
		if env.AccountId != target {
			t.Errorf("account = %d, want the restricted account %d", env.AccountId, target)
		}
		// It holds everywhere; what the envelope names is where it was given.
		if env.WorldId != 9 || env.Profile != "beta" || env.Revision != 254 {
			t.Errorf("origin = world %d profile %q revision %d; want 9, beta, 254", env.WorldId, env.Profile, env.Revision)
		}
		if env.EventId == "" || env.Ts == nil || env.SchemaVersion != 1 {
			t.Errorf("envelope is missing its id, time or schema version: %v", env)
		}
	}
}

// seedOwnedCharacter makes a portal account and a character of it, the way
// the portal's character creation does, and returns (game account, portal
// account).
func seedOwnedCharacter(t *testing.T, h *handler, email, name string) (gameID, portalID int64) {
	t.Helper()
	ctx := t.Context()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.db.ExecContext(ctx, h.db.Rebind(q), args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
	      VALUES (?, 1, 'x', 'active', '2026-12-23 00:00:00', '2026-12-23 00:00:00')`, email)
	if err := h.db.QueryRowContext(ctx, h.db.Rebind(`SELECT id FROM portal_account WHERE email = ?`), email).Scan(&portalID); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO account (username, password, registration_ip) VALUES (?, '!portal-managed!', 'portal')`, name)
	if err := h.db.QueryRowContext(ctx, h.db.Rebind(`SELECT id FROM account WHERE username = ?`), name).Scan(&gameID); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO portal_character (account_id, username, game_account_id, created_at)
	      VALUES (?, ?, ?, '2026-12-23 00:00:00')`, portalID, name, gameID)
	return gameID, portalID
}

// With auth_mode: account every auth event says which portal account owns
// the character: the person, where the game account is one of their
// characters. That holds for a login that was admitted and for every
// refusal that names a character somebody owns — the account service's own
// refusals included, which answer with a result and no ids.
func TestAccountMode_EventsNameTheOwningAccount(t *testing.T) {
	h, _ := newTestHandler(t)
	h.cfg.AuthMode = AuthModeAccount
	h.cfg.AutoRegister = false
	// Two game accounts nobody owns and a first portal account, so that
	// portal ids and game ids differ and a mix-up between the two cannot
	// pass.
	insertTestAccount(t, h.db, "padding1", "pw")
	insertTestAccount(t, h.db, "padding2", "pw")
	seedOwnedCharacter(t, h, "first@example.com", "filler")
	_, otherOwner := seedOwnedCharacter(t, h, "other@example.com", "other1")
	gameID, portalID := seedOwnedCharacter(t, h, "owner@example.com", "zezima")
	altID, altOwner := seedOwnedCharacter2(t, h, portalID, "zezima_alt")
	if altOwner != portalID || gameID == portalID || otherOwner == portalID {
		t.Fatalf("seed: game %d portal %d alt owner %d other owner %d", gameID, portalID, altOwner, otherOwner)
	}

	stub := &stubAccountService{}
	h.acct = stubAccountClient(t, stub)
	var reply *loginpb.PlayerLoginResponse
	login := func(name string) *eventspb.AuthEnvelope {
		t.Helper()
		cap := capture(t)
		var err error
		reply, err = h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
			SessionUuid: uuid.New().String(),
			NodeId:      9, Profile: "beta", Revision: 254, NodeMembers: true,
			Username: name, Password: "pw", Uid: 42, RemoteAddress: "192.168.1.1:12345",
		})
		if err != nil {
			t.Fatalf("PlayerLogin(%s): %v", name, err)
		}
		if len(cap.envelopes) != 1 {
			t.Fatalf("PlayerLogin(%s): %d envelopes, want 1", name, len(cap.envelopes))
		}
		return cap.envelopes[0]
	}

	// Admitted: the account service names both ids.
	stub.resp = &accountpb.VerifyGameLoginResponse{
		Result: accountpb.VerifyResult_VERIFY_RESULT_OK, GameAccountId: gameID, PortalAccountId: portalID,
		AccountAgeDays: new(uint32(0)), DisposableEmail: true}
	env := login("zezima")
	// What it says about the account goes along; "0 days" is not "not known".
	if ev := env.GetLogin(); ev == nil || ev.AccountAgeDays == nil || *ev.AccountAgeDays != 0 || !ev.DisposableEmail || ev.DiscordAgeDays != nil {
		t.Errorf("facts of the login event: %v", ev)
	}
	if env.GetLogin() == nil || env.AccountId != gameID || env.PortalAccountId != portalID {
		t.Fatalf("login event: account %d portal %d payload %T; want %d, %d, a login", env.AccountId, env.PortalAccountId, env.Payload, gameID, portalID)
	}
	// The world is told as well: the logout event is its own to send.
	if reply.PortalAccountId != portalID {
		t.Errorf("login reply: portal account %d, want %d", reply.PortalAccountId, portalID)
	}
	// So is a world that asks on behalf of a client that reconnects. That
	// reply is built on its own path and leaves no login event.
	reply, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(),
		NodeId:      9, Profile: "beta", Revision: 254, NodeMembers: true, Reconnecting: true, HasSave: true,
		Username: "zezima", Password: "pw", Uid: 42, RemoteAddress: "192.168.1.1:12345",
	})
	if err != nil || reply.Result != loginpb.LoginResult_LOGIN_RESULT_RECONNECT_OK || reply.PortalAccountId != portalID {
		t.Errorf("reconnect reply: %v portal %d err %v; want RECONNECT_OK and %d", reply.GetResult(), reply.GetPortalAccountId(), err, portalID)
	}

	// Refused by the account service, which answers with the result alone.
	for _, tc := range []struct {
		verify accountpb.VerifyResult
		want   eventspb.LoginFailedEvent_Reason
	}{
		{accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS, eventspb.LoginFailedEvent_REASON_INVALID_CREDENTIALS},
		{accountpb.VerifyResult_VERIFY_RESULT_THROTTLED, eventspb.LoginFailedEvent_REASON_RATE_LIMITED},
		{accountpb.VerifyResult_VERIFY_RESULT_ADDRESS_UNCONFIRMED, eventspb.LoginFailedEvent_REASON_ADDRESS_UNCONFIRMED},
		{accountpb.VerifyResult_VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR, eventspb.LoginFailedEvent_REASON_STAFF_NEEDS_TWO_FACTOR},
		{accountpb.VerifyResult_VERIFY_RESULT_ACCOUNT_DISABLED, eventspb.LoginFailedEvent_REASON_ACCOUNT_DISABLED},
	} {
		stub.resp = &accountpb.VerifyGameLoginResponse{Result: tc.verify}
		env := login("zezima_alt")
		ev := env.GetLoginFailed()
		if ev == nil || ev.Reason != tc.want {
			t.Fatalf("%v: event %v, want a failed login with reason %v", tc.verify, env, tc.want)
		}
		if env.AccountId != altID || env.PortalAccountId != portalID {
			t.Errorf("%v: account %d portal %d; want the character %d and its owner %d", tc.verify, env.AccountId, env.PortalAccountId, altID, portalID)
		}
	}

	// A name that is nobody's character names nobody.
	stub.resp = &accountpb.VerifyGameLoginResponse{Result: accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS}
	env = login("nobody")
	if env.GetLoginFailed() == nil || env.AccountId != 0 || env.PortalAccountId != 0 {
		t.Errorf("unknown name: account %d portal %d, want 0 and 0", env.AccountId, env.PortalAccountId)
	}
}

// seedOwnedCharacter2 adds another character to an existing portal account.
func seedOwnedCharacter2(t *testing.T, h *handler, portalID int64, name string) (gameID, owner int64) {
	t.Helper()
	ctx := t.Context()
	if _, err := h.db.ExecContext(ctx, h.db.Rebind(
		`INSERT INTO account (username, password, registration_ip) VALUES (?, '!portal-managed!', 'portal')`), name); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRowContext(ctx, h.db.Rebind(`SELECT id FROM account WHERE username = ?`), name).Scan(&gameID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.ExecContext(ctx, h.db.Rebind(
		`INSERT INTO portal_character (account_id, username, game_account_id, created_at)
		 VALUES (?, ?, ?, '2026-12-23 00:00:00')`), portalID, name, gameID); err != nil {
		t.Fatal(err)
	}
	return gameID, portalID
}

// The default auth_mode: local does not look at the portal's tables for a
// login: its events are what they were, with no owner, even when a portal
// account happens to own a character of that name.
func TestLocalMode_LoginEventsNameNoOwner(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "localpw", "rightpw")
	h.cfg.AutoRegister = false
	seedOwnedCharacter(t, h, "first@example.com", "filler")
	gameID, _ := seedOwnedCharacter(t, h, "owner@example.com", "zezima")
	// A password the local check can refuse: the portal's placeholder is
	// not a hash.
	if _, err := h.db.ExecContext(t.Context(), h.db.Rebind(
		`UPDATE account SET password = (SELECT password FROM account WHERE username = ?) WHERE id = ?`), "localpw", gameID); err != nil {
		t.Fatal(err)
	}

	cap := capture(t)
	resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(),
		NodeId:      9, Profile: "beta", NodeMembers: true,
		Username: "zezima", Password: "wrongpw", Uid: 42, RemoteAddress: "192.168.1.1:12345",
	})
	if err != nil || resp.Result != loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS {
		t.Fatalf("PlayerLogin: %v %v", resp, err)
	}
	if len(cap.envelopes) != 1 {
		t.Fatalf("%d envelopes, want 1", len(cap.envelopes))
	}
	env := cap.envelopes[0]
	if env.GetLoginFailed() == nil || env.AccountId != gameID || env.PortalAccountId != 0 {
		t.Errorf("local mode: account %d portal %d; want %d and no owner", env.AccountId, env.PortalAccountId, gameID)
	}
}

// A ban or mute names the owner of the character it was put on. It is put
// on that character alone: the owner's other characters are not touched.
func TestRestrictionEvent_NamesTheOwnerAndStaysOnTheCharacter(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "mod1", "pw")
	insertTestAccount(t, h.db, "padding", "pw")
	seedOwnedCharacter(t, h, "first@example.com", "filler")
	gameID, portalID := seedOwnedCharacter(t, h, "owner@example.com", "zezima")
	altID, _ := seedOwnedCharacter2(t, h, portalID, "zezima_alt")
	cap := capture(t)

	until := time.Now().Add(48 * time.Hour).Truncate(time.Millisecond)
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{NodeId: 9, Profile: "beta", Revision: 254,
		Staff: "mod1", Username: "zezima", Until: timestamppb.New(until),
	}); err != nil {
		t.Fatalf("PlayerBan: %v", err)
	}
	if len(cap.envelopes) != 1 || cap.envelopes[0].GetRestriction() == nil {
		t.Fatalf("envelopes: %v", cap.envelopes)
	}
	if env := cap.envelopes[0]; env.AccountId != gameID || env.PortalAccountId != portalID {
		t.Errorf("restriction: account %d portal %d; want %d and its owner %d", env.AccountId, env.PortalAccountId, gameID, portalID)
	}
	// The ban is the character's, not the person's.
	banned := func(id int64) bool {
		var until sql.NullTime
		if err := h.db.QueryRowContext(t.Context(), h.db.Rebind(
			`SELECT banned_until FROM account WHERE id = ?`), id).Scan(&until); err != nil {
			t.Fatal(err)
		}
		return until.Valid && until.Time.After(time.Now())
	}
	if !banned(gameID) {
		t.Fatal("the character was not banned")
	}
	if banned(altID) {
		t.Fatal("a ban on one character reached the owner's other character")
	}
}
