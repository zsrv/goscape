package world

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/io/packet"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/tapper"
	applog "github.com/zsrv/goscape/pkg/util/log"
)

// errCloseConn signals that the connection should be closed cleanly after a
// handled rejection (e.g. wrong revision, invalid credentials). It is not a
// real I/O error and should not be logged as one.
var errCloseConn = errors.New("close connection")

// maxClientInBufSize caps the incoming buffer to match the client's own limit,
// preventing unbounded memory growth from a misbehaving or malicious client.
const maxClientInBufSize = 65535

type ClientState int

const (
	ClientStateClosed ClientState = -1
	ClientStateLogin  ClientState = 0
	ClientStateGame   ClientState = 1
	// ClientStateOndemand marks a connection that has completed the op-15
	// handshake and is now serving OnDemand cache requests.
	// TS uses literal 2 for this state (TcpServer.ts:35-37, client.state===2
	// check; World.ts:2241: client.state = 2). Value must match TS exactly.
	ClientStateOndemand ClientState = 2
)

type client struct {
	conn      net.Conn
	log       *slog.Logger
	bufr      *bufio.Reader
	bufw      *bufio.Writer
	in        *packet.Packet
	inMu      sync.Mutex // guards in, opcode, waiting between reader goroutine and tick goroutine
	player    *Player    // nil until queueLogin; owned exclusively by tick goroutine after login
	encryptor *io2.Isaac
	decryptor *io2.Isaac
	server    *Server
	state     ClientState
	opcode    int
	waiting   int
	// loginSeed is the seed handed out on login op 14, nil when there is none
	// to use: it is taken by the login attempt that follows (TS
	// ClientSocket.loginSeed).
	loginSeed *[2]uint32
	// staffModLevel is the moderator/admin tier set from the login server's
	// gRPC response (server.go:546 — resp.GetStaffModLevel()). Copied onto
	// Player at newPlayer(). Read by handleClientCheat for the staff-only
	// command gates (::tele, ::getcoord) and by Chat for the rights byte.
	staffModLevel int32
	members       bool
	// mutedUntil is the account's mute deadline from the login response
	// (zero when not muted). Copied onto Player.mutedUntil at newPlayer(),
	// mirroring TS World.ts:1919 `player.muted_until = muted_until ? new
	// Date(muted_until) : null`.
	mutedUntil time.Time
	// username is the safe-form ("snake_case") account name from the RS2 login
	// packet, set after successful login at server.go's login handler. Copied
	// onto Player.username at newPlayer(); also drives Player.username37 (the
	// base37-long encoding consumed by the appearance buffer's name field).
	username string
	// lowMemory carries the client's low-memory capability bit from the
	// RS2 login packet (LoginRequest.LowMemory, parsed at server.go's
	// req.UnmarshalBinary). Copied onto Player at newPlayer(). Read by
	// script opcodes that trigger client audio loads (MIDI_SONG, MIDI_JINGLE).
	lowMemory bool
	// reconnecting carries whether the client used OpReqGameReconnect (opcode 18)
	// vs. OpReqInitGameConnection (opcode 16). Set at server.go's login-opcode
	// branch. Copied onto Player at newPlayer(). Read by buildArea.ShouldRebuild
	// to skip a full rebuild on actual reconnects.
	reconnecting bool
	// reconnectHasSave is what this world told the login server in the
	// PlayerLogin request's has_save: the reconnect was for a player who was
	// in the world at that moment, so no save was asked for or returned.
	reconnectHasSave bool
	// savePayload is the optional SAV bytes returned by the login server
	// on PlayerLogin (resp.GetSave()). Read once by processLogins on the
	// tick goroutine to populate the freshly-constructed Player via
	// LoadSave. Nil for fresh accounts; arbitrary length for returning
	// players.
	savePayload []byte
	// sessionUUID is the per-login session correlation key returned by
	// the login server's PlayerLogin RPC (resp.GetSessionUuid()). Copied
	// onto Player.session at newPlayer(). Empty for paths that bypass
	// the login bridge (standalone world, unit tests); tick.go's
	// "headless" fallback then applies. Slice 7 of friends-server bridge
	// arc.
	sessionUUID string
	// accountID is the persistent DB account.id returned by the login
	// server's PlayerLogin RPC (resp.GetAccountId(), int32 on the wire).
	// Widened to int64 to match the eventspb AccountId field across all
	// telemetry envelopes. Copied onto Player.accountID at newPlayer();
	// the world emits 0 for connections that bypass the login bridge
	// (unit tests, standalone world). NAI-Phase2 backfill.
	accountID int64
	// portalAccountID is the portal account that owns the character, from
	// the same reply; 0 with login.auth_mode: local. Copied onto Player for
	// the logout event and read by nothing else.
	portalAccountID int64
	// hopRemainingMs is the hop-timer cooldown remainder (milliseconds)
	// from the login server's PlayerLogin response, cached by
	// callPlayerLoginRPC ONLY when result == LOGIN_RESULT_HOP_TIMER
	// (rev-254 A4). Consumed once by handleLogin's reject dispatch to
	// render the 2-byte [21, min(255, remaining/1000)] wire reply
	// (sendLoginHopTimer). Always > 0 when set — the login server only
	// emits HOP_TIMER when remaining > 0 (TS LoginServer.ts:334).
	hopRemainingMs int64
	// tap is the seam handle owned by the tapper dskit module;
	// nil on tests that construct a client without a Server. Tap calls are
	// always gated on (c.tap != nil && c.sessionID != "").
	tap tapper.Tapper
	// sessionID is the key the recording of this session is stored under:
	// sessionUUID, if the login service gave one. Empty while nothing is
	// recorded, and again after SessionEnded.
	sessionID string
	// connID is the stable per-connection identity used as the OnDemand
	// clientQueue key + round-robin entry (ondemand.go). Minted once at
	// newClient and immutable thereafter — survives the many transient
	// clientODAdapter values created per onClientData call. Mirrors the
	// TS OnDemandThread clientId (TcpServer assigns a per-socket id).
	connID string
	// teardownRefs counts the goroutines that may still touch this
	// client's pooled buffers: the conn goroutine (always, from
	// newClient) and the tick goroutine (from successful login in
	// queueLogin until removePlayerOnTick). The last owner out
	// returns the buffers to their pools — releasing on the conn
	// goroutine alone recycled bufw into a NEW connection while the
	// tick was still flushing the old player's frames into it
	// (arch-28.4b).
	//
	// The refcount models those two owners (conn + tick) plus the OnDemand
	// pump goroutine (onDemand.serveClient → clientODAdapter.send), which
	// participates transiently: tryRef/dropRef bracket each send instead of
	// holding a standing ref like conn/tick. This closes the arch-28
	// residual where a pure-OnDemand connection's in-flight pump send could
	// race the conn goroutine's defer pool-returning the buffers
	// (arch-29.1 — see PORTING.md Arc 31).
	teardownRefs atomic.Int32
	connRefOnce  sync.Once
	tickRefOnce  sync.Once
	// closeReason records WHY this connection is ending. The goroutine that
	// decides to end it writes the reason; handleTCPConn's teardown defer
	// reads it and hands it to the tap. Zero means "nobody decided", which
	// reports as tapper.CloseReasonDisconnect.
	//
	// Every writer today runs on the TICK goroutine (processLogouts' two
	// timeout branches, the ::kick and RELAY_KICK arms, processShutdown,
	// recoverPlayer, handlePlayerScriptError, RequestLogout, and readPacket's
	// protocol rejections) while the reader is the CONNECTION goroutine, so
	// the field has to be synchronised. It holds a small code rather than the
	// pkg/tapper string because a string header is two words and cannot be
	// stored atomically, and because the write sits on paths that must not
	// allocate. An atomic word is also what client already uses for its other
	// cross-goroutine field (teardownRefs), so this adds no lock and no lock
	// ordering to reason about.
	//
	// Written at most once — first reason wins, via CompareAndSwap from
	// unset. The decision that STARTED the teardown is the one that explains
	// it; the socket error that follows as the peer goes away must not
	// overwrite it.
	closeReason atomic.Uint32
	// outPos is TS `client.out.pos` as it stands between writes: the framed
	// size of the packet LAST written to this client (TS reuses one output
	// buffer per client and rewinds it for every packet, NetworkPlayer.ts:
	// 201-203 @1d25566c). NetworkPlayer.updatePlayers/updateNpcs pass it to
	// rsbuf (NetworkPlayer.ts:287,291), which starts the info packet's
	// 4997-byte budget that many bytes down. Tick goroutine only.
	outPos int
	// disconnected is set once this connection is closed, by whichever side
	// closes it: the connection goroutine when the socket goes away, or the
	// tick when it closes the connection itself (logout, kick, reject). It is
	// goscape's form of TS swapping `player.client` for a NullClientSocket on
	// the socket 'close' event (TcpServer.ts:43-51 @1d25566c), and
	// client.connected() is TS isClientConnected (NetworkPlayer.ts:398-400).
	//
	// A player whose socket has closed is NOT removed: they stay in the world
	// until the ordinary logout rules let them go, or until a reconnect hands
	// their session a new client (Server.processLogins).
	disconnected atomic.Bool
	// adopted is set when a reconnect hands this connection to a player who
	// was already in the world (Server.reconnectPlayer). From then on the
	// connection always counts as connected, even after its socket has
	// closed — see connected().
	adopted atomic.Bool
	// out is the asynchronous socket writer that bufw drains into
	// (SEC1 M-2). Nothing but out's own goroutine calls conn.Write, so a
	// stalled peer can no longer hold the tick goroutine inside a socket
	// write. Nil only for clients built by hand in tests that never went
	// through newClient; closeConn tolerates that.
	out *outboundWriter
}

func newClient(conn net.Conn, writeTimeout time.Duration /*server *World,*/, logger *slog.Logger) *client {
	// SEC1 M-2: bufw flushes into the outbound writer, not straight into
	// the socket, so no flush on the tick goroutine can block on the peer.
	out := newOutboundWriter(conn, writeTimeout, logger)
	c := &client{
		log: logger,

		//server: server,
		conn: conn,
		bufr: getBufioReader64k(conn), // Wrap the connection with a buffered reader
		bufw: getBufioWriter64k(out),  // Wrap the outbound writer with a buffered writer
		out:  out,

		in: packet.Alloc(65536),

		state: ClientStateLogin,

		opcode: -1,

		connID: uuid.New().String(),
	}
	// The conn goroutine is always an owner of the pooled buffers, from
	// construction until its handleTCPConn defer runs (arch-28.4b).
	c.teardownRefs.Store(1)
	return c
}

// dropRef releases one buffer owner; the last one returns the pooled
// buffers. Callers use dropConnRef/dropTickRef (idempotent per side).
func (c *client) dropRef() {
	if c.teardownRefs.Add(-1) == 0 {
		c.in.Release()
		putBufioReader64k(c.bufr)
		putBufioWriter64k(c.bufw)
	}
}

// dropConnRef releases the conn goroutine's ref on the pooled buffers.
// Idempotent — safe to call more than once for the same client.
func (c *client) dropConnRef() { c.connRefOnce.Do(c.dropRef) }

// dropTickRef releases the tick goroutine's ref on the pooled buffers.
// Idempotent — safe to call more than once for the same client (the idle-
// logout and disconnect paths can both land on the same player).
func (c *client) dropTickRef() { c.tickRefOnce.Do(c.dropRef) }

// tryRef acquires a transient buffer reference iff the client is still
// live (refcount > 0). The OnDemand pump takes one around each send so
// dropRef's pool return can never race an in-flight frame flush. CAS
// loop: a plain Add would resurrect a client whose buffers were already
// returned.
func (c *client) tryRef() bool {
	for {
		v := c.teardownRefs.Load()
		if v <= 0 {
			return false
		}
		if c.teardownRefs.CompareAndSwap(v, v+1) {
			return true
		}
	}
}

// closeReasonCode enumerates the reasons a connection can end. It exists so
// the reason fits in one atomic word (see client.closeReason); the wire value
// a consumer sees is the pkg/tapper sentinel this maps to.
type closeReasonCode uint32

const (
	closeReasonCodeUnset closeReasonCode = iota
	closeReasonCodeLogout
	closeReasonCodeTimeout
	closeReasonCodeKick
	closeReasonCodeProtocol
	closeReasonCodeShutdown
	closeReasonCodeCrash
)

// tapperCloseReasons maps each code to the sentinel the tap carries. Indexed
// by closeReasonCode, so the order must match the constants above; the unset
// slot deliberately reports a disconnect.
var tapperCloseReasons = [...]string{
	closeReasonCodeUnset:    tapper.CloseReasonDisconnect,
	closeReasonCodeLogout:   tapper.CloseReasonLogout,
	closeReasonCodeTimeout:  tapper.CloseReasonTimeout,
	closeReasonCodeKick:     tapper.CloseReasonKick,
	closeReasonCodeProtocol: tapper.CloseReasonProtocol,
	closeReasonCodeShutdown: tapper.CloseReasonShutdown,
	closeReasonCodeCrash:    tapper.CloseReasonCrash,
}

// setCloseReason records why this connection is ending, keeping the FIRST
// reason offered. Cheap enough (one CAS, no allocation) to sit on the packet
// read path.
func (c *client) setCloseReason(code closeReasonCode) {
	c.closeReason.CompareAndSwap(uint32(closeReasonCodeUnset), uint32(code))
}

// tapCloseReason is the pkg/tapper sentinel for the recorded reason, or
// CloseReasonDisconnect when nothing recorded one.
func (c *client) tapCloseReason() string {
	code := c.closeReason.Load()
	if code >= uint32(len(tapperCloseReasons)) {
		return tapper.CloseReasonDisconnect
	}
	return tapperCloseReasons[code]
}

// maxRejectedTapBytes caps how much of a rejected inbound frame the tap
// records. The signal is the opcode itself — a consumer will not find it in
// that revision's packet table — so a little context is enough, and whatever
// else is buffered behind it may belong to another frame entirely.
const maxRejectedTapBytes = 64

// tapRejectedInbound records the inbound packet the server is about to close
// the connection over: the DECRYPTED opcode, and the payload bytes that are
// ALREADY buffered behind it, capped at maxRejectedTapBytes.
//
// It never waits for more bytes — the connection is ending — and it never
// allocates: buf aliases the connection's own buffer, and copying it is the
// Tapper implementation's job (see the contract in pkg/tapper). Guarded on
// Enabled() so an untapped build pays one interface call and nothing else,
// and it never logs the bytes.
func (c *client) tapRejectedInbound(accountID int64, opcode int, buf []byte) {
	if c.tap == nil || !c.tap.Enabled() {
		return
	}
	c.tap.Tap(accountID, c.sessionID, tapper.DirIn, uint8(opcode),
		buf[:min(len(buf), maxRejectedTapBytes)], time.Now())
}

// reportSessionEnded tells the tap this connection's session is over, with the
// reason whoever ended it recorded. Clearing sessionID makes it a no-op on a
// second call, so a session is reported exactly once.
func (c *client) reportSessionEnded(ts time.Time) {
	if c.tap == nil || c.sessionID == "" {
		return
	}
	c.tap.SessionEnded(c.accountID, c.sessionID, ts, c.tapCloseReason())
	c.sessionID = ""
}

// bufferData appends data to the incoming buffer, returning false and discarding
// the data if it would exceed maxClientInBufSize.
func (c *client) bufferData(data []byte) bool {
	if c.in.Len()+len(data) > maxClientInBufSize {
		return false
	}
	c.in.Write(data)
	return true
}

func (c *client) write(data []byte) {
	// TODO: return error?
	c.bufw.Write(data)
	applog.Trace(c.log, "sent data", "opcode", c.opcode, "num_bytes", len(data), "data", fmt.Sprintf("%v", data))
}

// flushWrite hands bufw's bytes to the outbound writer. Never blocks on
// the socket (SEC1 M-2): the writer goroutine owns write deadlines, so
// the only errors here are "queue overflowed" and "already closed".
func (c *client) flushWrite() error {
	return c.bufw.Flush()
}

// flushWriteOrClose flushes the buffered writer; on failure it closes the
// conn so the reader goroutine exits and tears the connection down through
// the normal disconnect path (TS: socket error event → close). bufio's
// error is sticky, so without the close a dead connection lingered,
// silently receiving nothing, until the read-side timeout.
//
// Since SEC1 M-2 a socket write failure surfaces asynchronously — the
// writer goroutine closes the conn itself and marks the writer failed, so
// the *next* flush is the one that reports it here. Either way the
// connection ends up closed and the read loop tears it down.
func (c *client) flushWriteOrClose() {
	if err := c.flushWrite(); err != nil {
		c.closeConn()
	}
}

// closeConn is the one way to close a client's connection: it stops new
// writes, drains already-flushed frames (bounded by writeTimeout) and
// then closes the socket, so a logout byte flushed just before close is
// still delivered (DEVIATION SEC1-D3, see outbound.go). Idempotent and
// safe from any goroutine; it never blocks on the network. The reader
// goroutine unblocks when the socket finally closes and runs the normal
// teardown.
//
// Writer goroutines are deliberately NOT tracked by tcpWg: at shutdown
// Server.Shutdown calls closeLiveConns first, which hard-closes every
// socket, so each writer fails its next write (or its drain) and exits
// promptly on its own rather than holding the wait group open for one
// write timeout per connection.
// DEVIATION SYNC289-D1: Engine-TS 8139461a deleted the 1000 ms setTimeout
// that TcpClientSocket.close / WSClientSocket.close used to wait out before
// ending the socket (TcpClientSocket.ts:20 @1d25566c). goscape does NOT
// follow. That timeout was a crude stand-in for the flush guarantee the
// SEC1-D3 bounded outbound writer provides properly: Close hands the socket
// to the drain path rather than cutting it, so a final packet still lands.
// Adopting the TS shape would reintroduce the truncated-final-packet bug
// SEC1-D3 fixed. See docs/PORTING.md, rev-274 engine sync entry.
func (c *client) closeConn() {
	c.disconnected.Store(true)
	if c.out != nil {
		c.out.Close()
		return
	}
	_ = c.conn.Close()
}

// shouldFlushOnTeardown reports whether handleTCPConn's teardown defer
// should flush c.bufw before closing the connection. Pure extraction of
// arch-29.1's flush-skip decision (server.go's teardown defer) so it can be
// pinned directly, independent of driving a real op-15 handshake through
// the full HandleConn path.
//
// True only for a pre-login connection (c.player == nil) that never
// transitioned to ClientStateOndemand: this goroutine is the sole writer
// of c.bufw in that case, so any pending login reply is worth flushing.
//
// False once a player exists — the tick goroutine co-owns bufw/c.in at
// that point, and flushing here would race the tick's own flushWrite; the
// caller's c.player != nil branch leaves the buffers to the tick and never
// calls this method. Also false for an
// OnDemand connection: the pump goroutine co-owns bufw via transient refs
// (arch-29.1), and every OnDemand write (op-15's own reply, and every
// clientODAdapter.send) already pairs with its own immediate flushWrite,
// so there is never anything pending to flush at teardown.
func (c *client) shouldFlushOnTeardown() bool {
	return c.player == nil && c.state != ClientStateOndemand
}

// connected reports whether this connection is still open — TS
// isClientConnected (NetworkPlayer.ts:398-400 @1d25566c). Safe from any
// goroutine.
//
// A connection that was handed to an in-world player by a reconnect stays
// "connected" for good. In Engine-TS a socket's close event detaches the
// socket from `client.player` (TcpServer.ts:47-50), and `client.player` is
// the NetworkPlayer that was CONSTRUCTED with that socket
// (NetworkPlayer.ts:47-53). For a reconnect that is the provisional player
// processLogins throws away after `other.client = player.client`
// (World.ts:839-843): nothing ever points the new socket back at `other`. So
// when a reconnected player's socket closes, the player in the world keeps
// the dead TcpClientSocket, isClientConnected stays true, decodeIn goes on
// refreshing lastConnected every tick, and the 50-tick no-connection logout
// never starts. The player is only let go by the 100-tick no-RESPONSE
// timeout (a forced logout, World.ts:744-747) — or by another reconnect.
// Reproduced; see TestReconnectedPlayerSocketCloseGoesUnnoticed.
func (c *client) connected() bool {
	return c != nil && (c.adopted.Load() || !c.disconnected.Load())
}

// queueLogin hands a session the login server accepted to the tick and
// transitions the connection to ClientStateGame. It writes NOTHING to the
// socket: as in TS, where onLoginMessage only does `this.newPlayers.add(
// player); client.state = 1` (World.ts:1943-1944 @1d25566c), the reply is
// decided and sent by processLogins on the next tick —
//
//	[13]                           the save does not decode
//	[17]                           member standing in a members area, on a
//	                               free world
//	[2, min(staffModLevel, 2), 1]  entered the world
//	[15]                           reconnected: took over the session of a
//	                               player who is still in the world
//	[5]                            already logged in / previous session still
//	                               being saved
//	[14]                           server is about to shut down
//	[7]                            world full
//
// goscape used to answer [2, staff, 1] from here, on the connection
// goroutine, before the tick had decided anything. That made the other
// replies unreachable, and with them the reconnect handover.
func (c *client) queueLogin() error {
	if c.server != nil {
		p := newPlayer(c)
		// TS draws the input-tracking jitter HERE, not on the tick: the
		// Player is constructed when the login thread's answer arrives, and
		// InputTracking's field initialiser calls Math.random() there and
		// then — for a reconnect's provisional player and for a login that is
		// then refused, too. processLogins uses the number drawn here
		// (NewInputTracking), so a seeded stream is consumed in the order
		// Engine-TS consumes it.
		p.trackingJitter, p.hasTrackingJitter = trackingOffset(inputTrackingJitterRange), true
		// appearanceInv is left at -1, as in TS (Player.ts:398 @1d25566c):
		// the [login] script binds it with buildappearance(worn). goscape
		// used to pre-bind the worn inventory here.
		c.player = p
		if c.out != nil {
			c.out.player.Store(true)
		}
		// tick co-owns the buffers until removePlayerOnTick (arch-28.4b).
		c.teardownRefs.Add(1)
	}
	c.state = ClientStateGame

	// The id the login service gave this login, which the events of the
	// session carry too, so that they lead to its recording. Only a login
	// without the login service has none.
	if c.tap != nil && c.tap.Enabled() {
		c.sessionID = cmp.Or(c.sessionUUID, uuid.New().String())
		c.tap.SessionStarted(c.accountID, c.sessionID, time.Now())
	}

	// Last: from here on the tick may use the connection, on its own
	// goroutine.
	if c.server != nil {
		c.server.appendNewPlayer(c.player)
	}
	return nil
}

// sendLoginError writes a single-byte login rejection code to the client,
// flushes it, and returns errCloseConn to signal the connection should close.
func (c *client) sendLoginError(code byte) error {
	c.bufw.WriteByte(code)
	c.log.Debug("send login error", "opcode", c.opcode, "num_bytes", c.in.Len(), "data", code)
	c.flushWrite() // best-effort; connection is closing regardless
	return errCloseConn
}

// sendLoginHopTimer writes the 2-byte hop-timer login reject
// [21, min(255, remainingMs/1000)], flushes it, and returns errCloseConn.
// Mirrors TS World.ts:1861-1866 @2e3bcf43:
//
//	} else if (reply === 10) {
//	    // hop timer
//	    const { remaining } = msg;
//	    client.send(Uint8Array.from([21, Math.min(255, remaining! / 1000)]));
//	    client.close();
//
// JS Uint8Array.from truncates the float toward zero, so Go's integer
// division (remainingMs/1000) is byte-identical for the positive values
// the login server emits. The <0 clamp is unreachable in practice
// (LoginServer.ts:334 only sends response 10 when remaining > 0) but
// keeps a zero/unset RemainingMs from wrapping to 255 via byte(-1).
func (c *client) sendLoginHopTimer(remainingMs int64) error {
	secs := min(remainingMs/1000, 255)
	if secs < 0 {
		secs = 0
	}
	c.bufw.WriteByte(loginresp.OpHopTimer.Opcode)
	c.bufw.WriteByte(byte(secs))
	c.log.Debug("send login hop timer", "opcode", c.opcode, "remaining_ms", remainingMs, "seconds_byte", secs)
	c.flushWrite() // best-effort; connection is closing regardless
	return errCloseConn
}

// clientODAdapter adapts *client to the odClient interface consumed by onDemand.
// It is wired by the connection read-loop in state ClientStateOndemand.
//
// send writes data through the buffered writer and flushes immediately.
// Race safety: after the op-15 handshake transitions state to ClientStateOndemand,
// the connection's read goroutine only reads — it never writes again. All
// sends come from the onDemand cycle goroutine via this adapter, making bufw
// access single-writer and race-safe without additional locking.
//
// close calls closeConn(), which drains any already-flushed frames and then
// closes the socket; that causes the read goroutine's bufr.Read to return an
// error, triggering the deferred cleanup (release, player remove, log). This
// mirrors TS client.close() → socket.destroy() (TcpServer.ts:57).
type clientODAdapter struct {
	c *client
}

func (a *clientODAdapter) send(data []byte) error {
	// arch-29.1: transient ref brackets the write+flush so teardown's
	// pool return waits out an in-flight frame. A refused send means the
	// connection is closing; serveClient treats it like any send error.
	if !a.c.tryRef() {
		return net.ErrClosed
	}
	defer a.c.dropRef()
	a.c.write(data)
	return a.c.flushWrite()
}

func (a *clientODAdapter) close() {
	a.c.closeConn()
}

// backlogged reports whether the connection's outbound queue has passed
// its soft high-water mark, so the pump should end this client's slice
// and retry on a later pass (SEC1 M-2 / DEVIATION SEC1-D3). Nil-safe:
// a client constructed without a writer (unit tests, parse-only paths)
// is never backlogged.
func (a *clientODAdapter) backlogged() bool {
	if a.c == nil || a.c.out == nil {
		return false
	}
	return a.c.out.Backlogged()
}

// id returns the stable per-connection identity (client.connID). The same
// underlying *client is wrapped by a fresh clientODAdapter on every
// onClientData call (server.go), so the identity must come from the
// connection, not the adapter.
func (a *clientODAdapter) id() string {
	return a.c.connID
}

/////////////

var (
	bufioReader64kPool sync.Pool
	bufioWriter64kPool sync.Pool
)

func getBufioReader64k(r io.Reader) *bufio.Reader {
	if v := bufioReader64kPool.Get(); v != nil {
		br := v.(*bufio.Reader)
		br.Reset(r)
		return br
	}
	return bufio.NewReaderSize(r, 64<<10)
}

func putBufioReader64k(b *bufio.Reader) {
	b.Reset(nil)
	bufioReader64kPool.Put(b)
}

func getBufioWriter64k(w io.Writer) *bufio.Writer {
	if v := bufioWriter64kPool.Get(); v != nil {
		bw := v.(*bufio.Writer)
		bw.Reset(w)
		return bw
	}
	return bufio.NewWriterSize(w, 64<<10)
}

func putBufioWriter64k(b *bufio.Writer) {
	b.Reset(nil)
	bufioWriter64kPool.Put(b)
}

var readBuf64kPool = sync.Pool{
	New: func() any { return make([]byte, 64<<10) },
}

func getReadBuf64k() []byte {
	return readBuf64kPool.Get().([]byte)
}

func putReadBuf64k(b []byte) {
	readBuf64kPool.Put(b)
}
