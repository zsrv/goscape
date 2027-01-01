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
	const notEvenTheSeed = "nothing, and it does not even read the seed"
	for name, send := range map[string][][]byte{
		"rubbish":                    {bytes.Repeat([]byte{0xee}, 300)},
		"a login of one byte":        {{16, 1, 0xff}},
		"a login without its sums":   {{16, 5, 0xff, 1, 35, 0, 9}},
		"nothing, and it hangs up":   {},
		notEvenTheSeed:               {},
		"half a login, and hangs up": {{16, 200, 1}},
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
			if name != notEvenTheSeed {
				go io.Copy(io.Discard, client)
			}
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
