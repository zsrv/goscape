package world

import (
	"encoding/json"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/fonttype"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// TestScriptError_ReferenceReport plays the scripts ScriptRunner.execute of
// Engine-TS fba2f4a3 was RUN on (pkg/script/testdata/ts225gen/runner.mts)
// through the server: what reaches the player's socket is one MESSAGE_GAME per
// line the reference's wrappedMessageGame makes of the report — the same
// breaks, in font p12 — or "Something went wrong." on a node without debug or
// in production, and what is logged is what the reference prints.
//
// Needs the reference cache for the font (GOSCAPE_REF225_DIR).
func TestScriptError_ReferenceReport(t *testing.T) {
	cache := ref225Cache()
	if cache == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
	}
	fonts, err := fonttype.Load(cache)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../pkg/script/testdata/ts225_runner_errors.txt")
	if err != nil {
		t.Fatal(err)
	}
	npcs, err := objtype.LoadNPCTypes(cache) // the generator's npc is type 0
	if err != nil {
		t.Fatal(err)
	}
	npcType0 := npcs.Configs[0]
	ran := 0
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var c struct {
			Name    string `json:"name"`
			Self    string `json:"self"`
			Scripts []struct {
				ID    uint32  `json:"id"`
				Name  string  `json:"name"`
				Path  string  `json:"path"`
				PCs   []int32 `json:"pcs"`
				Lines []int32 `json:"lines"`
				Ops   [][]any `json:"ops"`
			} `json:"scripts"`
			Wrapped []string `json:"wrapped"`
			Quiet   []string `json:"quiet"`
			Log     string   `json:"log"`
		}
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatal(err)
		}
		if c.Self == "none" {
			continue // nobody to run it as; TestExecute_ReferenceErrorReports has it
		}
		ran++
		t.Run(c.Name, func(t *testing.T) {
			s := newTestServer(t)
			s.fontTypes = fonts
			s.worldVars = worldVarsView{s: s}
			s.vars = make([]int32, 11) // the scripts count in number 10
			s.scriptProvider = script.NewProvider()
			for i, l := range c.Wrapped {
				c.Wrapped[i] = l[:min(len(l), messageGameMax)] // DEVIATION MSG-D1
			}
			var first *script.ScriptFile
			for _, sc := range c.Scripts {
				f := &script.ScriptFile{Name: sc.Name, FileName: path.Base(sc.Path)}
				for i := range sc.PCs {
					f.PCs = append(f.PCs, uint32(sc.PCs[i]))
					f.Lines = append(f.Lines, uint32(sc.Lines[i]))
				}
				for _, o := range sc.Ops {
					str := ""
					if len(o) > 2 {
						str = o[2].(string)
					}
					var op script.Opcode
					if name, ok := o[0].(string); ok {
						op = script.ScriptOpcodeMap[name]
					} else {
						op = script.Opcode(o[0].(float64))
					}
					f.Opcodes = append(f.Opcodes, op)
					f.IntOperands = append(f.IntOperands, int32(o[1].(float64)))
					f.StringOperands = append(f.StringOperands, str)
				}
				s.scriptProvider.RegisterAt(sc.ID, f)
				if first == nil {
					first = f
				}
			}

			for _, node := range []struct {
				name              string
				debug, production bool
			}{{"debug", true, false}, {"no debug", false, false}, {"production", true, true}} {
				if node.production && c.Self != "player" {
					continue // removes the npc; nothing to read here
				}
				s.cfg.NodeDebug, s.cfg.NodeProduction = node.debug, node.production
				clear(s.vars)
				logged := &capturingHandler{}
				s.logScript = slog.New(logged)
				if c.Self == "npc" {
					n := newTestNpc(1)
					n.typ = npcType0
					n.server = s
					s.runNpcScript(first, n, nil, script.TriggerProc, nil, nil)
				} else {
					want := c.Quiet
					if node.debug && !node.production {
						want = c.Wrapped
					}
					if got := scriptErrorMessages(t, s, first); !slices.Equal(got, want) {
						t.Errorf("%s: MESSAGE_GAME lines:\n got  %q\n want %q", node.name, got, want)
					}
				}

				var reports []string
				for _, r := range logged.records {
					r.Attrs(func(a slog.Attr) bool {
						if a.Key == "report" {
							reports = append(reports, a.Value.String())
						}
						return true
					})
				}
				if len(reports) != 1 || reports[0] != c.Log {
					t.Errorf("%s: logged:\n got  %q\n want %q", node.name, reports, c.Log)
				}
			}
		})
	}
	if ran != 28 {
		t.Errorf("%d cases, want 28", ran)
	}
}

// scriptErrorMessages runs sf for a player p1 and returns the text of every
// MESSAGE_GAME that reached the client.
func scriptErrorMessages(t *testing.T, s *Server, sf *script.ScriptFile) []string {
	t.Helper()
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.username = "p1"
	seed := [4]uint32{1, 2, 3, 4}
	p.client.encryptor = io2.New(seed)
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
	received := drainConn(t, cc) // not before the script, which can take longer than drainConn reads
	p.client.flushWrite()
	var got []string
	for _, pk := range decodeGameStream(t, <-received, seed) {
		if pk.name == "MESSAGE_GAME" {
			got = append(got, strings.TrimSuffix(string(pk.payload), "\n"))
		} else if pk.name != "LOGOUT" {
			t.Fatalf("unexpected packet %s", pk.name)
		}
	}
	return got
}
