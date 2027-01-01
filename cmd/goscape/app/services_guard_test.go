package app

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The packages that know nothing of the game: the services around it, and what
// they are made of. There is one version of them for all revisions. What goes
// by the revision there is asked of pkg/skill and pkg/playersave, by the
// revision that a world says it is of or that this package hands in.
var servicePackages = []string{
	"modules/account", "modules/developer", "modules/feed", "modules/friends", "modules/hiscore",
	"modules/login", "modules/playerdata", "modules/telemetry", "modules/website",
	"pkg/accountpb", "pkg/eventspb", "pkg/friendspb", "pkg/loginpb", "pkg/staffpb",
	"pkg/apiaccess", "pkg/charname", "pkg/clientip", "pkg/experience", "pkg/feed",
	"pkg/gamedb", "pkg/gamedb/gamedbtest", "pkg/grpcauth", "pkg/kafkaotel", "pkg/moderation",
	"pkg/openapitest", "pkg/playersave", "pkg/playersave/playersavetest", "pkg/portallogin",
	"pkg/problem", "pkg/ratelimit", "pkg/skill", "pkg/telemetry", "pkg/webhook",
	"pkg/dskit/middleware", "pkg/dskit/server", "pkg/dskit/services", "pkg/dskit/signals", "pkg/dskit/tracing",
	"pkg/util/jstring", "pkg/util/log", "pkg/util/testport",
}

// Nothing in them, their tests included, imports anything else of this module:
// not the game's tables, its packets or the world. Something new that they need
// is added to the list, and then held to the same.
func TestTheServicesDoNotImportTheGame(t *testing.T) {
	const module = "github.com/zsrv/goscape/"
	root := filepath.Join("..", "..", "..")
	for _, pkg := range servicePackages {
		files, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pkg), "*.go"))
		if err != nil || len(files) == 0 {
			t.Errorf("%s: no such package (%v)", pkg, err)
		}
		for _, file := range files {
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if of, ours := strings.CutPrefix(path, module); ours && !slices.Contains(servicePackages, of) {
					t.Errorf("%s/%s imports %s", pkg, filepath.Base(file), of)
				}
			}
		}
	}
}
