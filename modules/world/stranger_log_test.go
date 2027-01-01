package world

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

// Whoever connects can send anything, and a port scanner does. None of it is
// worth a line in the log of a world that runs at its usual level.
func TestStrangersWriteNothingToTheLog(t *testing.T) {
	handshake := []byte{14, 0}
	for name, send := range map[string][][]byte{
		"rubbish":                    {bytes.Repeat([]byte{0xee}, 300)},
		"a login without handshake":  {{16, 3, 1, 2, 3}},
		"a login of one byte":        {handshake, {16, 1, 0xff}},
		"a login without its sums":   {handshake, {16, 5, 0xff, 1, 35, 0, 9}},
		"nothing, and it hangs up":   {},
		"half a login, and hangs up": {handshake, {16, 200, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			s := newHandleConnTestServer(t)
			s.log = slog.New(slog.NewTextHandler(&logged, nil))
			s.initChildLoggers(s.log)
			client, server := net.Pipe()
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.HandleConn(server)
			}()
			go io.Copy(io.Discard, client)
			client.SetDeadline(time.Now().Add(5 * time.Second))
			for _, b := range send {
				if _, err := client.Write(b); err != nil {
					t.Fatal(err)
				}
			}
			client.Close()
			<-done
			if logged.Len() != 0 {
				t.Errorf("logged:\n%.600s", logged.String())
			}
		})
	}
}
