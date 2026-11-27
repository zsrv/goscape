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
// given state before its read loop starts — the peer's end, past the 8 seed
// bytes every connection is greeted with, and a channel closed when the
// server stops serving it.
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
	// the 8 seed bytes every connection is greeted with
	if _, err := io.ReadFull(peer, make([]byte, 8)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return c, peer, served
}

// closedWithin reports whether the peer sees the connection end within d.
func closedWithin(peer net.Conn, d time.Duration) bool {
	_ = peer.SetReadDeadline(time.Now().Add(d))
	_, err := peer.Read(make([]byte, 16))
	return err != nil && !errors.Is(err, os.ErrDeadlineExceeded)
}

// refuseLogin sends a login the server refuses before it needs a cache, a key
// or a login server — the revision is not this world's (World.ts:2120-2124
// @e1dea19f: `client.send(Uint8Array.from([6])); client.close();`) — and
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
// TcpClientSocket.ts:19-23 @e1dea19f) — unless the peer sends something, which
// destroys it at once (TcpServer.ts:31-34: `if (client.state === -1 || …) {
// client.terminate(); return; }`), or leaves first. That holds for a
// connection closed from the tick (a logout, a kick, the superseded socket of
// a reconnect), and from the read loop when it refuses a login, after which
// nothing was reading.
//
// The refused-login rows were RUN against Engine-TS e1dea19f (under bun, a
// raw socket to the game port, a login with the wrong revision; ms from the
// request): the socket ended at 1002 ms; at 200 ms when one more byte was
// sent at 200 ms; at 201 ms when the peer half-closed at 200 ms. The delay
// here is a short one in place of the 1000 ms.
func TestServerClosedConnection_StaysOpenForTheDelay(t *testing.T) {
	const long = 30 * time.Second // never reached by a passing test
	const quick = 5 * time.Second // "at once", with room for a loaded machine

	type closer struct {
		state   ClientState
		closeIt func(t *testing.T, c *client, peer net.Conn)
	}
	closers := map[string]closer{
		// the tick closes connections that are past the login. In the login
		// state a stray byte would end the read loop as an unknown opcode,
		// and the loop's `disconnected` check would not be what is tested.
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
// grace (World.ts:2215-2217 @e1dea19f, the last branch of onClientData:
// `} else { client.terminate(); }`). At this pin only 16 and 18 start a
// login; 14, the handshake of later revisions, is one more unknown opcode.
//
// RUN against Engine-TS e1dea19f: opcode 250 on a fresh connection, socket
// ended 3 ms later; opcode 14 and a zero byte, ended 0 ms later. goscape
// before this test (it lingered on every end of the read loop but the peer's
// own): 1001 ms, and 200 ms — when the next byte arrived.
func TestServerTerminatedConnection_IsNotKeptOpen(t *testing.T) {
	const long = 30 * time.Second
	const quick = 5 * time.Second

	for name, bytes := range map[string][]byte{
		"unknown opcode": {250},
		"opcode 14, a later revision's handshake": {14, 0},
	} {
		t.Run(name, func(t *testing.T) {
			_, peer, served := lingerConn(t, long, ClientStateLogin)
			if _, err := peer.Write(bytes); err != nil {
				t.Fatal(err)
			}
			if !closedWithin(peer, quick) {
				t.Fatal("the connection was kept open after an opcode no login starts with")
			}
			<-served
		})
	}
}
