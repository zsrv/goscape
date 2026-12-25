package ondemand

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// The expected addresses are what Fastify's req.ip gives for the same trust
// list (@fastify/proxy-addr), but for a hop that is no address: Fastify returns
// the text.
func TestRemoteAddr(t *testing.T) {
	const proxies = "10.0.0.0/8 192.0.2.1 fd00::/8"
	for _, tc := range []struct {
		name, trust, peer string
		xff               []string
		want              string // "" is the peer's
	}{
		{"nothing trusted", "", "10.0.0.1:4000", []string{"203.0.113.9"}, ""},
		{"not from a proxy", proxies, "198.51.100.7:4000", []string{"203.0.113.9"}, ""},
		{"from a proxy", proxies, "10.0.0.1:4000", []string{"203.0.113.9"}, "203.0.113.9:4000"},
		{"from a proxy given by its address", proxies, "192.0.2.1:4000", []string{"203.0.113.9"}, "203.0.113.9:4000"},
		{"what the client wrote does not count", proxies, "10.0.0.1:4000", []string{"1.2.3.4, 203.0.113.9"}, "203.0.113.9:4000"},
		{"two proxies", proxies, "10.0.0.1:4000", []string{"1.2.3.4, 203.0.113.9 , 10.0.0.2"}, "203.0.113.9:4000"},
		{"several headers", proxies, "10.0.0.1:4000", []string{"1.2.3.4", "203.0.113.9"}, "203.0.113.9:4000"},
		{"no header", proxies, "10.0.0.1:4000", nil, ""},
		{"only proxies: the first", proxies, "10.0.0.1:4000", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3:4000"},
		{"anybody trusted: the first", "0.0.0.0/0 ::/0", "198.51.100.7:4000", []string{"1.2.3.4, 203.0.113.9"}, "1.2.3.4:4000"},
		{"no address", proxies, "10.0.0.1:4000", []string{"nonsense"}, ""},
		{"mapped IPv4", proxies, "[::ffff:10.0.0.1]:4000", []string{"::ffff:203.0.113.9"}, "203.0.113.9:4000"},
		{"IPv6", proxies, "[fd00::1]:4000", []string{"2001:db8::5"}, "[2001:db8::5]:4000"},
	} {
		trusted, err := parseTrustedProxies(strings.Fields(tc.trust))
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.peer
		for _, v := range tc.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		got := ""
		if addr := remoteAddr(r, trusted); addr != nil {
			got = addr.String()
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}

	cfg := Config{WebSocket: WebSocketConfig{TrustedProxies: []string{"proxy.example"}}}
	if err := cfg.Validate(); err == nil {
		t.Error("Validate accepted a proxy that is neither an address nor a network")
	}
}

// The world sees that address on the connection it is handed.
func TestWebSocketHandler_PlayerBehindAProxy(t *testing.T) {
	handler := newFakeConnHandler()
	a, srv := newTestOnDemand(t, WebSocketConfig{Enable: true, MaxPayloadBytes: 1600}, handler)
	a.trustedProxies, _ = parseTrustedProxies([]string{"127.0.0.1", "::1"})

	ws, _, err := websocket.Dial(t.Context(), strings.Replace(srv.URL, "http", "ws", 1)+"/", &websocket.DialOptions{
		HTTPHeader: http.Header{"X-Forwarded-For": {"203.0.113.9"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ws.Close(websocket.StatusNormalClosure, "")
	select {
	case <-handler.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection did not reach the world")
	}
	conns, _ := handler.snapshot()
	if got := conns[0].RemoteAddr().String(); !strings.HasPrefix(got, "203.0.113.9:") {
		t.Errorf("the world sees %s, want 203.0.113.9", got)
	}
}
