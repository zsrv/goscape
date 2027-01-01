package encfilter

import (
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/wordenc/wordpack"
)

// FuzzFilter: whatever somebody says, the filter is done with it soon, since
// the whole game waits for it, and does not make it longer.
func FuzzFilter(f *testing.F) {
	filter, err := Load("../../../data/raw/wordenc")
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range []string{"hello there", "www dot runescape dot com", "sh1t f.u.c.k", "192.168.1.1 30000 1 2 3 4"} {
		p := packet.NewPacket(nil)
		wordpack.Pack(p, s)
		f.Add(p.Data)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		b = b[:min(len(b), 255)]
		start := time.Now()
		said := wordpack.Unpack(packet.NewPacket(b), len(b))
		heard := filter.Filter(said)
		if d := time.Since(start); d > time.Second {
			t.Fatalf("%q took %v", said, d)
		}
		if len([]rune(heard)) > len([]rune(said)) {
			t.Fatalf("%q became %q", said, heard)
		}
	})
}
