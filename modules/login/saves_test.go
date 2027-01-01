package login

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"google.golang.org/grpc/codes"

	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/playersave"
)

// files returns what is under a folder, by its path in it.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var all []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		all = append(all, rel)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// Whoever calls the login service says which profile it is about. That is the
// name of a folder in save_path, and no way out of it.
func TestProfileIsAFolder(t *testing.T) {
	h, savePath := newTestHandler(t)
	insertTestAccount(t, h.db, "zezima", "pw")
	h.cfg.SavePath = filepath.Join(savePath, "saves")
	save := makeValidSave(1)
	for _, profile := range []string{"", ".", "..", "../outside", "main/..", "main/sub", `main\sub`, "/tmp", ".new"} {
		_, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: profile, Username: "zezima", Save: save})
		requireCode(t, err, codes.InvalidArgument)
		_, err = h.PlayerAutosave(t.Context(), &loginpb.PlayerAutosaveRequest{NodeId: 1, Profile: profile, Username: "zezima", Save: save})
		requireCode(t, err, codes.InvalidArgument)
		_, err = h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{SessionUuid: uuid.New().String(), NodeId: 1, Profile: profile, Username: "zezima", Password: "pw"})
		requireCode(t, err, codes.InvalidArgument)
		_, err = h.WorldStartup(t.Context(), &loginpb.WorldStartupRequest{NodeId: 1, Profile: profile})
		requireCode(t, err, codes.InvalidArgument)
	}
	if got := files(t, savePath); len(got) != 0 {
		t.Errorf("files were written: %q", got)
	}
}

// A save of somebody there is no character of is not written anywhere.
func TestSaveOfNobody(t *testing.T) {
	h, savePath := newTestHandler(t)
	for _, name := range []string{"nobody", "../nobody"} {
		_, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: name, Save: makeValidSave(1)})
		requireCode(t, err, codes.NotFound)
		if _, err = h.PlayerAutosave(t.Context(), &loginpb.PlayerAutosaveRequest{NodeId: 1, Profile: "main", Username: name, Save: makeValidSave(1)}); err != nil {
			t.Error(err)
		}
	}
	if got := files(t, filepath.Dir(savePath)); len(got) != 0 {
		t.Errorf("files were written: %q", got)
	}
}

func TestSaveDir_Write(t *testing.T) {
	d := saveDir(t.TempDir())
	if err := d.replace("main", "a.sav", []byte("one")); err != nil {
		t.Fatal(err)
	}
	n, err := d.write("main", "a.sav", []byte("two"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.read("main", "a.sav"); err != nil || !bytes.Equal(got, []byte("one")) {
		t.Errorf("a save that is not kept yet is in its place: %q, %v", got, err)
	}
	n.drop()
	if got := files(t, string(d)); !slices.Equal(got, []string{"main/a.sav"}) {
		t.Errorf("after one save was kept and one dropped there is %q", got)
	}
	if n, err = d.write("main", "a.sav", []byte("three")); err != nil {
		t.Fatal(err)
	}
	if err := n.keep(); err != nil {
		t.Fatal(err)
	}
	n.done()
	if got, err := d.read("main", "a.sav"); err != nil || string(got) != "three" {
		t.Errorf("the save that was kept: %q, %v", got, err)
	}
}

// What a login service left behind that was stopped while it wrote a save goes,
// and one that is being written stays.
func TestSaveDir_Tidy(t *testing.T) {
	d := saveDir(t.TempDir())
	if _, err := saveDir(filepath.Join(string(d), "missing")).tidy(t.Context(), time.Now()); err != nil {
		t.Errorf("without a folder: %v", err)
	}
	if err := d.replace("main", "zezima.sav", []byte("good")); err != nil {
		t.Fatal(err)
	}
	var names []string
	for range 2 {
		n, err := d.write("main", "zezima.sav", []byte("half"))
		if err != nil {
			t.Fatal(err)
		}
		n.root.Close() // the end, as if by a power cut
		names = append(names, filepath.Join("main", n.tmp))
	}
	now := time.Now()
	old := now.Add(-2 * newSaveFor)
	for _, name := range []string{names[0], "main/zezima.sav"} {
		if err := os.Chtimes(filepath.Join(string(d), name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	gone, err := d.tidy(t.Context(), now)
	if err != nil || gone != 1 {
		t.Errorf("tidy = %d, %v, want 1", gone, err)
	}
	if got := files(t, string(d)); !slices.Equal(got, []string{names[1], "main/zezima.sav"}) {
		t.Errorf("after the tidying there is %q", got)
	}
}

// A save with less playtime than the one that is there would take progress
// back. One that is there and is broken stops everything: what it was worth
// nobody can say.
func TestWouldResetSave(t *testing.T) {
	d := saveDir(t.TempDir())
	check := func(save []byte, want bool) {
		t.Helper()
		if got, err := d.wouldResetSave("main", "p.sav", save); err != nil || got != want {
			t.Errorf("wouldResetSave = %v, %v, want %v", got, err, want)
		}
	}
	check(makeValidSave(50), false) // there is none
	if err := d.replace("main", "p.sav", makeValidSave(100)); err != nil {
		t.Fatal(err)
	}
	check(makeValidSave(50), true)
	check(makeValidSave(100), false)
	check(makeValidSave(150), false)

	for what, change := range map[string]func([]byte){
		"something else":    func(b []byte) { b[0] = 0 },
		"a version to come": func(b []byte) { b[3] = playersave.MaxVersion + 1 },
		"a wrong checksum":  func(b []byte) { b[len(b)-1] ^= 0xff },
	} {
		broken := makeValidSave(100)
		change(broken)
		if err := d.replace("main", "p.sav", broken); err != nil {
			t.Fatal(err)
		}
		if _, err := d.wouldResetSave("main", "p.sav", makeValidSave(150)); err == nil {
			t.Errorf("%s: no error", what)
		}
	}
}
