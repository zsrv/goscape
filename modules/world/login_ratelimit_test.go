package world

// login_ratelimit_test.go pins the per-address and per-device login rate limits
// of op 16/18 and the ttlAttemptCache behind them.
//
// TS contracts, Engine-TS @ba0a2ae0:
//
//	World.ts:177-178   — TTLCache windows: address 60s, device 15s.
//	World.ts:2176-2188 — the address, before anything in the login block is
//	    looked at; gated on node.production and a threshold above 0; EVERY
//	    attempt counts; attempts >= threshold → [16] + close.
//	World.ts:2235-2246 — the device: key `${uid}@${remoteAddress}` (uid read
//	    signed, g4s); same gate, count and threshold → [16] + close.

import (
	"net"
	"testing"
	"time"

	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
)

// loginAttempt feeds one login block through handleLogin and returns the reply
// byte. The block is of another revision, so an attempt the address limit lets
// through is answered with OpClientOutOfDate.
func loginAttempt(t *testing.T, c *client, clientConn net.Conn) byte {
	t.Helper()
	c.bufferData(buildRawLoginRequest([]byte{0xff}, [9]uint32{}))

	received := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 64)
		_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
		n, _ := clientConn.Read(buf)
		received <- buf[:n]
	}()

	if err := c.handleLogin(); err != errCloseConn {
		t.Errorf("err = %v, want errCloseConn", err)
	}
	got := <-received
	if len(got) != 1 {
		t.Fatalf("reply %v, want one byte", got)
	}
	return got[0]
}

// newRatelimitedClient builds a client wired to a production-mode test
// server with the given thresholds.
func newRatelimitedClient(t *testing.T, addressLimit, deviceLimit int) (*client, net.Conn, *Server) {
	t.Helper()
	c, clientConn := newTestClient(t)
	s := newTestServer(t)
	s.cfg.NodeProduction = true
	s.cfg.NodeRatelimitAddressLogin = addressLimit
	s.cfg.NodeRatelimitDeviceLogin = deviceLimit
	c.server = s
	return c, clientConn, s
}

// TestTTLAttemptCacheSlidingWindow pins the isaacs/ttlcache subset the TS
// attempt pattern exercises: every set re-arms the FULL TTL, so the window
// slides from the LAST attempt; an expired entry restarts at 1.
func TestTTLAttemptCacheSlidingWindow(t *testing.T) {
	var now time.Time
	base := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	cache := &ttlAttemptCache{nowFn: func() time.Time { return now }}
	const ttl = 10 * time.Second

	now = base
	if got := cache.bump("k", ttl); got != 1 {
		t.Fatalf("bump 1: got %d, want 1", got)
	}
	// 9s later — inside the window → 2, and the window re-arms from here.
	now = base.Add(9 * time.Second)
	if got := cache.bump("k", ttl); got != 2 {
		t.Fatalf("bump 2 (+9s): got %d, want 2", got)
	}
	// 18s after base but only 9s after the LAST attempt → still counting.
	now = base.Add(18 * time.Second)
	if got := cache.bump("k", ttl); got != 3 {
		t.Fatalf("bump 3 (+18s): got %d, want 3 (sliding window)", got)
	}
	// 10s exactly after the last attempt — entry expired (now !< expires) → reset.
	now = base.Add(28 * time.Second)
	if got := cache.bump("k", ttl); got != 1 {
		t.Fatalf("bump after expiry: got %d, want 1", got)
	}
	// Independent keys do not interact.
	if got := cache.bump("other", ttl); got != 1 {
		t.Fatalf("bump other key: got %d, want 1", got)
	}
}

// The default threshold is 30: attempts 1 to 29 get through to the other checks,
// the 30th does not.
//
// The loop reuses one *client: sendLoginError neither closes the connection nor
// changes the state. If handleLogin ever does either on a refusal, give each
// attempt a fresh client instead.
func TestAddressLimitThirtiethAttemptRejected(t *testing.T) {
	c, clientConn, _ := newRatelimitedClient(t, 30, 5)
	for i := 1; i <= 29; i++ {
		if got, want := loginAttempt(t, c, clientConn), loginresp.OpClientOutOfDate.Opcode; got != want {
			t.Fatalf("attempt %d: reply %d, want %d", i, got, want)
		}
	}
	if got, want := loginAttempt(t, c, clientConn), loginresp.OpTooManyAttempts.Opcode; got != want {
		t.Errorf("attempt 30: reply %d, want %d", got, want)
	}
}

// The window slides: once 60 seconds have passed since the LAST attempt the
// count starts again.
func TestAddressLimitWindowExpiryResets(t *testing.T) {
	c, clientConn, s := newRatelimitedClient(t, 3, 5)
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	s.loginAddressAttempts.nowFn = func() time.Time { return now }
	attempt := func(want byte) {
		t.Helper()
		if got := loginAttempt(t, c, clientConn); got != want {
			t.Fatalf("reply %d, want %d", got, want)
		}
	}
	through, refused := loginresp.OpClientOutOfDate.Opcode, loginresp.OpTooManyAttempts.Opcode
	attempt(through)
	attempt(through)
	now = now.Add(loginAddressAttemptTTL + time.Second)
	attempt(through) // counts as the first again
	attempt(through)
	attempt(refused)
}

func TestAddressLimitGating(t *testing.T) {
	for _, tc := range []struct {
		name       string
		production bool
		limit      int
	}{{"not production", false, 3}, {"threshold 0", true, 0}} {
		c, clientConn, s := newRatelimitedClient(t, tc.limit, 5)
		s.cfg.NodeProduction = tc.production
		for i := 1; i <= 5; i++ {
			if got, want := loginAttempt(t, c, clientConn), loginresp.OpClientOutOfDate.Opcode; got != want {
				t.Fatalf("%s, attempt %d: reply %d, want %d", tc.name, i, got, want)
			}
		}
	}
}

// TestDeviceLoginLimited pins the per-device limit helper feeding the
// op-16/18 path (World.ts:2235-2246 @ba0a2ae0): keyed `${uid}@${remoteAddress}`
// with the uid rendered SIGNED (TS g4s), threshold compare is >=, the
// 15s window slides, and the gate honors production/threshold.
func TestDeviceLoginLimited(t *testing.T) {
	t.Run("fifth_attempt_limited_and_uid_keyed", func(t *testing.T) {
		c, _, s := newRatelimitedClient(t, 30, 5)
		for i := 1; i <= 4; i++ {
			if c.deviceLoginLimited(1234) {
				t.Fatalf("uid 1234 attempt %d: limited early (want attempts < 5 admitted)", i)
			}
		}
		if !c.deviceLoginLimited(1234) {
			t.Error("uid 1234 attempt 5: want limited (attempts >= 5)")
		}
		// A different uid from the same address counts independently.
		for i := 1; i <= 4; i++ {
			if c.deviceLoginLimited(99) {
				t.Fatalf("uid 99 attempt %d: limited early — key must include the uid", i)
			}
		}
		// Rejected attempts kept incrementing uid 1234's count.
		if !c.deviceLoginLimited(1234) {
			t.Error("uid 1234 attempt 6: want still limited")
		}
		// Signed key rendering: TS reads the uid via g4s, so 0xFFFFFFFF
		// renders as "-1" in the key (World.ts:2168+2173).
		c.deviceLoginLimited(0xFFFFFFFF)
		s.loginDeviceAttempts.mu.Lock()
		_, negKey := s.loginDeviceAttempts.entries["-1@pipe"]
		s.loginDeviceAttempts.mu.Unlock()
		if !negKey {
			t.Error(`uid 0xFFFFFFFF: want cache key "-1@pipe" (signed g4s rendering)`)
		}
	})
	t.Run("window_expiry_resets", func(t *testing.T) {
		c, _, s := newRatelimitedClient(t, 30, 3)
		var now time.Time
		base := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
		s.loginDeviceAttempts.nowFn = func() time.Time { return now }

		now = base
		c.deviceLoginLimited(7)
		c.deviceLoginLimited(7)
		now = base.Add(loginDeviceAttemptTTL + time.Second)
		if c.deviceLoginLimited(7) {
			t.Error("post-expiry attempt: want admitted (count reset to 1)")
		}
	})
	t.Run("gating", func(t *testing.T) {
		c, _, s := newRatelimitedClient(t, 30, 1)
		s.cfg.NodeProduction = false
		if c.deviceLoginLimited(1) {
			t.Error("non-production: want limit disabled")
		}
		s.cfg.NodeProduction = true
		s.cfg.NodeRatelimitDeviceLogin = 0
		if c.deviceLoginLimited(1) {
			t.Error("threshold 0: want limit disabled")
		}
		// No server at all (unit-test clients): disabled.
		c.server = nil
		if c.deviceLoginLimited(1) {
			t.Error("nil server: want limit disabled")
		}
	})
}
