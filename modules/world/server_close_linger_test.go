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
// connections stay open for delay, and returns the server's client, the
// peer's end and a channel closed when the server stops serving it.
func lingerConn(t *testing.T, delay time.Duration) (c *client, peer net.Conn, served chan struct{}) {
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
	peer, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	conn := <-accepted
	t.Cleanup(func() { _ = conn.Close() })

	c = s.newConnClient(conn)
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

// A connection the server has closed stays open for the delay (TS
// TcpClientSocket.close: `state = -1; setTimeout(() => socket.end(), 1000)`,
// TcpClientSocket.ts:19-23 @e1dea19f) — unless the peer sends something, which
// destroys it at once (TcpServer.ts:29-34: `if (client.state === -1 || …) {
// client.terminate(); return; }`), or the peer goes first, after which there
// is nobody to keep it open for. The server closes a connection in two
// places: from the tick while the read loop is still reading (a logout, a
// kick, the superseded socket of a reconnect), and from the read loop's own
// teardown (a refused login, a protocol error).
func TestServerClosedConnection_LingersUnlessThePeerSpeaksOrLeaves(t *testing.T) {
	const long = 30 * time.Second // never reached by a passing test
	const quick = 5 * time.Second // "at once", with room for a loaded machine

	closers := map[string]func(t *testing.T, c *client, peer net.Conn){
		"closed from the tick": func(t *testing.T, c *client, _ net.Conn) {
			c.closeConn()
		},
		"closed by the read loop": func(t *testing.T, _ *client, peer net.Conn) {
			// an opcode no login starts with: handleLogin fails and the
			// read loop returns
			if _, err := peer.Write([]byte{250}); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, closeIt := range closers {
		t.Run(name+"/stays open for the delay", func(t *testing.T) {
			c, peer, served := lingerConn(t, 600*time.Millisecond)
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
			c, peer, served := lingerConn(t, long)
			closeIt(t, c, peer)
			time.Sleep(50 * time.Millisecond) // let the close be made first
			if _, err := peer.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			if !closedWithin(peer, quick) {
				t.Fatal("data on a closed connection did not end it")
			}
			<-served
		})
		t.Run(name+"/the peer leaving ends it at once", func(t *testing.T) {
			c, peer, served := lingerConn(t, long)
			closeIt(t, c, peer)
			time.Sleep(50 * time.Millisecond)
			_ = peer.Close()
			select {
			case <-served:
			case <-time.After(quick):
				t.Fatal("the server kept a connection whose peer had gone")
			}
			// the socket itself is closed, not left to the delay
			if _, err := c.conn.Write([]byte{0}); err == nil {
				t.Error("the server's socket is still open")
			}
		})
	}
}
