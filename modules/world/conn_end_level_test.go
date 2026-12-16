package world

import (
	"log/slog"
	"net"
	"testing"
	"time"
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
