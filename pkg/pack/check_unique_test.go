package pack

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckVarNameUniqueness_DistinctNamesAcrossPacks verifies that nil
// is returned when all names across multiple PackFiles are distinct.
func TestCheckVarNameUniqueness_DistinctNamesAcrossPacks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	pfA, err := newPackFileWithEntries(dir, "varp", map[int]string{0: "alpha", 1: "beta"})
	if err != nil {
		t.Fatalf("setup varp: %v", err)
	}
	pfB, err := newPackFileWithEntries(dir, "varn", map[int]string{0: "gamma", 1: "delta"})
	if err != nil {
		t.Fatalf("setup varn: %v", err)
	}
	pfC, err := newPackFileWithEntries(dir, "vars", map[int]string{0: "epsilon"})
	if err != nil {
		t.Fatalf("setup vars: %v", err)
	}

	if err := checkVarNameUniqueness(pfA, pfB, pfC); err != nil {
		t.Errorf("expected nil, got %v", err)
	}
}

// TestCheckVarNameUniqueness_DuplicateAcrossPacks verifies that an error
// is returned when the same name appears in two different PackFiles, and
// that the error message mentions the duplicated name.
func TestCheckVarNameUniqueness_DuplicateAcrossPacks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	pfA, err := newPackFileWithEntries(dir, "varp", map[int]string{0: "alpha", 1: "dup_name"})
	if err != nil {
		t.Fatalf("setup varp: %v", err)
	}
	pfB, err := newPackFileWithEntries(dir, "varn", map[int]string{0: "gamma", 1: "dup_name"})
	if err != nil {
		t.Fatalf("setup varn: %v", err)
	}

	err = checkVarNameUniqueness(pfA, pfB)
	if err == nil {
		t.Fatal("expected error for duplicate name, got nil")
	}
	if !strings.Contains(err.Error(), "dup_name") {
		t.Errorf("error %q does not mention the duplicate name %q", err.Error(), "dup_name")
	}
}

// TestCheckVarNameUniqueness_EmptySlotsIgnored verifies that sparse packs
// with empty slots (id present but name is "") do not cause false-positive
// duplicate errors.
func TestCheckVarNameUniqueness_EmptySlotsIgnored(t *testing.T) {
	t.Parallel()

	// Manually build sparse PackFiles: ids 0 and 2 are populated,
	// id 1 is absent (sparse gap produces "" from GetByID).
	pfA := &PackFile{
		Type:     "varp",
		Pack:     map[int]string{0: "alpha", 2: "beta"},
		Names:    map[string]struct{}{"alpha": {}, "beta": {}},
		NameToID: map[string]int{"alpha": 0, "beta": 2},
		Max:      3,
	}
	pfB := &PackFile{
		Type:     "varn",
		Pack:     map[int]string{0: "gamma", 2: "delta"},
		Names:    map[string]struct{}{"gamma": {}, "delta": {}},
		NameToID: map[string]int{"gamma": 0, "delta": 2},
		Max:      3,
	}

	if err := checkVarNameUniqueness(pfA, pfB); err != nil {
		t.Errorf("expected nil for sparse packs with distinct names, got %v", err)
	}
}

// newPackFileWithEntries is a test helper that constructs a PackFile from
// an in-memory map of id→name by writing a temporary .pack file and
// loading it via PackFile.Load.
func newPackFileWithEntries(tmpDir, packType string, entries map[int]string) (*PackFile, error) {
	packDir := filepath.Join(tmpDir, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		return nil, err
	}
	packPath := filepath.Join(packDir, packType+".pack")
	var content strings.Builder
	for id, name := range entries {
		content.WriteString(fmt.Sprintf("%d=%s\n", id, name))
	}
	if err := os.WriteFile(packPath, []byte(content.String()), 0o644); err != nil {
		return nil, err
	}
	pf := &PackFile{
		Type:     packType,
		SrcDir:   tmpDir,
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	if err := pf.Load(packPath); err != nil {
		return nil, err
	}
	return pf, nil
}

// TestCheckVarNameUniqueness_SamePackTwiceIsNoConflict: TS fills its Set from
// each pack's `names`, itself a Set (config/PackShared.ts:291-310,
// PackFileBase.ts:16,108-113 @3c16994c), so a name listed under two ids of one
// pack is a single entry. RUN at this pin: a tree whose varn.pack reads
// "0=a\n1=a\n" gets past the var-name check (it stops later, at the .seq
// checksum).
func TestCheckVarNameUniqueness_SamePackTwiceIsNoConflict(t *testing.T) {
	t.Parallel()
	pf := &PackFile{
		Type:     "varn",
		Pack:     map[int]string{0: "a", 1: "a"},
		Names:    map[string]struct{}{"a": {}},
		NameToID: map[string]int{"a": 1},
		Max:      2,
	}
	other := &PackFile{
		Type:     "vars",
		Pack:     map[int]string{0: "b"},
		Names:    map[string]struct{}{"b": {}},
		NameToID: map[string]int{"b": 0},
		Max:      1,
	}
	if err := checkVarNameUniqueness(pf, other); err != nil {
		t.Errorf("got %v, want nil", err)
	}
}

// TestPackConfigs_VarNameConflictIsSeenInTheSamePack pins where the var-name
// check sits: after the pack indexes have been revalidated (new names given
// ids and saved) and after the constants have loaded. TS: packAll runs
// revalidatePack (PackAll.ts:36), then packConfigs runs loadConstants and
// the check (config/PackShared.ts:261-310 @3c16994c).
//
// goscape ran the check first, against the indexes as they were on disk, so
// a name added in this pack — every varn / vars name on a fresh clone, where
// those indexes do not exist yet — was compared one pack late: the first pack
// went through with the same name in two var domains.
//
// Every expectation — which error, and what pack/varn.pack, vars.pack and
// varp.pack hold afterwards — is from RUNNING tools/pack/Build.ts at this pin
// (bun, the 245.2 reference tools) over the same tiny tree (goscape's messages are TS's with the first letter
// lower-cased; TS says "You may need to edit <src>/pack/varp.pack" for the
// missing id).
func TestPackConfigs_VarNameConflictIsSeenInTheSamePack(t *testing.T) {
	const varn, vars, varp = "[dup]\ntype=int\n", "[dup]\ntype=int\n", "[dup]\n"
	for _, tc := range []struct {
		name    string
		files   map[string]string // under srcDir
		verify  Verify
		wantErr string
		packs   map[string]string // pack/<name> contents afterwards; "" = absent
	}{
		{
			name:    "new varn and vars names, no index yet",
			files:   map[string]string{"scripts/configs/n.varn": varn, "scripts/configs/s.vars": vars},
			verify:  DefaultVerify(),
			wantErr: "non-unique var name found: dup",
			packs:   map[string]string{"varn.pack": "0=dup\n", "vars.pack": "0=dup\n"},
		},
		{
			name: "a duplicate constant is reported first, the indexes are already saved",
			files: map[string]string{"scripts/configs/n.varn": varn, "scripts/configs/s.vars": vars,
				"scripts/configs/c.constant": "^a = 1\n^a = 2\n"},
			verify:  DefaultVerify(),
			wantErr: "duplicate constant found: a",
			packs:   map[string]string{"varn.pack": "0=dup\n", "vars.pack": "0=dup\n"},
		},
		{
			name: "a transmitted config without an id is reported before either",
			files: map[string]string{"scripts/configs/n.varn": varn, "scripts/configs/s.vars": vars,
				"scripts/configs/c.constant": "^a = 1\n^a = 2\n", "scripts/configs/p.varp": "[newvarp]\n"},
			verify:  DefaultVerify(),
			wantErr: "pack/varp.pack",
			packs:   map[string]string{"varn.pack": "", "vars.pack": ""},
		},
		{
			name: "a listed varp and a new varn",
			files: map[string]string{"scripts/configs/p.varp": varp, "pack/varp.pack": "0=dup\n",
				"scripts/configs/n.varn": varn},
			verify:  DefaultVerify(),
			wantErr: "non-unique var name found: dup",
			packs:   map[string]string{"varn.pack": "0=dup\n"},
		},
		{
			name: "two conflicts: the varp/varn one is found before the varp/vars one",
			files: map[string]string{
				"scripts/configs/p.varp": "[zz]\n\n[aa]\n", "pack/varp.pack": "0=zz\n1=aa\n",
				"scripts/configs/n.varn": "[aa]\ntype=int\n", "scripts/configs/s.vars": "[zz]\ntype=int\n"},
			verify:  DefaultVerify(),
			wantErr: "non-unique var name found: aa",
			packs:   map[string]string{"varn.pack": "0=aa\n", "vars.pack": "0=zz\n"},
		},
		{
			name:    "build.verify off: a new varp name is given an id, then compared",
			files:   map[string]string{"scripts/configs/p.varp": varp, "scripts/configs/s.vars": vars},
			verify:  Verify{SkipBuild: true},
			wantErr: "non-unique var name found: dup",
			packs:   map[string]string{"varp.pack": "0=dup\n", "vars.pack": "0=dup\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, body := range tc.files {
				writeFile(t, filepath.Join(dir, filepath.FromSlash(rel)), body)
			}
			ClearFsCache()
			err := PackConfigs(dir, filepath.Join(dir, "out"), tc.verify)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("first pack: err = %v, want one containing %q", err, tc.wantErr)
			}
			for name, want := range tc.packs {
				got, readErr := os.ReadFile(filepath.Join(dir, "pack", name))
				if want == "" {
					if readErr == nil {
						t.Errorf("pack/%s was written (%q); TS stops before it", name, got)
					}
					continue
				}
				if readErr != nil || string(got) != want {
					t.Errorf("pack/%s = %q (%v), want %q", name, got, readErr, want)
				}
			}
		})
	}
}

// TestPackConfigs_IndexIsRewrittenAsTSSavesIt: validateConfigPack ends in
// pack.save() for every family it may register into — the server-only ones
// always, the transmitted ones when BUILD_VERIFY is off (PackFile.ts:84-92,
// :123-125 @3c16994c) — and save() writes the file from what load() kept
// (PackFileBase.ts:115-127): a comment or blank line, a line whose id the
// loader skips (" 7=x") and the tail of "0=a=tail" are gone afterwards. A
// transmitted family's file is not touched while BUILD_VERIFY is on.
//
// The file contents are from RUNNING tools/pack/Build.ts at this pin over
// this tree, with BUILD_VERIFY on and off. goscape rewrote an index only
// when it had added a name to it, so those lines stayed.
func TestPackConfigs_IndexIsRewrittenAsTSSavesIt(t *testing.T) {
	for _, tc := range []struct {
		name               string
		verify             Verify
		wantVarn, wantVarp string
	}{
		{"BUILD_VERIFY on", DefaultVerify(), "0=a\n", "// keep\n0=p\n"},
		{"BUILD_VERIFY off", Verify{SkipBuild: true}, "0=a\n", "0=p\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "scripts", "configs", "n.varn"), "[a]\ntype=int\n")
			writeFile(t, filepath.Join(dir, "scripts", "configs", "p.varp"), "[p]\n")
			writeFile(t, filepath.Join(dir, "pack", "varn.pack"), "// note\n\n0=a=tail\n 7=x\n")
			writeFile(t, filepath.Join(dir, "pack", "varp.pack"), "// keep\n0=p\n")
			// The script index is saved by regenScriptPack on every pack.
			writeFile(t, filepath.Join(dir, "scripts", "scripts", "a.rs2"), "[proc,a]\nreturn;\n")
			writeFile(t, filepath.Join(dir, "pack", "script.pack"), "// note\n0=[proc,a]\n\n")
			ClearFsCache()
			// The pack itself stops later (this tree cannot match the pinned
			// checksums); the indexes are revalidated before anything packs.
			_ = PackConfigs(dir, filepath.Join(dir, "out"), tc.verify)
			for name, want := range map[string]string{"varn.pack": tc.wantVarn, "varp.pack": tc.wantVarp, "script.pack": "0=[proc,a]\n"} {
				got, err := os.ReadFile(filepath.Join(dir, "pack", name))
				if err != nil || string(got) != want {
					t.Errorf("pack/%s = %q (%v), want %q", name, got, err, want)
				}
			}
		})
	}
}
