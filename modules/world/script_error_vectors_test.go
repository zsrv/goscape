package world

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/fonttype"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// scriptErrorLog keeps the attributes of the records of a logger.
type scriptErrorLog struct{ records []map[string]any }

func (l *scriptErrorLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *scriptErrorLog) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *scriptErrorLog) WithGroup(string) slog.Handler            { return l }
func (l *scriptErrorLog) Handle(_ context.Context, r slog.Record) error {
	m := map[string]any{"msg": r.Message}
	r.Attrs(func(a slog.Attr) bool { m[a.Key] = a.Value.Any(); return true })
	l.records = append(l.records, m)
	return nil
}

// TestRunScript_ErrorReport_ReferenceVectors runs the cases of pkg/script's
// testdata/ts225_runner_vectors.txt that start a script on a protected
// player — ScriptRunner.execute of Engine-TS at the pin, RUN under bun —
// through Server.runScript and compares, per case:
//
//   - the MESSAGE_GAME packets the player receives with every string the
//     reference handed to Player.messageGame, in order: the error, the file,
//     the header and the frames, each broken at 456 pixels of font 1;
//   - the log record with the reference's console.error lines: the same
//     message, file and backtrace.
//
// pkg/script TestExecute_ReferenceVectors replays all the cases on the
// interpreter alone.
func TestRunScript_ErrorReport_ReferenceVectors(t *testing.T) {
	data, err := os.ReadFile("../../pkg/script/testdata/ts225_runner_vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	var font *fonttype.FontType
	ran := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "#font1 "); ok {
			var adv [256]byte
			for i, w := range strings.Fields(rest) {
				n, err := strconv.Atoi(w)
				if err != nil {
					t.Fatal(err)
				}
				adv[i] = byte(n)
			}
			font = fonttype.FromAdvances(adv)
			continue
		}
		f := strings.Split(line, "\t")
		if strings.HasPrefix(line, "#") || len(f) != 3 {
			continue
		}
		var c struct {
			Self    string `json:"self"`
			Setup   string `json:"setup"`
			Scripts []struct {
				ID    uint32   `json:"id"`
				Name  string   `json:"name"`
				File  string   `json:"file"`
				Ops   [][]any  `json:"ops"`
				PCs   []uint32 `json:"pcs"`
				Lines []uint32 `json:"lines"`
				Ints  uint16   `json:"ints"`
			} `json:"scripts"`
		}
		var want struct {
			Sent    []string `json:"sent"`
			Console []string `json:"console"`
		}
		if err := json.Unmarshal([]byte(f[1]), &c); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(f[2]), &want); err != nil {
			t.Fatal(err)
		}
		if c.Self != "player" || c.Setup != "pP" {
			continue
		}
		ran++
		t.Run(f[0], func(t *testing.T) {
			log := &scriptErrorLog{}
			s := newTestServer(t)
			s.logScript = slog.New(log)
			s.fontTypes = []*fonttype.FontType{{}, font}
			s.scriptProvider = script.NewProvider()
			s.varsTypes = &objtype.VarsTypeConfigs{}
			s.configsView = serverConfigsView{s: s}
			var first *script.ScriptFile
			for _, d := range c.Scripts {
				sf := &script.ScriptFile{
					Name: d.Name, FileName: d.File, PCs: d.PCs, Lines: d.Lines,
					IntArgCount: d.Ints, IntLocalCount: d.Ints, InstructionCount: uint32(len(d.Ops)),
				}
				for _, op := range d.Ops {
					name := op[0].(string)
					code, ok := script.ScriptOpcodeMap[name]
					if num, isNum := strings.CutPrefix(name, "#"); isNum {
						n, err := strconv.Atoi(num)
						code, ok = script.Opcode(n), err == nil
					}
					if !ok {
						t.Fatalf("no opcode %s", name)
					}
					operand, text := 0.0, ""
					if len(op) > 1 {
						operand, _ = op[1].(float64)
					}
					if len(op) > 2 {
						text, _ = op[2].(string)
					}
					sf.Opcodes = append(sf.Opcodes, code)
					sf.IntOperands = append(sf.IntOperands, int32(operand))
					sf.StringOperands = append(sf.StringOperands, text)
				}
				s.scriptProvider.RegisterAt(d.ID, sf)
				if first == nil {
					first = sf
				}
			}
			p, cc := newTestPlayer(t)
			p.client.server = s
			seed := [4]uint32{1, 2, 3, 4}
			p.client.encryptor = io2.New(seed)
			s.runScript(first, p, nil, script.TriggerProc, true, nil, nil)
			// The reader starts once the script is over: it waits 100ms for
			// data, nothing reaches the connection before the flush, and a
			// script that runs into the instruction limit takes longer than
			// that under the race detector.
			received := drainConn(t, cc)
			p.client.flushWrite()

			got := []string{}
			for _, pk := range decodeGameStream(t, <-received, seed) {
				if pk.name != "MESSAGE_GAME" {
					t.Fatalf("unexpected packet %s", pk.name)
				}
				got = append(got, strings.TrimSuffix(string(pk.payload), "\n"))
			}
			for i, text := range want.Sent { // DEVIATION MSG-D1: what a MESSAGE_GAME can carry
				want.Sent[i] = text[:min(len(text), messageGameMax)]
			}
			if !slices.Equal(got, want.Sent) {
				t.Errorf("the player receives\n got  %q\n want %q", got, want.Sent)
			}

			var logged []string
			for _, r := range log.records {
				if r["msg"] != "script execute error" {
					continue
				}
				logged = append(logged, "script error: "+r["err"].(error).Error(), "file: "+r["file"].(string), "")
				logged = append(logged, r["backtrace"].([]string)...)
			}
			console := want.Console
			if len(console) > 0 { // "printError Player script error - username:..."
				console = console[1:]
			}
			if !slices.Equal(logged, console) {
				t.Errorf("the log\n got  %q\n want %q", logged, console)
			}
		})
	}
	if ran != 36 {
		t.Errorf("%d cases, want 36", ran)
	}
}
