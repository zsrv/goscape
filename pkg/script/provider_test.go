package script

import (
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// buildFakeDat writes a minimal script.dat with the given version and one script entry.
func buildFakeDat(version int, entries [][]byte) []byte {
	var dat []byte
	dat = binary.BigEndian.AppendUint32(dat, uint32(len(entries)))
	dat = binary.BigEndian.AppendUint32(dat, uint32(version))
	for _, e := range entries {
		dat = append(dat, e...)
	}
	return dat
}

// buildFakeIdx writes a minimal script.idx for the given entry sizes.
func buildFakeIdx(sizes []int) []byte {
	var idx []byte
	idx = binary.BigEndian.AppendUint32(idx, uint32(len(sizes))) // entryCount header
	for _, s := range sizes {
		idx = binary.BigEndian.AppendUint32(idx, uint32(s))
	}
	return idx
}

// buildTrivialScript builds the smallest decodable script blob.
func buildTrivialScript(name string, lookupKey uint32) []byte {
	instrs := []testInstr{{op: OpReturn, intOp: 0}}
	return buildScript(name, "test.rs2", lookupKey, 0, 0, 0, 0, instrs)
}

func TestProviderLoadDiagnosticsUseInjectedLogger(t *testing.T) {
	rec, lg := captureLogger()
	p := NewProvider(lg)

	dir := t.TempDir()
	// entryCount=1 but the dat carries no blob bytes; idx declares size 10 for
	// id 0: ten zero bytes are decoded, which throws (minimum length), and
	// the load fails as a whole.
	dat := buildFakeDat(CompilerVersion, [][]byte{{}})
	idx := buildFakeIdx([]int{10})
	if err := os.WriteFile(filepath.Join(dir, "script.dat"), dat, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script.idx"), idx, 0644); err != nil {
		t.Fatal(err)
	}

	if n, err := p.Load(dir); err == nil || n != -1 {
		t.Fatalf("Load = %d, %v; want -1 and an error", n, err)
	}

	found := false
	for i := range rec.records {
		if strings.HasPrefix(rec.records[i].Message, "script.Load: failed to load script") {
			found = true
		}
	}
	if !found {
		t.Fatalf("want the 'failed to load script' diagnostic on the injected logger; got %d records", len(rec.records))
	}
}

// TestProviderParse_ReferenceBehaviour: what ScriptProvider.parse of
// Engine-TS fba2f4a3 does with a pack, one case after the other on ONE
// provider (the tables of a failed load are those of the load before). The
// expected values are from RUNNING parse under node on the same bytes, and
// then asking getByName / get (testdata/ts245gen/providerparse.mts).
func TestProviderParse_ReferenceBehaviour(t *testing.T) {
	be := func(n int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(n)) }
	mk := func(name string) []byte {
		b := append([]byte(name), 0)
		b = append(b, "t.rs2\x00\xff\xff\xff\xff\x00\x00\x00\x00\x15\x00"...)
		b = append(b, be(1)...)
		return append(b, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1)
	}
	a, b, c := mk("[proc,a]"), mk("[proc,b]"), mk("[proc,c]")
	type script struct {
		name string
		n    int
	}
	none := script{name: "none"}
	cases := []struct {
		label   string
		entries int
		sizes   []int
		blobs   [][]byte
		want    int // parse's result; -1 with the tables untouched
		fails   bool
		names   string // which of [proc,a] [proc,b] [proc,c] "" are known afterwards
		s0, s1  script
	}{
		{"two good scripts", 2, []int{len(a), len(b)}, [][]byte{a, b}, 2, false, "ab", script{"[proc,a]", 1}, script{"[proc,b]", 1}},
		{"second script is a 10-byte blob", 2, []int{len(a), 10}, [][]byte{c, b[:10]}, -1, true, "ab", script{"[proc,a]", 1}, script{"[proc,b]", 1}},
		{"reload: one script, another name", 1, []int{len(c)}, [][]byte{c}, 1, false, "c", script{"[proc,c]", 1}, none},
		{"a size of zero is no script", 2, []int{0, len(b)}, [][]byte{b}, 1, false, "b", none, script{"[proc,b]", 1}},
		{"negative size", 2, []int{len(a), -5}, [][]byte{a}, -1, true, "b", none, script{"[proc,b]", 1}},
		{"dat ends 6 bytes into the second script", 2, []int{len(a), len(b)}, [][]byte{a, b[:6]}, -1, true, "b", none, script{"[proc,b]", 1}},
		{"dat ends 6 bytes before the end of the second script", 2, []int{len(a), len(b)}, [][]byte{a, b[:len(b)-6]}, -1, true, "b", none, script{"[proc,b]", 1}},
		{"dat holds no blob at all, size 40", 1, []int{40}, nil, -1, true, "b", none, script{"[proc,b]", 1}},
		// DEVIATION: the reference throws a RangeError out of parse here;
		// Load fails the load, tables untouched.
		{"idx has fewer sizes than the dat has entries", 3, []int{len(a), len(b)}, [][]byte{a, b}, -1, true, "b", none, script{"[proc,b]", 1}},
		{"negative entry count", -1, []int{len(a)}, [][]byte{a}, -1, true, "b", none, script{"[proc,b]", 1}},
		{"good pack again", 2, []int{len(a), len(b)}, [][]byte{a, b}, 2, false, "ab", script{"[proc,a]", 1}, script{"[proc,b]", 1}},
	}
	p := NewProvider(slog.New(slog.DiscardHandler))
	for _, tc := range cases {
		dat := append(be(tc.entries), be(CompilerVersion)...)
		for _, blob := range tc.blobs {
			dat = append(dat, blob...)
		}
		idx := be(tc.entries)
		for _, size := range tc.sizes {
			idx = append(idx, be(size)...)
		}
		got, err := p.parse(dat, idx)
		if got != tc.want || (err != nil) != tc.fails {
			t.Errorf("%s: parse = %d, %v; want %d, error %v", tc.label, got, err, tc.want, tc.fails)
		}
		names := ""
		for _, n := range []struct{ name, tag string }{{"[proc,a]", "a"}, {"[proc,b]", "b"}, {"[proc,c]", "c"}, {"", "_"}} {
			if p.GetByName(n.name) != nil {
				names += n.tag
			}
		}
		if names != tc.names {
			t.Errorf("%s: names known afterwards %q, want %q", tc.label, names, tc.names)
		}
		for id, want := range []script{tc.s0, tc.s1} {
			got := none
			if f := p.GetByID(uint32(id)); f != nil {
				got = script{f.Name, len(f.Opcodes)}
			}
			if got != want {
				t.Errorf("%s: script %d afterwards is %+v, want %+v", tc.label, id, got, want)
			}
		}
	}
}

func TestProviderRejectsVersionMismatch(t *testing.T) {
	dir := t.TempDir()

	blob := buildTrivialScript("[proc,x]", 0xFFFFFFFF)
	dat := buildFakeDat(19, [][]byte{blob}) // wrong version
	idx := buildFakeIdx([]int{len(blob)})

	if err := os.WriteFile(filepath.Join(dir, "script.dat"), dat, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script.idx"), idx, 0644); err != nil {
		t.Fatal(err)
	}

	p := NewProvider()
	_, err := p.Load(dir)
	if err == nil {
		t.Fatal("expected error for version mismatch, got nil")
	}
}

func TestProviderLoadRealCache(t *testing.T) {
	// Pinned to the rev-274 reference cache (Engine-TS dee467c8, compiler
	// version 27) — the repo's own data/pack is revision-specific generated
	// output that refreshes later in the migration (Task T24); per-branch
	// reference pinning avoids the cross-revision-cache hazard.
	ref := os.Getenv("GOSCAPE_REF245_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF245_DIR not set; skipping real-cache load")
	}
	cacheDir := filepath.Join(ref, "data", "pack", "server")
	if _, err := os.Stat(filepath.Join(cacheDir, "script.dat")); os.IsNotExist(err) {
		t.Skip("Server245.2-ref cache not present; skipping")
	}

	p := NewProvider()
	if _, err := p.Load(cacheDir); err != nil {
		t.Fatalf("Load real cache: %v", err)
	}
	if p.Count() == 0 {
		t.Fatal("expected non-zero script count")
	}

	// GetByName should return at least one script.
	var found *ScriptFile
	for name := range p.byName {
		found = p.GetByName(name)
		if found != nil {
			break
		}
	}
	if found == nil {
		t.Fatal("GetByName returned nil for all known names")
	}
}

func TestProviderGetByTriggerFallback(t *testing.T) {
	// Build three scripts with specific/category/global lookup keys for trigger=5.
	trigger := ServerTriggerType(5)
	typeID := 10
	catID := 3

	specificKey := LookupKeyForType(trigger, typeID)
	categoryKey := LookupKeyForCategory(trigger, catID)
	globalKey := uint32(trigger)

	p := NewProvider()
	p.byKey = make(map[uint32]*ScriptFile)
	p.byName = make(map[string]*ScriptFile)

	specific := &ScriptFile{Name: "specific", LookupKey: specificKey}
	category := &ScriptFile{Name: "category", LookupKey: categoryKey}
	global := &ScriptFile{Name: "global", LookupKey: globalKey}

	p.byKey[specificKey] = specific
	p.byKey[categoryKey] = category
	p.byKey[globalKey] = global

	// All three present: specific wins.
	got := p.GetByTrigger(trigger, typeID, catID)
	if got != specific {
		t.Errorf("expected specific, got %v", got)
	}

	// Remove specific: category wins.
	delete(p.byKey, specificKey)
	got = p.GetByTrigger(trigger, typeID, catID)
	if got != category {
		t.Errorf("expected category, got %v", got)
	}

	// Remove category: global wins.
	delete(p.byKey, categoryKey)
	got = p.GetByTrigger(trigger, typeID, catID)
	if got != global {
		t.Errorf("expected global, got %v", got)
	}

	// Remove global: nil.
	delete(p.byKey, globalKey)
	got = p.GetByTrigger(trigger, typeID, catID)
	if got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

func TestProviderByNameUnique(t *testing.T) {
	// When two scripts share a name, the last-decoded wins (map overwrite).
	dir := t.TempDir()

	blob1 := buildTrivialScript("[proc,x]", 0xFFFFFFFF)
	blob2 := buildTrivialScript("[proc,x]", 0xFFFFFFFF) // same name, different blob

	dat := buildFakeDat(CompilerVersion, [][]byte{blob1, blob2})
	idx := buildFakeIdx([]int{len(blob1), len(blob2)})

	if err := os.WriteFile(filepath.Join(dir, "script.dat"), dat, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script.idx"), idx, 0644); err != nil {
		t.Fatal(err)
	}

	p := NewProvider()
	if _, err := p.Load(dir); err != nil {
		t.Fatalf("Load: %v", err)
	}

	f := p.GetByName("[proc,x]")
	if f == nil {
		t.Fatal("GetByName returned nil for existing name")
	}
	// Both blobs decode to the same content; just assert we got one back.
	if f.Name != "[proc,x]" {
		t.Errorf("name: got %q want %q", f.Name, "[proc,x]")
	}
}

func TestGetByLookupKey(t *testing.T) {
	p := NewProvider()
	f := &ScriptFile{Name: "[test,key]", LookupKey: 0x1234}
	p.Register(f)

	if got := p.GetByLookupKey(0x1234); got != f {
		t.Errorf("GetByLookupKey(0x1234): got %v, want %v", got, f)
	}
	if got := p.GetByLookupKey(0x9999); got != nil {
		t.Errorf("GetByLookupKey(missing): got %v, want nil", got)
	}
}

func TestGetByTriggerSpecificTypeOnly(t *testing.T) {
	p := NewProvider()
	typeKey := LookupKeyForType(TriggerAdvanceStat, 0) // stat 0 = Attack
	sf := &ScriptFile{Name: "[advancestat,attack]", LookupKey: typeKey}
	p.Register(sf)

	got := p.GetByTriggerSpecific(TriggerAdvanceStat, 0, -1)
	if got != sf {
		t.Errorf("type-specific lookup: got %v, want %v", got, sf)
	}
}

func TestGetByTriggerSpecificCategoryOnly(t *testing.T) {
	p := NewProvider()
	catKey := LookupKeyForCategory(TriggerChangeStat, 7) // category 7
	sf := &ScriptFile{Name: "[changestat,_cat7]", LookupKey: catKey}
	p.Register(sf)

	got := p.GetByTriggerSpecific(TriggerChangeStat, -1, 7)
	if got != sf {
		t.Errorf("category-only lookup: got %v, want %v", got, sf)
	}
}

func TestGetByTriggerSpecificGlobalOnly(t *testing.T) {
	p := NewProvider()
	globalKey := uint32(TriggerChangeStat)
	sf := &ScriptFile{Name: "[changestat,_]", LookupKey: globalKey}
	p.Register(sf)

	got := p.GetByTriggerSpecific(TriggerChangeStat, -1, -1)
	if got != sf {
		t.Errorf("global-only lookup: got %v, want %v", got, sf)
	}
}

func TestGetByTriggerSpecificNoFallback(t *testing.T) {
	// Register ONLY the global tier; specific lookup must NOT fall through.
	p := NewProvider()
	globalKey := uint32(TriggerAdvanceStat)
	p.Register(&ScriptFile{Name: "[advancestat,_]", LookupKey: globalKey})

	got := p.GetByTriggerSpecific(TriggerAdvanceStat, 0, -1)
	if got != nil {
		t.Errorf("type-specific lookup with only-global registered: got %v, want nil (no fallback)", got)
	}
}

func TestGetByTriggerSpecificTypeShortCircuitsCategory(t *testing.T) {
	// type=5, cat=3 — only category script registered. Specific must return nil
	// because typeID != -1 picks the type tier and ignores the cat tier.
	p := NewProvider()
	catKey := LookupKeyForCategory(TriggerChangeStat, 3)
	p.Register(&ScriptFile{Name: "[changestat,_cat3]", LookupKey: catKey})

	got := p.GetByTriggerSpecific(TriggerChangeStat, 5, 3)
	if got != nil {
		t.Errorf("type-tier short-circuit: got %v, want nil (cat ignored when type set)", got)
	}
}

func TestGetByTriggerSpecificMissingReturnsNil(t *testing.T) {
	p := NewProvider() // empty
	if got := p.GetByTriggerSpecific(TriggerChangeStat, 0, -1); got != nil {
		t.Errorf("empty provider: got %v, want nil", got)
	}
}

func TestProviderLoad_ReturnsCountOfDecodedScripts(t *testing.T) {
	dir := t.TempDir()

	blob1 := buildTrivialScript("[proc,a]", 0xFFFFFFFF)
	blob2 := buildTrivialScript("[proc,b]", 0xFFFFFFFF)
	blob3 := buildTrivialScript("[proc,c]", 0xFFFFFFFF)

	dat := buildFakeDat(CompilerVersion, [][]byte{blob1, blob2, blob3})
	idx := buildFakeIdx([]int{len(blob1), len(blob2), len(blob3)})

	if err := os.WriteFile(filepath.Join(dir, "script.dat"), dat, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script.idx"), idx, 0644); err != nil {
		t.Fatal(err)
	}

	p := NewProvider()
	count, err := p.Load(dir)
	if err != nil {
		t.Fatalf("Load returned err: %v", err)
	}
	if count != 3 {
		t.Errorf("count: got %d, want 3", count)
	}
}

func TestProviderLoad_ReturnsMinusOneOnReadError(t *testing.T) {
	p := NewProvider()
	count, err := p.Load(t.TempDir()) // empty dir → script.dat ReadFile fails
	if err == nil {
		t.Fatal("Load expected to return error on missing dat")
	}
	if count != -1 {
		t.Errorf("count: got %d, want -1 on top-level error", count)
	}
}

func TestProviderNames(t *testing.T) {
	p := NewProvider()
	p.Register(&ScriptFile{Name: "[opheldu,tinderbox]", LookupKey: 0xFFFFFFFF})
	p.Register(&ScriptFile{Name: "[opheldu,logs]", LookupKey: 0xFFFFFFFF})
	p.Register(&ScriptFile{Name: "[proc,unrelated]", LookupKey: 0xFFFFFFFF})

	got := p.Names()
	slices.Sort(got)
	want := []string{"[opheldu,logs]", "[opheldu,tinderbox]", "[proc,unrelated]"}
	if !slices.Equal(got, want) {
		t.Errorf("Names(): got %v, want %v", got, want)
	}
}
