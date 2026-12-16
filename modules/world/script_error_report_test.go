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
	"github.com/zsrv/goscape/pkg/script"
)

// TestScriptError_ReferenceReport plays the scripts ScriptRunner.execute of
// Engine-TS 1d25566c was RUN on (pkg/script/testdata/ts274gen/runner.mts)
// through the server: what reaches the player's socket is one MESSAGE_GAME per
// line the reference's wrappedMessageGame makes of the report — the same
// breaks, in font p12 — and what is logged is what the reference prints.
//
// Needs the reference cache for the font (GOSCAPE_REF274_DIR).
func TestScriptError_ReferenceReport(t *testing.T) {
	cache := ref274Cache()
	if cache == "" {
		t.Skip("GOSCAPE_REF274_DIR not set")
	}
	fonts, err := fonttype.Load(cache)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../pkg/script/testdata/ts274_runner_errors.txt")
	if err != nil {
		t.Fatal(err)
	}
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
			Log     string   `json:"log"`
			Console []string `json:"console"`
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
			s.vars = make([]int32, 1)
			s.scriptProvider = script.NewProvider()
			logged := &capturingHandler{}
			s.logScript = slog.New(logged)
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

			if c.Self == "npc" {
				n := newTestNpc(1)
				n.server = s
				s.runNpcScript(first, n, nil, script.TriggerProc, nil, nil)
			} else {
				p, cc := newTestPlayer(t)
				p.client.server = s
				p.username = "p1"
				seed := [4]uint32{1, 2, 3, 4}
				p.client.encryptor = io2.New(seed)
				received := drainConn(t, cc)
				s.runScript(first, p, nil, script.TriggerProc, true, nil, nil)
				p.client.flushWrite()
				var got []string
				for _, pk := range decodeGameStream(t, <-received, seed) {
					if pk.name != "MESSAGE_GAME" {
						t.Fatalf("unexpected packet %s", pk.name)
					}
					got = append(got, strings.TrimSuffix(string(pk.payload), "\n"))
				}
				for i, l := range c.Wrapped {
					c.Wrapped[i] = l[:min(len(l), messageGameMax)] // DEVIATION MSG-D1
				}
				if !slices.Equal(got, c.Wrapped) {
					t.Errorf("MESSAGE_GAME lines:\n got  %q\n want %q", got, c.Wrapped)
				}
			}

			want := strings.Join(append([]string{c.Log}, c.Console...), "\n")
			var reports []string
			for _, r := range logged.records {
				r.Attrs(func(a slog.Attr) bool {
					if a.Key == "report" {
						reports = append(reports, a.Value.String())
					}
					return true
				})
			}
			if len(reports) != 1 || reports[0] != want {
				t.Errorf("logged:\n got  %q\n want %q", reports, want)
			}
		})
	}
	if ran != 28 {
		t.Errorf("%d cases, want 28", ran)
	}
}
