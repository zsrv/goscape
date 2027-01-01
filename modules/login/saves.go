package login

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"hash/maphash"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/playersave"
)

// The players' saves are files under save_path, a folder for each profile:
//
//	main/zezima.sav            the save
//	main/zezima.sav.rejected   the last one that was not to replace it
//	main/.new/…                one that is being written
//
// What a file is called comes from the database, but the profile is what the
// caller says, so it has to be the name of a folder and nothing else. Every
// file is opened through an os.Root besides, which no name leads out of.

// newSaves is the folder, in each profile's, of the saves that are being
// written. Each is moved to its place when it is whole. What is left in it
// when the login service is stopped in between is nobody's, and is deleted
// once it is older than newSaveFor.
const (
	newSaves   = ".new"
	newSaveFor = time.Hour
)

// validProfile reports whether a profile can be one.
func validProfile(profile string) bool {
	return filepath.IsLocal(profile) && !strings.ContainsAny(profile, `/\`) && !strings.HasPrefix(profile, ".")
}

// saveDir is save_path.
type saveDir string

// open opens the folder of a profile. fs.ErrNotExist when nobody has saved
// there yet, unless it is to be made.
func (d saveDir) open(profile string, make bool) (*os.Root, error) {
	if !validProfile(profile) {
		return nil, fmt.Errorf("%q is not a profile", profile)
	}
	if make {
		if err := os.MkdirAll(filepath.Join(string(d), profile, newSaves), 0o755); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(filepath.Join(string(d), profile))
}

// read returns what is in a file of a profile.
func (d saveDir) read(profile, file string) ([]byte, error) {
	root, err := d.open(profile, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(file)
}

// newSave is a save that is written, and not in its place yet.
type newSave struct {
	root      *os.Root
	tmp, file string
}

// write writes a save that is to be file, and waits until the disk has it. It
// replaces nothing before keep.
func (d saveDir) write(profile, file string, save []byte) (_ *newSave, err error) {
	root, err := d.open(profile, true)
	if err != nil {
		return nil, fmt.Errorf("write save: %w", err)
	}
	n := &newSave{root: root, tmp: path.Join(newSaves, rand.Text()), file: file}
	defer func() {
		if err != nil {
			n.drop()
			err = fmt.Errorf("write save: %w", err)
		}
	}()
	f, err := root.OpenFile(n.tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.Write(save)
	if err == nil {
		// Before it is moved to its place: a power cut could leave an empty
		// file there otherwise.
		err = f.Sync()
	}
	return n, errors.Join(err, f.Close())
}

// keep puts the save in its place, in one step.
func (n *newSave) keep() error {
	if err := n.root.Rename(n.tmp, n.file); err != nil {
		return fmt.Errorf("write save: %w", err)
	}
	n.tmp = ""
	return nil
}

// done waits until the disk has what keep did, and ends the use of n.
func (n *newSave) done() {
	// The save is written and in its place. What can go wrong here only makes
	// it less certain that it is after a power cut, and fails nothing.
	if dir, err := n.root.Open("."); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	n.root.Close()
}

// drop ends the use of n. What was written and not kept is deleted. After done
// it does nothing.
func (n *newSave) drop() {
	if n.tmp != "" {
		_ = n.root.Remove(n.tmp)
	}
	n.root.Close()
}

// replace writes a save and puts it in its place.
func (d saveDir) replace(profile, file string, save []byte) error {
	n, err := d.write(profile, file, save)
	if err != nil {
		return err
	}
	if err := n.keep(); err != nil {
		n.drop()
		return err
	}
	n.done()
	return nil
}

// remove deletes the files of characters, by what their files are called, in
// every profile, and returns how many went.
func (d saveDir) remove(names []string) (int, error) {
	if len(names) == 0 {
		return 0, nil
	}
	root, err := os.OpenRoot(string(d))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil // nobody has saved here yet
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	profiles, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return 0, err
	}
	gone := 0
	var errs []error
	for _, profile := range profiles {
		if !profile.IsDir() {
			continue
		}
		for _, name := range names {
			for _, file := range []string{name + ".sav", name + ".sav.rejected"} {
				switch err := root.Remove(path.Join(profile.Name(), file)); {
				case err == nil:
					gone++
				case !errors.Is(err, fs.ErrNotExist):
					errs = append(errs, err)
				}
			}
		}
	}
	return gone, errors.Join(errs...)
}

// tidy deletes the saves that were being written when a login service was
// stopped, in every profile, and returns how many there were.
func (d saveDir) tidy(ctx context.Context, now time.Time) (int, error) {
	root, err := os.OpenRoot(string(d))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil // nobody has saved here yet
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	left, err := fs.Glob(root.FS(), "*/"+newSaves+"/*")
	if err != nil {
		return 0, err
	}
	gone := 0
	var errs []error
	for _, name := range left {
		if ctx.Err() != nil {
			break
		}
		info, err := root.Lstat(name)
		if err == nil && now.Sub(info.ModTime()) > newSaveFor {
			if err = root.Remove(name); err == nil {
				gone++
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return gone, errors.Join(errs...)
}

// wouldResetSave reports whether save would roll back the player's progress,
// which is when the one that is there has more playtime (ticks in the game).
// TS LoginServer.wouldResetSaveFile (LoginServer.ts:126-141).
//
// One that is there and cannot be read is an error, as it is in TS, where
// PlayerLoading.load throws (PlayerLoading.ts:55-68) and nothing is written:
// whoever looks after the server has to see to it first.
func (d saveDir) wouldResetSave(profile, file string, save []byte) (bool, error) {
	there, err := d.read(profile, file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !playersave.Valid(there) {
		return false, fmt.Errorf("the save that is there, %s, is not valid", filepath.Join(string(d), profile, file))
	}
	before, ok := playersave.Playtime(there)
	now, ok2 := playersave.Playtime(save)
	return ok && ok2 && before > now, nil
}

// judge writes the save of a character, for whoever calls it to put in place,
// if it is one and would not roll back the player's progress. TS
// LoginServer.writeSave (LoginServer.ts:168-185 @fba2f4a3).
//
// One that is refused is no error, and nil. The world drops its copy after the
// logout, so it is kept beside the good one, for somebody to look at.
//
// file is what the character's save files are called, without the ending: its
// name, or the one it had when it was created (accountRow.SaveName).
func (h *handler) judge(profile, file string, save []byte) (*newSave, error) {
	problem := ""
	if !playersave.Valid(save) {
		problem = "the save is invalid"
	} else if reset, err := h.saves().wouldResetSave(profile, file+".sav", save); err != nil {
		return nil, err
	} else if reset {
		problem = "it would reset progress"
	}
	if problem != "" {
		return nil, h.rejectSave(profile, file, save, problem)
	}
	return h.saves().write(profile, file+".sav", save)
}

// persistSave is judge, and puts the save in place.
func (h *handler) persistSave(profile, file string, save []byte) error {
	n, err := h.judge(profile, file, save)
	if err != nil || n == nil {
		return err
	}
	if err := n.keep(); err != nil {
		n.drop()
		return err
	}
	n.done()
	return nil
}

// rejectSave keeps a save that is not to be the character's as
// <file>.sav.rejected, and says why in the log.
func (h *handler) rejectSave(profile, file string, save []byte, problem string) error {
	file += ".sav.rejected"
	if err := h.saves().replace(profile, file, save); err != nil {
		return fmt.Errorf("keep the rejected save: %w", err)
	}
	h.log.Error("rejected a save and kept a copy of it",
		slog.String("problem", problem), slog.String("profile", profile), slog.String("copy", filepath.Join(h.cfg.SavePath, profile, file)))
	return nil
}

func (h *handler) saves() saveDir { return saveDir(h.cfg.SavePath) }

// saveLocks lets one save of a character be handled at a time. Whether a save
// may be written depends on the one that is there (wouldResetSave), and
// the two steps together have to be one: an autosave that was held up must not
// go over the save of the logout that came after it. Characters share a lock
// now and then, which only makes one wait for the other.
type saveLocks [64]sync.Mutex

var saveLockSeed = maphash.MakeSeed()

// lock waits for its turn and returns what ends it.
func (l *saveLocks) lock(profile, file string) (unlock func()) {
	m := &l[maphash.String(saveLockSeed, profile+"/"+file)%uint64(len(l))]
	m.Lock()
	return m.Unlock
}
