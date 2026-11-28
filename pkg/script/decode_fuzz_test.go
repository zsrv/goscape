package script

import (
	"bufio"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The corpora under testdata/ are what Engine-TS e1dea19f makes of malformed
// script bytes, obtained by RUNNING it (bun 1.2.20):
// tools/serverdiff/ts/lift/scriptdecode.ts calls the reference's own
// ScriptFile.decode and ScriptProvider.parse on every input and writes down
// the result. Each line is "<input>\t<what the reference did>".
//
// decode_fuzz.tsv.gz — 2,284 script blobs: 23 hand-built scripts (among them
// the bytes the compiler writes for a string with a character outside the
// BMP, whose low byte 00 ends the string early — `mes("😀")` is `3d 00`),
// every truncation of four of them from the end and every third from the
// front, 1,600 seeded mutations (bit flips, byte overwrites, insertions,
// deletions, the trailer-length word and other counts rewritten), runs of
// 00 and ff, and 300 random blobs. The reference threw on 1,129 of them.
//
// parse_fuzz.tsv.gz — 79 (script.dat, script.idx) pairs, see
// TestParseMatchesScriptProviderParse.
//
// The inputs are tools/serverdiff/ts/lift/scriptdecode_inputs.py's (seeded).

func readCorpus(t *testing.T, name string) [][2]string {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		in, want, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("%s: line %d has no tab", name, len(out)+1)
		}
		out = append(out, [2]string{in, want})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	if s == "-" {
		return []byte{}
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// describeScript writes a decoded script the way the lift does
// (JSON.stringify of its `describe`).
func describeScript(f *ScriptFile) string {
	ints := func(n int, at func(i int) string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = at(i)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	var sw []string
	for _, table := range f.SwitchTables {
		keys := make([]int32, 0, len(table))
		for k := range table {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		sw = append(sw, ints(len(keys), func(i int) string { return fmt.Sprintf("[%d,%d]", keys[i], table[keys[i]]) }))
	}
	return fmt.Sprintf(`{"name":%q,"src":%q,"key":%d,"params":%s,"pcs":%s,"lines":%s,"locals":[%d,%d,%d,%d],"sw":[%s],"ops":%s,"ints":%s,"strs":%s}`,
		hex.EncodeToString([]byte(f.Name)), hex.EncodeToString([]byte(f.SourceFile)), int32(f.LookupKey),
		ints(len(f.ParamTypes), func(i int) string { return strconv.Itoa(int(f.ParamTypes[i])) }),
		ints(len(f.PCs), func(i int) string { return strconv.Itoa(int(int32(f.PCs[i]))) }),
		ints(len(f.Lines), func(i int) string { return strconv.Itoa(int(int32(f.Lines[i]))) }),
		f.IntLocalCount, f.StringLocalCount, f.IntArgCount, f.StringArgCount,
		strings.Join(sw, ","),
		ints(len(f.Opcodes), func(i int) string { return strconv.Itoa(int(f.Opcodes[i])) }),
		ints(len(f.Opcodes), func(i int) string {
			if f.Opcodes[i] == OpPushConstantString {
				return "null"
			}
			return strconv.Itoa(int(f.IntOperands[i]))
		}),
		ints(len(f.Opcodes), func(i int) string {
			if f.Opcodes[i] != OpPushConstantString {
				return "null"
			}
			return strconv.Quote(hex.EncodeToString([]byte(f.StringOperands[i])))
		}))
}

// Decode makes of every blob what ScriptFile.decode makes of it: the same
// script, or an error where the reference throws — and it never panics.
func TestDecodeMatchesScriptFileDecode(t *testing.T) {
	corpus := readCorpus(t, "decode_fuzz.tsv.gz")
	if len(corpus) != 2284 {
		t.Fatalf("corpus has %d cases, want 2284", len(corpus))
	}
	threw, bad := 0, 0
	for n, c := range corpus {
		blob := unhex(t, c[0])
		got := func() (got string) {
			defer func() {
				if r := recover(); r != nil {
					got = fmt.Sprint("PANIC ", r)
				}
			}()
			f, err := Decode(blob)
			if err != nil {
				return "throw"
			}
			return describeScript(f)
		}()
		want := c[1]
		if strings.HasPrefix(want, "throw ") {
			threw++
			want = "throw"
		}
		if got != want {
			bad++
			if bad <= 12 {
				t.Errorf("case %d (%d bytes) %s\n got %s\nwant %s", n, len(blob), c[0], got, want)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d blobs decoded differently from ScriptFile.decode", bad, len(corpus))
	}
	if threw != 1129 {
		t.Errorf("the reference threw on %d blobs, want 1129", threw)
	}
}
