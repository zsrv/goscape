package world

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	jstring "github.com/goscape/goscape-services/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/script"
)

// logouts returns the captured envelopes that carry a LogoutEvent.
func (c *captureEmitter) logouts() []*eventspb.AuthEnvelope {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*eventspb.AuthEnvelope
	for _, e := range c.authEnvs {
		if e.GetLogout() != nil {
			out = append(out, e)
		}
	}
	return out
}

func captureEvents(t *testing.T) *captureEmitter {
	t.Helper()
	cap := &captureEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)
	return cap
}

// logoutRig is a world with one player, "bob", in it.
func logoutRig(t *testing.T) (*Server, *Player, *captureEmitter) {
	t.Helper()
	s := newTestServer(t)
	s.cfg.NodeID = 7
	s.cfg.NodeProfile = "beta"
	s.currentTick = 1000
	p := registerActivePlayer(t, s, "bob", 1)
	p.accountID = 991
	p.lastConnected, p.lastResponse = s.currentTick, s.currentTick
	return s, p, captureEvents(t)
}

func wantLogout(t *testing.T, cap *captureEmitter, want eventspb.LogoutEvent_Reason) *eventspb.AuthEnvelope {
	t.Helper()
	got := cap.logouts()
	if len(got) != 1 {
		t.Fatalf("%d logout events, want 1", len(got))
	}
	if r := got[0].GetLogout().GetReason(); r != want {
		t.Fatalf("reason = %v, want %v", r, want)
	}
	return got[0]
}

func TestLogoutEvent_SaysWhoWhereAndHowLong(t *testing.T) {
	s, p, cap := logoutRig(t)
	p.portalAccountID = 17
	p.session = "4b0c7a52-3d4e-4b0e-9d63-0a3f4f0e7f11"
	p.enteredAt = time.Now().Add(-(2*time.Hour + 900*time.Millisecond))

	p.RequestLogout()
	s.processLogouts()

	env := wantLogout(t, cap, eventspb.LogoutEvent_REASON_USER_INITIATED)
	if env.AccountId != 991 || env.PortalAccountId != 17 || env.WorldId != 7 || env.Profile != "beta" || env.Revision != revision.Expected {
		t.Errorf("envelope: account %d portal %d world %d profile %q revision %d; want 991, 17, 7, beta, %d",
			env.AccountId, env.PortalAccountId, env.WorldId, env.Profile, env.Revision, revision.Expected)
	}
	if env.EventId == "" || env.SchemaVersion != 1 || time.Since(env.GetTs().AsTime()).Abs() > time.Minute {
		t.Errorf("envelope is missing its id, time or schema version: %v", env)
	}
	// Whole seconds, rounded down.
	if got := env.GetLogout().GetSessionSeconds(); got != 7200 {
		t.Errorf("session_seconds = %d, want 7200", got)
	}
	if got := env.GetLogout().GetSessionUuid(); got != p.session {
		t.Errorf("session_uuid = %q, want the login's, %q", got, p.session)
	}
}

func TestLogoutEvent_Reasons(t *testing.T) {
	tick := func(s *Server) {
		s.currentTick++
		s.processLogouts()
	}
	for _, tc := range []struct {
		name string
		do   func(t *testing.T, s *Server, p *Player)
		want eventspb.LogoutEvent_Reason
	}{
		{"idle timer from the client", func(t *testing.T, s *Server, p *Player) {
			if _, err := handleIdleTimer(p, nil); err != nil {
				t.Fatal(err)
			}
			tick(s)
		}, eventspb.LogoutEvent_REASON_IDLE_TIMEOUT},

		{"connection closed and nobody came back", func(_ *testing.T, s *Server, p *Player) {
			p.client.closeConn()
			s.currentTick += timeoutNoConnection
			p.lastResponse = s.currentTick
			s.processLogouts()
		}, eventspb.LogoutEvent_REASON_CONNECTION_LOST},

		{"connection open and silent", func(_ *testing.T, s *Server, p *Player) {
			s.currentTick += timeoutNoResponse
			p.lastConnected = s.currentTick
			s.processLogouts()
		}, eventspb.LogoutEvent_REASON_CONNECTION_LOST},

		{"kicked through the friends server", func(_ *testing.T, s *Server, _ *Player) {
			s.KickPlayer(jstring.ToBase37("bob"))
			s.drainRelayActions()
			tick(s)
		}, eventspb.LogoutEvent_REASON_KICKED},

		{"banned in game", func(_ *testing.T, s *Server, _ *Player) {
			s.notifyPlayerBan("mod", "bob", time.Now().Add(time.Hour))
			tick(s)
		}, eventspb.LogoutEvent_REASON_KICKED},

		{"a fault in the player's turn", func(_ *testing.T, s *Server, p *Player) {
			func() {
				defer recoverPlayer(p, "test", discardLogger())
				panic("boom")
			}()
			tick(s)
		}, eventspb.LogoutEvent_REASON_SERVER_ERROR},

		{"a script the engine could not finish", func(_ *testing.T, s *Server, p *Player) {
			s.cfg.NodeProduction = true
			s.runScript(brokenScript("[proc,broken]"), p, nil, script.TriggerProc, true, nil, nil)
			tick(s)
		}, eventspb.LogoutEvent_REASON_SERVER_ERROR},

		{"the world restarting", func(_ *testing.T, s *Server, p *Player) {
			p.preventLogoutUntil = s.currentTick + 1000
			s.shutdownTick = s.currentTick
			s.processLogouts()
		}, eventspb.LogoutEvent_REASON_SERVER_SHUTDOWN},

		{"the process stopping", func(_ *testing.T, s *Server, _ *Player) {
			s.saveAllOnShutdown()
		}, eventspb.LogoutEvent_REASON_SERVER_SHUTDOWN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, cap := logoutRig(t)
			tc.do(t, s, p)
			if s.registered(p) {
				t.Fatal("preflight: the player is still in the world")
			}
			wantLogout(t, cap, tc.want)
		})
	}
}

// ::kick is a third way to the same end, through the command itself.
func TestLogoutEvent_KickCommand(t *testing.T) {
	staff, cc, s := teleTestPlayer(t)
	s.cfg.NodeProduction = true
	staff.staffModLevel = 3
	go io.Copy(io.Discard, cc)
	bob := registerActivePlayer(t, s, "bob", staff.Slot()+1)
	bob.accountID = 991
	bob.lastConnected, bob.lastResponse = s.currentTick, s.currentTick
	cap := captureEvents(t)

	dispatchTeleCheat(t, staff, "kick bob")
	s.processLogouts()

	if env := wantLogout(t, cap, eventspb.LogoutEvent_REASON_KICKED); env.AccountId != 991 {
		t.Errorf("account %d was logged out, want 991", env.AccountId)
	}
}

// The reason is why the player left, not why they once asked to. Pressing
// logout in combat is refused; the player plays on, and what ends the session
// hours later is what counts. The connection's own close reason, which is
// first-wins from the moment of asking, would say "logout" here.
func TestLogoutEvent_ARefusedLogoutIsNotTheReason(t *testing.T) {
	s, p, cap := logoutRig(t)
	p.preventLogoutUntil = s.currentTick + 16
	p.RequestLogout()
	s.processLogouts()
	if !s.registered(p) || len(cap.logouts()) != 0 {
		t.Fatal("preflight: the logout was not refused")
	}

	s.currentTick += 6000
	p.lastConnected, p.lastResponse = s.currentTick, s.currentTick
	s.processLogouts()
	if !s.registered(p) {
		t.Fatal("preflight: a refused request must not come back by itself")
	}
	p.client.closeConn()
	s.currentTick += timeoutNoConnection
	s.processLogouts()

	wantLogout(t, cap, eventspb.LogoutEvent_REASON_CONNECTION_LOST)
}

// A player on the way out keeps the reason that put them there, whatever
// finds them still in the world.
func TestLogoutEvent_TheFirstReasonStays(t *testing.T) {
	s, p, cap := logoutRig(t)
	p.preventLogoutUntil = s.currentTick + 1000 // in combat: the kick has to wait
	s.KickPlayer(jstring.ToBase37("bob"))
	s.drainRelayActions()
	s.processLogouts()
	if !s.registered(p) {
		t.Fatal("preflight: the player left at once")
	}
	s.shutdownTick = s.currentTick
	s.processLogouts()

	wantLogout(t, cap, eventspb.LogoutEvent_REASON_KICKED)
}

// One stay is one event: the clock starts when the player enters the world
// and a reconnect does not restart it.
func TestLogoutEvent_OneStayAcrossAReconnect(t *testing.T) {
	s := newTestServer(t)
	cap := captureEvents(t)
	before := time.Now()
	p, _ := inWorldPlayer(t, s, "bob")
	if p.enteredAt.Before(before) || p.enteredAt.After(time.Now()) {
		t.Fatalf("enteredAt = %v, want the moment of entering the world", p.enteredAt)
	}
	p.accountID = 991
	p.enteredAt = p.enteredAt.Add(-time.Hour)

	p.client.closeConn()
	_, conn := queuedLogin(t, s, "bob", true)
	drained := drainConn(t, conn)
	s.currentTick++
	s.processLogins()
	_ = p.client.flushWrite()
	<-drained
	if s.playerInWorldByUsername("bob") != p {
		t.Fatal("preflight: the reconnect did not take over the player")
	}
	if n := len(cap.logouts()); n != 0 {
		t.Fatalf("%d logout events after a reconnect, want none", n)
	}

	p.RequestLogout()
	s.processLogouts()
	env := wantLogout(t, cap, eventspb.LogoutEvent_REASON_USER_INITIATED)
	if got := env.GetLogout().GetSessionSeconds(); got < 3600 || got > 3660 {
		t.Errorf("session_seconds = %d, want the whole hour before the reconnect counted", got)
	}
}

func TestLogoutEvent_OnlyForAPlayerWhoWasIn(t *testing.T) {
	t.Run("removed twice", func(t *testing.T) {
		s, p, cap := logoutRig(t)
		s.removePlayerOnTick(p)
		s.removePlayerOnTick(p)
		if n := len(cap.logouts()); n != 1 {
			t.Errorf("%d logout events, want 1", n)
		}
	})
	t.Run("turned away before entering", func(t *testing.T) {
		s := newTestServer(t)
		cap := captureEvents(t)
		s.shutdownTick = s.currentTick
		c, conn := queuedLogin(t, s, "bob", false)
		c.player.accountID = 991
		drained := drainConn(t, conn)
		s.processLogins()
		<-drained
		if s.playerInWorldByUsername("bob") != nil {
			t.Fatal("preflight: the player entered a world that is shutting down")
		}
		if n := len(cap.logouts()); n != 0 {
			t.Errorf("%d logout events, want none", n)
		}
	})
	t.Run("no account", func(t *testing.T) {
		s, p, cap := logoutRig(t)
		p.accountID = 0
		s.removePlayerOnTick(p)
		if n := len(cap.logouts()); n != 0 {
			t.Errorf("%d logout events for a player of no account, want none", n)
		}
	})
}

// Every place that sends a player on their way says why: loggingOut is set in
// markLoggingOut and nowhere else. A bare assignment works — the player
// leaves — and reports an unspecified reason, which nothing else would catch.
func TestLoggingOutIsOnlySetWithAReason(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	set := regexp.MustCompile(`\.loggingOut\s*=[^=]`)
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for line := range strings.SplitSeq(string(raw), "\n") {
			n++
			code, _, _ := strings.Cut(line, "//")
			if !set.MatchString(code) {
				continue
			}
			seen++
			if f != "logout_event.go" {
				t.Errorf("%s:%d sets loggingOut directly; use markLoggingOut", f, n)
			}
		}
	}
	if seen == 0 {
		t.Error("found no assignment at all: the pattern no longer matches markLoggingOut")
	}
}
