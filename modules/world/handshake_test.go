package world

// The login handshake of revision 225 (World.onClientData and TcpServer.ts
// @ba0a2ae0): the server speaks first, with 8 seed bytes, and the only login
// opcodes are 16 and 18. The handshake on opcode 14 and the file connection on
// opcode 15 came with 244.

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/cache"
	loginreq "github.com/zsrv/goscape/pkg/io/protocol/login/req"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// dialWorld opens a connection to a server without a login service, on which a
// login that passes every check is answered with OpTryAgain, and reads the seed.
func dialWorld(t *testing.T) (net.Conn, [8]byte) {
	t.Helper()
	s := newHandleConnTestServer(t)
	s.players = newPlayerList(1)
	conn, server := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); s.HandleConn(server) }()
	t.Cleanup(func() { conn.Close(); <-done })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var seed [8]byte
	if _, err := io.ReadFull(conn, seed[:]); err != nil {
		t.Fatalf("read the seed: %v", err)
	}
	return conn, seed
}

func TestConnectSeed(t *testing.T) {
	_, first := dialWorld(t)
	_, second := dialWorld(t)
	if first == second {
		t.Errorf("two connections got the same seed %v", first)
	}
	// TS: p4(Math.floor(Math.random() * 0x00ffffff)), so the top byte is 0.
	if first[0] != 0 || second[0] != 0 {
		t.Errorf("seeds %v and %v: the first word has 24 bits", first, second)
	}
}

// The server does not look at what a login carries in the place of its seed.
func TestLoginDoesNotCheckTheSeed(t *testing.T) {
	prev := cache.CRC()
	sentinel := [9]uint32{11, 22, 33, 44, 55, 66, 77, 88, 99}
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: sentinel[:]})
	t.Cleanup(func() { cache.SetCRCForTest(prev) })

	conn, _ := dialWorld(t)
	data, err := (&loginreq.GameLogin{
		Username: "test", Password: "pw", UID: 0x1234, Revision: revision.Expected,
		ArchiveChecksums: sentinel, ISAACSeed: [4]uint32{1, 2, 3, 4},
	}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(data); err != nil {
		t.Fatal(err)
	}
	var reply [1]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		t.Fatal(err)
	}
	if got, want := reply[0], loginresp.OpTryAgain.Opcode; got != want {
		t.Errorf("reply %d, want %d (every check passed)", got, want)
	}
}

// Any other opcode ends the connection without a reply (TS client.terminate()),
// 14 and 15 of the later revisions included.
func TestOtherLoginOpcodesClose(t *testing.T) {
	for _, opcode := range []byte{0, 14, 15, 17, 99} {
		conn, _ := dialWorld(t)
		if _, err := conn.Write([]byte{opcode, 0}); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		if n, err := conn.Read(b[:]); n != 0 || err != io.EOF {
			t.Errorf("opcode %d: read %v, %v; want the connection closed", opcode, b[:n], err)
		}
	}
}

// The reply to an accepted login is one byte: 18 for staff of any level, else 2
// (World.processLogins, World.ts:910-914 @ba0a2ae0). The TICK sends it, not the
// connection goroutine: queueLogin only queues the player and moves the
// connection to ClientStateGame.
func TestLoginReplyStaffTierMatrix(t *testing.T) {
	cases := []struct {
		staffModLevel int32
		want          byte
	}{{0, 2}, {1, 18}, {2, 18}, {3, 18}}
	for _, tc := range cases {
		s := newTestServer(t)
		c, clientConn := newTestClient(t)
		c.server = s
		c.staffModLevel = tc.staffModLevel

		if got := loginReplyViaTick(t, s, c, clientConn); got != tc.want {
			t.Errorf("staff level %d: got byte %d, want %d", tc.staffModLevel, got, tc.want)
		}
		if c.state != ClientStateGame {
			t.Errorf("state after queueLogin: got %v, want ClientStateGame", c.state)
		}
	}
}

// loginReplyViaTick runs an accepted login the way production does —
// queueLogin on the connection side, then one processLogins on the tick —
// and returns the first byte the client receives.
func loginReplyViaTick(t *testing.T, s *Server, c *client, clientConn net.Conn) byte {
	t.Helper()
	received := make(chan byte, 1)
	go func() {
		var buf [1]byte
		_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.ReadFull(clientConn, buf[:]); err == nil {
			received <- buf[0]
		}
		_, _ = io.Copy(io.Discard, clientConn) // the login burst that follows
	}()

	if err := c.queueLogin(); err != nil {
		t.Fatalf("queueLogin: %v", err)
	}
	if n := c.bufw.Buffered(); n != 0 {
		t.Fatalf("queueLogin wrote %d bytes; the reply belongs to processLogins", n)
	}
	s.processLogins()
	_ = c.flushWrite()

	select {
	case got := <-received:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the login reply")
		return 0
	}
}
