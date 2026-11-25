package ondemand

import (
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// WebSocketHandler upgrades HTTP requests with `Upgrade: websocket` to a
// WebSocket and bridges binary frames into the world module's TCP connection
// handler. Mirrors the `/` route and the `websocket` block of Bun.serve in
// Engine-TS web.ts:45-191 @9aadcec4:
//
//	const upgraded = server.upgrade(req, { data: {
//	    client: new WSClientSocket(),
//	    remoteAddress: getIp(req)
//	} });
//	...
//	websocket: {
//	    maxPayloadLength: 2000,
//	    open(ws) {
//	        /* TODO: ...token and origin checks, commented out... */
//	        ws.data.client.init(ws, ws.data.remoteAddress ?? ws.remoteAddress);
//	    },
//
// # Origin allowlist
//
// PORTING-EXCEPTION (rev244-b3-ws-origin): TS 244 (9aadcec4) has the entire
// open/origin-check block commented out as a TODO (web.ts:125-154). goscape
// retains its pre-existing origin check (AllowedOrigins allowlist enforced
// before upgrade handshake) as a deliberate security improvement — the TS
// upstream TODO acknowledges this is important but defers implementation.
// The configured AllowedOrigins slice is enforced BEFORE the upgrade
// handshake. An empty slice ⇒ allow all, which is all TS does at this pin.
// A non-empty slice ⇒ the request's Origin header must exactly match one
// entry; otherwise the request is rejected with 403 before any upgrade is
// attempted. (Later pins test the origin in open(), after the upgrade, and
// drop the socket; that is not this pin's behaviour and is not ported
// here.) See docs/PORTING.md.
//
// # Client address
//
// getIp (web.ts:17-25) is the first entry of `cf-connecting-ip`, else of
// `x-forwarded-for`; with neither header TS uses the socket's own address
// (`?? ws.remoteAddress`, web.ts:156). The net.Conn handed to the world
// reports that address from RemoteAddr — it is what the login request and
// the per-address accounting read. TS itself notes that trusting the header
// is not safe when the origin is reachable directly.
//
// # Message size
//
// maxPayloadLength is MaxPayloadBytes (default 2000): a larger inbound
// message closes the connection with 1009 and none of it reaches the world
// (see wsMessageConn). No compression is negotiated.
//
// # What a WS connection may do
//
// TS dispatches each message by connection state and lets a WS client into
// the on-demand protocol (state 2) only when NODE_WS_ONDEMAND is set
// (web.ts:170-175). goscape hands the connection to the world's state
// machine, which treats it like any other; `ws_ondemand` is declared but
// not enforced (PORTING-EXCEPTION rev244-b3-ws-ondemand-gate, see
// config.go).
//
// # Fallthrough
//
// Requests without an `Upgrade: websocket` header (case-insensitive) are
// delegated to RootHandler so plain GET / requests still hit the existing
// static dispatch chain. This lets us register a single GET / route when
// the WS bridge is enabled.
//
// After upgrade, the WS connection is wrapped as a net.Conn (wsMessageConn)
// so that binary messages arrive as raw bytes — the world module's
// connection state machine reads RS2 framing off the net.Conn as if it were
// a TCP connection. HandleConn takes ownership of the wrapped net.Conn and
// blocks for the lifetime of the connection.
func (a *OnDemand) WebSocketHandler(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		a.RootHandler(w, r)
		return
	}

	// Pre-upgrade origin allowlist (see doc comment above).
	if !a.originAllowed(r.Header.Get("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}

	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// We enforce our own origin allowlist (empty-default-allow-all, as
		// TS at this pin); InsecureSkipVerify disables coder/websocket's
		// stricter same-host default so the pre-upgrade gate above is
		// authoritative.
		InsecureSkipVerify: true,
		// Bun negotiates no compression unless perMessageDeflate is set.
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		a.log.Debug("websocket upgrade failed", "err", err, "sourceIPs", a.clientIP(r))
		return
	}

	// Wrap the WebSocket as net.Conn. Binary messages flow as raw bytes; the
	// world module's per-connection state machine is unaware of the WS
	// framing. We pass context.Background() because the wrapped conn lives
	// for the duration of HandleConn (which owns close), not r.Context()
	// (which is cancelled when this handler returns per http.Hijacker docs).
	netConn := newWSMessageConn(context.Background(), wsConn, a.cfg.WebSocket.MaxPayloadBytes)
	netConn.remote = wsRemoteAddr(wsClientAddr(r))

	// HandleConn takes ownership of netConn (including closing it) and
	// blocks for the lifetime of the connection.
	a.worldConn.HandleConn(netConn)
}

// originAllowed implements the empty-default-allow-all origin policy. An
// empty AllowedOrigins slice permits any Origin (including missing); a
// non-empty slice requires exact match against the Origin header.
func (a *OnDemand) originAllowed(origin string) bool {
	if len(a.cfg.WebSocket.AllowedOrigins) == 0 {
		return true
	}
	return slices.Contains(a.cfg.WebSocket.AllowedOrigins, origin)
}

// wsClientAddr is the address TS gives the client socket:
// `getIp(req) ?? ws.remoteAddress` (web.ts:17-25, 156 @9aadcec4) — the first
// comma-separated entry of cf-connecting-ip, or failing that of
// x-forwarded-for, trimmed; with neither header (or an empty one) the
// address of the socket itself.
func wsClientAddr(r *http.Request) string {
	forwarded := r.Header.Get("cf-connecting-ip")
	if forwarded == "" {
		forwarded = r.Header.Get("x-forwarded-for")
	}
	if forwarded == "" {
		return r.RemoteAddr
	}
	first, _, _ := strings.Cut(forwarded, ",")
	return strings.TrimSpace(first)
}

// wsRemoteAddr is the net.Addr a WS connection reports for its peer.
type wsRemoteAddr string

func (a wsRemoteAddr) Network() string { return "websocket" }
func (a wsRemoteAddr) String() string  { return string(a) }

// wsMessageConn is the net.Conn the world reads a WebSocket client through.
// Writes, Close and the write deadline are websocket.NetConn's.
// Reads are its own, one whole message at a time, for the sake of the size
// limit:
//
// Bun enforces maxPayloadLength on the message. One that is too large
// is never emitted — the 'message' handler does not run for it, so no byte
// of it is buffered for World.onClientData — and the socket is closed with
// 1009. websocket.NetConn instead streams a message to its reader as it
// arrives and applies the limit as it goes: the first limit+1 bytes of an
// oversized message have already been handed over when the connection is
// closed. The world would act on them (a login block at the front of an
// oversized message would be processed). Reading the message whole
// (websocket.Conn.Read) rejects it whole.
type wsMessageConn struct {
	net.Conn
	ws *websocket.Conn

	// rest is what Read has not yet returned of the current message.
	rest []byte

	// The read deadline, as websocket.NetConn implements it: a timer that
	// cancels the context of a read in progress, or marks the next one
	// expired. A cancelled read closes the connection.
	readMu      sync.Mutex
	readCtx     context.Context
	readCancel  context.CancelFunc
	readTimer   *time.Timer
	readExpired atomic.Bool
	readEOFed   bool

	// remote, when set, is what RemoteAddr reports (see wsClientAddr);
	// websocket.NetConn has no peer address of its own.
	remote net.Addr
}

// RemoteAddr reports the client address TS would use for this connection.
func (c *wsMessageConn) RemoteAddr() net.Addr {
	if c.remote != nil {
		return c.remote
	}
	return c.Conn.RemoteAddr()
}

// newWSMessageConn wraps ws. maxPayload <= 0 means no limit.
func newWSMessageConn(ctx context.Context, ws *websocket.Conn, maxPayload int64) *wsMessageConn {
	c := &wsMessageConn{
		// NetConn sets the read limit to -1; the real one is applied below.
		Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary),
		ws:   ws,
	}
	if maxPayload > 0 {
		ws.SetReadLimit(maxPayload)
	}
	c.readCtx, c.readCancel = context.WithCancel(ctx)
	c.readTimer = time.AfterFunc(math.MaxInt64, func() {
		if !c.readMu.TryLock() {
			// A read is in progress: cancel it.
			c.readCancel()
			return
		}
		defer c.readMu.Unlock()
		// Future reads fail until the deadline is reset.
		c.readExpired.Store(true)
	})
	c.readTimer.Stop()
	return c
}

func (c *wsMessageConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	for len(c.rest) == 0 {
		if c.readExpired.Load() {
			return 0, fmt.Errorf("failed to read: %w", context.DeadlineExceeded)
		}
		if c.readEOFed {
			return 0, io.EOF
		}
		typ, data, err := c.ws.Read(c.readCtx)
		if err != nil {
			switch websocket.CloseStatus(err) {
			case websocket.StatusNormalClosure, websocket.StatusGoingAway:
				c.readEOFed = true
				return 0, io.EOF
			}
			return 0, err
		}
		if typ != websocket.MessageBinary {
			err := fmt.Errorf("unexpected frame type read (expected %v): %v", websocket.MessageBinary, typ)
			c.ws.Close(websocket.StatusUnsupportedData, err.Error())
			return 0, err
		}
		c.rest = data
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *wsMessageConn) SetReadDeadline(t time.Time) error {
	c.readExpired.Store(false)
	if t.IsZero() {
		c.readTimer.Stop()
	} else {
		c.readTimer.Reset(max(time.Until(t), 1))
	}
	return nil
}

func (c *wsMessageConn) SetDeadline(t time.Time) error {
	_ = c.Conn.SetWriteDeadline(t)
	return c.SetReadDeadline(t)
}

func (c *wsMessageConn) Close() error {
	c.readTimer.Stop()
	c.readCancel()
	return c.Conn.Close()
}
