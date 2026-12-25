package account

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	uaFirefoxLinux = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	uaPhoneSafari  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1"
)

func TestDescribeBrowser(t *testing.T) {
	for ua, want := range map[string]string{
		uaFirefoxLinux: "Firefox on Linux",
		uaPhoneSafari:  "Safari on iPhone",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/138.0.0.0 Safari/537.36":                     "Chrome on Windows",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/138.0.0.0 Safari/537.36 Edg/138.0.0.0":       "Edge on Windows",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/138.0.0.0 Safari/537.36 OPR/120.0.0.0":                 "Opera on Linux",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Safari/605.1.15":               "Safari on macOS",
		"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/28.0 Chrome/130.0.0.0 Mobile Safari/537.36": "Samsung Internet on Android",
		"Mozilla/5.0 (iPad; CPU OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/138.0.0.0 Mobile/15E148 Safari/604.1":   "Chrome on iPad",
		"curl/8.9.1":            "Unknown browser",
		"":                      "Unknown browser",
		"something for Windows": "Windows",
	} {
		if got := describeBrowser(ua); got != want {
			t.Errorf("%q: %q, want %q", ua, got, want)
		}
	}
}

// otherSession opens a session of the account beside the client's own.
func otherSession(t *testing.T, p *portal, s *Store, id int64, ip, ua string) (hash string) {
	t.Helper()
	raw, _ := NewRawToken()
	if err := s.CreateSession(t.Context(), id, HashToken(raw), ip, ua, p.cfg.Session); err != nil {
		t.Fatal(err)
	}
	return HashToken(raw)
}

func alive(t *testing.T, p *portal, s *Store, hash string) bool {
	t.Helper()
	_, err := s.SessionAccount(t.Context(), hash, p.cfg.Session)
	return err == nil
}

func TestSessions_ListAndEnd(t *testing.T) {
	p, s, srv, c, id, raw := authedPortal(t)
	phone := otherSession(t, p, s, id, "203.0.113.7", uaPhoneSafari)
	desk := otherSession(t, p, s, id, "198.51.100.4", uaFirefoxLinux)
	otherID, _ := s.CreateAccount(t.Context(), "b@example.com", "x")
	stranger := otherSession(t, p, s, otherID, "192.0.2.99", uaFirefoxLinux)

	page := func() string {
		resp, err := c.Get(srv.URL + "/settings/password")
		if err != nil {
			t.Fatal(err)
		}
		return readBody(t, resp)
	}
	body := page()
	for _, want := range []string{"Safari on iPhone", "203.0.113.7", "Firefox on Linux", "198.51.100.4", "Log out everywhere else"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not show %q", want)
		}
	}
	if strings.Contains(body, "192.0.2.99") {
		t.Fatal("the page shows another account's session")
	}
	if n := strings.Count(body, "this browser"); n != 1 {
		t.Errorf("%d sessions are called this browser", n)
	}
	for _, hash := range []string{phone, desk, HashToken(raw)} {
		if strings.Contains(body, hash) {
			t.Error("the page holds a token hash")
		}
	}
	// One button for each of the others and none for this one.
	ids := regexp.MustCompile(`name="id" value="(\d+)"`).FindAllStringSubmatch(body, -1)
	if len(ids) != 2 {
		t.Fatalf("%d sessions can be ended one by one, want 2", len(ids))
	}

	end := func(id string) *http.Response {
		resp := postForm(t, c, srv.URL+"/settings/sessions/end", url.Values{"id": {id}})
		resp.Body.Close()
		return resp
	}
	list, err := s.Sessions(t.Context(), id, HashToken(raw), p.cfg.Session)
	if err != nil || len(list) != 3 {
		t.Fatalf("sessions: %v %v", list, err)
	}
	var phoneID string
	for i, m := range ids {
		if strings.Contains(body[strings.LastIndex(body[:strings.Index(body, ids[i][0])], "<tr>"):strings.Index(body, ids[i][0])], "iPhone") {
			phoneID = m[1]
		}
	}
	if resp := end(phoneID); resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/settings/password?msg=") {
		t.Fatalf("end one: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if alive(t, p, s, phone) || !alive(t, p, s, desk) || !alive(t, p, s, HashToken(raw)) {
		t.Fatal("ending the phone's session ended another or none")
	}

	// Another account's session is out of reach, whatever number is sent.
	theirs, _ := s.Sessions(t.Context(), otherID, "", p.cfg.Session)
	end(strconv.FormatInt(theirs[0].ID, 10))
	if !alive(t, p, s, stranger) {
		t.Fatal("a session of another account was ended")
	}
	if resp := end("x"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("no number: %d", resp.StatusCode)
	}
	if a := auditActions(t, s, "account.session_end"); len(a) != 1 || a[0].Target != accountTarget(id) {
		t.Errorf("audit rows for one ended session: %+v", a)
	}

	// All the others at once.
	otherSession(t, p, s, id, "203.0.113.8", uaPhoneSafari)
	resp := postForm(t, c, srv.URL+"/settings/sessions/end-others", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("end others: %d", resp.StatusCode)
	}
	left, _ := s.Sessions(t.Context(), id, HashToken(raw), p.cfg.Session)
	if len(left) != 1 || !left[0].Current || !alive(t, p, s, stranger) {
		t.Fatalf("after ending the others: %+v", left)
	}
	if body := page(); strings.Contains(body, "Log out everywhere else") || !strings.Contains(body, "this browser") {
		t.Error("alone, the page still offers to end other sessions")
	}
}

// Both actions change something, so both want the session and its token.
func TestSessions_EndNeedsLoginAndToken(t *testing.T) {
	p, s, srv, c, id, _ := authedPortal(t)
	other := otherSession(t, p, s, id, "203.0.113.7", uaPhoneSafari)
	_, anon := portalClient(t, p)
	for _, path := range []string{"/settings/sessions/end", "/settings/sessions/end-others"} {
		resp, err := c.PostForm(srv.URL+path, url.Values{"id": {"2"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s without a csrf token: %d", path, resp.StatusCode)
		}
		resp, err = anon.PostForm(srv.URL+path, url.Values{"id": {"2"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
			t.Errorf("%s logged out: %d %q", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if !alive(t, p, s, other) {
		t.Fatal("the other session is gone")
	}
}

func TestStore_Sessions(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	id, _ := s.CreateAccount(ctx, "a@example.com", "x")
	cfg := SessionConfig{IdleTTL: time.Hour, AbsoluteTTL: 24 * time.Hour}
	for _, h := range []string{"first", "second", "idle", "old", "before"} {
		if err := s.CreateSession(ctx, id, h, "192.0.2.1", "ua", cfg); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	set := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.db.Rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	set(`UPDATE portal_session SET expires_at = ? WHERE token_hash = 'idle'`, now.Add(-time.Minute))
	set(`UPDATE portal_session SET created_at = ? WHERE token_hash = 'old'`, now.Add(-25*time.Hour))
	set(`UPDATE portal_session SET created_at = ?, last_used_at = NULL WHERE token_hash = 'before'`, now.Add(-2*time.Hour))
	set(`UPDATE portal_session SET last_used_at = ? WHERE token_hash = 'second'`, now.Add(-time.Hour))
	set(`UPDATE portal_session SET last_used_at = ? WHERE token_hash = 'first'`, now.Add(-90*time.Minute))

	// Using a session says so.
	if _, err := s.SessionAccount(ctx, "first", cfg); err != nil {
		t.Fatal(err)
	}
	list, err := s.Sessions(ctx, id, "second", cfg)
	if err != nil || len(list) != 3 {
		t.Fatalf("the idle one and the old one are over: %+v %v", list, err)
	}
	if d := time.Since(list[0].LastUsedAt); d > time.Minute || list[0].Current {
		t.Errorf("the session just used is not first: %+v", list[0])
	}
	if !list[1].Current || list[2].Current {
		t.Errorf("which session is asking: %+v", list)
	}
	// One from before the column was there goes by when it was opened.
	if !list[2].LastUsedAt.Equal(list[2].CreatedAt) || time.Since(list[2].LastUsedAt) < time.Hour {
		t.Errorf("a session with no last use: %+v", list[2])
	}
}

// What a browser says about itself is stored as text a database takes, and
// not at any length.
func TestCreateSession_UserAgentIsMadeSafe(t *testing.T) {
	s := openTestStore(t)
	id, _ := s.CreateAccount(t.Context(), "a@example.com", "x")
	cfg := SessionConfig{IdleTTL: time.Hour, AbsoluteTTL: 24 * time.Hour}
	for ua, want := range map[string]string{
		"a\xff\xfeb":                      "ab",
		strings.Repeat("x", 5000):         strings.Repeat("x", maxUserAgent),
		strings.Repeat("x", 511) + "é...": strings.Repeat("x", 511), // cut inside a character
	} {
		if err := s.CreateSession(t.Context(), id, "h", "", ua, cfg); err != nil {
			t.Fatal(err)
		}
		list, _ := s.Sessions(t.Context(), id, "", cfg)
		if len(list) != 1 || list[0].UserAgent != want {
			t.Errorf("%.20q...: stored %q", ua, list[0].UserAgent)
		}
		_ = s.DeleteSession(t.Context(), "h")
	}
}
