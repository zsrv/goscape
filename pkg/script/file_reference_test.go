package script

import (
	"bufio"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// decodeCanon is Decode's result in the form testdata/ts254gen/scriptdecode.mts
// prints the reference decoder's: every field of the script, or "throw".
func decodeCanon(data []byte) string {
	f, err := Decode(data)
	if err != nil {
		return "throw"
	}
	ints := func(n int, at func(i int) int64) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprint(at(i))
		}
		return strings.Join(parts, ",")
	}
	tables := make([]string, len(f.SwitchTables))
	for i, t := range f.SwitchTables {
		var cases []string
		for k, v := range t {
			cases = append(cases, fmt.Sprintf("%d:%d", k, v))
		}
		slices.Sort(cases)
		tables[i] = strings.Join(cases, " ")
	}
	strs := make([]string, len(f.StringOperands))
	for i, s := range f.StringOperands {
		strs[i] = hex.EncodeToString([]byte(s))
	}
	return strings.Join([]string{
		"ok",
		"name=" + hex.EncodeToString([]byte(f.Name)),
		"src=" + hex.EncodeToString([]byte(f.SourceFile)),
		fmt.Sprintf("key=%d", int32(f.LookupKey)),
		"params=" + ints(len(f.ParamTypes), func(i int) int64 { return int64(f.ParamTypes[i]) }),
		"pcs=" + ints(len(f.PCs), func(i int) int64 { return int64(int32(f.PCs[i])) }),
		"lines=" + ints(len(f.Lines), func(i int) int64 { return int64(int32(f.Lines[i])) }),
		fmt.Sprintf("locals=%d,%d,%d,%d", f.IntLocalCount, f.StringLocalCount, f.IntArgCount, f.StringArgCount),
		"switch=" + strings.Join(tables, "|"),
		fmt.Sprintf("n=%d", len(f.Opcodes)),
		"ops=" + ints(len(f.Opcodes), func(i int) int64 { return int64(f.Opcodes[i]) }),
		"ints=" + ints(len(f.IntOperands), func(i int) int64 { return int64(f.IntOperands[i]) }),
		"strs=" + strings.Join(strs, ","),
	}, " ")
}

// TestDecode_ReferenceCorpus replays testdata/ts254_scriptdecode.txt.gz: script
// blobs — well-formed ones, every truncation of them, bit flips, overwritten
// trailers, random bytes, and each of those that decodes with the right
// instruction count in its trailer — each with what ScriptFile.decode of Engine-TS
// fba2f4a3 made of it, RUN under node (testdata/ts254gen/scriptdecode.mts).
// Decode must return the same script, field for field, or fail where the
// reference throws; and must never panic.
func TestDecode_ReferenceCorpus(t *testing.T) {
	file, err := os.Open("testdata/ts254_scriptdecode.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	cases, throws, fails := 0, 0, 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		in, want, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("bad line %q", line)
		}
		data, err := hex.DecodeString(in)
		if err != nil {
			t.Fatal(err)
		}
		cases++
		if want == "throw" {
			throws++
		}
		if got := decodeCanon(data); got != want {
			if fails++; fails <= 10 {
				t.Errorf("%s\n  got  %s\n  want %s", in, got, want)
			}
		}
	}
	if fails > 10 {
		t.Errorf("... and %d more", fails-10)
	}
	t.Logf("%d blobs, %d of them thrown out by the reference", cases, throws)
	if _, err := Decode(nil); err == nil {
		t.Error("Decode(nil) succeeded")
	}
	if cases != 9422 {
		t.Errorf("%d cases, want 9422", cases)
	}
}

// FuzzDecode: no input makes Decode panic or allocate without bound.
func FuzzDecode(f *testing.F) {
	f.Add([]byte{})
	f.Add(make([]byte, 16))
	f.Add([]byte("a\x00b\x00\xff\xff\xff\xff\x00\x00\x00\x00\x15\x00\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x0d"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		_ = decodeCanon(data)
	})
}

// TestLineNumber_ReferenceVectors replays testdata/ts254_linenumber.txt: what
// `${script.lineNumber(pc)}` — the line a script error's backtrace prints
// (ScriptRunner.ts:195,200 @1d25566c) — is for eleven line tables at twelve
// pcs each, RUN under node at the pin by testdata/ts254gen/linenumber.mts on
// scripts the reference decoded from the blobs in the file. A missing line is
// "undefined" (an empty table, a first entry above the pc) and both columns
// of the table are signed. goscape printed 0 for the first and read the
// lines unsigned.
func TestLineNumber_ReferenceVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/ts254_linenumber.txt")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for line := range strings.Lines(string(raw)) {
		blobHex, results, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok {
			t.Fatalf("malformed vector %q", line)
		}
		blob, err := hex.DecodeString(blobHex)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Decode(blob)
		if err != nil {
			t.Fatalf("Decode(%s): %v; the reference decodes it", blobHex, err)
		}
		for result := range strings.FieldsSeq(results) {
			pcText, want, _ := strings.Cut(result, "=")
			var pc int
			if _, err := fmt.Sscan(pcText, &pc); err != nil {
				t.Fatal(err)
			}
			if got := lineText(f, pc); got != want {
				t.Errorf("line table pcs=%v lines=%v, pc %d: %q, want %q", f.PCs, f.Lines, pc, got, want)
			}
			checked++
		}
	}
	if checked != 11*12 {
		t.Errorf("checked %d results, want %d", checked, 11*12)
	}
}
