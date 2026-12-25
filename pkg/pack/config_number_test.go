package pack

import (
	"bytes"
	"testing"
)

// The tests in this file pin the JavaScript number semantics of the config
// sites that TS parses with a bare parseInt / Number (no validating regex).
// Each expectation is what the cited TS expression yields under Node 24.

func TestParseLenientInt(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
		ok   bool
	}{
		{"5", 5, true}, {"5abc", 5, true}, {" 5", 5, true}, {"5.9", 5, true}, {"+5", 5, true},
		{"-5", -5, true}, {"0x10", 16, true}, {"010", 10, true}, {"1_000", 1, true}, {"5,6", 5, true},
		{"", 0, false}, {"abc", 0, false}, {"-", 0, false}, {".5", 0, false},
	} {
		got, ok := parseLenientInt(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseLenientInt(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestKeySuffixIndex(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"1", 0, true}, {"10", 9, true}, {"2x", 1, true}, {"0x10", 15, true},
		{"0", 0, false}, {"-3", 0, false}, {"", 0, false}, {"x", 0, false},
	} {
		got, ok := keySuffixIndex(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("keySuffixIndex(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseConfigCoord(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want [5]int
		ok   bool
	}{
		{[]string{"0", "50", "50", "1", "2"}, [5]int{0, 50, 50, 1, 2}, true},
		{[]string{"3", "255", "255", "63", "63"}, [5]int{3, 255, 255, 63, 63}, true},
		{[]string{"0", "50", "50", "1", "2x"}, [5]int{0, 50, 50, 1, 2}, true}, // parseInt("2x") === 2
		{[]string{" 1", "0x10", "07", "1.5", "2"}, [5]int{1, 16, 7, 1, 2}, true},
		{[]string{"0", "50", "50", "1", "2", "junk"}, [5]int{0, 50, 50, 1, 2}, true}, // patrol: extra parts ignored
		{[]string{"4", "50", "50", "1", "2"}, [5]int{}, false},
		{[]string{"0", "256", "50", "1", "2"}, [5]int{}, false},
		{[]string{"0", "50", "50", "64", "2"}, [5]int{}, false},
		{[]string{"0", "50", "50", "-1", "2"}, [5]int{}, false},
		{[]string{"0", "50", "50", "1", ""}, [5]int{}, false},
		{[]string{"0", "50", "50", "1"}, [5]int{}, false},
	} {
		level, mX, mZ, lX, lZ, ok := parseConfigCoord(tc.in)
		if got := [5]int{level, mX, mZ, lX, lZ}; ok != tc.ok || got != tc.want {
			t.Errorf("parseConfigCoord(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// TestLenientSites_Parse covers one value per site that Go used to parse
// strictly (strconv) and reject, where the TS expression accepts it.
func TestLenientSites_Parse(t *testing.T) {
	mp, cp, sp, op, pt, lk := objTestRegistries(t)
	objParse := parseObjConfigFor(mp, cp, sp, op, lk, pt)
	objName := op.GetByID(0)
	modelName := mp.GetByID(0)

	check := func(name string, parse ParseFn, key, value string, want ConfigValue) {
		t.Helper()
		got, known, err := parse(key, value)
		if !known || err != nil {
			t.Errorf("%s: %s=%s → known=%v err=%v, want accepted", name, key, value, known, err)
			return
		}
		switch w := want.(type) {
		case []int:
			g, ok := got.([]int)
			if !ok || len(g) != len(w) {
				t.Errorf("%s: %s=%s → %#v, want %#v", name, key, value, got, want)
				return
			}
			for i := range w {
				if g[i] != w[i] {
					t.Errorf("%s: %s=%s → %#v, want %#v", name, key, value, got, want)
					return
				}
			}
		default:
			if got != want {
				t.Errorf("%s: %s=%s → %#v, want %#v", name, key, value, got, want)
			}
		}
	}
	reject := func(name string, parse ParseFn, key, value string) {
		t.Helper()
		if _, known, err := parse(key, value); !known || err == nil {
			t.Errorf("%s: %s=%s → known=%v err=%v, want an invalid-value error", name, key, value, known, err)
		}
	}

	// ObjConfig.ts:154-157 count, :104-107 manwear, :72-78 recol, :111-131 weight.
	check("obj", objParse, "count1", objName+",5x", objCountPair{Obj: 0, Count: 5})
	check("obj", objParse, "count1", objName+", 7,9", objCountPair{Obj: 0, Count: 7})
	reject("obj", objParse, "count1", objName+",x")
	reject("obj", objParse, "count1", objName+",0")
	check("obj", objParse, "manwear", modelName+",3px", objManWomanWearPair{Model: 0, Offset: 3})
	reject("obj", objParse, "manwear", modelName+",px")
	check("obj", objParse, "recol1s", "12abc", 12)
	check("obj", objParse, "recol1s", "abc", 0)  // NaN, written as 0
	check("obj", objParse, "recol10s", "7", 7)   // two-digit slot is a valid key
	check("obj", objParse, "recolxs", "7", 7)    // the key[5] guard never fires
	check("obj", objParse, "weight", "kg", 0)    // Number("") === 0
	check("obj", objParse, "weight", "1e1g", 10) // Number, not parseInt
	check("obj", objParse, "weight", " 2 kg", 2000)
	check("obj", objParse, "weight", "1.5oz", 42) // 42.52425 truncated by p2
	check("obj", objParse, "weight", "abckg", 0)  // NaN passes both range checks
	check("obj", objParse, "weight", "0x10g", 16) // Number("0x10") === 16
	reject("obj", objParse, "weight", "32767.5g") // range check is on the unrounded value
	reject("obj", objParse, "weight", "33kg")     // 33000 > 32767
	reject("obj", objParse, "weight", "5")        // no unit

	// InvConfig.ts:74-88.
	invParse := parseInvConfigFor(op)
	check("inv", invParse, "stock1", objName+",10x", []int{0, 10})
	check("inv", invParse, "stock1", objName+",10,0x10", []int{0, 10, 16})
	reject("inv", invParse, "stock1", objName+",x")

	// SeqConfig.ts:77-83 delay, :84-93 walkmerge.
	seqParse := parseSeqConfigFor(newTestPF("anim", map[int]string{0: "a"}), op)
	check("seq", seqParse, "delay1", "4 ticks", 4)
	reject("seq", seqParse, "delay1", "ticks")
	check("seq", seqParse, "walkmerge", "label_3,label_x,7,a_b_9", []int{3, 0, 7, 0})
}

// TestLenientSites_PackIndices pins the key-suffix index sites. Go read
// one digit (recol10s landed on slot 0 instead of 9) and indexed its slice
// with -1 for a zero suffix, which panicked.
func TestLenientSites_PackIndices(t *testing.T) {
	// SeqConfig.ts:168-175: frame0 / delay0 only set a JS property.
	seqPack := newTestPF("seq", map[int]string{0: "s"})
	withZero := map[string][]ConfigLine{"s": {
		{Key: "frame0", Value: 9}, {Key: "iframe0", Value: 9}, {Key: "delay0", Value: 9},
		{Key: "frame1", Value: 3}, {Key: "delay1", Value: 2},
	}}
	withoutZero := map[string][]ConfigLine{"s": {{Key: "frame1", Value: 3}, {Key: "delay1", Value: 2}}}
	_, a := packSeqConfigs(withZero, seqPack, nil)
	_, b := packSeqConfigs(withoutZero, seqPack, nil)
	if !bytes.Equal(a.Dat.Data, b.Dat.Data) {
		t.Errorf("seq: zero-suffix keys changed the output:\n got % x\nwant % x", a.Dat.Data, b.Dat.Data)
	}

	// ObjConfig.ts:263: recol10s is slot 9 — a ten-entry opcode 40 block.
	objPack := newTestPF("obj", map[int]string{0: "o"})
	_, client, err := packObjConfigs(map[string][]ConfigLine{"o": {
		{Key: "recol0s", Value: 5}, // slot -1: dropped
		{Key: "recol10s", Value: 7}, {Key: "recol10d", Value: 8},
	}}, objPack, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte{0, 1, 40, 10}, bytes.Repeat([]byte{0, 0, 0, 0}, 9)...)
	want = append(want, 0, 7, 0, 8)
	if !bytes.HasPrefix(client.Dat.Data, want) {
		t.Errorf("obj recol10: got % x, want prefix % x", client.Dat.Data, want)
	}

	// SpotAnimConfig.ts:123-131: the index is used in arithmetic, so a
	// suffix with no number makes the opcode NaN → byte 0; a key that does
	// not end in 's' is the 'd' form.
	spotPack := newTestPF("spotanim", map[int]string{0: "p"})
	_, sc := packSpotAnimConfigs(map[string][]ConfigLine{"p": {
		{Key: "recol10s", Value: 1}, {Key: "recol2x", Value: 2}, {Key: "recolxs", Value: 3},
	}}, spotPack, nil)
	wantSpot := []byte{0, 1, 49, 0, 1, 51, 0, 2, 0, 0, 3, 0}
	if !bytes.Equal(sc.Dat.Data, wantSpot) {
		t.Errorf("spotanim recol: got % x, want % x", sc.Dat.Data, wantSpot)
	}

	// MesAnimConfig.ts:70-76: Number(suffix) — "len" is 0 → opcode 1,
	// "len2.5" → opcode 2.5 → byte 2, "len1x" is NaN → skipped.
	mesPack := newTestPF("mesanim", map[int]string{0: "m"})
	pd := packMesAnimConfigs(map[string][]ConfigLine{"m": {
		{Key: "len", Value: 1}, {Key: "len2.5", Value: 2}, {Key: "len1x", Value: 3}, {Key: "len 4 ", Value: 4},
	}}, mesPack, nil)
	wantMes := []byte{0, 1, 1, 0, 1, 2, 0, 2, 4, 0, 4, 250, 'm', 10, 0}
	if !bytes.Equal(pd.Dat.Data, wantMes) {
		t.Errorf("mesanim len keys: got % x, want % x", pd.Dat.Data, wantMes)
	}
}
