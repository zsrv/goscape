package pack

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadOrderNumericLines(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.order")
	if err := os.WriteFile(p, []byte("0\n5\n\n12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadOrder(p)
	want := []int{0, 5, 12}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestLoadOrderMissing(t *testing.T) {
	if got := LoadOrder("/nonexistent.order"); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

// TestLoadPack_NameEndsAtSecondEquals: TS loadPack destructures
// `const [id, name] = x.split('=')` (NameMap.ts:26), so "1=b=c" is "b".
// By reading: at this pin one unpack tool calls loadPack
// (tools/unpack/sound/PrintOrderDirectory.ts:34 @2e3bcf43); nothing in the
// packer does, and nothing calls LoadPack here.
func TestLoadPack_NameEndsAtSecondEquals(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.pack")
	if err := os.WriteFile(p, []byte("0=a\n1=b=c\n2=d="), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := LoadPack(p), []string{"a", "b", "d"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLoadPackSparseArray(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.pack")
	if err := os.WriteFile(p, []byte("0=alpha\n3=delta\n5=epsilon"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadPack(p)
	if len(got) < 6 {
		t.Fatalf("len=%d, want ≥6 (sparse)", len(got))
	}
	if got[0] != "alpha" || got[3] != "delta" || got[5] != "epsilon" {
		t.Fatalf("indexed values wrong: %v", got)
	}
	if got[1] != "" || got[2] != "" || got[4] != "" {
		t.Fatalf("gaps not preserved as empty: %v", got)
	}
}

func TestLoadDirExactDoesNotFilterEmpties(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("a\n\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	var got [][]string
	LoadDirExact(dir, ".txt", func(src []string, _, _ string) {
		got = append(got, src)
	})
	if len(got) != 1 {
		t.Fatalf("expected 1 file, got %d", len(got))
	}
	// TS LoadDirExact does NOT filter empties; should see ["a","","b",""] (trailing newline → empty).
	if len(got[0]) != 4 {
		t.Fatalf("expected 4 lines (incl empties), got %d: %v", len(got[0]), got[0])
	}
}

func TestNameMapLoadDirFiltersEmpties(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("a\n\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	var got [][]string
	NameMapLoadDir(dir, ".txt", func(src []string, _, _ string) {
		got = append(got, src)
	})
	if len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("expected 1 file with 2 non-empty lines, got %v", got)
	}
}

// TestLoadPack_LoneCR pins loadPack at the rev-254 pin (NameMap.ts:18-32 @
// 2e3bcf43): 'ascii' decoding and split(/\r?\n/), so a lone \r stays in
// the line. "1\r2=beta" then has the id text "1\r2", which is not an array
// index (TS sets a named property), so only id 0 is loaded. (The rev-244
// pin stripped every \r, and this test used to expect id 12 = "beta".)
func TestLoadPack_LoneCR(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cr.pack")
	if err := os.WriteFile(p, []byte("0=alpha\r\n1\r2=beta"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadPack(p)
	if want := []string{"alpha"}; !slices.Equal(got, want) {
		t.Fatalf("LoadPack = %q, want %q", got, want)
	}
}

// TestLoadOrder_LenientLines pins loadOrder (NameMap.ts:4-14 @ 2e3bcf43):
// split(/\r?\n/), empty lines dropped, parseInt per line — so "1\r2" is 1
// and "12 " is 12. (This test used to pin the rev-244 strip-every-\r
// behaviour: "1\r2\n3" → [12, 3].)
func TestLoadOrder_LenientLines(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cr.order")
	if err := os.WriteFile(p, []byte("1\r2\n3\r\n\n12 \n 7 // seven\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := LoadOrder(p)
	want := []int{1, 3, 12, 7}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestNameMapReaders_ASCII pins the 'ascii' decoding of the NameMap.ts
// readers: a UTF-8 "é" (C3 A9) in a pack name reads as "C)".
func TestNameMapReaders_ASCII(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.pack")
	if err := os.WriteFile(p, []byte("0=caf\xc3\xa9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	if got, want := LoadPack(p), []string{"cafC)"}; !slices.Equal(got, want) {
		t.Errorf("LoadPack = %q, want %q", got, want)
	}
	var lines []string
	NameMapLoadDir(dir, ".pack", func(src []string, _, _ string) { lines = src })
	if want := []string{"0=cafC)"}; !slices.Equal(lines, want) {
		t.Errorf("NameMapLoadDir = %q, want %q", lines, want)
	}
}
