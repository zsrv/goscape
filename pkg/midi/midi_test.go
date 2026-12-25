package midi

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/io/jagfile"
)

// buildMidi assembles a single-track format-0 SMF blob with the given
// division and raw track-event bytes.
func buildMidi(division int, events []byte) []byte {
	var out []byte
	out = append(out, 'M', 'T', 'h', 'd')
	out = binary.BigEndian.AppendUint32(out, 6)
	out = binary.BigEndian.AppendUint16(out, 0) // format
	out = binary.BigEndian.AppendUint16(out, 1) // tracks
	out = binary.BigEndian.AppendUint16(out, uint16(division))
	out = append(out, 'M', 'T', 'r', 'k')
	out = binary.BigEndian.AppendUint32(out, uint32(len(events)))
	out = append(out, events...)
	return out
}

var endOfTrack = []byte{0x00, 0xff, 0x2f, 0x00}

// TestParseLengthDefaultTempo: no Set Tempo event → default 500000 µs per
// quarter note (TS Midi.ts:203 `let currentTempo = 500000`). PPQ=96,
// maxTick=96 → exactly one quarter note → 500ms.
func TestParseLengthDefaultTempo(t *testing.T) {
	events := []byte{
		0x00, 0x90, 0x3c, 0x40, // delta 0, NoteOn
		0x60, 0x80, 0x3c, 0x40, // delta 96, NoteOff
	}
	events = append(events, endOfTrack...)
	ms, ok := ParseLength(buildMidi(96, events))
	if !ok {
		t.Fatal("ParseLength: ok=false, want true")
	}
	if ms != 500 {
		t.Errorf("ms: got %d, want 500 (96 ticks @ PPQ 96, default 500000µs/qn)", ms)
	}
}

// TestParseLengthTempoEvent: a Set Tempo (FF 51 03) at tick 0 governs the
// whole track (TS Midi.ts:142-145 + 207-220). 250000 µs/qn halves the
// default → 250ms for one quarter note.
func TestParseLengthTempoEvent(t *testing.T) {
	events := []byte{
		0x00, 0xff, 0x51, 0x03, 0x03, 0xd0, 0x90, // delta 0, SetTempo 250000
		0x00, 0x90, 0x3c, 0x40, // delta 0, NoteOn (running status seed)
		0x60, 0x80, 0x3c, 0x40, // delta 96, NoteOff
	}
	events = append(events, endOfTrack...)
	ms, ok := ParseLength(buildMidi(96, events))
	if !ok {
		t.Fatal("ParseLength: ok=false, want true")
	}
	if ms != 250 {
		t.Errorf("ms: got %d, want 250 (tempo 250000µs/qn)", ms)
	}
}

// TestParseLengthSMPTEDivision pins the SMPTE branch (TS Midi.ts:191-198):
// division bit 15 set → frames/second = two's complement of the high
// byte, ticks/frame = low byte. fps 25 (high byte 0x100-25 = 0xE7) ×
// 40 ticks/frame = 1000 ticks/second; maxTick 500 → 500ms. Tempo events
// are IGNORED on this path (wall-clock division).
func TestParseLengthSMPTEDivision(t *testing.T) {
	events := []byte{
		0x00, 0x90, 0x3c, 0x40, // delta 0, NoteOn
		0x83, 0x74, 0x80, 0x3c, 0x40, // delta 500 (varlen 83 74), NoteOff
	}
	events = append(events, endOfTrack...)
	division := 0xE7<<8 | 40 // SMPTE 25fps, 40 ticks/frame
	ms, ok := ParseLength(buildMidi(division, events))
	if !ok {
		t.Fatal("ParseLength: ok=false, want true")
	}
	if ms != 500 {
		t.Errorf("ms: got %d, want 500 (500 ticks @ 1000 ticks/sec SMPTE)", ms)
	}
}

// TestParseLengthRunningStatus: a data byte (<0x80) reuses the previous
// channel status (TS Midi.ts:110-122).
func TestParseLengthRunningStatus(t *testing.T) {
	events := []byte{
		0x00, 0x90, 0x3c, 0x40, // delta 0, NoteOn — sets running status
		0x60, 0x3c, 0x00, // delta 96, running-status NoteOn vel 0
	}
	events = append(events, endOfTrack...)
	ms, ok := ParseLength(buildMidi(96, events))
	if !ok {
		t.Fatal("ParseLength: ok=false, want true")
	}
	if ms != 500 {
		t.Errorf("ms: got %d, want 500", ms)
	}
}

// TestParseLengthRiffWrapped: a RIFF/RMID container is unwrapped to its
// 'data' chunk before parsing (TS unwrapRiffMidi, Midi.ts:226-258 —
// "attack1.mid has a RIFF header").
func TestParseLengthRiffWrapped(t *testing.T) {
	events := []byte{0x60, 0x90, 0x3c, 0x40} // delta 96, NoteOn
	events = append(events, endOfTrack...)
	smf := buildMidi(96, events)

	var riff []byte
	riff = append(riff, 'R', 'I', 'F', 'F')
	riff = binary.LittleEndian.AppendUint32(riff, uint32(4+8+len(smf)))
	riff = append(riff, 'R', 'M', 'I', 'D')
	riff = append(riff, 'd', 'a', 't', 'a')
	riff = binary.LittleEndian.AppendUint32(riff, uint32(len(smf)))
	riff = append(riff, smf...)

	ms, ok := ParseLength(riff)
	if !ok {
		t.Fatal("ParseLength(RIFF): ok=false, want true")
	}
	if ms != 500 {
		t.Errorf("ms: got %d, want 500", ms)
	}
}

// TestParseLengthMalformedRejects mirrors the TS null returns.
func TestParseLengthMalformedRejects(t *testing.T) {
	cases := map[string][]byte{
		"empty-after-min-len": make([]byte, 20),
		"bad-chunk-id":        append([]byte("XXXX"), make([]byte, 16)...),
	}
	for name, blob := range cases {
		if _, ok := ParseLength(blob); ok {
			t.Errorf("%s: ok=true, want false", name)
		}
	}
	// Sub-minimum data: TS returns null at `data.length < 14`.
	if _, ok := ParseLength([]byte{1, 2, 3}); ok {
		t.Error("short blob: ok=true, want false")
	}
}

// writePacked puts a .mid file into the packed cache the way audio.PackMidi
// does: bzip2, the length in place of its header.
func writePacked(t *testing.T, cacheDir, dir, name string, data []byte) {
	t.Helper()
	packed, err := jagfile.BZip2Compress(data, true, false, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cacheDir, "client", dir, name+".mid")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, packed, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLoad holds the names and lengths to what TS Midi.load makes of the same
// content: a song before a jingle of the same name, a name that contains a
// space or an equals sign, and a length of 0 — with its warning — for a track
// that is missing or is no MIDI file. Such a track keeps its name.
func TestLoad(t *testing.T) {
	half := buildMidi(96, append([]byte{0x60, 0x90, 0x3c, 0x40}, endOfTrack...))
	whole := buildMidi(96, append([]byte{0x81, 0x40, 0x90, 0x3c, 0x40}, endOfTrack...))
	dir := t.TempDir()
	writePacked(t, dir, "songs", "scape main", half)
	writePacked(t, dir, "jingles", "scape main", whole)
	writePacked(t, dir, "jingles", "advance attack", whole)
	writePacked(t, dir, "songs", "broken", []byte{0xde, 0xad})
	writePacked(t, dir, "songs", "a=b", half)
	list := "0=scape main\r\n2=advance attack\n3=gone\n4=broken\nno separator\n5=a=b\n"
	if err := os.MkdirAll(filepath.Join(dir, "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, PackFileName), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}

	var warnings []string
	c := Load(dir, func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) })
	for _, want := range []struct {
		id          int
		name        string
		length, tks int
	}{
		{-1, "", 0, 1},
		{0, "scape main", 500, 2},
		{1, "", 0, 1},
		{2, "advance attack", 1000, 3},
		{3, "gone", 0, 1},
		{4, "broken", 0, 1},
		{5, "a=b", 500, 2},
		{99, "", 0, 1},
	} {
		if name, length, tks := c.Name(want.id), c.GetLength(want.id), c.GetTickLength(want.id); name != want.name || length != want.length || tks != want.tks {
			t.Errorf("id %d: name %q, %d ms, %d ticks; want %q, %d ms, %d ticks", want.id, name, length, tks, want.name, want.length, want.tks)
		}
	}
	if want := []string{"Missing midi id=3", "Failed to parse midi id=4"}; !slices.Equal(warnings, want) {
		t.Errorf("warnings %q, want %q", warnings, want)
	}
}

// Without a track list there are no names, and so no music; a nil *Cache (a
// bare test server) behaves the same.
func TestLoadWithoutPack(t *testing.T) {
	var warnings []string
	c := Load(t.TempDir(), func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) })
	if want := []string{"No MIDI pack found."}; !slices.Equal(warnings, want) {
		t.Errorf("warnings %q, want %q", warnings, want)
	}
	for _, c := range []*Cache{c, nil} {
		if c.Name(0) != "" || c.GetLength(0) != 0 || c.GetTickLength(0) != 1 {
			t.Errorf("id 0: name %q, %d ms, %d ticks", c.Name(0), c.GetLength(0), c.GetTickLength(0))
		}
	}
}
