package pack

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// CrawlConfigNames walks <srcDir>/scripts recursively, parses every
// file with the given extension, and returns the unique set of
// [header] tokens found at the start of any line.
//
// If includeBrackets is true, returned names include the surrounding
// square brackets ("[name]"); otherwise just "name".
//
// The single TS-specific exclusion is <srcDir>/scripts/engine.rs2 —
// this file holds compiler type signatures for built-in commands and
// must NOT be treated as a packable config.
//
// Under `build.verifyFolder` (verify.Folder(), TS default true) a file that
// declares a name must sit in the right kind of directory — see
// checkSourceFolder. The first offending file fails the crawl.
//
// TS source: tools/pack/PackFile.ts:366-403 (crawlConfigNames) @ 1d25566c.
func CrawlConfigNames(srcDir, ext string, includeBrackets bool, verify Verify) ([]string, error) {
	enginePath := filepath.Join(srcDir, "scripts", "engine.rs2")
	var names []string
	var folderErr error
	err := LoadDirExtFull(filepath.Join(srcDir, "scripts"), ext, func(lines []string, file string) {
		if file == enginePath || folderErr != nil {
			return
		}
		for _, line := range lines {
			if !strings.HasPrefix(line, "[") {
				continue
			}
			// TS runs the folder check for every `[` line, before it looks
			// at the name (PackFile.ts:378-397).
			if verify.Folder() {
				if folderErr = checkSourceFolder(file, ext); folderErr != nil {
					return
				}
			}
			end := strings.Index(line, "]")
			if end < 0 {
				continue
			}
			name := line[:end+1]
			if !includeBrackets {
				name = name[1 : len(name)-1]
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if folderErr != nil {
		return nil, folderErr
	}
	return names, nil
}

// checkSourceFolder is the `build.verifyFolder` rule of crawlConfigNames
// (tools/pack/PackFile.ts:384-395 @ 1d25566c): a .rs2 file must be in a
// directory named `scripts` and any other config in one named `configs`,
// directly or one level down. Anything within three levels below an
// `_unpack` directory is exempt, and so is every .flo file.
func checkSourceFolder(file, ext string) error {
	dir := path.Base(path.Dir(file))
	parent := path.Base(path.Dir(path.Dir(file)))
	parentParent := path.Base(path.Dir(path.Dir(path.Dir(file))))
	if dir == "_unpack" || parent == "_unpack" || parentParent == "_unpack" || ext == ".flo" {
		return nil
	}
	if ext == ".rs2" && dir != "scripts" && parent != "scripts" {
		return verifyErrorf("Script file %s must be located inside a \"scripts\" directory.", file)
	}
	if ext != ".rs2" && dir != "configs" && parent != "configs" {
		return verifyErrorf("Config file %s must be located inside a \"configs\" directory.", file)
	}
	return nil
}

// CrawlConfigCategories collects category names from the `category=` lines of
// .loc, .npc and .obj sources, in that extension order, first-seen wins.
//
// Categories are the one config family with no source files of their own —
// Content ships no .category files — so pack/category.pack cannot be derived
// from a header crawl the way every other index is. Content gitignores it, so
// a fresh clone has none and every `category=` reference fails to resolve
// until it is rebuilt from these references.
//
// TS source: tools/pack/PackFile.ts:crawlConfigCategories.
func CrawlConfigCategories(srcDir string) ([]string, error) {
	scripts := filepath.Join(srcDir, "scripts")
	var names []string
	for _, ext := range []string{".loc", ".npc", ".obj"} {
		err := LoadDirExtFull(scripts, ext, func(lines []string, file string) {
			for _, line := range lines {
				after, ok := strings.CutPrefix(line, "category=")
				if !ok {
					continue
				}
				if !slices.Contains(names, after) {
					names = append(names, after)
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return names, nil
}
