package world

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

// Somebody who connects and says nothing costs the world next to nothing.
func TestAnIdleConnectionIsSmall(t *testing.T) {
	r := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			newClient(nil, time.Second, discardLogger())
		}
	})
	if got := r.AllocedBytesPerOp(); got > 32<<10 {
		t.Errorf("%d bytes for one connection", got)
	}
}

// What is sent in one tick may be far more than the buffer, as the maps of a
// login are, and so may what has come in when the tick looks.
func TestBuffersTakeMoreThanTheirSize(t *testing.T) {
	server, peer := net.Pipe()
	defer peer.Close()
	c := newClient(server, 5*time.Second, discardLogger())
	data := make([]byte, 60_000)
	for i := range data {
		data[i] = byte(i * 7)
	}

	if !c.bufferData(data[:40_000]) || !c.bufferData(data[40_000:]) {
		t.Fatal("what came in did not fit")
	}
	if got := c.in.Next(len(data)); !bytes.Equal(got, data) {
		t.Error("what came in is not what was sent")
	}

	got := make(chan []byte, 1)
	go func() {
		b := make([]byte, len(data))
		io.ReadFull(peer, b)
		got <- b
	}()
	for chunk := range bytes.SplitAfterSeq(data, []byte{0xff}) {
		c.write(chunk)
	}
	if err := c.flushWrite(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(<-got, data) {
		t.Error("what went out is not what was written")
	}
	c.closeConn()
}

// Every packet of every player goes through write: showing its bytes for the
// trace log costs more than the rest of it, so it is done only if somebody
// reads them.
func TestWriteMakesNoTextForATraceThatIsOff(t *testing.T) {
	c := newClient(nil, time.Second, discardLogger())
	c.bufw.Reset(io.Discard)
	data := make([]byte, 300)
	if got := testing.AllocsPerRun(100, func() { c.write(data) }); got != 0 {
		t.Errorf("%v allocations for one write, want none", got)
	}
}
