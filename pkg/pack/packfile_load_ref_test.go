package pack

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// describePack renders a PackFile the way the TS harness printed one:
// max, the id->name entries by id, the distinct names sorted, and the
// name->id entries sorted by name.
func describePack(pf *PackFile) string {
	var entries, names, n2i []string
	for _, id := range slices.Sorted(maps.Keys(pf.Pack)) {
		entries = append(entries, fmt.Sprintf("%d=%q", id, pf.Pack[id]))
	}
	for _, name := range slices.Sorted(maps.Keys(pf.Names)) {
		names = append(names, fmt.Sprintf("%q", name))
	}
	for _, name := range slices.Sorted(maps.Keys(pf.NameToID)) {
		n2i = append(n2i, fmt.Sprintf("%q->%d", name, pf.NameToID[name]))
	}
	return fmt.Sprintf("max=%d pack{%s} names[%s] nameToId{%s}",
		pf.Max, strings.Join(entries, " "), strings.Join(names, ","), strings.Join(n2i, " "))
}

// emptyPackFile is a PackFile that has not been loaded (NewPackFile reloads on
// construction, as the TS constructor does at this pin).
func emptyPackFile(srcDir, packType string) *PackFile {
	return &PackFile{
		Type:     packType,
		SrcDir:   srcDir,
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
}

// TestPackFileLoad_ReferenceVectors: what TS PackFile.load makes of each kind
// of line (tools/pack/PackFileBase.ts:50-72 @ 2e3bcf43). Every `want` is the
// state of a TS PackFile after load() was RUN on that file content at the pin
// (bun, the 254 reference tools)
// (names and name->id pairs listed in sorted order here), or the message it
// threw.
//
// goscape took everything after the first '=' as the name: "1=b=c" was
// "b=c" and "0=a=" was "a=" where TS has "b" and "a", and "1==d" / "0=="
// loaded as "=d" / "=" where TS stops with "Pack file has an empty name".
func TestPackFileLoad_ReferenceVectors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       string // describePack, or "THROW <message>"
	}{
		{"plain", "0=a\n1=b\n", `max=2 pack{0="a" 1="b"} names["a","b"] nameToId{"a"->0 "b"->1}`},
		{"second equals", "0=a\n1=b=c\n2=d\n", `max=3 pack{0="a" 1="b" 2="d"} names["a","b","d"] nameToId{"a"->0 "b"->1 "d"->2}`},
		{"trailing equals", "0=a=\n", `max=1 pack{0="a"} names["a"] nameToId{"a"->0}`},
		{"double equals", "0=a\n1==d\n", "THROW pack file has an empty name t.pack:2"},
		{"double equals alone", "0==\n", "THROW pack file has an empty name t.pack:1"},
		{"empty name", "0=a\n1=\n2=c\n", "THROW pack file has an empty name t.pack:2"},
		{"no equals", "0=a\nnoeq\n2=c\n", `max=3 pack{0="a" 2="c"} names["a","c"] nameToId{"a"->0 "c"->2}`},
		{"non-digit id", "0=a\nx=y\n-1=m\n 3=e\n4 =n\n5=f\n", `max=6 pack{0="a" 5="f"} names["a","f"] nameToId{"a"->0 "f"->5}`},
		{"spaces kept", "0=a \n1= b\n2=c d\n", `max=3 pack{0="a " 1=" b" 2="c d"} names[" b","a ","c d"] nameToId{" b"->1 "a "->0 "c d"->2}`},
		{"leading zeros", "007=h\n08=i\n", `max=9 pack{7="h" 8="i"} names["h","i"] nameToId{"h"->7 "i"->8}`},
		{"crlf", "0=a\r\n1=b\r\n", `max=2 pack{0="a" 1="b"} names["a","b"] nameToId{"a"->0 "b"->1}`},
		{"lone cr", "0=a\r1=b\n", `max=1 pack{0="a\r1"} names["a\r1"] nameToId{"a\r1"->0}`},
		{"blank lines, no final newline", "\n0=a\n\n\n3=d", `max=4 pack{0="a" 3="d"} names["a","d"] nameToId{"a"->0 "d"->3}`},
		{"duplicate id", "0=a\n1=b\n0=z\n", `max=2 pack{0="z" 1="b"} names["b","z"] nameToId{"a"->0 "b"->1 "z"->0}`},
		{"duplicate name", "0=a\n1=a\n", `max=2 pack{0="a" 1="a"} names["a"] nameToId{"a"->1}`},
		{"ids past 32 bits", "2147483648=big\n4294967296=bigger\n", `max=4294967297 pack{2147483648="big" 4294967296="bigger"} names["big","bigger"] nameToId{"big"->2147483648 "bigger"->4294967296}`},
		{"digits then junk", "5x=a\n6=b\n", `max=7 pack{6="b"} names["b"] nameToId{"b"->6}`},
		{"empty file", "", `max=0 pack{} names[] nameToId{}`},
		{"non-ASCII digit", "١=a\n1=b\n", `max=2 pack{1="b"} names["b"] nameToId{"b"->1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "t.pack")
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			ClearFsCache()
			pf := emptyPackFile(filepath.Dir(path), "t")
			got := ""
			if err := pf.Load(path); err != nil {
				got = "THROW " + strings.Replace(err.Error(), filepath.Dir(path)+string(filepath.Separator), "", 1)
			} else {
				got = describePack(pf)
			}
			if got != tc.want {
				t.Errorf("\n got  %s\n want %s", got, tc.want)
			}
		})
	}
}

// TestPackFileLoad_IDTooLargeIsSkipped is a deliberate difference. RUN: TS
// registers `99999999999999999999=big` under the float 1e20 and sets max to
// 100000000000000000000, and every loop over the pack's ids (`for (let id =
// 0; id < Pack.max; id++)`, in each config packer) then never finishes.
// goscape leaves the line out.
func TestPackFileLoad_IDTooLargeIsSkipped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.pack")
	if err := os.WriteFile(path, []byte("0=a\n99999999999999999999=big\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	pf := emptyPackFile(filepath.Dir(path), "t")
	if err := pf.Load(path); err != nil {
		t.Fatal(err)
	}
	if got, want := describePack(pf), `max=1 pack{0="a"} names["a"] nameToId{"a"->0}`; got != want {
		t.Errorf("\n got  %s\n want %s", got, want)
	}
}
