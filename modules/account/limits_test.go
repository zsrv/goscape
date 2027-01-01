package account

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"testing"
)

// comesFrom has a client's requests come from an address of its choice, which
// the portal is told by a proxy that it trusts.
type comesFrom struct{ addr string }

func (c *comesFrom) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-For", c.addr)
	return http.DefaultTransport.RoundTrip(r)
}

func (c *comesFrom) use(p *portal, client *http.Client) {
	p.trustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	client.Transport = c
}

// One line has more IPv6 addresses than anybody can count, and is one caller.
func TestPortalLimits_CountANetwork(t *testing.T) {
	for _, c := range []struct {
		name    string
		address string // with %d for a number
		through int    // how many of 20 registrations
	}{
		{"one /64", "2001:db8:1:2::%x", registerLimit},
		{"a /64 each", "2001:db8:1:%x::1", 20},
		{"IPv4", "203.0.113.%d", 20},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := newTestPortal(t)
			srv, client := portalClient(t, p)
			from := &comesFrom{}
			from.use(p, client)
			through := 0
			for i := range 20 {
				from.addr = fmt.Sprintf(c.address, i+1)
				form := url.Values{"email": {fmt.Sprintf("p%d@example.com", i)}, "password": {"correct-horse"}, "password2": {"correct-horse"}}
				resp := postForm(t, client, srv.URL+"/register", form)
				resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusFound:
					through++
				case http.StatusTooManyRequests:
				default:
					t.Fatalf("status %d", resp.StatusCode)
				}
			}
			if through != c.through {
				t.Errorf("%d of 20 got through, want %d", through, c.through)
			}
		})
	}
}

// Nobody can have the portal fill a mailbox, from however many addresses, and
// the page does not say that there was no mail this time.
func TestPortalForgot_CountsTheMailbox(t *testing.T) {
	p, s := newTestPortal(t)
	srv, client := portalClient(t, p)
	verifiedAccount(t, s, "a@example.com")
	from := &comesFrom{}
	from.use(p, client)
	var said string
	for i := range 2 * mailLimit {
		from.addr = fmt.Sprintf("203.0.113.%d", i+1)
		resp := postForm(t, client, srv.URL+"/forgot-password", url.Values{"email": {"a@example.com"}})
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK || said != "" && body != said {
			t.Errorf("request %d: %d, and another page than before", i+1, resp.StatusCode)
		}
		said = body
	}
	p.mailWG.Wait()
	if n := p.mailer.(*recordingMailer).count(); n != mailLimit {
		t.Errorf("%d mails to one person, want %d", n, mailLimit)
	}
}

// Made-up emails cost as much work as real ones, so they are counted together.
func TestPortalLogin_CountsAllEmails(t *testing.T) {
	p, _ := newTestPortal(t)
	srv, client := portalClient(t, p)
	from := &comesFrom{addr: "203.0.113.1"}
	from.use(p, client)
	try := func(i int) int {
		t.Helper()
		resp := loginForm(t, client, srv.URL, fmt.Sprintf("p%d@example.com", i), "wrong-password")
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := range loginLimitAll {
		if got := try(i); got != http.StatusOK {
			t.Fatalf("attempt %d: %d", i+1, got)
		}
	}
	if got := try(loginLimitAll); got != http.StatusTooManyRequests {
		t.Errorf("one more: %d", got)
	}
	from.addr = "203.0.113.2"
	if got := try(loginLimitAll + 1); got != http.StatusOK {
		t.Errorf("from another address: %d", got)
	}
}
