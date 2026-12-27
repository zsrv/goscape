package account

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/clientip"
)

func TestConfig_TrustedProxiesMustBeCIDRs(t *testing.T) {
	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.PublicURL = "http://portal.test"
	cfg.TrustedProxies = []string{"10.0.0.1"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted a trusted_proxies entry that is not a CIDR")
	}
	cfg.TrustedProxies = []string{"10.0.0.1/32"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

// TestRegisterLimit_IsPerClientBehindAProxy: behind a reverse proxy every
// request has the proxy's peer address. The registration limit (5 an hour
// an address) used to be one bucket for the whole site there.
func TestRegisterLimit_IsPerClientBehindAProxy(t *testing.T) {
	p, _ := newTestPortal(t)
	p.trustedProxies, _ = clientip.ParseTrustedProxies([]string{"127.0.0.0/8", "::1/128"})
	srv, c := portalClient(t, p)

	register := func(client, email string) int {
		form := url.Values{"email": {email}, "password": {"hunter2hunter2"}, "password2": {"hunter2hunter2"}}
		form.Set("csrf", csrfFor(t, c, srv.URL+"/register"))
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/register", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", client)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := range registerLimit {
		if code := register("203.0.113.1", "a"+string(rune('0'+i))+"@example.com"); code == http.StatusTooManyRequests {
			t.Fatalf("registration %d from the first client was limited", i+1)
		}
	}
	if code := register("203.0.113.1", "over@example.com"); code != http.StatusTooManyRequests {
		t.Errorf("registration %d from the first client: status %d, want 429", registerLimit+1, code)
	}
	if code := register("203.0.113.2", "other@example.com"); code == http.StatusTooManyRequests {
		t.Error("a second client behind the same proxy was limited by the first client's registrations")
	}
}
