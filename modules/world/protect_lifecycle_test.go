package world

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// TestProtectedAccess_ReferenceLifeCycle replays testdata/ts245_protect.txt:
// small scripts RUN on the reference's own Player, Npc, World and command
// handlers (Engine-TS 3c16994c, tools/serverdiff/ts/lift/protect.ts), each
// with the state it left after its first run and after its resume — the
// execution, the two protected pointers, player.protect of both players, the
// probe varps, and the first message the script's player was told (a script
// error's first line, word for word).
// goscape must leave the same.
//
// What the table says of the reference:
//   - the protected pointers are removed after EVERY run by a player or an
//     npc; a suspended script holds none while it waits;
//   - a resume by the player (p_delay over, a dialogue answered) grants the
//     PRIMARY one again, whoever started the script and whether or not it was
//     protected before; the secondary one is gone;
//   - a resume by the world queue (world_delay) or by the npc (npc_delay)
//     grants nothing: a protected varp or inv write then aborts the script
//     ("pop_varp %mcannon requires protected access", "inv_clear $inv
//     requires protected access: worn"), and p_finduid of the script's own
//     player is an ordinary p_finduid — it fails while that player cannot be
//     accessed;
//   - a protected COMMAND tests the same pointer at this pin
//     (checkedHandler) and aborts where a protected varp does:
//     "p_stopaction Required pointer: ProtectedActivePlayer, current:
//     ActivePlayer, ActiveNpc";
//   - player.protect of a player a script is suspended on is the run's
//     protect argument: false after an unprotected run that took the player
//     with p_finduid;
//   - a script error is told to the player the script was STARTED for, and
//     to nobody when an npc started it — whoever resumed it.
func TestProtectedAccess_ReferenceLifeCycle(t *testing.T) {
	data, err := os.ReadFile("testdata/ts245_protect.txt")
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		f := strings.Split(line, " | ")
		if len(f) != 6 {
			t.Fatalf("bad line %q", line)
		}
		cases++
		label, who, block, code, wantFirst, wantSecond := f[0], f[1], f[2], f[3], f[4], f[5]
		t.Run(label, func(t *testing.T) {
			fx := newProtectFixture(t)
			sf := fx.assemble(t, code)
			var state *script.ScriptState
			if who == "npc" {
				state = fx.s.buildNpcScriptState(sf, fx.npc, fx.p, script.TriggerAiOpPlayer1, nil, nil)
				fx.s.resumeOrFinishNpc(state, fx.npc)
			} else {
				protect := who == "protected"
				state = fx.s.buildPlayerScriptState(sf, fx.p, fx.npc, script.TriggerOpNpc1, protect, nil, nil)
				fx.s.resumeOrFinish(state, fx.p, protect)
			}
			if got := fx.observe(state); got != protectComparable(wantFirst) {
				t.Errorf("after the first run:\n  got  %s\n  want %s", got, protectComparable(wantFirst))
			}
			if wantSecond == "-" {
				if state.Execution != script.Finished && state.Execution != script.Aborted {
					t.Errorf("the script is %v; the reference's ended in its first run", state.Execution)
				}
				return
			}
			switch block {
			case "P":
				fx.p.modalState = modalStateMain
			case "Q":
				fx.q.modalState = modalStateMain
			}
			fx.resume(state)
			if got := fx.observe(state); got != protectComparable(wantSecond) {
				t.Errorf("after the resume:\n  got  %s\n  want %s", got, protectComparable(wantSecond))
			}
		})
	}
	if cases != 39 {
		t.Errorf("%d cases, want 39", cases)
	}
}

// protectComparable is the reference's state line as it is: the first
// message the player was told — `told "<first message>"` — included, since a
// script error's text is the reference's.
func protectComparable(state string) string { return state }

type protectFixture struct {
	s          *Server
	p, q       *Player
	npc        *Npc
	pOut, qOut *bytes.Buffer
}

const (
	protectFreeVarp = 0
	protectProtVarp = 1
	protectInv      = 0
)

func newProtectFixture(t *testing.T) *protectFixture {
	t.Helper()
	s := newTestServer(t)
	s.worldVars = worldVarsView{s: s}
	s.configsView = serverConfigsView{s: s}
	s.currentTick = 100
	s.varpTypes = &objtype.VarpTypeConfigs{
		Configs: []*objtype.VarPlayerType{
			{ID: protectFreeVarp, DebugName: "free", Protect: false},
			{ID: protectProtVarp, DebugName: "mcannon", Protect: true}, // the reference's protected probe varp, named in its error
		},
		ConfigNames: map[string]int{"free": protectFreeVarp, "mcannon": protectProtVarp},
	}
	s.invTypes = &objtype.InvTypeConfigs{
		Configs:     []*objtype.InvType{{ID: protectInv, DebugName: "worn", Protect: true, Size: 4}},
		ConfigNames: map[string]int{"worn": protectInv},
	}
	fx := &protectFixture{s: s}
	mk := func(slot int) (*Player, *bytes.Buffer) {
		p, _ := newTestPlayer(t)
		p.client.server = s
		p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
		out := &bytes.Buffer{}
		p.client.bufw = bufio.NewWriterSize(out, 1<<16)
		p.username37 = uint64(slot)
		p.pid = slot
		p.uid = composeUID(p.username37, slot)
		p.varps = make([]int32, 2)
		s.players.set(slot, p)
		return p, out
	}
	fx.p, fx.pOut = mk(1)
	fx.q, fx.qOut = mk(2)
	typ := &objtype.NpcType{ID: 0, DebugName: "test_npc", Size: 1}
	fx.npc = NewNpc(1, 0, 3094, 3107, 0, typ)
	fx.npc.nid = 1
	fx.npc.server = s
	s.npcs[1] = fx.npc
	return fx
}

// assemble builds the script of a testdata line: "OP operand; OP; ...".
func (fx *protectFixture) assemble(t *testing.T, code string) *script.ScriptFile {
	t.Helper()
	sym := map[string]int{
		"PROT": protectProtVarp, "FREE": protectFreeVarp, "INV": protectInv,
		"PROT2": protectProtVarp + 1<<16, "UIDP": fx.p.uid, "UIDQ": fx.q.uid,
	}
	sf := &script.ScriptFile{Name: "[proc,lift]", SourceFile: "lift/protect.rs2", FileName: "protect.rs2", PCs: []uint32{0}, Lines: []uint32{1}}
	for _, ins := range strings.Split(code, "; ") {
		name, operand, _ := strings.Cut(ins, " ")
		op, ok := script.ScriptOpcodeMap[name]
		if !ok {
			t.Fatalf("no opcode %q", name)
		}
		v := 0
		if operand != "" {
			var known bool
			if v, known = sym[operand]; !known {
				n, err := strconv.Atoi(operand)
				if err != nil {
					t.Fatalf("operand %q", operand)
				}
				v = n
			}
		}
		sf.Opcodes = append(sf.Opcodes, op)
		sf.IntOperands = append(sf.IntOperands, int32(v))
		sf.StringOperands = append(sf.StringOperands, "")
	}
	return sf
}

// resume brings a suspended script back the way the engine does: the world
// queue, the npc's turn, or the tick of the player it is parked on.
func (fx *protectFixture) resume(state *script.ScriptState) {
	_ = fx.p.client.flushWrite()
	fx.pOut.Reset()
	switch state.Execution {
	case script.WorldSuspended:
		for range 3 {
			if state.Execution != script.WorldSuspended {
				break
			}
			fx.s.processWorldQueue()
		}
	case script.NpcSuspended:
		fx.npc.delayed = false
		if fx.npc.activeScript == state {
			state.Execution = script.Running
			fx.s.resumeOrFinishNpc(state, fx.npc)
		}
	default:
		holder := fx.q
		if fx.p.activeScript == state {
			holder = fx.p
		}
		holder.delayed = false
		fx.s.resumePlayerScript(holder)
	}
}

func (fx *protectFixture) observe(state *script.ScriptState) string {
	exec := map[script.Execution]string{
		script.Aborted: "ABORTED", script.Running: "RUNNING", script.Finished: "FINISHED", script.Suspended: "SUSPENDED",
		script.PauseButton: "PAUSEBUTTON", script.CountDialog: "COUNTDIALOG", script.NpcSuspended: "NPC_SUSPENDED", script.WorldSuspended: "WORLD_SUSPENDED",
	}[state.Execution]
	flag := func(on bool, c string) string {
		if on {
			return c
		}
		return "-"
	}
	_ = fx.p.client.flushWrite()
	// the first game message the player was sent: a script error's first
	// line (no font is loaded here, so it is not wrapped), newline-terminated
	told := ""
	if out := fx.pOut.Bytes(); bytes.Contains(out, []byte("script error")) {
		told = string(out[bytes.Index(out, []byte("script error")):])
		told, _, _ = strings.Cut(told, "\n")
	}
	return fmt.Sprintf("%s ptr %s%s protect %s%s varp %d/%d %d/%d told %q", exec,
		flag(state.Pointers&script.PtrProtectedActivePlayer != 0, "P"), flag(state.Pointers&script.PtrProtectedActivePlayer2 != 0, "Q"),
		flag(fx.p.protect, "P"), flag(fx.q.protect, "Q"),
		fx.p.varps[protectProtVarp], fx.p.varps[protectFreeVarp], fx.q.varps[protectProtVarp], fx.q.varps[protectFreeVarp], told)
}
