package world

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// lingerConn accepts one loopback connection for a Server whose closed
// connections stay open for delay, and returns the server's client — in the
// given state before its read loop starts — the peer's end and a channel
// closed when the server stops serving it. (At this pin a fresh connection is
// sent nothing: there is no greeting to read.)
func lingerConn(t *testing.T, delay time.Duration, state ClientState) (c *client, peer *net.TCPConn, served chan struct{}) {
	t.Helper()
	s := newTestServer(t)
	s.cfg.TCPServerReadTimeout = time.Minute
	s.cfg.TCPServerWriteTimeout = time.Minute
	s.socketCloseDelay = delay

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	p, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	peer = p.(*net.TCPConn)
	t.Cleanup(func() { _ = peer.Close() })
	conn := <-accepted
	t.Cleanup(func() { _ = conn.Close() })

	c = s.newConnClient(conn)
	c.state = state
	served = make(chan struct{})
	go func() {
		defer close(served)
		s.serveClient(c)
	}()
	return c, peer, served
}

// closedWithin reports whether the peer sees the connection end within d.
func closedWithin(peer net.Conn, d time.Duration) bool {
	_ = peer.SetReadDeadline(time.Now().Add(d))
	_, err := peer.Read(make([]byte, 16))
	return err != nil && !errors.Is(err, os.ErrDeadlineExceeded)
}

// refuseLogin sends a login the server refuses before it needs a cache, a key
// or a login server — the revision is not this world's (World.ts:2158-2162
// @9aadcec4: `client.send(Uint8Array.from([6])); client.close();`) — and
// reads the refusal, so the server has closed the connection when it returns.
func refuseLogin(t *testing.T, peer net.Conn) {
	t.Helper()
	// opcode 16, length, revision, info, nine archive CRCs, two more bytes
	login := append([]byte{16, 40, byte(expectedRevision + 1), 0}, make([]byte, 38)...)
	if _, err := peer.Write(login); err != nil {
		t.Fatal(err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	var reply [1]byte
	if _, err := io.ReadFull(peer, reply[:]); err != nil || reply[0] != 6 {
		t.Fatalf("login reply: got %v, %v; want 6", reply, err)
	}
}

// A connection the server has closed stays open for the delay (TS
// TcpClientSocket.close: `state = -1; setTimeout(() => socket.end(), 1000)`,
// TcpClientSocket.ts:19-23 @9aadcec4) — unless the peer sends something, which
// destroys it at once (TcpServer.ts:24-29: `if (client.state === -1 || …) {
// client.terminate(); return; }`), or the peer goes first, after which there
// is nobody to keep it open for. The server closes a connection in two
// places: from the tick while the read loop is still reading (a logout, a
// kick, the superseded socket of a reconnect), and from the read loop when it
// refuses a login, after which nothing was reading.
//
// The refused-login rows were RUN against Engine-TS 9aadcec4 (under bun, a
// login with the wrong revision): the socket ended 1004 ms after the request;
// at 200 ms when one more byte was sent at 200 ms; at 201 ms when the peer
// half-closed at 200 ms. goscape before lingerAfterClose: 1001 ms in all
// three. The delay here is a short one in place of the 1000 ms.
func TestServerClosedConnection_LingersUnlessThePeerSpeaksOrLeaves(t *testing.T) {
	const long = 30 * time.Second // never reached by a passing test
	const quick = 5 * time.Second // "at once", with room for a loaded machine

	type closer struct {
		state   ClientState
		closeIt func(t *testing.T, c *client, peer net.Conn)
	}
	closers := map[string]closer{
		// the tick closes connections that are past the login: without the
		// read loop's own check their bytes would only be buffered for a
		// player that is no longer read
		"closed from the tick": {ClientStateGame, func(t *testing.T, c *client, _ net.Conn) {
			c.closeConn()
			time.Sleep(50 * time.Millisecond) // let the close be made first
		}},
		"login refused by the read loop": {ClientStateLogin, func(t *testing.T, _ *client, peer net.Conn) {
			refuseLogin(t, peer)
		}},
	}
	for name, cl := range closers {
		state, closeIt := cl.state, cl.closeIt
		t.Run(name+"/stays open for the delay", func(t *testing.T) {
			c, peer, served := lingerConn(t, 600*time.Millisecond, state)
			closeIt(t, c, peer)
			if closedWithin(peer, 250*time.Millisecond) {
				t.Fatal("the connection ended before the delay was over")
			}
			if !closedWithin(peer, quick) {
				t.Fatal("the connection was not ended after the delay")
			}
			<-served
		})
		t.Run(name+"/data from the peer ends it at once", func(t *testing.T) {
			c, peer, served := lingerConn(t, long, state)
			closeIt(t, c, peer)
			if _, err := peer.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			if !closedWithin(peer, quick) {
				t.Fatal("data on a closed connection did not end it")
			}
			<-served
		})
		t.Run(name+"/the peer leaving ends it at once", func(t *testing.T) {
			c, peer, served := lingerConn(t, long, state)
			closeIt(t, c, peer)
			// a half-close: the peer can still see what the server does
			if err := peer.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			if !closedWithin(peer, quick) {
				t.Fatal("the server kept its side of a connection whose peer had gone")
			}
			select {
			case <-served:
			case <-time.After(quick):
				t.Fatal("the server kept serving a connection whose peer had gone")
			}
			// the socket itself is closed, not left to the delay
			if _, err := c.conn.Write([]byte{0}); err == nil {
				t.Error("the server's socket is still open")
			}
		})
	}
}

// Not every way the read loop ends a connection is a close(): an opcode no
// login starts with is TS client.terminate() — socket.destroy(), no second of
// grace (World.ts:2243-2245 @9aadcec4, the last branch of onClientData:
// `} else { client.terminate(); }`).
//
// RUN against Engine-TS 9aadcec4: opcode 250 on a fresh connection, socket
// ended 3 ms later; the handshake (14, answered with its 17 bytes) and then
// 250 at 200 ms, ended at 200 ms. goscape with the close delay and before
// this test: 1001 ms and 1200 ms.
func TestServerTerminatedConnection_IsNotKeptOpen(t *testing.T) {
	const long = 30 * time.Second
	const quick = 5 * time.Second

	t.Run("unknown opcode", func(t *testing.T) {
		_, peer, served := lingerConn(t, long, ClientStateLogin)
		if _, err := peer.Write([]byte{250}); err != nil {
			t.Fatal(err)
		}
		if !closedWithin(peer, quick) {
			t.Fatal("the connection was kept open after an opcode no login starts with")
		}
		<-served
	})
	t.Run("unknown opcode after the handshake", func(t *testing.T) {
		_, peer, served := lingerConn(t, long, ClientStateLogin)
		if _, err := peer.Write([]byte{14, 0}); err != nil {
			t.Fatal(err)
		}
		_ = peer.SetReadDeadline(time.Now().Add(quick))
		if _, err := io.ReadFull(peer, make([]byte, 17)); err != nil {
			t.Fatalf("handshake reply: %v", err)
		}
		if _, err := peer.Write([]byte{250}); err != nil {
			t.Fatal(err)
		}
		if !closedWithin(peer, quick) {
			t.Fatal("the connection was kept open after an opcode no login starts with")
		}
		<-served
	})
}
