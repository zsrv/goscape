package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The packages that know nothing of the game, with what is below them: the
// services around it, and what they are made of. There is one version of them
// for all revisions. What goes by the revision there is asked of pkg/skill and
// pkg/playersave, by the revision that a world says it is of or that this
// package hands in.
var servicePackages = []string{
	"modules/account", "modules/developer", "modules/feed", "modules/friends", "modules/hiscore",
	"modules/login", "modules/packetcapture", "modules/playerdata", "modules/telemetry", "modules/website",
	"pkg/accountpb", "pkg/eventspb", "pkg/friendspb", "pkg/loginpb", "pkg/staffpb",
	"pkg/admin", "pkg/apiaccess", "pkg/charname", "pkg/clientip", "pkg/dskit", "pkg/experience", "pkg/feed",
	"pkg/gamedb", "pkg/grpcauth", "pkg/kafkaotel", "pkg/moderation", "pkg/openapitest", "pkg/packetcapture",
	"pkg/playersave", "pkg/portallogin", "pkg/problem", "pkg/ratelimit", "pkg/shipper", "pkg/skill",
	"pkg/tapper", "pkg/telemetry", "pkg/webhook",
	"pkg/util/jstring", "pkg/util/log", "pkg/util/pemtoken", "pkg/util/testport",
}

// Nothing in them, their tests included, imports anything else of this module:
// not the game's tables, its packets or the world. Something new that they need
// is added to the list, and then held to the same.
func TestTheServicesDoNotImportTheGame(t *testing.T) {
	const module = "github.com/zsrv/goscape/"
	root := filepath.Join("..", "..", "..")
	for _, pkg := range servicePackages {
		found := false
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(pkg)), func(file string, _ fs.DirEntry, err error) error {
			if err != nil || filepath.Ext(file) != ".go" {
				return err
			}
			found = true
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				of, ours := strings.CutPrefix(path, module)
				if ours && !slices.ContainsFunc(servicePackages, func(p string) bool { return of == p || strings.HasPrefix(of, p+"/") }) {
					t.Errorf("%s imports %s", strings.TrimPrefix(filepath.ToSlash(file), "../../../"), of)
				}
			}
			return nil
		})
		if err != nil || !found {
			t.Errorf("%s: no such package (%v)", pkg, err)
		}
	}
}
