package script

import (
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Provider.Parse against ScriptProvider.parse on script packs that are not
// well formed.
//
// testdata/ts245_scriptpack_vectors.txt: script packs (script.idx, script.dat)
// that are well formed or damaged in one way each, with what
// ScriptProvider.parse returned for each — RUN on a provider that already held
// one script — and what the provider held afterwards (decode.mts --packs).
// Regenerate like the decode vectors, with GOSCAPE_SCRIPTPACK_CORPUS_OUT and
// `bun run gen/decode.mts --packs <in> <out>`.

//go:embed testdata/ts245_scriptpack_vectors.txt
var scriptPackVectors string

type packCase struct{ idx, dat []byte }

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func scriptPackCorpus() []packCase {
	script := func(name string, key uint32) []byte {
		return corpusScript{name: name, source: "p.rs2", key: key, lines: [][2]uint32{{0, 1}}, code: code(int(OpReturn), 0), count: 1}.blob()
	}
	a, b, c := script("[proc,a]", 0xFFFFFFFF), script("[opnpc1,b]", 0x0001280B), script("[label,c]", 0xFFFFFFFF)
	be := func(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }
	// pack builds the two files: the dat's script count and version, the
	// idx's skipped word and one size per blob (the blob's length unless
	// sizes says otherwise).
	pack := func(entries, version int, blobs [][]byte, sizes ...int) packCase {
		pc := packCase{idx: be(entries), dat: append(be(entries), be(version)...)}
		for i, blob := range blobs {
			size := len(blob)
			if i < len(sizes) && sizes[i] != -99 {
				size = sizes[i]
			}
			pc.idx = append(pc.idx, be(size)...)
			pc.dat = append(pc.dat, blob...)
		}
		return pc
	}
	const v = CompilerVersion
	var out []packCase
	add := func(pc packCase) { out = append(out, pc) }
	cut := func(pc packCase, datBytes, idxBytes int) packCase {
		return packCase{idx: pc.idx[:len(pc.idx)-idxBytes], dat: pc.dat[:len(pc.dat)-datBytes]}
	}

	good := pack(3, v, [][]byte{a, b, c})
	add(good)
	add(pack(0, v, nil))
	add(pack(5, v, [][]byte{a, nil, b, nil, c}))                                                 // empty slots
	add(pack(3, v, [][]byte{a, script("[proc,a]", 0x0001280B), script("[proc,z]", 0x0001280B)})) // a name and a key twice
	add(pack(2, v, [][]byte{script("", 0), script("", 0xFFFFFFFE)}))

	// one script that does not decode, in each of the three ways and in each position
	bad := [][]byte{make([]byte, 10), append(slices.Clone(a[:len(a)-2]), 0xFF, 0xFF), slices.Repeat([]byte{'a'}, 16)}
	for _, x := range bad {
		add(pack(3, v, [][]byte{x, b, c}))
		add(pack(3, v, [][]byte{a, x, c}))
		add(pack(3, v, [][]byte{a, b, x}))
	}

	// script.dat cut short: the last script loses its tail, or all of itself, or more
	for _, n := range []int{1, 2, 3, 5, 14, 15, 16, 20, len(c) - 1, len(c), len(c) + 1, len(c) + len(b), len(c) + len(b) + len(a)} {
		add(cut(good, n, 0))
	}
	// script.idx cut short, or with sizes the dat's count does not reach
	for _, n := range []int{1, 3, 4, 5, 8, 12} {
		add(cut(good, 0, n))
	}
	add(packCase{idx: append(slices.Clone(good.idx), be(500)...), dat: good.dat})
	add(packCase{idx: []byte{0, 0}, dat: pack(0, v, nil).dat})
	add(packCase{idx: []byte{0, 0, 0}, dat: pack(1, v, [][]byte{a}).dat})

	// sizes that are not the scripts'
	add(pack(3, v, [][]byte{a, b, c}, -1))
	add(pack(3, v, [][]byte{a, b, c}, -99, -0x80000000))
	add(pack(3, v, [][]byte{a, b, c}, -99, -99, len(c)+16))
	add(pack(3, v, [][]byte{a, b, c}, -99, -99, len(c)+100))
	add(pack(3, v, [][]byte{a, b, c}, -99, -99, len(c)+4096))
	add(pack(3, v, [][]byte{a, b, c}, len(a)-1))
	add(pack(3, v, [][]byte{a, b, c}, len(a)+1))
	add(pack(3, v, [][]byte{a, b, c}, -99, 15))

	// script counts that are not the pack's
	add(pack(-1, v, [][]byte{a, b, c}))
	add(pack(-0x80000000, v, nil))
	add(pack(0x7FFFFFFF, v, [][]byte{a, b, c}))
	add(pack(4, v, [][]byte{a, b, c}))
	add(pack(2, v, [][]byte{a, b, c}))
	add(pack(1, v, [][]byte{bad[0], b, c}))

	// another compiler's version; files too short to say
	for _, version := range []int{0, v - 1, v + 1, -1} {
		add(pack(3, version, [][]byte{a, b, c}))
	}
	add(packCase{idx: good.idx, dat: nil})
	add(packCase{idx: nil, dat: good.dat})
	add(packCase{idx: nil, dat: nil})
	for _, n := range []int{1, 3, 4, 7, 8} {
		add(packCase{idx: good.idx, dat: good.dat[:n]})
	}
	add(packCase{idx: good.idx, dat: append(be(3), be(v + 1)[:3]...)})
	return out
}

// holds renders what a Provider holds, as decode.mts renders the reference's.
func (p *Provider) holds() string {
	id := func(f *ScriptFile) int { return slices.Index(p.scripts, f) }
	var ids, names, keys []string
	for i, f := range p.scripts {
		if f != nil {
			ids = append(ids, strconv.Itoa(i))
		}
	}
	for name, f := range p.byName {
		names = append(names, fmt.Sprintf("%x=%d", name, id(f)))
	}
	for key, f := range p.byKey {
		keys = append(keys, fmt.Sprintf("%d=%d", int32(key), id(f)))
	}
	slices.Sort(names)
	slices.Sort(keys)
	return fmt.Sprintf("scripts=%d[%s] names=%s keys=%s", len(p.scripts), strings.Join(ids, ","), strings.Join(names, ","), strings.Join(keys, ","))
}

func TestProviderLoad_ReferenceVectors(t *testing.T) {
	corpus := scriptPackCorpus()
	if out := os.Getenv("GOSCAPE_SCRIPTPACK_CORPUS_OUT"); out != "" {
		var b strings.Builder
		for _, pc := range corpus {
			fmt.Fprintf(&b, "%x %x\n", pc.idx, pc.dat)
		}
		if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d packs to %s", len(corpus), out)
		return
	}

	row, counts := 0, map[string]int{}
	for line := range strings.Lines(scriptPackVectors) {
		line = strings.TrimRight(line, "\n")
		if line == "" || line[0] == '#' {
			continue
		}
		fields := strings.Split(line, "\t")
		if row >= len(corpus) || len(fields) != 3 || fields[0] != fmt.Sprintf("%x %x", corpus[row].idx, corpus[row].dat) {
			t.Fatalf("vector %d is not pack %d of scriptPackCorpus: regenerate the file", row, row)
		}
		wantVerdict, wantHolds := fields[1], fields[2]

		// a provider that already holds one script, as after an earlier load
		p := NewProvider(discardLogger())
		p.RegisterAt(0, &ScriptFile{Name: "[proc,old]", LookupKey: 77})

		n, err := p.Parse(corpus[row].dat, corpus[row].idx)
		// The reference's three failures (see ErrScriptPack*): parse returns
		// -1; the process exits; an exception leaves parse. goscape returns
		// -1 for each, with the error that says which.
		var got string
		switch {
		case err == nil:
			got = fmt.Sprintf("return %d", n)
		case n != -1:
			got = fmt.Sprintf("an error with a count of %d", n)
		case errors.Is(err, ErrScriptPackDecode):
			got = "return -1"
		case errors.Is(err, ErrScriptPackFatal):
			got = "fatal"
		case errors.Is(err, ErrScriptPackRange):
			got = "uncaught RangeError"
		default:
			got = "error " + err.Error()
		}
		if got != wantVerdict {
			t.Errorf("pack %d (idx %x): got %q (%v), want %q", row, corpus[row].idx, got, err, wantVerdict)
		}
		if holds := p.holds(); holds != wantHolds {
			t.Errorf("pack %d (idx %x), %s: the provider holds\n got  %s\n want %s", row, corpus[row].idx, wantVerdict, holds, wantHolds)
		}
		counts[strings.TrimRight(wantVerdict, "0123456789")]++
		row++
	}
	if row != len(corpus) {
		t.Fatalf("%d vectors for %d packs: regenerate the file", row, len(corpus))
	}
	t.Logf("%d packs: %v", row, counts)
}

// A script indexed far past the end of script.dat is not padded with zeros
// and decoded, as the reference would (DEVIATION, see maxScriptPadding): the
// load fails, at once and without the allocation.
func TestProviderParse_HugeIndexedSizeFailsTheLoad(t *testing.T) {
	a := corpusScript{name: "[proc,a]", key: 0xFFFFFFFF, code: code(int(OpReturn), 0), count: 1}.blob()
	for _, size := range []int{len(a) + maxScriptPadding + 1, 0x7FFFFFFF} {
		dat := append(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 1), CompilerVersion), a...)
		idx := binary.BigEndian.AppendUint32(make([]byte, 4), uint32(size))
		p := NewProvider(discardLogger())
		p.RegisterAt(0, &ScriptFile{Name: "[proc,old]", LookupKey: 77})
		if n, err := p.Parse(dat, idx); n != -1 || !errors.Is(err, ErrScriptPackDecode) {
			t.Errorf("size %d: Parse = %d, %v; want -1 and ErrScriptPackDecode", size, n, err)
		}
		if p.GetByName("[proc,old]") == nil || p.GetByName("[proc,a]") != nil {
			t.Errorf("size %d: a failed load changed what the provider holds", size)
		}
	}
}
