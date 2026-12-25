package packall

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

// Build packs like PackAll and puts the result in outDir only when every
// stage has succeeded: a failed build leaves the pack that was there as it
// was, and a server that is serving from outDir keeps doing so while the build
// runs. It returns what the build changed.
//
// Engine-TS reaches the same with a journal of the files it overwrote
// (Packer.build, Build.rollback @ba0a2ae0), on top of a packer that rebuilds
// only what a changed source touches. goscape's packer rewrites its outputs, so
// it writes them to a copy of the pack and moves that into place.
//
// dataPackDir is PackAll's; anything but outDir is read where it is.
func Build(srcDir, outDir, dataPackDir, rawDir string, verify pack.Verify) (Result, error) {
	root := filepath.Join(outDir, stageRoot)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	stage, err := os.MkdirTemp(root, "stage-")
	if err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(stage)
		_ = os.Remove(root) // stays if another build is running
	}()

	// The stages decide what to rebuild by comparing file times, so the copy
	// keeps them.
	if err := copyPack(outDir, stage); err != nil {
		return Result{}, fmt.Errorf("build: copy the current pack: %w", err)
	}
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

// copyPack copies the pack in dir to stage. What is in dir but not in a pack
// is left alone: hidden files other than .stamps are not the packer's.
func copyPack(dir, stage string) error {
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") && d.Name() != ".stamps" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		to := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(path, to)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil // no pack yet
	}
	return err
}

func copyFile(from, to string) (err error) {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

// publish moves every file the build wrote from stage to outDir and reports
// which of them differ from the ones they replace.
func publish(stage, outDir string) (Result, error) {
	res := Result{Changed: map[string]bool{}}
	squares := map[[2]int]*MapChange{}
	moved := map[string]bool{}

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
		info, err := d.Info()
		if err != nil {
			return err
		}
		if old, err := os.Stat(to); err == nil && old.Size() == info.Size() && old.ModTime().Equal(info.ModTime()) {
			return nil // the copy, not written since
		}
		after, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		before, err := os.ReadFile(to)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Rename(path, to); err != nil {
			return err
		}
		moved[filepath.ToSlash(rel)] = true
		if err == nil && bytes.Equal(before, after) {
			return nil
		}
		res.note(filepath.ToSlash(rel), before, after, squares)
		return nil
	})
	if err != nil {
		return res, err
	}

	// The packer deletes the files of a mapsquare or a tune that has left the
	// content.
	for _, dir := range []string{"server/maps", "client/maps", "client/songs", "client/jingles"} {
		entries, err := os.ReadDir(filepath.Join(outDir, dir))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return res, err
		}
		for _, e := range entries {
			if _, err := os.Stat(filepath.Join(stage, dir, e.Name())); err == nil || !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if moved[dir+"/"+e.Name()] {
				continue
			}
			path := filepath.Join(outDir, dir, e.Name())
			before, err := os.ReadFile(path)
			if err != nil {
				return res, err
			}
			if err := os.Remove(path); err != nil {
				return res, err
			}
			res.note(dir+"/"+e.Name(), before, nil, squares)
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
