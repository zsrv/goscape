package packall

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/compiler"
)

// buildContent is TestPackAll_TwelveStageSmoke's content with one script that
// can be broken, and a pack directory with a worldmap.jag, so that no worldmap
// is built.
func buildContent(t *testing.T) (dir, outDir, rawDir string) {
	t.Helper()
	pack.ClearFsCache()
	dir = t.TempDir()
	for name, text := range map[string]string{
		"scripts/o.obj":      "[bronze_sword]\nname=Bronze sword\n",
		"scripts/helper.rs2": "[proc,helper]\nreturn;\n",
		"scripts/i.inv":      "[backpack]\n",
		"scripts/n.varn":     "[npc_hp]\ntype=int\n",
		"scripts/s.vars":     "[shared_xp]\ntype=int\n",
		"scripts/d.dbtable":  "[records]\n",
		"pack/obj.pack":      "0=bronze_sword\n",
		"pack/script.pack":   "0=[proc,helper]\n",
		"pack/inv.pack":      "0=backpack\n",
		"pack/varn.pack":     "0=npc_hp\n",
		"pack/vars.pack":     "0=shared_xp\n",
		"pack/dbtable.pack":  "0=records\n",
		"pack/synth.order":   "",
		"maps/free2play.csv": "",
	} {
		writeFile(t, filepath.Join(dir, name), text)
	}
	rawDir = filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	outDir = filepath.Join(dir, "data", "pack")
	writeFile(t, filepath.Join(outDir, "mapview", "worldmap.jag"), "\x00")
	if err := pack.WriteFormatStamp(outDir); err != nil {
		t.Fatal(err)
	}
	return dir, outDir, rawDir
}

// tree is every file of the pack with its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// touchLater rewrites a source file with a time after everything packed so far.
func touchLater(t *testing.T, path, text string) {
	t.Helper()
	writeFile(t, path, text)
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// A build names what it changed, and a build of the same content changes
// nothing.
func TestBuild_ReportsWhatChanged(t *testing.T) {
	dir, outDir, rawDir := buildContent(t)
	build := func() []string {
		t.Helper()
		res, err := Build(dir, outDir, outDir, rawDir, pack.NoVerify())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(outDir, stageRoot)); err == nil {
			t.Error("the build left its working directory behind")
		}
		return slices.Sorted(maps.Keys(res.Changed))
	}

	first := build()
	for _, part := range []string{"client", "obj", "ondemand", "script"} {
		if !slices.Contains(first, part) {
			t.Errorf("the first build changed %v, want %s among them", first, part)
		}
	}
	if again := build(); len(again) != 0 {
		t.Errorf("a build of the same content changed %v", again)
	}

	touchLater(t, filepath.Join(dir, "scripts", "helper.rs2"), "[proc,helper]\ndef_int $a = 1;\nreturn;\n")
	if got := build(); !slices.Equal(got, []string{"script"}) {
		t.Errorf("an edited script changed %v, want the scripts only", got)
	}
}

// A build that fails changes no file of the pack that was there: Engine-TS
// restores what it overwrote (Build.rollback). PackAll by itself has emptied
// the client's cache by then.
func TestBuild_FailureKeepsThePack(t *testing.T) {
	dir, outDir, rawDir := buildContent(t)
	if _, err := Build(dir, outDir, outDir, rawDir, pack.NoVerify()); err != nil {
		t.Fatal(err)
	}
	before := tree(t, outDir)

	touchLater(t, filepath.Join(dir, "scripts", "o.obj"), "[bronze_sword]\nname=Iron sword\n")
	touchLater(t, filepath.Join(dir, "scripts", "helper.rs2"), "[proc,helper]\nno_such_command;\n")
	res, err := Build(dir, outDir, outDir, rawDir, pack.NoVerify())
	if err == nil {
		t.Fatal("a script that does not compile was packed")
	}
	if !res.Empty() {
		t.Errorf("a failed build reports changes: %+v", res)
	}
	if after := tree(t, outDir); !maps.Equal(before, after) {
		t.Error("a failed build changed the pack")
	}
}

// publish pairs land and locs, whichever of them changed, and sees a square
// that is gone.
func TestPublish_Maps(t *testing.T) {
	outDir, stage := t.TempDir(), t.TempDir()
	old := time.Now().Add(-time.Hour)
	for name, text := range map[string]string{
		"m50_50": "land", "l50_50": "locs", "n50_50": "npcs", "o50_50": "objs", // locs edited
		"m40_40": "a", "l40_40": "b", "n40_40": "c", "o40_40": "d", // gone
		"m30_30": "a", "l30_30": "b", // untouched
		"n20_20": "npcs", // npcs edited
	} {
		for _, d := range []string{outDir, stage} {
			if d == stage && name[1:] == "40_40" {
				continue
			}
			path := filepath.Join(d, "server", "maps", name)
			writeFile(t, path, text)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFile(t, filepath.Join(stage, "server", "maps", "l50_50"), "more locs")
	writeFile(t, filepath.Join(stage, "server", "maps", "n20_20"), "other npcs")
	writeFile(t, filepath.Join(stage, "server", "maps", "m10_10"), "new")
	writeFile(t, filepath.Join(stage, "server", "maps", "free2play.csv"), "not a square")

	res, err := publish(stage, outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 0 {
		t.Errorf("Changed = %v, want nothing but maps", res.Changed)
	}
	is := func(e *Edit, before, after string) bool {
		return e != nil && bytes.Equal(e.Old, []byte(before)) && bytes.Equal(e.New, []byte(after))
	}
	var at [][2]int
	for _, m := range res.Maps {
		at = append(at, [2]int{m.X, m.Z})
	}
	if want := [][2]int{{10, 10}, {20, 20}, {40, 40}, {50, 50}}; !slices.Equal(at, want) {
		t.Fatalf("changed squares %v, want %v", at, want)
	}
	if m := res.Maps[0]; !is(m.Land, "", "new") || m.Locs == nil {
		t.Errorf("new square: %+v", m)
	}
	if m := res.Maps[1]; m.Land != nil || m.Locs != nil || m.Objs != nil || !is(m.Npcs, "npcs", "other npcs") {
		t.Errorf("square with other npcs: %+v", m)
	}
	if m := res.Maps[2]; !is(m.Land, "a", "") || !is(m.Locs, "b", "") || !is(m.Npcs, "c", "") || !is(m.Objs, "d", "") || m.Land.New != nil {
		t.Errorf("square that is gone: %+v", m)
	}
	if m := res.Maps[3]; !is(m.Land, "land", "land") || !is(m.Locs, "locs", "more locs") || m.Npcs != nil {
		t.Errorf("square with other locs: %+v", m)
	}
	if _, err := os.Stat(filepath.Join(outDir, "server", "maps", "m40_40")); err == nil {
		t.Error("the files of the square that is gone are still there")
	}
}

// What a mistake in the content is reported as: the file, the line and the
// words of Engine-TS's packer.
func TestBuild_ErrorsNameTheLine(t *testing.T) {
	for _, tc := range []struct{ file, text, want string }{
		{"scripts/o.obj", "// swords\n[bronze_sword]\n\nbogus=1\n", "scripts/o.obj:4: Invalid property key: bogus=1"},
		{"scripts/o.obj", "[bronze_sword]\ncost=abc\n", "scripts/o.obj:2: Invalid property value: cost=abc"},
		{"scripts/o.obj", "[bronze_sword\n", "scripts/o.obj:1: Missing closing bracket: [bronze_sword"},
		{"scripts/o.obj", "[bronze_sword]\nname\n", "scripts/o.obj:2: Missing property separator: name"},
		{"scripts/o.obj", "[]\n", "scripts/o.obj:1: No config name"},
		{"scripts/o.obj", "[bronze_sword]\n[bronze_sword]\n", "scripts/o.obj:2: Duplicate config found: bronze_sword"},
		{"scripts/z.obj", "\n[bronze_sword]\n", "scripts/z.obj:2: Duplicate config found: bronze_sword (also in scripts/o.obj)"},
		{"scripts/i.inv", "[backpack]\nsize=1\nstock1=bronze_sword,1,1\nstock2=bronze_sword,1,1\n", "Error packing [backpack]: stock2 is larger than size=1"},
		{"scripts/helper.rs2", "[proc,helper]\nfoo;\nbar;\n", "scripts/helper.rs2:2:1: 'foo' could not be resolved to a symbol.\nscripts/helper.rs2:3:1: 'bar' could not be resolved to a symbol."},
	} {
		dir, outDir, rawDir := buildContent(t)
		touchLater(t, filepath.Join(dir, tc.file), tc.text)
		_, err := Build(dir, outDir, outDir, rawDir, pack.NoVerify())
		stage, ok := errors.AsType[*StageError](err)
		if !ok {
			t.Errorf("%q: error %v, want a stage's", tc.text, err)
			continue
		}
		got := stage.Err.Error()
		if scripts, ok := errors.AsType[*compiler.ScriptErrors](err); ok {
			got = strings.Join(scripts.Lines, "\n")
		}
		if got = strings.ReplaceAll(got, dir+"/", ""); got != tc.want {
			t.Errorf("%q:\n got %s\nwant %s", tc.text, got, tc.want)
		}
	}
}
