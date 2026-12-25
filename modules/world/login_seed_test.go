package world

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/cache"
	loginreq "github.com/zsrv/goscape/pkg/io/protocol/login/req"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// The seed the server hands out on login op 14 comes back inside the RSA
// block of op 16/18, as the last two words of the ISAAC seed, and is good for
// one login (World.ts:2236-2293 @fba2f4a3): a login block recorded on another
// connection cannot be sent again.
func TestLoginSeed(t *testing.T) {
	prev := cache.CRC()
	sentinel := [9]uint32{11, 22, 33, 44, 55, 66, 77, 88, 99}
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: sentinel[:]})
	t.Cleanup(func() { cache.SetCRCForTest(prev) })

	// dial opens a connection to a server without a login service: a login
	// that passes every check of the handshake is answered with OpTryAgain.
	dial := func(t *testing.T) net.Conn {
		s := newHandleConnTestServer(t)
		s.players = newPlayerList(1)
		conn, server := net.Pipe()
		done := make(chan struct{})
		go func() { defer close(done); s.HandleConn(server) }()
		t.Cleanup(func() { conn.Close(); <-done })
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	handshake := func(t *testing.T, conn net.Conn) [2]uint32 {
		t.Helper()
		if _, err := conn.Write([]byte{14, 0}); err != nil {
			t.Fatal(err)
		}
		var reply [17]byte
		if _, err := io.ReadFull(conn, reply[:]); err != nil {
			t.Fatal(err)
		}
		return [2]uint32{binary.BigEndian.Uint32(reply[9:]), binary.BigEndian.Uint32(reply[13:])}
	}
	login := func(t *testing.T, conn net.Conn, seed [2]uint32) byte {
		t.Helper()
		data, err := (&loginreq.GameLogin{
			Username: "test", Password: "pw", UID: 0x1234, Revision: revision.Expected,
			ArchiveChecksums: sentinel, ISAACSeed: [4]uint32{1, 2, seed[0], seed[1]},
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
		return reply[0]
	}

	t.Run("its own seed", func(t *testing.T) {
		conn := dial(t)
		if got, want := login(t, conn, handshake(t, conn)), loginresp.OpTryAgain.Opcode; got != want {
			t.Errorf("reply %d, want %d (every check passed)", got, want)
		}
	})
	t.Run("the seed of the latest handshake counts", func(t *testing.T) {
		conn := dial(t)
		first := handshake(t, conn)
		handshake(t, conn)
		if got, want := login(t, conn, first), loginresp.OpClientOutOfDate.Opcode; got != want {
			t.Errorf("reply %d, want %d", got, want)
		}
	})
	t.Run("another connection's seed", func(t *testing.T) {
		recorded := handshake(t, dial(t))
		conn := dial(t)
		handshake(t, conn)
		if got, want := login(t, conn, recorded), loginresp.OpClientOutOfDate.Opcode; got != want {
			t.Errorf("reply %d, want %d", got, want)
		}
	})
	t.Run("one word right", func(t *testing.T) {
		for i := range 2 {
			conn := dial(t)
			seed := handshake(t, conn)
			seed[i]++
			if got, want := login(t, conn, seed), loginresp.OpClientOutOfDate.Opcode; got != want {
				t.Errorf("word %d wrong: reply %d, want %d", i, got, want)
			}
		}
	})
	t.Run("no handshake", func(t *testing.T) {
		if got, want := login(t, dial(t), [2]uint32{}), loginresp.OpLoginServerRejected.Opcode; got != want {
			t.Errorf("reply %d, want %d", got, want)
		}
	})
	t.Run("used up by the first login", func(t *testing.T) {
		c, conn := newTestClient(t)
		c.loginSeed = &[2]uint32{3, 4}
		c.bufferData(buildRawLoginRequest([]byte{0xff, 0x01, 0x12}, sentinel))
		go func() { _, _ = io.Copy(io.Discard, conn) }()
		_ = c.handleLogin()
		if c.loginSeed != nil {
			t.Error("the seed is still there after a login attempt")
		}
	})
}
