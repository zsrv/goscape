package world

import (
	"net"
	"sync"
	"testing"
	"time"
)

// closeTimeConn records when the server side of a connection is closed.
type closeTimeConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *closeTimeConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// serveClosedConn serves one end of a pipe as handleTCPConn does — its two
// halves, newConnClient and serveClient, called here so the test holds the
// client — on a server whose sockets linger for `delay` after a server-side
// close, closes the connection from the server side (what a logout or a login
// refusal does), and returns the peer end, the channel that closes when the
// server's socket really closes, and the moment of the server-side close.
func serveClosedConn(t *testing.T, delay time.Duration) (peer net.Conn, closed <-chan struct{}, at time.Time) {
	t.Helper()
	s := newTestServer(t)
	s.socketCloseDelay = delay
	s.cfg.NodeDebugSocket = true // no read deadline
	a, b := net.Pipe()
	sc := &closeTimeConn{Conn: a, closed: make(chan struct{})}
	t.Cleanup(func() { _ = b.Close(); _ = sc.Close() })
	c := s.newConnClient(sc)
	go s.serveClient(c)
	c.closeConn()
	return b, sc.closed, time.Now()
}

// TestServerClosedConn_LingersUntouched is the baseline for the two tests
// below: with no traffic and the peer still there, the socket the server has
// closed stays open for the whole delay (TcpClientSocket.ts:19-23 @9aadcec4).
func TestServerClosedConn_LingersUntouched(t *testing.T) {
	const delay = 400 * time.Millisecond
	_, closed, at := serveClosedConn(t, delay)
	select {
	case <-closed:
		t.Fatalf("socket closed %v after the server-side close, want it open for %v", time.Since(at), delay)
	case <-time.After(delay / 2):
	}
	select {
	case <-closed:
	case <-time.After(5 * delay):
		t.Fatal("socket was never closed")
	}
}

// TestServerClosedConn_DataDestroysItAtOnce: TS TcpServer's data handler
// starts with
//
//	if (client.state === -1 || client.remaining <= 0) { client.terminate(); return; }
//
// (TcpServer.ts:24-29 @9aadcec4): a byte arriving on a socket the server has
// closed — state -1, its end() still up to a second away — destroys the
// socket there and then. Read off the source; pinned here.
func TestServerClosedConn_DataDestroysItAtOnce(t *testing.T) {
	const delay = 5 * time.Second
	peer, closed, at := serveClosedConn(t, delay)
	go func() { _, _ = peer.Write([]byte{1}) }()
	select {
	case <-closed:
		if d := time.Since(at); d > delay/5 {
			t.Errorf("socket closed %v after the data arrived, want at once", d)
		}
	case <-time.After(delay / 2):
		t.Fatal("data on a server-closed connection did not close it; it is waiting out the delay")
	}
}

// TestServerClosedConn_PeerGoingFirstEndsTheWait: when the peer closes its
// end during the second, the socket's 'close' event has already fired in TS
// and the pending end() has nothing left to end; here the read fails and the
// connection is torn down without waiting out the delay.
func TestServerClosedConn_PeerGoingFirstEndsTheWait(t *testing.T) {
	const delay = 5 * time.Second
	peer, closed, at := serveClosedConn(t, delay)
	_ = peer.Close()
	select {
	case <-closed:
		if d := time.Since(at); d > delay/5 {
			t.Errorf("socket closed %v after the peer went, want at once", d)
		}
	case <-time.After(delay / 2):
		t.Fatal("the peer going first did not end the wait")
	}
}
