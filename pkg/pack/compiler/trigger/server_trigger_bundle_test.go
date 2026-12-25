package trigger

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/pointer"
)

// bundleTriggers reads the trigger table out of a published runescript
// bundle (dist/runescript.js): the minifier keeps the static members of
// ServerTriggerType readable,
//
//	static OPNPC1=new z({id:10,name:"OPNPC1",subjectMode:I.Type(W.NPC),pointers:new Set([Q.ACTIVE_PLAYER,…])});
//
// One line per trigger, in declaration order: id, name, subject mode,
// whether parameters and returns are allowed, the pointers.
func bundleTriggers(t *testing.T, bundle string) []string {
	t.Helper()
	b, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	first := regexp.MustCompile(`static PROC=new (\w+)\(\{id:0,name:"PROC"`).FindStringSubmatchIndex(s)
	if first == nil {
		t.Fatalf("no trigger table in %s", bundle)
	}
	class := s[first[2]:first[3]]
	entry := regexp.MustCompile(`static \w+=new ` + regexp.QuoteMeta(class) + `\(\{(.*?)\}\);`)
	var out []string
	for _, m := range entry.FindAllStringSubmatch(s[first[0]:], -1) {
		body := m[1]
		field := func(re string) string {
			if m := regexp.MustCompile(re).FindStringSubmatch(body); m != nil {
				return m[1]
			}
			return ""
		}
		mode := "name" // TriggerType's default subject mode
		if sm := regexp.MustCompile(`subjectMode:\w+\.(\w+)(?:\(([^()]*)\))?`).FindStringSubmatch(body); sm != nil {
			mode = strings.ToLower(sm[1])
			if mode == "type" {
				args := strings.Split(sm[2], ",")
				flag := func(i int) bool { return len(args) <= i || args[i] == "!0" } // category and global default to true
				typeName := args[0][strings.LastIndex(args[0], ".")+1:]
				mode = fmt.Sprintf("type(%s,%v,%v)", strings.ToLower(typeName), flag(1), flag(2))
			}
		}
		pointers := "none"
		if list := regexp.MustCompile(`pointers:new Set\(\[(.*?)\]\)`).FindStringSubmatch(body); list != nil {
			var names []string
			for p := range strings.SplitSeq(list[1], ",") {
				if _, name, ok := strings.Cut(p, "."); ok {
					names = append(names, strings.ToLower(name))
				}
			}
			slices.Sort(names)
			pointers = strings.Join(names, ",")
		} else if strings.Contains(body, "pointers:") {
			pointers = "all"
		}
		line := fmt.Sprintf("%s %s %s params=%v returns=%v pointers=%s", field(`id:(\d+)`), strings.ToLower(field(`name:"(\w+)"`)), mode,
			strings.Contains(body, "allowParameters:!0"), strings.Contains(body, "allowReturns:!0"), pointers)
		if r := field(`(?:^|,)returns:\w+\.(\w+)`); r != "" {
			line += " returnType=" + strings.ToLower(r)
		}
		if p := field(`(?:^|,)parameters:\w+\.(\w+)`); p != "" {
			line += " parameterType=" + strings.ToLower(p)
		}
		out = append(out, line)
	}
	return out
}

// goTriggers prints ServerTriggerTypeAll in bundleTriggers' form.
func goTriggers() []string {
	var out []string
	for _, tr := range ServerTriggerTypeAll {
		mode := "none"
		if IsNameMode(tr.SubjectMode) {
			mode = "name"
		} else if tm, ok := IsTypeMode(tr.SubjectMode); ok {
			mode = fmt.Sprintf("type(%s,%v,%v)", tm.Type.Representation(), tm.Category, tm.Global)
		}
		pointers := "none"
		if tr.Pointers != nil {
			var names []string
			for _, p := range tr.Pointers.All() {
				// the bundle's member names: P_ACTIVE_PLAYER2 for ".p_active_player"
				name := p.Representation
				if rest, ok := strings.CutPrefix(name, "."); ok {
					name = rest + "2"
				}
				names = append(names, name)
			}
			slices.Sort(names)
			pointers = strings.Join(names, ",")
			if len(names) == len(pointer.All) {
				pointers = "all"
			}
		}
		line := fmt.Sprintf("%d %s %s params=%v returns=%v pointers=%s", tr.ID, tr.Identifier, mode, tr.AllowParameters, tr.AllowReturns, pointers)
		if tr.Returns != nil {
			line += " returnType=" + tr.Returns.Representation()
		}
		if tr.Parameters != nil {
			line += " parameterType=" + tr.Parameters.Representation()
		}
		out = append(out, line)
	}
	return out
}

// TestServerTriggers_ReferenceBundle: every trigger — id, name, subject
// mode, parameters, returns, pointers — is what the runescript release the
// pinned Engine-TS bundles declares. Needs GOSCAPE_REF289_DIR (the reference
// `engine` directory); the table is READ out of its
// node_modules/@lostcityrs/runescript/dist/runescript.js, not out of a
// RuneScriptTS source checkout, whose head is not the published release.
func TestServerTriggers_ReferenceBundle(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF289_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF289_DIR not set")
	}
	want := bundleTriggers(t, filepath.Join(ref, "node_modules", "@lostcityrs", "runescript", "dist", "runescript.js"))
	got := goTriggers()
	if len(want) < 100 {
		t.Fatalf("read only %d triggers from the bundle", len(want))
	}
	for i := range max(len(want), len(got)) {
		var w, g string
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g {
			t.Errorf("trigger %d:\n  reference: %s\n  goscape:   %s", i, w, g)
		}
	}
}
