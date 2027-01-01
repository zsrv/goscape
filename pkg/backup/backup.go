// Package backup copies what the players of a server have done, and puts a
// copy back: the SQLite database, and the folder of the saves. They belong
// together. A character without its save begins anew.
//
// A copy is a folder that is called by its time in UTC:
//
//	20270101T043000Z/goscape.db             the database, if it is a SQLite one
//	20270101T043000Z/players/main/zezima.sav
//
// It has that name only once everything is in it.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	nameLayout   = "20060102T150405Z"
	databaseName = "goscape.db"
	savesName    = "players"

	// unfinished ends the name of a copy that is being made. One that is left
	// of a run that was ended is deleted once it is older than unfinishedFor.
	unfinished    = ".unfinished"
	unfinishedFor = 24 * time.Hour

	// restoring is where Restore puts the saves before it deletes the old ones.
	restoring = ".restoring"
)

// Place is where a server has what its players have done.
type Place struct {
	Database string // the SQLite file; "" when the database is a PostgreSQL one
	Saves    string // login.save_path
}

// Make copies everything in p into a new folder in out, and returns its path.
// The server may run meanwhile. Afterwards, only the newest keep copies stay,
// if keep is not 0; the names of those that were deleted are returned, too. An
// error with a path is one of the deleting: the copy is complete.
//
// The database comes first. Whoever is in it has a save at least as new then;
// the other way round, a character could be in the copy without its save.
func Make(ctx context.Context, p Place, out string, keep int, now time.Time) (path string, deleted []string, err error) {
	now = now.UTC()
	out, err = filepath.Abs(out)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return "", nil, err
	}
	path = filepath.Join(out, now.Format(nameLayout))
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return "", nil, fmt.Errorf("%s is there already (%v)", path, err)
	}
	work := path + unfinished
	// Nobody else may read it: there are password hashes and addresses in it.
	if err := os.Mkdir(work, 0o700); err != nil {
		return "", nil, err
	}
	if err := fill(ctx, p, work); err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(work))
	}
	if err := os.Rename(work, path); err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(work))
	}
	syncDir(out)
	deleted, err = prune(out, keep, now)
	return path, deleted, err
}

func fill(ctx context.Context, p Place, work string) error {
	nobody := false
	if p.Database != "" {
		file := filepath.Join(work, databaseName)
		if err := copyDatabase(ctx, p.Database, file); err != nil {
			return fmt.Errorf("the database %s: %w", p.Database, err)
		}
		n, err := characters(ctx, file)
		if err != nil {
			return fmt.Errorf("the copy of the database %s: %w", p.Database, err)
		}
		nobody = n == 0
	}
	saves := filepath.Join(work, savesName)
	err := copySaves(p.Saves, saves)
	if errors.Is(err, errNoSaves) && nobody {
		err = os.Mkdir(saves, 0o700)
	}
	if err != nil {
		return fmt.Errorf("the saves: %w", err)
	}
	syncDir(work)
	return nil
}

// prune deletes all copies in out but the newest keep, and what runs that were
// ended have left. What is not called as a copy is left alone.
func prune(out string, keep int, now time.Time) (deleted []string, err error) {
	entries, err := os.ReadDir(out)
	if err != nil {
		return nil, err
	}
	var copies, old []string
	for _, e := range entries {
		name, isUnfinished := strings.CutSuffix(e.Name(), unfinished)
		made, err := time.Parse(nameLayout, name)
		switch {
		case err != nil || !e.IsDir():
		case !isUnfinished:
			copies = append(copies, e.Name())
		case now.Sub(made) > unfinishedFor:
			old = append(old, e.Name())
		}
	}
	slices.Sort(copies)
	if keep > 0 && len(copies) > keep {
		old = append(old, copies[:len(copies)-keep]...)
	}
	var errs []error
	for _, name := range old {
		if err := os.RemoveAll(filepath.Join(out, name)); err != nil {
			errs = append(errs, err)
			continue
		}
		deleted = append(deleted, name)
	}
	return deleted, errors.Join(errs...)
}

// ErrInUse is what Restore gives when a program has the database open.
var ErrInUse = errors.New("a program is using it: stop the server first")

// Restore puts the copy in from in the place of everything that p has now. It
// looks at the whole copy and writes it beside what is there before it deletes
// anything. If it is ended in between, it can be run again.
//
// A server that runs is only noticed by its SQLite database.
func Restore(ctx context.Context, from string, p Place) error {
	if name := filepath.Base(filepath.Clean(from)); strings.HasSuffix(name, unfinished) {
		return fmt.Errorf("%s is not complete", from)
	}
	copied := Place{Database: filepath.Join(from, databaseName), Saves: filepath.Join(from, savesName)}
	if fi, err := os.Stat(copied.Saves); err != nil {
		return fmt.Errorf("this is not a copy that was made with backup: %w", err)
	} else if !fi.IsDir() {
		return fmt.Errorf("this is not a copy that was made with backup: %s is not a folder", copied.Saves)
	}
	_, err := os.Stat(copied.Database)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	case err == nil && p.Database == "":
		return fmt.Errorf("there is a database in %s: say where it belongs, or put %s back by hand if you want the saves alone", from, savesName)
	case err != nil && p.Database != "":
		return fmt.Errorf("there is no database in %s", from)
	}

	newDatabase := p.Database + restoring
	if p.Database != "" {
		if err := checkDatabase(ctx, copied.Database); err != nil {
			return fmt.Errorf("the copy of the database %s is damaged: %w", copied.Database, err)
		}
		if err := release(ctx, p.Database); err != nil {
			return fmt.Errorf("the database %s: %w", p.Database, err)
		}
		if err := os.MkdirAll(filepath.Dir(p.Database), 0o755); err != nil {
			return err
		}
		if err := os.Remove(newDatabase); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := copyFile(copied.Database, newDatabase); err != nil {
			return errors.Join(err, os.Remove(newDatabase))
		}
	}
	// The folder of the saves may be a volume, which cannot be replaced; what
	// is in it can.
	newSaves := filepath.Join(p.Saves, restoring)
	if err := os.MkdirAll(p.Saves, 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(newSaves); err != nil {
		return err
	}
	if err := copySaves(copied.Saves, newSaves); err != nil {
		return errors.Join(fmt.Errorf("the saves: %w", err), os.RemoveAll(newSaves))
	}

	if p.Database != "" {
		// What is in a -wal is the newest state of whatever database is beside
		// it, for SQLite, and it would damage another one.
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if err := os.Remove(p.Database + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if err := os.Rename(newDatabase, p.Database); err != nil {
			return err
		}
		syncDir(filepath.Dir(p.Database))
	}
	entries, err := os.ReadDir(p.Saves)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == restoring || e.Name() == lostAndFound {
			continue
		}
		if err := os.RemoveAll(filepath.Join(p.Saves, e.Name())); err != nil {
			return err
		}
	}
	entries, err = os.ReadDir(newSaves)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(newSaves, e.Name()), filepath.Join(p.Saves, e.Name())); err != nil {
			return err
		}
	}
	syncDir(p.Saves)
	return os.Remove(newSaves)
}

// open opens a SQLite file that is there.
func open(file, query string) (*sql.DB, error) {
	if _, err := os.Stat(file); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	abs = filepath.ToSlash(abs)
	if !strings.HasPrefix(abs, "/") { // C:/…
		abs = "/" + abs
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: abs, RawQuery: query}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// copyDatabase writes the state that from has right now, whatever is done to
// it meanwhile, into a file of its own, without -wal and -shm.
func copyDatabase(ctx context.Context, from, to string) error {
	db, err := open(from, "mode=rw&_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, to); err != nil {
		return err
	}
	if err := os.Chmod(to, 0o600); err != nil {
		return err
	}
	f, err := os.OpenFile(to, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// characters says how many characters are in the copy of a database, and with
// that whether it is a database of goscape's.
func characters(ctx context.Context, file string) (n int, err error) {
	db, err := open(file, "mode=ro")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM account`).Scan(&n)
	return n, err
}

// checkDatabase reads all of a copy.
func checkDatabase(ctx context.Context, file string) error {
	// A copy is not written to, so nothing beside it is needed or made.
	db, err := open(file, "mode=ro&immutable=1")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	return nil
}

// release finds out whether a program has the database open, which every part
// of goscape that uses it has for as long as it runs: leaving the WAL, which
// this one is about to lose anyway, takes the database for oneself alone.
//
// That the old database is damaged may be why there is a restore, so any other
// error is none.
func release(ctx context.Context, file string) error {
	db, err := open(file, "mode=rw")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer db.Close()
	var mode string
	err = db.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode)
	if e, ok := errors.AsType[*sqlite.Error](err); ok {
		switch e.Code() & 0xff {
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return ErrInUse
		}
	}
	return ctx.Err()
}

// errNoSaves: the folder of the saves is not there.
var errNoSaves = errors.New("there is no such folder")

// lostAndFound is a folder that some file systems have at their top.
const lostAndFound = "lost+found"

// copySaves copies the folder of the saves. A save is only ever replaced by
// another file, so one that is read is a whole one.
//
// Left out is what begins with a dot: the folder .new that each profile has
// for saves that are being written, and what an ended restore has left.
func copySaves(from, to string) error {
	if from == "" {
		return errNoSaves
	}
	root, err := os.OpenRoot(from)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", from, errNoSaves)
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		target := filepath.Join(to, filepath.FromSlash(name))
		switch {
		case errors.Is(err, fs.ErrNotExist) && name != ".":
			return nil // deleted since its folder was read
		case err != nil:
			return err
		case name != "." && (strings.HasPrefix(e.Name(), ".") || name == lostAndFound):
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		case e.IsDir():
			return os.Mkdir(target, 0o700)
		case !e.Type().IsRegular():
			return fmt.Errorf("%s is neither a file nor a folder", filepath.Join(from, filepath.FromSlash(name)))
		}
		f, err := root.Open(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer f.Close()
		return write(f, target)
	})
}

func copyFile(from, to string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return write(f, to)
}

// write makes a file, and waits until the disk has it.
func write(from io.Reader, to string) error {
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// syncDir has the disk know what was made or renamed in a folder. Windows
// cannot, and then only a power cut in the next seconds matters.
func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
}
