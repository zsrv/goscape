package account

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// waysIn gives an account everything that gets somebody into it without its
// password, or is about to, and returns how many rows of it there are.
func waysIn(t *testing.T, s *Store, id int64) (left func() map[string]int) {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	for _, purpose := range []string{TokenPurposeVerifyEmail, TokenPurposeResetPassword, TokenPurposeLogin2FA} {
		if err := s.CreateToken(ctx, id, purpose, HashToken(fmt.Sprintf("%s-%d", purpose, id)), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateSession(ctx, id, HashToken(fmt.Sprintf("session-%d", id)), "192.0.2.1", "ua", defaultConfig(t).Session); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordLoginApproval(ctx, id, awayNet, "203.0.113.9", "zezima", now, time.Hour); err != nil {
		t.Fatal(err)
	}
	return func() map[string]int {
		t.Helper()
		out := map[string]int{}
		for _, table := range []string{"portal_token", "portal_session", "portal_login_approval"} {
			var n int
			if err := s.db.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM `+table+` WHERE account_id = ?`), id).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				out[table] = n
			}
		}
		return out
	}
}

// A new password, however it is set, and a new address end whatever was begun
// with the old one, and nothing of anybody else's.
func TestStore_EndsAccess(t *testing.T) {
	for name, change := range map[string]func(s *Store, id int64) error{
		"a new password": func(s *Store, id int64) error { return s.SetPassword(t.Context(), id, "new") },
		"a reset": func(s *Store, id int64) error {
			got, err := s.ResetPassword(t.Context(), HashToken(fmt.Sprintf("%s-%d", TokenPurposeResetPassword, id)), "new")
			if err == nil && got != id {
				return fmt.Errorf("of account %d, want %d", got, id)
			}
			return err
		},
		"a new address": func(s *Store, id int64) error {
			if err := s.SetPendingEmailChange(t.Context(), id, "new@example.com", HashToken("change"), time.Hour); err != nil {
				return err
			}
			_, _, _, err := s.ApplyEmailChange(t.Context(), HashToken("change"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, s := newTestPortal(t)
			id, other := verifiedAccount(t, s, "a@example.com"), verifiedAccount(t, s, "b@example.com")
			left, others := waysIn(t, s, id), waysIn(t, s, other)
			before := len(others())
			if err := change(s, id); err != nil {
				t.Fatal(err)
			}
			if got := left(); len(got) != 0 {
				t.Errorf("still there: %v", got)
			}
			if got := others(); len(got) != before {
				t.Errorf("of somebody else there is left: %v", got)
			}
		})
	}
}

// A link that is not in force changes nothing.
func TestStore_ResetPassword_NoLink(t *testing.T) {
	_, s := newTestPortal(t)
	id := verifiedAccount(t, s, "a@example.com")
	if err := s.CreateToken(t.Context(), id, TokenPurposeResetPassword, HashToken("old"), -time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateToken(t.Context(), id, TokenPurposeVerifyEmail, HashToken("other"), time.Hour); err != nil {
		t.Fatal(err)
	}
	before, _ := s.AccountByID(t.Context(), id)
	for _, raw := range []string{"old", "other", "none"} {
		if _, err := s.ResetPassword(t.Context(), HashToken(raw), "new"); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if after, _ := s.AccountByID(t.Context(), id); after.PasswordHash != before.PasswordHash {
		t.Error("the password changed")
	}
}

// Two links were mailed. The owner uses the newer one; the older, in the
// hands of whoever else reads that mailbox, is no good after it.
func TestPasswordReset_OneLinkEndsTheOthers(t *testing.T) {
	p, s := newTestPortal(t)
	mailer := p.mailer.(*recordingMailer)
	srv, c := portalClient(t, p)
	id := verifiedAccount(t, s, "a@example.com")
	var tokens []string
	for range 2 {
		postForm(t, c, srv.URL+"/forgot-password", url.Values{"email": {"a@example.com"}}).Body.Close()
		p.mailWG.Wait()
		tokens = append(tokens, strings.TrimPrefix(extractLink(t, mailer.last(t).Body, "http://portal.test/reset-password?token="), "http://portal.test/reset-password?token="))
	}
	reset := func(token, pw string) string {
		return readBody(t, postForm(t, c, srv.URL+"/reset-password", url.Values{"token": {token}, "password": {pw}, "password2": {pw}}))
	}
	reset(tokens[1], "plinth-otter-9")
	owners, err := s.AccountByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := VerifyPassword("plinth-otter-9", owners.PasswordHash); !ok {
		t.Fatal("the newer link set no password")
	}
	reset(tokens[0], "walrus-teapot-4")
	if after, _ := s.AccountByID(t.Context(), id); after.PasswordHash != owners.PasswordHash {
		t.Error("the older link set another password after it")
	}
}

// While the database does not answer nobody is told that they are logged out.
func TestLogout_ThatDidNotHappen(t *testing.T) {
	_, s, srv, c, _, raw := authedPortal(t)
	if _, err := s.db.ExecContext(t.Context(), `CREATE TRIGGER no_end BEFORE DELETE ON portal_session BEGIN SELECT RAISE(FAIL, 'no'); END`); err != nil {
		t.Skip("needs SQLite: ", err)
	}
	resp := postForm(t, c, srv.URL+"/logout", url.Values{"csrf": {csrfToken(raw)}})
	if body := readBody(t, resp); resp.StatusCode != http.StatusInternalServerError || !strings.Contains(body, "still logged in") {
		t.Errorf("answered %d %q", resp.StatusCode, body)
	}
	if len(resp.Cookies()) != 0 {
		t.Errorf("the cookie is taken away: %v", resp.Cookies())
	}
}
