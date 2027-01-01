package playersave_test

import (
	"encoding/binary"
	"testing"

	"github.com/zsrv/goscape/pkg/playersave"
	"github.com/zsrv/goscape/pkg/playersave/playersavetest"
	"github.com/zsrv/goscape/pkg/skill"
)

func TestSave(t *testing.T) {
	var xp [skill.Slots]int32
	for i := range xp {
		xp[i] = int32(i+1) * 1000
	}
	save := playersavetest.Make(123, xp)
	if !playersave.Valid(save) {
		t.Fatal("a good save is not taken for one")
	}
	if got, ok := playersave.Playtime(save); !ok || got != 123 {
		t.Errorf("Playtime = %d, %v", got, ok)
	}
	if got, ok := playersave.XP(save); !ok || got != xp {
		t.Errorf("XP = %v, %v", got, ok)
	}

	// The first version had a playtime of two bytes.
	old := append([]byte(nil), save[:26]...)
	binary.BigEndian.PutUint16(old[2:], 1)
	old = playersavetest.Seal(append(old, save[28:len(save)-4]...))
	if got, ok := playersave.XP(old); !playersave.Valid(old) || !ok || got != xp {
		t.Errorf("version 1: XP = %v, %v", got, ok)
	}
}

func TestValid_Not(t *testing.T) {
	good := playersavetest.Make(1, [skill.Slots]int32{})
	with := func(change func(b []byte)) []byte {
		b := append([]byte(nil), good[:len(good)-4]...)
		change(b)
		return playersavetest.Seal(b)
	}
	broken := append([]byte(nil), good...)
	broken[len(broken)-1] ^= 1
	for what, save := range map[string][]byte{
		"nothing":               nil,
		"too short":             good[:7],
		"something else":        with(func(b []byte) { b[0] = 0 }),
		"version 0":             with(func(b []byte) { b[3] = 0 }),
		"a version to come":     with(func(b []byte) { b[3] = playersave.MaxVersion + 1 }),
		"a wrong checksum":      broken,
		"the end is cut off":    good[:len(good)-1],
		"something is appended": append(append([]byte(nil), good...), 0),
	} {
		if playersave.Valid(save) {
			t.Errorf("%s: taken for a save", what)
		}
	}
}

func TestTooShort(t *testing.T) {
	save := playersavetest.Make(1, [skill.Slots]int32{})
	if _, ok := playersave.Playtime(save[:27]); ok {
		t.Error("Playtime of a save that ends before it")
	}
	for _, n := range []int{0, 3, 28, 28 + skill.Slots*5 - 1} {
		if _, ok := playersave.XP(save[:n]); ok {
			t.Errorf("XP of a save of %d bytes", n)
		}
	}
}
