package packall

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/midi"
	"github.com/zsrv/goscape/pkg/pack"
)

// Result is what a Build changed in the pack.
type Result struct {
	// Changed names the parts of the pack whose bytes are new: "client" for
	// the client's config, interface, media and other archives, "preload" for
	// its maps and music, "script", "frame" for the length of the animation
	// frames, and for the server's configs the name of the file ("obj",
	// "varp", "interface", ...).
	// Engine-TS's packer gives its outputs the same tags (BuildResult.changed,
	// tools/pack/core/Packer.ts @ba0a2ae0).
	Changed map[string]bool
	// Maps are the mapsquares whose server files changed.
	Maps []MapChange
}

// Empty reports whether the build left the pack as it was.
func (r Result) Empty() bool { return len(r.Changed) == 0 && len(r.Maps) == 0 }

// MapChange is one changed mapsquare. A part that did not change is nil, but
// Land and Locs come together: placing locs needs the land under them.
type MapChange struct {
	X, Z                   int
	Land, Locs, Npcs, Objs *Edit
}

// Edit is a file before and after; nil is no file.
type Edit struct{ Old, New []byte }

// stageRoot is where a Build works, below the output directory so that the
// finished files can be moved into place with a rename.
const stageRoot = ".build"

// packDirs are the directories of a pack whose files are all the packer's. What
// a pack has beside them, every pack has.
var packDirs = []string{"client", "mapview", "server"}

// Build packs like PackAll and puts the result in outDir when every stage has
// succeeded: a failed build leaves the pack that was there as it was, and a
// server that is serving from outDir keeps doing so while the build runs.
//
// It packs everything, in an empty directory, so that what comes out never
// depends on the pack that was there. Files that come out as they were are left
// alone, and Build reports the others.
//
// Engine-TS packs only what a changed source touches, with a journal of the
// files it overwrote (Packer.build, Build.rollback @ba0a2ae0).
//
// dataPackDir is PackAll's; anything but outDir is read where it is.
func Build(srcDir, outDir, dataPackDir, rawDir string, verify pack.Verify) (Result, error) {
	root := filepath.Join(outDir, stageRoot)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	removeAbandoned(root)
	stage, err := os.MkdirTemp(root, "stage-")
	if err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(stage)
		_ = os.Remove(root) // stays if another build is running
	}()

	if filepath.Clean(dataPackDir) == filepath.Clean(outDir) {
		dataPackDir = stage
	}
	if err := packAll(srcDir, stage, dataPackDir, rawDir, symbolsDir(outDir), verify); err != nil {
		return Result{}, err
	}
	res, err := publish(stage, outDir)
	if err != nil {
		return Result{}, fmt.Errorf("build: put the pack in place: %w", err)
	}
	return res, nil
}

// removeAbandoned deletes what builds that were killed have left behind. A
// build takes seconds; an hour old is not one that is running.
func removeAbandoned(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// publish moves the files of stage that differ from those in outDir there, and
// deletes those that are not in the pack any more. It reports which.
func publish(stage, outDir string) (Result, error) {
	res := Result{Changed: map[string]bool{}}
	squares := map[[2]int]*MapChange{}

	err := filepath.WalkDir(stage, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		to := filepath.Join(outDir, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		before, err := os.ReadFile(to)
		if err == nil && bytes.Equal(before, after) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Rename(path, to); err != nil {
			return err
		}
		res.note(filepath.ToSlash(rel), before, after, squares)
		return os.WriteFile(path, nil, 0o644) // it is in the pack, for what follows
	})
	if err != nil {
		return res, err
	}

	for _, dir := range packDirs {
		err := filepath.WalkDir(filepath.Join(outDir, dir), func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(outDir, path)
			if err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(stage, rel)); !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			before, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			res.note(filepath.ToSlash(rel), before, nil, squares)
			return nil
		})
		if err != nil {
			return res, err
		}
	}

	for _, at := range slices.SortedFunc(maps.Keys(squares), func(a, b [2]int) int { return slices.Compare(a[:], b[:]) }) {
		ch := squares[at]
		// Land without locs or the other way round: add the one that is the
		// same as before (Maps.ts, end of packMaps).
		if ch.Land != nil && ch.Locs == nil {
			ch.Locs = unchanged(outDir, "l", at)
		} else if ch.Locs != nil && ch.Land == nil {
			ch.Land = unchanged(outDir, "m", at)
		}
		res.Maps = append(res.Maps, *ch)
	}
	return res, nil
}

func unchanged(outDir, part string, at [2]int) *Edit {
	data, err := os.ReadFile(filepath.Join(outDir, "server", "maps", fmt.Sprintf("%s%d_%d", part, at[0], at[1])))
	if err != nil {
		return &Edit{}
	}
	return &Edit{Old: data, New: data}
}

// note records the change of one output file, named as in the pack.
func (r *Result) note(rel string, before, after []byte, squares map[[2]int]*MapChange) {
	dir, name, _ := strings.Cut(rel, "/")
	switch {
	case dir == "client" && strings.Contains(name, "/"):
		r.Changed["preload"] = true
	case dir == "client":
		r.Changed["client"] = true
	case rel == midi.PackFileName: // read at the start of the world only, as in TS
	case rel == "server/frame_del.dat":
		r.Changed["frame"] = true
	case dir == "server":
		square, isMap := strings.CutPrefix(name, "maps/")
		if !isMap {
			tag, _, _ := strings.Cut(name, ".")
			r.Changed[tag] = true
			return
		}
		var part string
		var at [2]int
		if n, err := fmt.Sscanf(square, "%1s%d_%d", &part, &at[0], &at[1]); n != 3 || err != nil {
			return // the zone lists, which a running world does not read again
		}
		ch := squares[at]
		if ch == nil {
			ch = &MapChange{X: at[0], Z: at[1]}
			squares[at] = ch
		}
		edit := &Edit{Old: before, New: after}
		switch part {
		case "m":
			ch.Land = edit
		case "l":
			ch.Locs = edit
		case "n":
			ch.Npcs = edit
		case "o":
			ch.Objs = edit
		}
	}
}
