package account

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/zsrv/goscape/pkg/accountpb"
)

func TestHashing_Bound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHashing(Argon2Config{MaxConcurrent: 2})
		var mu sync.Mutex
		var busy, now, most int
		var work sync.WaitGroup
		for range 100 {
			work.Go(func() {
				leave, err := h.enter(t.Context(), webPatience)
				if err != nil {
					mu.Lock()
					busy++
					mu.Unlock()
					return
				}
				mu.Lock()
				now++
				most = max(most, now)
				mu.Unlock()
				time.Sleep(100 * time.Millisecond) // what a hash takes
				mu.Lock()
				now--
				mu.Unlock()
				leave()
				leave() // gives up no more than it had
			})
		}
		work.Wait()
		// Two at a time for two seconds; which of two things at the same
		// moment comes first is not ours to say.
		if most != 2 || busy < 58 || busy > 60 {
			t.Errorf("%d at once, %d turned away; want 2, and about 60", most, busy)
		}
		if len(h.slots) != 0 {
			t.Errorf("%d are still taken", len(h.slots))
		}
	})
}

// fill takes all the room there is to hash passwords until the returned
// function is called.
func fill(t *testing.T, h *hashing) (done func()) {
	t.Helper()
	var leaves []func()
	for range cap(h.slots) {
		leave, err := h.enter(t.Context(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		leaves = append(leaves, leave)
	}
	return func() {
		for _, leave := range leaves {
			leave()
		}
	}
}

// Whoever there is no room for is turned away, hears the same whether or not
// the address has an account, and loses nothing by it: no attempt is counted,
// and a link to set a new password stays good.
func TestPortal_TooManyPasswordsAtOnce(t *testing.T) {
	p, s := newTestPortal(t)
	srv, client := portalClient(t, p)
	id := verifiedAccount(t, s, "a@example.com")
	done := fill(t, p.hashing)
	var said []string
	for _, email := range []string{"a@example.com", "nobody@example.com"} {
		resp := loginForm(t, client, srv.URL, email, "wrong-password")
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
			t.Errorf("%s: %d, %v", email, resp.StatusCode, resp.Header)
		}
		said = append(said, readBody(t, resp))
	}
	if said[0] != said[1] {
		t.Errorf("one hears %q and the other %q", said[0], said[1])
	}
	var attempts int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM portal_login_throttle`).Scan(&attempts); err != nil || attempts != 0 {
		t.Errorf("%d attempts counted, %v", attempts, err)
	}

	raw, err := NewRawToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateToken(t.Context(), id, TokenPurposeResetPassword, HashToken(raw), time.Hour); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"token": {raw}, "password": {"another-horse-1"}, "password2": {"another-horse-1"}}
	resp := postForm(t, client, srv.URL+"/reset-password", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("reset: %d", resp.StatusCode)
	}

	// A link that there is not is no reason to wait.
	form.Set("token", "made-up")
	begun := time.Now()
	resp = postForm(t, client, srv.URL+"/reset-password", form)
	if body := readBody(t, resp); !strings.Contains(body, "invalid or expired") || time.Since(begun) > webPatience/2 {
		t.Errorf("a made-up link: %d after %v", resp.StatusCode, time.Since(begun))
	}

	done()
	form.Set("token", raw)
	resp = postForm(t, client, srv.URL+"/reset-password", form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("reset when there is room: %d", resp.StatusCode)
	}
}

func TestVerifyGameLogin_TooManyPasswordsAtOnce(t *testing.T) {
	s := openTestStore(t)
	seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
	hs := newHashing(testArgon2())
	done := fill(t, hs)
	defer done()
	c := startGuardedServer(t, Config{Argon2: testArgon2()}, s, withHashing(hs))
	_, err := c.VerifyGameLogin(t.Context(), &accountpb.VerifyGameLoginRequest{CharacterName: "zezima", Password: "x", RemoteAddress: "192.0.2.1:1"})
	if status.Code(err) != codes.Unavailable {
		t.Errorf("%v, want Unavailable", err)
	}
}
