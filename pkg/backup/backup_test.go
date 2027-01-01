package backup

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

var atNight = time.Date(2027, 1, 1, 4, 30, 0, 0, time.UTC)

// server is a server's place, with the database open as its services have it.
type server struct {
	Place
	t    *testing.T
	pool *gamedb.DB
}

func newServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	s := &server{t: t, Place: Place{Database: filepath.Join(dir, "data", "goscape.db"), Saves: filepath.Join(dir, "data", "players")}}
	s.start()
	return s
}

func (s *server) start() {
	s.t.Helper()
	var cfg gamedb.Config
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	cfg.SQLite.DSN = s.Database
	pool, err := gamedb.Open(cfg, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	s.pool = pool
	s.t.Cleanup(func() { pool.Close() })
	if err := pool.Migrate(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

func (s *server) character(name string) {
	s.t.Helper()
	if _, err := s.pool.Exec(`INSERT INTO account (username, password, save_name) VALUES (?, 'x', ?)`, name, name); err != nil {
		s.t.Fatal(err)
	}
}

func (s *server) characters() []string {
	s.t.Helper()
	rows, err := s.pool.Query(`SELECT username FROM account ORDER BY username`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			s.t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// files lists the files below dir, with what is in them.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var all []string
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		all = append(all, filepath.ToSlash(rel)+"="+string(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func equal(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, e := range entries {
		all = append(all, e.Name())
	}
	return all
}

func TestThereAndBack(t *testing.T) {
	s := newServer(t)
	s.character("zezima")
	put(t, s.Saves, "main/zezima.sav", "level 99")
	put(t, s.Saves, "main/zezima.sav.rejected", "level 1")
	put(t, s.Saves, "beta/zezima.sav", "level 50")
	put(t, s.Saves, "main/.new/ABC", "half a sa")
	if fi, err := os.Stat(s.Database + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("nothing is in the WAL, so this shows less than it should: %v", err)
	}

	out := filepath.Join(t.TempDir(), "backups")
	path, _, err := Make(t.Context(), s.Place, out, 0, atNight.In(time.FixedZone("", 3600)))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "20270101T043000Z"); path != want {
		t.Errorf("the copy is %s, want %s", path, want)
	}
	equal(t, "the folder", names(t, out), "20270101T043000Z")
	equal(t, "the copy", names(t, path), "goscape.db", "players")
	saves := []string{"beta/zezima.sav=level 50", "main/zezima.sav=level 99", "main/zezima.sav.rejected=level 1"}
	equal(t, "the saves in the copy", files(t, filepath.Join(path, "players")), saves...)

	// the game goes on
	s.character("later")
	put(t, s.Saves, "main/later.sav", "level 3")
	put(t, s.Saves, "main/zezima.sav", "level 1")

	before := files(t, s.Saves)
	if err := Restore(t.Context(), path, s.Place); !errors.Is(err, ErrInUse) {
		t.Fatalf("restoring under a running server: %v, want %v", err, ErrInUse)
	}
	equal(t, "the saves, after it refused", files(t, s.Saves), before...)
	equal(t, "the characters, after it refused", s.characters(), "later", "zezima")
	equal(t, "the data folder, after it refused", names(t, filepath.Dir(s.Database)), "goscape.db", "goscape.db-shm", "goscape.db-wal", "players")

	// as after a crash: a WAL is left, here one that fits nothing
	s.pool.Close()
	put(t, filepath.Dir(s.Database), "goscape.db-wal", strings.Repeat("no WAL", 1000))
	put(t, filepath.Dir(s.Database), "goscape.db-shm", "")
	for range 2 { // and once more, since it may be run again
		if err := Restore(t.Context(), path, s.Place); err != nil {
			t.Fatal(err)
		}
		equal(t, "the data folder", names(t, filepath.Dir(s.Database)), "goscape.db", "players")
		equal(t, "the saves", files(t, s.Saves), saves...)
	}
	s.start()
	equal(t, "the characters", s.characters(), "zezima")
	equal(t, "the copy", names(t, path), "goscape.db", "players")
}

// A copy that is made while players come and go has a save for every character
// that is in it.
func TestMake_WhileTheServerWrites(t *testing.T) {
	s := newServer(t)
	put(t, s.Saves, "main/first.sav", "x")
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ctx.Err() == nil; i++ {
			name := fmt.Sprintf("p%d", i)
			put(t, s.Saves, "main/"+name+".sav", "x")
			s.character(name)
		}
	})
	defer wg.Wait()
	defer stop()
	for i := range 5 {
		out := t.TempDir()
		path, _, err := Make(t.Context(), s.Place, out, 0, atNight.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		copied := &server{t: t, Place: Place{Database: filepath.Join(path, "goscape.db")}}
		if err := checkDatabase(t.Context(), copied.Database); err != nil {
			t.Fatal(err)
		}
		copied.start()
		for _, name := range copied.characters() {
			if _, err := os.Stat(filepath.Join(path, "players", "main", name+".sav")); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestMake_KeepsTheNewest(t *testing.T) {
	saves, out := t.TempDir(), t.TempDir()
	put(t, saves, "main/zezima.sav", "x")
	for _, dir := range []string{"20261230T043000Z", "20261231T043000Z", "20261229T043000Z" + unfinished, "20270101T040000Z" + unfinished, "20000101", "my own"} {
		put(t, out, dir+"/file", "x")
	}
	put(t, out, "20000101T000000Z", "a file, and no copy")
	_, deleted, err := Make(t.Context(), Place{Saves: saves}, out, 2, atNight)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "deleted", deleted, "20261229T043000Z"+unfinished, "20261230T043000Z")
	equal(t, "the folder", names(t, out), "20000101", "20000101T000000Z", "20261231T043000Z", "20270101T040000Z"+unfinished, "20270101T043000Z", "my own")
	if _, _, err := Make(t.Context(), Place{Saves: saves}, out, 2, atNight); err == nil {
		t.Error("a second copy at the same time replaces the first")
	}
}

// Whatever cannot be copied: there is no copy then, and none is deleted for it.
func TestMake_AllOrNothing(t *testing.T) {
	saves := t.TempDir()
	put(t, saves, "main/zezima.sav", "x")
	text := filepath.Join(t.TempDir(), "text")
	if err := os.WriteFile(text, bytes.Repeat([]byte("no database"), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]Place{
		"no saves":         {Saves: filepath.Join(saves, "elsewhere")},
		"saves not said":   {},
		"no database":      {Saves: saves, Database: filepath.Join(saves, "goscape.db")},
		"another database": {Saves: saves, Database: text},
	} {
		t.Run(name, func(t *testing.T) { nothing(t, p) })
	}
	t.Run("a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("links need a right of their own")
		}
		if err := os.Symlink("zezima.sav", filepath.Join(saves, "main", "link.sav")); err != nil {
			t.Fatal(err)
		}
		nothing(t, Place{Saves: saves})
	})
}

func nothing(t *testing.T, p Place) {
	t.Helper()
	out := t.TempDir()
	put(t, out, "20261230T043000Z/file", "x")
	path, deleted, err := Make(t.Context(), p, out, 1, atNight)
	if err == nil || path != "" || deleted != nil {
		t.Errorf("Make = %q, %q, %v, want an error and nothing else", path, deleted, err)
	}
	equal(t, "the folder", names(t, out), "20261230T043000Z")
}

// A new server has no folder for saves until the first player leaves. One with
// characters has, or it is looked for in the wrong place.
func TestMake_NobodyHasSaved(t *testing.T) {
	s := newServer(t)
	path, _, err := Make(t.Context(), s.Place, t.TempDir(), 0, atNight)
	if err != nil {
		t.Fatal(err)
	}
	s.character("zezima")
	if _, _, err := Make(t.Context(), s.Place, t.TempDir(), 0, atNight); !errors.Is(err, errNoSaves) {
		t.Errorf("a character and no saves: %v, want %v", err, errNoSaves)
	}
	s.pool.Close()
	put(t, s.Saves, "main/zezima.sav", "x")
	if err := Restore(t.Context(), path, s.Place); err != nil {
		t.Fatal(err)
	}
	equal(t, "the saves", names(t, s.Saves))
}

func TestRestore_OverADamagedDatabase(t *testing.T) {
	s := newServer(t)
	s.character("zezima")
	put(t, s.Saves, "main/zezima.sav", "x")
	path, _, err := Make(t.Context(), s.Place, t.TempDir(), 0, atNight)
	if err != nil {
		t.Fatal(err)
	}
	s.pool.Close()
	put(t, filepath.Dir(s.Database), "goscape.db", strings.Repeat("no database", 1000))
	if err := Restore(t.Context(), path, s.Place); err != nil {
		t.Fatal(err)
	}
	s.start()
	equal(t, "the characters", s.characters(), "zezima")
}

// A copy that is not what it should be changes nothing.
func TestRestore_RefusesABadCopy(t *testing.T) {
	s := newServer(t)
	s.character("zezima")
	put(t, s.Saves, "main/zezima.sav", "x")
	good, _, err := Make(t.Context(), s.Place, t.TempDir(), 0, atNight)
	if err != nil {
		t.Fatal(err)
	}
	s.pool.Close()
	database, err := os.ReadFile(filepath.Join(good, "goscape.db"))
	if err != nil {
		t.Fatal(err)
	}
	want := files(t, filepath.Dir(s.Database))

	bad := func(name string, change func(dir string), p Place) {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "20270101T043000Z")
			if err := os.CopyFS(dir, os.DirFS(good)); err != nil {
				t.Fatal(err)
			}
			change(dir)
			if name == "not complete" {
				dir += unfinished
			}
			if err := Restore(t.Context(), dir, p); err == nil {
				t.Error("it is restored")
			}
			if got := files(t, filepath.Dir(s.Database)); !slices.Equal(got, want) {
				t.Error("something has changed")
			}
		})
	}
	bad("damaged", func(dir string) {
		b := slices.Clone(database)
		for i := len(b) / 2; i < len(b)/2+20000; i++ {
			b[i] ^= 0x55
		}
		put(t, dir, "goscape.db", string(b))
	}, s.Place)
	bad("cut off", func(dir string) { put(t, dir, "goscape.db", string(database[:len(database)/2])) }, s.Place)
	bad("without the database", func(dir string) { os.Remove(filepath.Join(dir, "goscape.db")) }, s.Place)
	bad("without the saves", func(dir string) { os.RemoveAll(filepath.Join(dir, "players")) }, s.Place)
	bad("with a database that nobody asked for", func(string) {}, Place{Saves: s.Saves})
	bad("not complete", func(dir string) { os.Rename(dir, dir+unfinished) }, s.Place)
}

// The folder of the saves can be a volume: it stays, and so does what the file
// system has in it.
func TestRestore_IntoAVolume(t *testing.T) {
	from := t.TempDir()
	put(t, from, "players/main/zezima.sav", "level 99")
	saves := t.TempDir()
	put(t, saves, "main/later.sav", "x")
	put(t, saves, "beta/later.sav", "x")
	put(t, saves, "lost+found/x", "x")
	put(t, saves, restoring+"/old/x.sav", "of one that was ended")
	before, err := os.Stat(saves)
	if err != nil {
		t.Fatal(err)
	}
	if err := Restore(t.Context(), from, Place{Saves: saves}); err != nil {
		t.Fatal(err)
	}
	equal(t, "the saves", files(t, saves), "lost+found/x=x", "main/zezima.sav=level 99")
	if after, err := os.Stat(saves); err != nil || !os.SameFile(before, after) {
		t.Errorf("the folder is another one (%v)", err)
	}
}
