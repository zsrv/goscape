package pack

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestPackConfigs_ClientChecksumMismatchFailsThePack pins the tail of TS
// readConfigs (config/PackShared.ts:311-318 @1d25566c):
//
//	if (Environment.build.verify && validate && !validate(client.dat, server.dat)) {
//	    throw new Error(`${extension} checksum mismatch!\n...`);
//	}
//	saveClient(client.dat, client.idx);
//	saveServer(server.dat, server.idx);
//
// A client config file that does not match the checksum pinned for the
// reference content fails the pack before anything of that family is saved.
// goscape used to print the mismatch and save both.
//
// The fixture keeps its config under scripts/configs/, so only build.verify
// stands between it and a clean pack.
func TestPackConfigs_ClientChecksumMismatchFailsThePack(t *testing.T) {
	srcDir := t.TempDir()
	writeFile(t, filepath.Join(srcDir, "scripts", "configs", "v.varp"), "[quest_points]\ntype=int\nscope=perm\n")
	writeFile(t, filepath.Join(srcDir, "pack", "varp.pack"), "0=quest_points\n")
	ClearFsCache()

	outDir := t.TempDir()
	err := PackConfigs(srcDir, outDir, DefaultVerify())
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("PackConfigs(TS defaults) = %v, want an ErrVerify", err)
	}
	// .seq is the first transmitted family TS packs (PackShared.ts:596).
	if !strings.Contains(err.Error(), ".seq checksum mismatch!") {
		t.Errorf("error %q, want the TS `.seq checksum mismatch!`", err)
	}
	for _, f := range []string{"server/seq.dat", "server/seq.idx", "client/config"} {
		if _, statErr := os.Stat(filepath.Join(outDir, f)); statErr == nil {
			t.Errorf("%s was saved although its checksum failed", f)
		}
	}

	ClearFsCache()
	outDir = t.TempDir()
	if err := PackConfigs(srcDir, outDir, Verify{SkipBuild: true}); err != nil {
		t.Fatalf("PackConfigs(build.verify off) = %v, want nil", err)
	}
	for _, f := range []string{"server/seq.dat", "server/varp.dat", "client/config"} {
		if _, statErr := os.Stat(filepath.Join(outDir, f)); statErr != nil {
			t.Errorf("%s missing after an unverified pack: %v", f, statErr)
		}
	}
}

// TestCheckSourceFolder pins the build.verifyFolder rule of crawlConfigNames
// (tools/pack/PackFile.ts:384-395 @1d25566c):
//
//	const parentParent = basename(dirname(dirname(dirname(file))));
//	const parent = basename(dirname(dirname(file)));
//	const dir = basename(dirname(file));
//	if (dir !== '_unpack' && parent !== '_unpack' && parentParent !== '_unpack' && ext !== '.flo') {
//	    if (ext === '.rs2' && dir !== 'scripts' && parent !== 'scripts') {
//	        throw new Error(`Script file ${file} must be located inside a "scripts" directory.`);
//	    } else if (ext !== '.rs2' && dir !== 'configs' && parent !== 'configs') {
//	        throw new Error(`Config file ${file} must be located inside a "configs" directory.`);
//	    }
//	}
func TestCheckSourceFolder(t *testing.T) {
	const script, config = "Script file", "Config file"
	for _, tc := range []struct {
		file, ext, wantErr string
	}{
		{"src/scripts/a.rs2", ".rs2", ""},                         // the root is itself named scripts
		{"src/scripts/skill/scripts/a.rs2", ".rs2", ""},           // dir
		{"src/scripts/skill/scripts/sub/a.rs2", ".rs2", ""},       // parent
		{"src/scripts/skill/scripts/s1/s2/a.rs2", ".rs2", script}, // two levels down is too deep
		{"src/scripts/skill/a.rs2", ".rs2", ""},                   // parent is the scripts root
		{"src/scripts/skill/sub/a.rs2", ".rs2", script},
		{"src/scripts/skill/configs/a.rs2", ".rs2", script},
		{"src/scripts/a.obj", ".obj", config},
		{"src/scripts/skill/a.obj", ".obj", config},
		{"src/scripts/skill/configs/a.obj", ".obj", ""},
		{"src/scripts/skill/configs/sub/a.obj", ".obj", ""},
		{"src/scripts/skill/configs/s1/s2/a.obj", ".obj", config},
		{"src/scripts/skill/scripts/a.obj", ".obj", config},
		{"src/scripts/_unpack/a.obj", ".obj", ""},
		{"src/scripts/_unpack/s1/a.obj", ".obj", ""},
		{"src/scripts/_unpack/s1/s2/a.obj", ".obj", ""},
		{"src/scripts/_unpack/s1/s2/s3/a.obj", ".obj", config},
		{"src/scripts/_unpack/s1/s2/a.rs2", ".rs2", ""},
		{"src/scripts/anywhere/at/all/a.flo", ".flo", ""},
	} {
		err := checkSourceFolder(tc.file, tc.ext)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: err = %v, want nil", tc.file, err)
		case tc.wantErr != "":
			want := tc.wantErr + " " + tc.file + " must be located inside a "
			if !errors.Is(err, ErrVerify) || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("%s: err = %v, want an ErrVerify starting %q", tc.file, err, want)
			}
		}
	}
}

// TestCrawlConfigNames_VerifyFolder pins where that rule applies: only to a
// file that declares a name (the check sits inside the `[`-line branch),
// never to scripts/engine.rs2 (skipped before any line is read), and not at
// all with build.verifyFolder off. goscape did not have the check.
func TestCrawlConfigNames_VerifyFolder(t *testing.T) {
	srcDir := t.TempDir()
	scripts := filepath.Join(srcDir, "scripts")
	writeScript(t, filepath.Join(scripts, "skill", "configs"), "good.obj", "[coins]\nname=Coins\n")
	writeScript(t, filepath.Join(scripts, "skill"), "notes.obj", "// nothing declared here\nname=stray\n")
	writeScript(t, scripts, "engine.rs2", "[command,nothing]\n")
	ClearFsCache()

	got, err := CrawlConfigNames(srcDir, ".obj", false, DefaultVerify())
	if err != nil || !slices.Equal(got, []string{"coins"}) {
		t.Fatalf("well-placed tree: names=%v err=%v, want [coins]", got, err)
	}
	if _, err := CrawlConfigNames(srcDir, ".rs2", true, DefaultVerify()); err != nil {
		t.Fatalf("engine.rs2 must not be folder-checked: %v", err)
	}

	bad := filepath.Join(scripts, "skill", "bad.obj")
	writeScript(t, filepath.Join(scripts, "skill"), "bad.obj", "[stray]\nname=Stray\n")
	ClearFsCache()
	_, err = CrawlConfigNames(srcDir, ".obj", false, DefaultVerify())
	want := "Config file " + filepath.ToSlash(bad) + ` must be located inside a "configs" directory.`
	if !errors.Is(err, ErrVerify) || err.Error() != want {
		t.Fatalf("misplaced config: err = %v, want %q", err, want)
	}
	// build.verify and build.verifyPack do not switch it off.
	if _, err := CrawlConfigNames(srcDir, ".obj", false, Verify{SkipBuild: true, SkipPack: true}); !errors.Is(err, ErrVerify) {
		t.Errorf("build.verify and build.verifyPack off: err = %v, want an ErrVerify", err)
	}
	got, err = CrawlConfigNames(srcDir, ".obj", false, Verify{SkipFolder: true})
	if err != nil || !slices.Equal(got, []string{"stray", "coins"}) {
		t.Fatalf("build.verifyFolder off: names=%v err=%v, want [stray coins]", got, err)
	}
}

// TestValidateConfigPack_VerifyOffRegistersTransmitted pins the two
// `!transmitted || (!Environment.build.verify && transmitted)` arms of TS
// validateConfigPack (tools/pack/PackFile.ts:143-151, :184-186 @1d25566c):
// with build.verify off a transmitted family is treated like a server-only
// one — every unknown name gets the next free id, in crawl order, and the
// index is saved. goscape had only the verify-on behaviour: an error.
func TestValidateConfigPack_VerifyOffRegistersTransmitted(t *testing.T) {
	srcDir := t.TempDir()
	writeScript(t, filepath.Join(srcDir, "scripts"), "a.obj",
		"[coins]\nmodel=c\n\n[bronze_dagger]\nmodel=bd\n\n[cert_coins]\nmodel=cc\n")
	writeFile(t, filepath.Join(srcDir, "pack", "obj.pack"), "4=coins\n")
	ClearFsCache()

	reg := &Registry{SrcDir: srcDir, Verify: Verify{SkipBuild: true, SkipFolder: true}}
	pf, err := reg.EnsureObj()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateConfigPack(srcDir, pf, ".obj", true, nil); err != nil {
		t.Fatalf("validateConfigPack(build.verify off): %v", err)
	}
	if got := pf.GetByName("bronze_dagger"); got != 5 {
		t.Errorf("bronze_dagger = %d, want 5 (pack.max++)", got)
	}
	if got := pf.GetByName("cert_coins"); got != 6 {
		t.Errorf("cert_coins = %d, want 6 (TS registers every crawled name)", got)
	}
	data, _ := os.ReadFile(filepath.Join(srcDir, "pack", "obj.pack"))
	if want := "4=coins\n5=bronze_dagger\n6=cert_coins\n"; string(data) != want {
		t.Errorf("obj.pack = %q, want %q", data, want)
	}
}

// TestGenerateConfigPackIndexes_TransmittedUpFront pins that transmitted
// families are validated in the pre-pass, as TS validates every pack in
// revalidatePack() before packConfigs() (PackAll.ts:126, :137 @1d25566c).
//
// With build.verify off that is what lets a server-only family that packs
// EARLIER resolve a transmitted name registered in the same run: mesanim
// packs before seq and resolves `anim=` through seq.pack. With it on, the
// missing id is the error reported — not the checksum of whichever family
// happens to pack first.
func TestGenerateConfigPackIndexes_TransmittedUpFront(t *testing.T) {
	seed := func(t *testing.T) string {
		srcDir := t.TempDir()
		writeScript(t, filepath.Join(srcDir, "scripts"), "a.seq", "[new_seq]\n")
		writeScript(t, filepath.Join(srcDir, "scripts"), "a.mesanim", "[talk]\nlen1=new_seq\n")
		writeFile(t, filepath.Join(srcDir, "pack", "seq.pack"), "")
		ClearFsCache()
		return srcDir
	}

	srcDir := seed(t)
	if err := PackConfigs(srcDir, t.TempDir(), Verify{SkipBuild: true, SkipFolder: true}); err != nil {
		t.Fatalf("build.verify off: PackConfigs = %v, want the new seq registered before mesanim packs", err)
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "pack", "seq.pack")); string(data) != "0=new_seq\n" {
		t.Errorf("seq.pack = %q, want %q", data, "0=new_seq\n")
	}

	srcDir = seed(t)
	err := PackConfigs(srcDir, t.TempDir(), Verify{SkipFolder: true})
	if !errors.Is(err, ErrVerify) || !strings.Contains(err.Error(), "missing seq pack ID for [new_seq]") {
		t.Fatalf("build.verify on: err = %v, want the missing seq pack ID error", err)
	}
	if data, _ := os.ReadFile(filepath.Join(srcDir, "pack", "seq.pack")); string(data) != "" {
		t.Errorf("seq.pack = %q, want it untouched under build.verify", data)
	}
}

// TestRegistry_InterfacePack pins validateInterfacePack (tools/pack/PackFile.ts
// :217-253 @1d25566c), which goscape had not ported: every .if file needs an
// id line for itself and for each of its components, and under
// build.verifyFolder it must sit in a directory named `interfaces`, or one
// level below one.
func TestRegistry_InterfacePack(t *testing.T) {
	seed := func(t *testing.T, ifPath, pack string) (srcDir, file string) {
		srcDir = t.TempDir()
		file = filepath.Join(srcDir, "scripts", ifPath)
		writeFile(t, file, "// a comment\n[com_0]\ntype=layer\n[com_1]\ntype=text\n")
		writeFile(t, filepath.Join(srcDir, "pack", "interface.pack"), pack)
		ClearFsCache()
		return srcDir, filepath.ToSlash(file)
	}
	const full = "0=bank\n1=bank:com_0\n2=bank:com_1\n"

	for _, ifPath := range []string{"interfaces/bank.if", "ui/interfaces/bank.if", "ui/interfaces/sub/bank.if"} {
		srcDir, _ := seed(t, ifPath, full)
		pf, err := NewPackRegistry(srcDir, DefaultVerify()).EnsureInterface()
		if err != nil || pf.GetByName("bank:com_1") != 2 {
			t.Errorf("%s: pf=%v err=%v, want the pack loaded", ifPath, pf, err)
		}
	}

	for _, ifPath := range []string{"bank.if", "ui/bank.if", "ui/interfaces/s1/s2/bank.if"} {
		srcDir, file := seed(t, ifPath, full)
		_, err := NewPackRegistry(srcDir, DefaultVerify()).EnsureInterface()
		want := "Interface file " + file + ` must be located inside an "interfaces" directory.`
		if !errors.Is(err, ErrVerify) || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", ifPath, err, want)
		}
		// Only build.verifyFolder switches it.
		if _, err := NewPackRegistry(srcDir, Verify{SkipBuild: true, SkipPack: true}).EnsureInterface(); !errors.Is(err, ErrVerify) {
			t.Errorf("%s, build.verify and build.verifyPack off: err = %v, want an ErrVerify", ifPath, err)
		}
		if _, err := NewPackRegistry(srcDir, Verify{SkipFolder: true}).EnsureInterface(); err != nil {
			t.Errorf("%s, build.verifyFolder off: err = %v, want nil", ifPath, err)
		}
	}

	// The id-line checks are not verify settings: they hold with all three off.
	srcDir, file := seed(t, "interfaces/bank.if", "1=bank:com_0\n2=bank:com_1\n")
	_, err := NewPackRegistry(srcDir, NoVerify()).EnsureInterface()
	want := srcDir + "/pack/interface.pack is missing ID for interface bank from " + file
	if err == nil || err.Error() != want || errors.Is(err, ErrVerify) {
		t.Errorf("no interface id: err = %v, want plain %q", err, want)
	}
	srcDir, file = seed(t, "interfaces/bank.if", "0=bank\n1=bank:com_0\n")
	_, err = NewPackRegistry(srcDir, NoVerify()).EnsureInterface()
	want = srcDir + "/pack/interface.pack is missing ID for component bank:com_1 from " + file
	if err == nil || err.Error() != want {
		t.Errorf("no component id: err = %v, want %q", err, want)
	}

	// A plain Registry (the unpack tools) has no validator.
	srcDir, _ = seed(t, "bank.if", "")
	if _, err := (&Registry{SrcDir: srcDir}).EnsureInterface(); err != nil {
		t.Errorf("plain Registry: err = %v, want nil", err)
	}
}
