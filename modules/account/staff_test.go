package account

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/accountpb"
)

func setStaffLevel(t *testing.T, s *Store, name string, level int) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), s.db.Rebind(`UPDATE account SET staff_mod_level = ? WHERE username = ?`), level, name); err != nil {
		t.Fatal(err)
	}
}

// staffPortal is an account with a staff character and one of its own, both
// logged in to the game, and a browser that is logged in to the website.
func staffPortal(t *testing.T) (p *portal, s *Store, relay *fakeRelay, base string, client *http.Client, id int64) {
	t.Helper()
	p, s, srv, client, id, _ := authedPortal(t)
	relay = &fakeRelay{}
	p.games = newTestGameSessions(t, s, relay)
	for i, name := range []string{"mod_ash", "ash"} {
		if _, err := s.CreateCharacter(t.Context(), id, name, 5); err != nil {
			t.Fatal(err)
		}
		putInGame(t, s, name, "main", i+1)
	}
	setStaffLevel(t, s, "mod_ash", 1)
	return p, s, relay, srv.URL, client, id
}

// A staff character needs two-factor login on its account; the same account's
// other characters do not, and a wrong password is a wrong password.
func TestStaffCharacter_NeedsTwoFactor(t *testing.T) {
	const staffHeld = accountpb.VerifyResult_VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR
	const addr = "203.0.113.5:4000"
	p, s, _, base, client, id := staffPortal(t)
	cfg := p.cfg
	cfg.GameLogin.ConfirmNewAddress = ConfirmOff
	game := startBufconnServer(t, cfg, s)
	page := func() string {
		t.Helper()
		resp, err := client.Get(base + "/dashboard")
		if err != nil {
			t.Fatal(err)
		}
		return readBody(t, resp)
	}
	const notice = "a staff character can log in to the game only while"

	if got := tryGameLogin(t, game, "mod_ash", "hunter22!", addr); got != staffHeld {
		t.Errorf("staff without two-factor login: %v", got)
	}
	if got := tryGameLogin(t, game, "ash", "hunter22!", addr); got != gameOK {
		t.Errorf("the account's own character: %v", got)
	}
	if got := tryGameLogin(t, game, "mod_ash", "wrong", addr); got != accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS {
		t.Errorf("wrong password: %v, which says the character is staff", got)
	}
	if body := page(); !strings.Contains(body, "<strong>mod_ash</strong>") || strings.Contains(body, "<strong>ash</strong>") || !strings.Contains(body, notice) {
		t.Errorf("the dashboard does not say why: %q", body)
	}
	// A setup that was begun and not confirmed is not two-factor login.
	if err := s.SetPendingTwoFactor(t.Context(), id, "x"); err != nil {
		t.Fatal(err)
	}
	if got := tryGameLogin(t, game, "mod_ash", "hunter22!", addr); got != staffHeld {
		t.Errorf("with an unfinished setup: %v", got)
	}

	// The rule can be switched off.
	off := cfg
	off.TwoFactor.StaffRequired = false
	if got := tryGameLogin(t, startBufconnServer(t, off, s), "mod_ash", "hunter22!", addr); got != gameOK {
		t.Errorf("with staff_required off: %v", got)
	}

	enableTwoFactor(t, p, s, id)
	if got := tryGameLogin(t, game, "mod_ash", "hunter22!", addr); got != gameOK {
		t.Errorf("with two-factor login: %v", got)
	}
	if strings.Contains(page(), notice) {
		t.Error("the dashboard still asks for two-factor login")
	}
}

// With places to approve as well, the staff rule is the first to answer: a
// request nobody could approve would only send the owner a useless mail.
func TestStaffCharacter_LeavesNoApprovalRequest(t *testing.T) {
	p, s, _, _, _, id := staffPortal(t)
	cfg := p.cfg
	cfg.SMTP.Host = "mail.test"
	cfg.GameLogin.ConfirmNewAddress = ConfirmAll
	if got := tryGameLogin(t, startBufconnServer(t, cfg, s), "mod_ash", "hunter22!", "203.0.113.5:4000"); got != accountpb.VerifyResult_VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR {
		t.Errorf("result: %v", got)
	}
	if n := pendingNetworks(t, s, id); len(n) != 0 {
		t.Errorf("requests left: %v", n)
	}
}

// Turning two-factor login off takes the staff character out of the game, and
// only that one; so does an admin's turning it off.
func TestStaffCharacter_LeavesTheGameWithTwoFactor(t *testing.T) {
	for _, tc := range []struct {
		name     string
		required bool
	}{{"required", true}, {"not required", false}} {
		t.Run(tc.name, func(t *testing.T) {
			p, s, relay, base, client, id := staffPortal(t)
			p.cfg.TwoFactor.StaffRequired = tc.required
			f := enableTwoFactor(t, p, s, id)
			resp := postForm(t, client, base+"/settings/2fa/disable", url.Values{"current": {"hunter22!"}, "code": {f.code()}})
			resp.Body.Close()
			if on, _ := s.TwoFactorEnabled(t.Context(), id); on {
				t.Fatalf("two-factor login is still on: %d", resp.StatusCode)
			}
			if tc.required {
				eventually(t, "the staff character is asked to leave", func() bool { return slices.Contains(relay.kicked(), "1:mod_ash") })
			}
			time.Sleep(5 * p.games.again) // both sweeps
			for _, kicked := range relay.kicked() {
				if kicked != "1:mod_ash" || !tc.required {
					t.Errorf("kicked %s", kicked)
				}
			}
		})
	}
	t.Run("by an admin", func(t *testing.T) {
		p, s, srv, client, raw := adminPortal(t)
		relay := &fakeRelay{}
		p.games = newTestGameSessions(t, s, relay)
		id := seedVerifiedAccountWithCharacter(t, s, "mod@example.com", "mod_ash")
		setStaffLevel(t, s, "mod_ash", 3)
		putInGame(t, s, "mod_ash", "main", 1)
		enableTwoFactor(t, p, s, id)
		resp := postForm(t, client, srv.URL+"/admin/accounts/"+strconv.FormatInt(id, 10)+"/reset-2fa", url.Values{"csrf": {csrfToken(raw)}})
		resp.Body.Close()
		eventually(t, "the staff character is asked to leave", func() bool { return slices.Contains(relay.kicked(), "1:mod_ash") })
	})
}
