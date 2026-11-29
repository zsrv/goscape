package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	isaac "github.com/zsrv/goscape/pkg/io/isaac"
	loginreq "github.com/zsrv/goscape/pkg/io/protocol/login/req"
)

// prot is one row of the protocol tables dumped from the RUNNING Engine-TS
// server (ServerGameProt / ClientGameProt): the framing the driver applies to
// both servers' streams comes from the reference, never from goscape.
type prot struct {
	Name   string `json:"name"`
	ID     int    `json:"id"`
	Length int    `json:"length"`
}

type protTables struct {
	Revision int      `json:"revision"`
	Server   []prot   `json:"server"`
	Zone     []prot   `json:"zone"`
	Client   []prot   `json:"client"`
	Crcs     []uint32 `json:"crcs"`

	serverByID   map[int]prot
	zoneByID     map[int]prot
	clientByName map[string]prot
}

func loadProt(path string) (*protTables, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := &protTables{}
	if err := json.Unmarshal(b, t); err != nil {
		return nil, err
	}
	t.serverByID = map[int]prot{}
	for _, p := range t.Server {
		t.serverByID[p.ID] = p
	}
	// Zone messages sent after UPDATE_ZONE_PARTIAL_FOLLOWS are ordinary
	// top-level packets with ids from ServerGameZoneProt; inside
	// UPDATE_ZONE_PARTIAL_ENCLOSED the same ids appear unmasked.
	t.zoneByID = map[int]prot{}
	for _, p := range t.Zone {
		t.zoneByID[p.ID] = p
		if q, dup := t.serverByID[p.ID]; dup {
			return nil, fmt.Errorf("zone prot %s and server prot %s share id %d", p.Name, q.Name, p.ID)
		}
		t.serverByID[p.ID] = p
	}
	t.clientByName = map[string]prot{}
	for _, p := range t.Client {
		t.clientByName[p.Name] = p
	}
	return t, nil
}

// harness owns the control connection, the sessions and the transcript.
type harness struct {
	gameAddr string
	ctrl     net.Conn
	ctrlR    *bufio.Reader
	prot     *protTables
	names    *names
	cacheDir string
	world    *clientWorld // lazily loaded collision map, see route.go
	out      io.Writer
	quiet    time.Duration
	settle   time.Duration
	sessions []*session
	tick     int
	draws    uint64
	steps    uint64
}

// session is one client connection.
type session struct {
	h    *harness
	name string
	user string
	conn net.Conn

	mu     sync.Mutex
	buf    []byte
	last   time.Time
	closed bool

	// stage: 0 = before the login reply, 1 = in game (ISAAC framing).
	stage int
	enc   *isaac.Isaac // client -> server opcodes
	dec   *isaac.Isaac // server -> client opcodes
	// pending opcode already decrypted (its ISAAC value is spent) while the
	// rest of the packet has not arrived yet.
	havePendingOp bool
	pendingOp     int
	dead          bool
	seedCounter   uint32
	npcs          []seenNpc // npcs in view, in the order NPC_INFO lists them
	px, pz        int       // own position, from PLAYER_INFO
	level         int       // own level, from PLAYER_INFO
	finishSeen    int       // FINISH_TRACKING packets received
	tutFlash      int       // the tab a TUT_FLASH made flash, -1 for none
	pid           int       // own player slot, from UPDATE_PID
	invs          map[int][]invSlot
	rc            realClient
	pendingAct    func()
	baseX, baseZ  int // build-area origin, from REBUILD_NORMAL
}

func (h *harness) logf(format string, args ...any) {
	fmt.Fprintf(h.out, format+"\n", args...)
}

// connect opens a new game connection.
func (h *harness) connect(name string) *session {
	conn, err := net.Dial("tcp", h.gameAddr)
	if err != nil {
		panic(err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	s := &session{h: h, name: name, conn: conn, last: time.Now(), tutFlash: -1}
	h.sessions = append(h.sessions, s)
	go s.readLoop(conn)
	h.logf("%s> CONNECT", name)
	s.handshake()
	return s
}

// handshake reads the 8 seed bytes the server greets every connection with.
// REVISION-SPECIFIC: at this pin they are sent on accept (TcpServer.ts:24-27
// @e1dea19f), before the client has said anything; there is no login op 14.
// They are two draws of the shared random stream, so they are part of the
// comparison.
func (s *session) handshake() {
	hs := s.readExactly(8, 5*time.Second)
	s.h.logf("%s< HANDSHAKE %s", s.name, hex.EncodeToString(hs))
}

func (s *session) readLoop(conn net.Conn) {
	tmp := make([]byte, 65536)
	for {
		n, err := conn.Read(tmp)
		s.mu.Lock()
		if s.conn != conn {
			// superseded by a reconnect on the same session name
			s.mu.Unlock()
			return
		}
		if n > 0 {
			s.buf = append(s.buf, tmp[:n]...)
			s.last = time.Now()
		}
		if err != nil {
			s.closed = true
			s.last = time.Now()
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
}

// readExactly blocks until n bytes have arrived (pre-login handshake only).
func (s *session) readExactly(n int, timeout time.Duration) []byte {
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		if len(s.buf) >= n {
			b := append([]byte(nil), s.buf[:n]...)
			s.buf = s.buf[n:]
			s.mu.Unlock()
			return b
		}
		closed := s.closed
		s.mu.Unlock()
		if closed || time.Now().After(deadline) {
			panic(fmt.Sprintf("%s: wanted %d handshake bytes, connection closed=%v", s.name, n, closed))
		}
		time.Sleep(time.Millisecond)
	}
}

func (s *session) raw(b []byte) {
	if _, err := s.conn.Write(b); err != nil {
		s.h.logf("%s> WRITE-ERROR %v", s.name, err)
	}
}

// login sends the op-16 (or op-18 when reconnect) login block. The seed bytes
// were read when the socket was opened (handshake). The reply arrives on a
// later tick.
func (s *session) login(user, pass string, reconnect bool) {
	s.seedCounter++
	seed := [4]uint32{0x11111111 * s.seedCounter, 0x22222222, 0x33333333, 0x44444444 + uint32(len(s.name))}
	req := loginreq.GameLogin{
		Username:  user,
		Password:  pass,
		ISAACSeed: seed,
		UID:       1337,
		Revision:  uint8(s.h.prot.Revision),
		LowMemory: false,
	}
	copy(req.ArchiveChecksums[:], s.h.prot.Crcs)
	b, err := req.MarshalBinary()
	if err != nil {
		panic(err)
	}
	b = javaSignedRSA(b, len(req.Username)+len(req.Password))
	if reconnect {
		b[0] = 18
	}
	s.enc = isaac.New(seed)
	for i := range seed {
		seed[i] += 50
	}
	s.dec = isaac.New(seed)
	s.stage = 0
	s.havePendingOp = false
	s.npcs = nil
	s.rc.login()
	s.raw(b)
	op := "LOGIN"
	if reconnect {
		op = "RECONNECT"
	}
	s.h.logf("%s> %s user=%s", s.name, op, user)
}

// reconnectSocket replaces the session's socket with a fresh connection
// (the old one is closed if it is still open).
func (s *session) reopen() {
	s.mu.Lock()
	old := s.conn
	s.mu.Unlock()
	_ = old.Close()
	conn, err := net.Dial("tcp", s.h.gameAddr)
	if err != nil {
		panic(err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	s.mu.Lock()
	s.conn = conn
	s.buf = nil
	s.closed = false
	s.dead = false
	s.last = time.Now()
	s.mu.Unlock()
	go s.readLoop(conn)
	s.h.logf("%s> CONNECT", s.name)
	s.handshake()
}

// reopenKeepingOld is reopen without closing the old socket: the caller gets
// it back and decides when it goes away.
func (s *session) reopenKeepingOld() net.Conn {
	s.mu.Lock()
	old := s.conn
	s.mu.Unlock()
	conn, err := net.Dial("tcp", s.h.gameAddr)
	if err != nil {
		panic(err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	s.mu.Lock()
	s.conn = conn
	s.buf = nil
	s.closed = false
	s.dead = false
	s.last = time.Now()
	s.mu.Unlock()
	go s.readLoop(conn)
	s.h.logf("%s> CONNECT (old socket left open)", s.name)
	s.handshake()
	return old
}

// drop closes the socket without logging out.
func (s *session) drop() {
	_ = s.conn.Close()
	s.h.logf("%s> DROP", s.name)
}

// send writes one game packet: ISAAC-masked opcode, length prefix as the
// reference's ClientGameProt table says, payload.
func (s *session) send(name string, payload []byte) {
	p, ok := s.h.prot.clientByName[name]
	if !ok {
		panic("unknown client prot " + name)
	}
	out := []byte{byte(uint32(p.ID) + s.enc.GetNext())}
	switch p.Length {
	case -1:
		out = append(out, byte(len(payload)))
	case -2:
		out = append(out, byte(len(payload)>>8), byte(len(payload)))
	default:
		if len(payload) != p.Length {
			panic(fmt.Sprintf("%s: payload %d bytes, prot says %d", name, len(payload), p.Length))
		}
	}
	out = append(out, payload...)
	s.raw(out)
	s.rc.heartbeat = 0
	s.h.logf("%s> %s %s", s.name, name, hex.EncodeToString(payload))
}

// step runs one server tick and records everything every session received.
func (h *harness) step() {
	if _, err := fmt.Fprintln(h.ctrl, "tick"); err != nil {
		panic(err)
	}
	line, err := h.ctrlR.ReadString('\n')
	if err != nil {
		panic(err)
	}
	var tick int
	var draws, steps uint64
	if _, err := fmt.Sscanf(strings.TrimSpace(line), "ok %d %d %d", &tick, &draws, &steps); err != nil {
		panic("bad tick reply: " + line)
	}
	h.tick = tick
	// draws: numbers taken from the shared random stream this tick. steps:
	// steps off a target's own tile chosen this tick — the one random choice
	// that is not a draw of that stream (see scenarioOnTile).
	if steps != h.steps {
		h.logf("== tick %d draws +%d steps +%d", tick, draws-h.draws, steps-h.steps)
	} else {
		h.logf("== tick %d draws +%d", tick, draws-h.draws)
	}
	h.draws, h.steps = draws, steps
	h.collect()
}

// collect waits until every session has been quiet for h.quiet, then decodes
// and records what arrived.
func (h *harness) collect() {
	start := time.Now()
	for {
		latest := start
		for _, s := range h.sessions {
			s.mu.Lock()
			if s.last.After(latest) {
				latest = s.last
			}
			s.mu.Unlock()
		}
		if time.Since(latest) >= h.quiet {
			break
		}
		time.Sleep(time.Millisecond)
	}
	for _, s := range h.sessions {
		s.drain()
	}
}

func (s *session) drain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead {
		s.buf = nil
		return
	}
	for {
		if s.stage == 0 {
			if len(s.buf) == 0 {
				break
			}
			// REVISION-SPECIFIC: the reply to a login is ONE byte at this
			// pin — 2, or 18 for a staff account (World.ts:911-915
			// @e1dea19f) — and 15 for a reconnect.
			switch s.buf[0] {
			case 2, 18:
				s.h.logf("%s< LOGIN_REPLY %s", s.name, hex.EncodeToString(s.buf[:1]))
				s.buf = s.buf[1:]
				s.stage = 1
			case 15:
				s.h.logf("%s< LOGIN_REPLY 0f", s.name)
				s.buf = s.buf[1:]
				s.stage = 1
			default:
				s.h.logf("%s< LOGIN_REPLY %s", s.name, hex.EncodeToString(s.buf))
				s.buf = nil
			}
			continue
		}
		if !s.havePendingOp {
			if len(s.buf) < 1 {
				break
			}
			s.pendingOp = int(byte(uint32(s.buf[0]) - s.dec.GetNext()))
			s.havePendingOp = true
			s.buf = s.buf[1:]
		}
		p, ok := s.h.prot.serverByID[s.pendingOp]
		if !ok {
			s.h.logf("%s< DESYNC unknown opcode %d, %d bytes follow: %s", s.name, s.pendingOp, len(s.buf), hex.EncodeToString(s.buf))
			s.buf = nil
			s.dead = true
			break
		}
		hdr, size := 0, p.Length
		switch p.Length {
		case -1:
			if len(s.buf) < 1 {
				return
			}
			hdr, size = 1, int(s.buf[0])
		case -2:
			if len(s.buf) < 2 {
				return
			}
			hdr, size = 2, int(s.buf[0])<<8|int(s.buf[1])
		}
		if len(s.buf) < hdr+size {
			return
		}
		payload := s.buf[hdr : hdr+size]
		s.h.logf("%s< %s %s%s", s.name, p.Name, hex.EncodeToString(payload), s.describe(p.Name, payload))
		s.buf = s.buf[hdr+size:]
		s.havePendingOp = false
		if p.Name == "LOGOUT" {
			// The client's answer to LOGOUT is logout(): it closes its
			// stream there and then and reads nothing more (client.java).
			// What a server writes after it never reaches anybody. At this
			// pin Engine-TS does write more after an automated ban:
			// notifyPlayerBan writes LOGOUT and calls client.close()
			// (World.ts:2268-2272 @e1dea19f), which ends the socket a second
			// later (TcpClientSocket.ts:19-23); the player still counts as
			// connected meanwhile, and removePlayer writes LOGOUT again.
			// goscape writes nothing to a connection it has closed. The
			// driver hangs up as the client does, so the comparison does not
			// see past a LOGOUT (found by `social`: tick 62, connection B).
			s.h.logf("%s> HANGUP", s.name)
			s.buf = nil
			s.dead = true
			_ = s.conn.Close()
			return
		}
	}
	if s.closed {
		s.h.logf("%s< CLOSED", s.name)
		s.dead = true
	}
}

// wait sleeps in wall-clock time, for work the servers do off the tick (the
// login service answering, a save being written, the friend server
// answering), then records whatever arrived meanwhile: Engine-TS writes
// friend-server answers to the socket as they come in, between ticks.
func (h *harness) wait() {
	time.Sleep(h.settle)
	h.collect()
}

// waitShort is wait for work that involves no password hashing: the friend
// server's answer after a login, the save hand-off after a logout.
func (h *harness) waitShort() {
	time.Sleep(h.settle / 4)
	h.collect()
}

// dbg asks the server to evaluate a debugging expression (JavaScript with
// World in scope on the Engine-TS side; a no-op on goscape) and records the
// answer as a comment, which the comparison ignores.
func (h *harness) dbg(expr string) {
	fmt.Fprintln(h.ctrl, "dbg "+expr)
	line, err := h.ctrlR.ReadString('\n')
	if err != nil {
		panic(err)
	}
	h.logf("# dbg %s => %s", expr, strings.TrimSpace(line))
}

func (h *harness) quit() {
	fmt.Fprintln(h.ctrl, "quit")
}

// javaSignedRSA rewrites the RSA block at the end of a login packet the way
// the Java client writes it: BigInteger.toByteArray() is two's complement, so
// a ciphertext whose top bit is set carries a leading zero byte. goscape's
// client-side helper writes the bare magnitude, which Engine-TS — reading it
// back with a signed BigInteger (Packet.ts:474) — takes for a negative number
// and answers with login reply 6. goscape's own RSADec accepts both forms.
func javaSignedRSA(b []byte, _ int) []byte {
	// layout: opcode, size, revision (1 byte at this pin), info, 9 crcs, rsaLen, rsa…
	hdr := 2 + 1 + 1 + 36
	if b[2] == 0xff {
		hdr += 2
	}
	rsaLen := int(b[hdr])
	if hdr+1+rsaLen != len(b) {
		panic("login packet layout changed")
	}
	if b[hdr+1]&0x80 == 0 {
		return b
	}
	out := append([]byte(nil), b[:hdr]...)
	out = append(out, byte(rsaLen+1), 0)
	out = append(out, b[hdr+1:]...)
	out[1]++
	return out
}
