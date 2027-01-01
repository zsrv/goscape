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
// can be broken. There are no maps in it, and so no worldmap is built.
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

	writeFile(t, filepath.Join(dir, "scripts", "helper.rs2"), "[proc,helper]\ndef_int $a = 1;\nreturn;\n")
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

	writeFile(t, filepath.Join(dir, "scripts", "o.obj"), "[bronze_sword]\nname=Iron sword\n")
	writeFile(t, filepath.Join(dir, "scripts", "helper.rs2"), "[proc,helper]\nno_such_command;\n")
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

// What was packed before has no part in a build: packing edited content over an
// earlier pack gives the pack that an empty directory gets.
func TestBuild_SameAsACleanPack(t *testing.T) {
	// The edits that a packer misses which goes by the times of the files: a
	// constant in a file of its own, a category that moves the ids of others, a
	// source that is gone, one that is older than the pack, and none at all.
	edits := map[string]func(t *testing.T, dir string){
		"nothing": func(*testing.T, string) {},
		"constant": func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "scripts/c.constant"), "^amount = 7\n")
		},
		"category": func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "scripts/a.obj"), "[another]\ncategory=aaa\n")
			writeFile(t, filepath.Join(dir, "pack/obj.pack"), "0=bronze_sword\n1=another\n")
		},
		"last source of a kind": func(t *testing.T, dir string) {
			remove(t, filepath.Join(dir, "scripts/b.enum"), filepath.Join(dir, "scripts/e.enum"))
		},
		"one source of a kind": func(t *testing.T, dir string) { remove(t, filepath.Join(dir, "scripts/b.enum")) },
		"older than the pack": func(t *testing.T, dir string) {
			path := filepath.Join(dir, "scripts/e.enum")
			writeFile(t, path, "[amounts]\ninputtype=int\noutputtype=int\nval=1,9\n")
			old := time.Now().Add(-24 * time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		},
		"interface": func(t *testing.T, dir string) { remove(t, filepath.Join(dir, "scripts/side.if")) },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			dir, outDir, rawDir := buildContent(t)
			for name, text := range map[string]string{
				"scripts/c.constant":   "^amount = 5\n",
				"scripts/e.enum":       "[amounts]\ninputtype=int\noutputtype=int\nval=1,^amount\n",
				"scripts/b.enum":       "[others]\ninputtype=int\noutputtype=int\nval=1,2\n",
				"scripts/h.hunt":       "[hunters]\ntype=obj\ncheck_category=weapon\nfind_newmode=opobj1\n",
				"scripts/o.obj":        "[bronze_sword]\nname=Bronze sword\ncategory=weapon\n",
				"scripts/main.if":      "[pic]\ntype=model\nwidth=10\nheight=10\nmodel=thing\n",
				"scripts/side.if":      "[text]\ntype=text\nwidth=10\nheight=10\ntext=Side\n",
				"pack/enum.pack":       "0=amounts\n1=others\n",
				"pack/hunt.pack":       "0=hunters\n",
				"pack/interface.pack":  "0=main\n1=main:pic\n2=side\n3=side:text\n",
				"pack/interface.order": "0\n1\n2\n3\n",
				"pack/model.pack":      "0=thing\n",
				"models/thing.ob2":     "not looked at",
			} {
				writeFile(t, filepath.Join(dir, name), text)
			}
			build := func(out string) map[string]string {
				t.Helper()
				if _, err := Build(dir, out, out, rawDir, pack.NoVerify()); err != nil {
					t.Fatal(err)
				}
				return tree(t, out)
			}
			build(outDir)
			edit(t, dir)
			over, clean := build(outDir), build(filepath.Join(dir, "clean", "pack"))
			for file := range maps.Keys(clean) {
				if over[file] != clean[file] {
					t.Errorf("%s is not that of a clean pack", file)
				}
				delete(over, file)
			}
			for file := range maps.Keys(over) {
				t.Errorf("%s is not in a clean pack", file)
			}
		})
	}
}

func remove(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

// What a build that was killed has left behind is gone after the next one.
func TestBuild_RemovesAbandonedStages(t *testing.T) {
	dir, outDir, rawDir := buildContent(t)
	abandoned, running := filepath.Join(outDir, stageRoot, "stage-1"), filepath.Join(outDir, stageRoot, "stage-2")
	for _, d := range []string{abandoned, running} {
		writeFile(t, filepath.Join(d, "client", "config"), "x")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(abandoned, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(dir, outDir, outDir, rawDir, pack.NoVerify()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abandoned); err == nil {
		t.Error("the directory of a build that was killed is still there")
	}
	if _, err := os.Stat(running); err != nil {
		t.Errorf("the directory of another build: %v", err)
	}
}

// publish pairs land and locs, whichever of them changed, and sees a square
// that is gone.
func TestPublish_Maps(t *testing.T) {
	outDir, stage := t.TempDir(), t.TempDir()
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
			writeFile(t, filepath.Join(d, "server", "maps", name), text)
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
		writeFile(t, filepath.Join(dir, tc.file), tc.text)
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
