package world

import (
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestConnEndLevel reads from real loopback connections that end in each way
// and checks the level the end is logged at: an ordinary logout or an idle
// peer is not an error.
func TestConnEndLevel(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(server, peer *net.TCPConn)
		want slog.Level
	}{
		{"the server closed it", func(server, _ *net.TCPConn) { server.Close() }, slog.LevelDebug},
		{"the peer was idle", func(server, _ *net.TCPConn) { server.SetReadDeadline(time.Now().Add(-time.Second)) }, slog.LevelDebug},
		{"the peer reset it", func(_, peer *net.TCPConn) { peer.SetLinger(0); peer.Close() }, slog.LevelError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			peer, err := net.Dial("tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			server, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()

			tc.end(server.(*net.TCPConn), peer.(*net.TCPConn))
			_, err = server.Read(make([]byte, 1))
			if err == nil {
				t.Fatal("the read succeeded")
			}
			if got := connEndLevel(err); got != tc.want {
				t.Errorf("connEndLevel(%v) = %v, want %v", err, got, tc.want)
			}
		})
	}
}

// TestConnEndLevel_BrowserGone cuts a WebSocket without the closing message,
// as a browser does that is killed or loses its network. For TCP that is a
// plain end of the stream, and it is no more of an error here.
func TestConnEndLevel_BrowserGone(t *testing.T) {
	ended := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			ended <- err
			return
		}
		_, err = websocket.NetConn(r.Context(), c, websocket.MessageBinary).Read(make([]byte, 1))
		ended <- err
	}))
	defer srv.Close()
	peer, _, err := websocket.Dial(t.Context(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	peer.CloseNow()
	err = <-ended
	if err == nil {
		t.Fatal("the read succeeded")
	}
	if got := connEndLevel(err); got != slog.LevelDebug {
		t.Errorf("connEndLevel(%v) = %v, want %v", err, got, slog.LevelDebug)
	}
}
