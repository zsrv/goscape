package world

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/io/packet"
)

// FuzzLoadSave: a save file is refused or loaded, and what was loaded can be
// saved and loaded again and is the same then. Its checksum is made right, or
// nothing else would be tried.
func FuzzLoadSave(f *testing.F) {
	saves, err := filepath.Glob("testdata/playerloading/*.sav")
	if err != nil || len(saves) == 0 {
		f.Fatalf("no saves to begin with: %v", err)
	}
	for _, file := range saves {
		b, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:len(b)-4])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 9 {
			return
		}
		b = append([]byte{0x20, 0x04, 0}, b[3:]...)
		b = binary.BigEndian.AppendUint32(b, uint32(packet.GetCRC(b, 0, len(b))))

		p, invs := newTestPlayerForLoadSave(t)
		if err := LoadSave(p, b, invs, nil); err != nil {
			return
		}
		saved := p.Save(invs, nil)
		q, invs := newTestPlayerForLoadSave(t)
		if err := LoadSave(q, saved, invs, nil); err != nil {
			t.Fatalf("what was loaded and saved does not load: %v", err)
		}
		if again := q.Save(invs, nil); string(again) != string(saved) {
			t.Error("a save that is loaded and saved is another one")
		}
	})
}
