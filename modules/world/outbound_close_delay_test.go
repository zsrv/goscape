package world

import (
	"io"
	"net"
	"testing"
	"time"
)

// TS TcpClientSocket.close at this pin does not end the socket: it marks it
// closed and ends it a second later (TcpClientSocket.ts:19-23 @3c16994c):
//
//	close(): void {
//	    // give time to acknowledge and receive packets
//	    this.state = -1;
//	    setTimeout(() => this.socket.end(), 1000);
//	}
//
// Seen by RUNNING both whole servers (tools/serverdiff): in every scenario
// with a logout the client's socket closed during the logout tick on goscape
// and after the following tick on Engine-TS — the only difference left in 16
// of the 17 scenarios. These tests use a short delay in place of the 1000 ms.

func closeDelayPair(t *testing.T, delay time.Duration) (peer net.Conn, sc *closeSignalConn, o *outboundWriter) {
	t.Helper()
	peer, server := net.Pipe()
	t.Cleanup(func() { peer.Close(); server.Close() })
	sc = newCloseSignalConn(server)
	o = newOutboundWriter(sc, 2*time.Second, discardLogger())
	o.closeDelay = delay
	return peer, sc, o
}

func TestOutboundWriter_CloseKeepsTheSocketOpenForTheDelay(t *testing.T) {
	const delay = 300 * time.Millisecond
	peer, sc, o := closeDelayPair(t, delay)
	if _, err := o.Write([]byte{5}); err != nil { // the LOGOUT byte, say
		t.Fatal(err)
	}
	start := time.Now()
	o.Close()

	got := make([]byte, 1)
	if _, err := io.ReadFull(peer, got); err != nil || got[0] != 5 {
		t.Fatalf("queued byte: got %v, %v", got, err)
	}
	select {
	case <-sc.closed:
		t.Fatalf("socket closed %v after Close, want it open for %v", time.Since(start), delay)
	case <-time.After(delay / 2):
	}
	select {
	case <-sc.closed:
		if d := time.Since(start); d < delay {
			t.Errorf("socket closed after %v, want at least %v", d, delay)
		}
	case <-time.After(5 * delay):
		t.Fatal("socket was never closed")
	}
	if _, err := o.Write([]byte{1}); err == nil {
		t.Error("a write after Close was accepted")
	}
}

// Nothing was ever written (a connection closed before any reply): the same
// delay applies — TS's close() does not look at what was sent.
func TestOutboundWriter_CloseDelayWithoutAnyWrite(t *testing.T) {
	const delay = 200 * time.Millisecond
	_, sc, o := closeDelayPair(t, delay)
	start := time.Now()
	o.Close()
	select {
	case <-sc.closed:
		if d := time.Since(start); d < delay {
			t.Errorf("socket closed after %v, want at least %v", d, delay)
		}
	case <-time.After(5 * delay):
		t.Fatal("socket was never closed")
	}
}

// Abort is TS terminate() (socket.destroy()): it does not wait — what the
// server does when data arrives on a socket it has closed (TcpServer.ts:
// 25-28), and what is left to do when the peer went first.
func TestOutboundWriter_AbortCutsTheDelayShort(t *testing.T) {
	for name, write := range map[string]bool{"after a write": true, "without a write": false} {
		t.Run(name, func(t *testing.T) {
			peer, sc, o := closeDelayPair(t, time.Hour)
			if write {
				go func() { _, _ = io.Copy(io.Discard, peer) }()
				if _, err := o.Write([]byte{5}); err != nil {
					t.Fatal(err)
				}
			}
			o.Close()
			o.Abort()
			select {
			case <-sc.closed:
			case <-time.After(2 * time.Second):
				t.Fatal("Abort did not close the socket")
			}
		})
	}
}

// A writer with no delay — one built without a Server — closes as soon as it
// has drained, as before.
func TestOutboundWriter_NoDelayClosesAtOnce(t *testing.T) {
	_, sc, o := closeDelayPair(t, 0)
	o.Close()
	select {
	case <-sc.closed:
	case <-time.After(time.Second):
		t.Fatal("socket not closed")
	}
}

// NewServer gives its connections TS's 1000 ms.
func TestServerSocketCloseDelayIsTheTSSecond(t *testing.T) {
	if tsSocketCloseDelay != time.Second {
		t.Fatalf("tsSocketCloseDelay = %v, want 1s (TcpClientSocket.ts:22)", tsSocketCloseDelay)
	}
}
