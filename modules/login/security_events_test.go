package login

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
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
				NodeId: 9, Profile: "beta", Revision: 254, NodeMembers: true,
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
		NodeId: 1, Profile: "main", NodeMembers: true,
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
		NodeId: 1, Profile: "main", Username: "other", Password: "pw", RemoteAddress: "192.168.1.1:1",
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
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{
		Staff: "mod1", Username: "target", Until: timestamppb.New(until),
	}); err != nil {
		t.Fatalf("PlayerBan: %v", err)
	}
	past := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	if _, err := h.PlayerMute(t.Context(), &loginpb.PlayerMuteRequest{
		Staff: "not_an_account", Username: "target", Until: timestamppb.New(past),
	}); err != nil {
		t.Fatalf("PlayerMute: %v", err)
	}
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{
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
		// Account-wide, and the request names no world: no world, no profile,
		// this binary's revision.
		if env.WorldId != 0 || env.Profile != "" || env.Revision != revision.Expected {
			t.Errorf("origin = world %d profile %q revision %d; want 0, empty, %d", env.WorldId, env.Profile, env.Revision, revision.Expected)
		}
		if env.EventId == "" || env.Ts == nil || env.SchemaVersion != 1 {
			t.Errorf("envelope is missing its id, time or schema version: %v", env)
		}
	}
}
