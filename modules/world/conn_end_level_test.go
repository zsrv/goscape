package world

import (
	"context"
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

// TestConnEndLevel_Browser ends WebSocket connections, whose errors are not
// those of a TCP connection: a read that is stopped by its deadline or by the
// server closing the connection says that its context was canceled. A browser
// that is killed or loses its network cuts the connection without the closing
// message.
func TestConnEndLevel_Browser(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(server net.Conn, peer *websocket.Conn)
	}{
		{"the browser is gone", func(_ net.Conn, peer *websocket.Conn) { peer.CloseNow() }},
		{"the browser was idle", func(server net.Conn, _ *websocket.Conn) { server.SetReadDeadline(time.Now().Add(-time.Second)) }},
		{"the server closed it", func(server net.Conn, _ *websocket.Conn) { server.Close() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conns := make(chan net.Conn, 1)
			ended := make(chan error, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					close(conns)
					return
				}
				// Not the request's context, which ends with the request: so
				// does modules/ondemand.
				conn := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
				conns <- conn
				_, err = conn.Read(make([]byte, 1))
				ended <- err
			}))
			defer srv.Close()
			peer, _, err := websocket.Dial(t.Context(), srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.CloseNow()
			server, ok := <-conns
			if !ok {
				t.FailNow()
			}
			defer server.Close()

			tc.end(server, peer)
			err = <-ended
			if err == nil {
				t.Fatal("the read succeeded")
			}
			if got := connEndLevel(err); got != slog.LevelDebug {
				t.Errorf("connEndLevel(%v) = %v, want %v", err, got, slog.LevelDebug)
			}
		})
	}
}
