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
// handler. Mirrors the `/` route's wsHandler and the FastifyWebsocket options
// of Engine-TS web.ts:63-136 @1d25566c:
//
//	await fastify.register(FastifyWebsocket, {
//	    options: {
//	        maxPayload: 1600,
//	        perMessageDeflate: false,
//	        verifyClient: function (info, next) {
//	            if (Environment.web.allowedOrigin && info.req.headers.origin !== Environment.web.allowedOrigin) {
//	                next(false);
//	                return;
//	            }
//	            next(true);
//	        }
//	    }
//	});
//
// # Origin
//
// verifyClient runs before the upgrade; `next(false)` makes the ws library
// abort the handshake with 401. goscape checks its AllowedOrigins list at
// the same point and answers 401. (An older pin had the check commented
// out, and goscape's was documented as an addition; at this pin it is TS's.)
// The one difference is that goscape takes a list where TS takes a single
// origin.
//
// # Message size and compression
//
// maxPayload is MaxPayloadBytes (default 1600): a larger inbound message
// closes the connection with 1009 and none of it reaches the world (see
// wsMessageConn). perMessageDeflate: false — no compression is negotiated.
//
// # Subprotocol
//
// The web clients ask for one, "binary" (ClientStream.ts), and a browser ends a
// connection whose answer does not name one that it asked for. TS names none
// itself and leaves it to the ws library, which answers with the first that was
// asked for, whatever it is (websocket-server.js completeUpgrade).
//
// # What a WS connection may do
//
// TS dispatches each message by connection state — `if (client.state === 0)
// World.onClientData(client); else if (client.state === 2)
// OnDemand.onClientData(client);` (web.ts:108-112) — so a WS client logs
// in, plays, or switches to the on-demand protocol exactly as a TCP client
// does. There is no switch that withholds on-demand from WS connections at
// this pin. goscape hands the connection to the world's state machine,
// which treats it like any other; the `ws_ondemand` option that used to be
// declared here, and was never enforced, is gone.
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

	// verifyClient: refused before the upgrade, 401 (see doc comment above).
	if !a.originAllowed(r.Header.Get("Origin")) {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}

	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// We enforce our own origin allowlist (empty-default-allow-all to
		// mirror TS); InsecureSkipVerify disables coder/websocket's stricter
		// same-host default so the pre-upgrade gate above is authoritative.
		InsecureSkipVerify: true,
		// perMessageDeflate: false.
		CompressionMode: websocket.CompressionDisabled,
		Subprotocols:    firstSubprotocol(r),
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
	netConn.remote = remoteAddr(r, a.trustedProxies)

	// HandleConn takes ownership of netConn (including closing it) and
	// blocks for the lifetime of the connection.
	a.worldConn.HandleConn(netConn)
}

// firstSubprotocol is what the ws library answers a handshake with: the first
// subprotocol the client asks for, or none if it asks for none.
func firstSubprotocol(r *http.Request) []string {
	first, _, _ := strings.Cut(r.Header.Get("Sec-WebSocket-Protocol"), ",")
	if first = strings.TrimSpace(first); first == "" {
		return nil
	}
	return []string{first}
}

// originAllowed is TS verifyClient's test: with nothing configured any
// Origin (including none) passes; otherwise the Origin header must equal a
// configured origin exactly.
func (a *OnDemand) originAllowed(origin string) bool {
	if len(a.cfg.WebSocket.AllowedOrigins) == 0 {
		return true
	}
	return slices.Contains(a.cfg.WebSocket.AllowedOrigins, origin)
}

// wsMessageConn is the net.Conn the world reads a WebSocket client through.
// Writes, Close, the local address and the write deadline are websocket.NetConn's.
// Reads are its own, one whole message at a time, for the sake of the size
// limit:
//
// TS's ws library enforces maxPayload on the message. One that is too large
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

	// remote is the player's address if a trusted proxy is in between, else
	// nil (see remoteAddr).
	remote net.Addr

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

// RemoteAddr is the address the world bans, limits and records a login by.
func (c *wsMessageConn) RemoteAddr() net.Addr {
	if c.remote != nil {
		return c.remote
	}
	return c.Conn.RemoteAddr()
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
