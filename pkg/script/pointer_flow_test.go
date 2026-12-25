package script

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// Does goscape's run-time pointer guard (DEVIATION SYNC289-D5) ever refuse a
// script the reference compiler accepted? This file answers it for a whole
// script pack by abstract interpretation of the BYTECODE with two rule sets
// side by side:
//
//   - the COMPILER's (runescript 0.9.8 PointerChecker): a trigger starts with
//     the pointers of its trigger type; a command needs its `require`, then
//     loses its `corrupt` and gains its `set` — a `conditional` set only on
//     the true edge of the test for `true` that follows it;
//     a pop of a protected varp / varbit needs p_active_player; a varn needs
//     active_npc; a gosub or jump is the callee's own flow (the compiler
//     summarises it — required before set, set on every return, corrupted on
//     some return — which is the same thing seen from the caller).
//     testdata/ts274_command_pointers.json is ScriptOpcodePointers.ts, dumped
//     by RUNNING it under node at the pin; testdata/ts274_trigger_pointers.json
//     is ServerTriggerType's `pointers`, read out of the pinned compiler
//     bundle (node_modules/@lostcityrs/runescript/dist/runescript.js).
//   - GOSCAPE's run-time state: what the require* helpers accept. The entity
//     pointers start as the engine binds them for the trigger, gain the same
//     `set`s (held against the handlers, call by call, by
//     vecCheckCompilerPointers in the reference-vector replays), and are
//     never taken away — a `corrupt` clears nothing at run time. Protected
//     access is two things at run time. The protected BIT follows the
//     reference: gone after every run by a player or an npc
//     (ScriptState.ReleaseProtected), back on a player-side resume, not on a
//     resume by the world queue or an npc — it is what Engine-TS itself
//     tests (protected varps and invs, the p_finduid short cut), and it is
//     NOT what this walk models. The guard reads the bit or
//     PtrGuardProtected, the record of a grant that nothing clears: that is
//     the fact modelled here, and it is a superset of the compiler's
//     p_active_player. modelNpcTail models the guard as it was before the
//     record existed — the bit alone, lost for good when an NPC's script
//     suspended — to show what that cost.
//
// A finding is an instruction where the compiler's requirement holds on every
// path and goscape's bits could be short on some path.

type ptrFacts uint32

var ptrFactNames = []string{
	"active_player", "active_player2", "p_active_player", "p_active_player2",
	"active_npc", "active_npc2", "active_loc", "active_loc2", "active_obj", "active_obj2",
	"find_player", "find_npc", "find_loc", "find_obj", "find_db",
	"last_com", "last_int", "last_item", "last_slot", "last_targetslot", "last_useitem", "last_useslot",
}

// ptrRuntimeFacts are the facts goscape has a run-time bit for.
const ptrRuntimeFacts ptrFacts = 1<<10 - 1 | 1<<14 // the ten entity pointers and find_db

func ptrFact(name string) ptrFacts {
	i := slices.Index(ptrFactNames, name)
	if i < 0 {
		panic("unknown pointer " + name)
	}
	return 1 << i
}

func ptrFactSet(names []string) ptrFacts {
	var f ptrFacts
	for _, n := range names {
		f |= ptrFact(n)
	}
	return f
}

func (f ptrFacts) String() string {
	var out []string
	for i, n := range ptrFactNames {
		if f&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return strings.Join(out, ",")
}

// ptrCommand is one row of the compiler's table, for one spelling of the
// command (bare, or with the leading dot).
type ptrCommand struct {
	require, set, corrupt ptrFacts
	conditional           bool
}

type ptrTables struct {
	// commands[op][0] is the bare command, [1] the dot command (nil when
	// the table has no *2 entry: the compiler then knows no dot command).
	commands map[Opcode][2]*ptrCommand
	triggers map[string]ptrFacts
}

func loadPtrTables(t testing.TB) *ptrTables {
	t.Helper()
	var cmds map[string]struct {
		Op          int      `json:"op"`
		Require     []string `json:"require"`
		Require2    []string `json:"require2"`
		Set         []string `json:"set"`
		Set2        []string `json:"set2"`
		Corrupt     []string `json:"corrupt"`
		Corrupt2    []string `json:"corrupt2"`
		Conditional bool     `json:"conditional"`
	}
	readJSON(t, "testdata/ts274_command_pointers.json", &cmds)
	var trigs map[string]struct {
		Pointers []string `json:"pointers"`
	}
	readJSON(t, "testdata/ts274_trigger_pointers.json", &trigs)
	tb := &ptrTables{commands: map[Opcode][2]*ptrCommand{}, triggers: map[string]ptrFacts{}}
	for _, c := range cmds {
		if c.Require == nil && c.Set == nil && c.Corrupt == nil {
			continue // LoadSpecialSymbols: no pointer information at all
		}
		row := [2]*ptrCommand{{ptrFactSet(c.Require), ptrFactSet(c.Set), ptrFactSet(c.Corrupt), c.Conditional}}
		if len(c.Require2)+len(c.Set2)+len(c.Corrupt2) > 0 {
			row[1] = &ptrCommand{ptrFactSet(c.Require2), ptrFactSet(c.Set2), ptrFactSet(c.Corrupt2), c.Conditional}
		}
		tb.commands[Opcode(c.Op)] = row
	}
	for name, tr := range trigs {
		tb.triggers[name] = ptrFactSet(tr.Pointers)
	}
	return tb
}

func readJSON(t testing.TB, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// ptrState is the pair the walk carries: what the compiler knows to be set
// on every path here, and what goscape is sure to have set on every path.
type ptrState struct{ s, g ptrFacts }

func (a ptrState) meet(b ptrState) ptrState { return ptrState{a.s & b.s, a.g & b.g} }

const ptrTop = ptrFacts(1<<32 - 1)

type ptrFinding struct {
	script string
	pc     int
	op     Opcode
	short  ptrFacts
	root   string
}

type ptrWalker struct {
	tb       *ptrTables
	scripts  func(id uint32) *ScriptFile
	protVarp func(id int) bool // is the varp protected
	varbit   func(id int) int  // base varp of a varbit, -1 if unknown
	// modelNpcTail: an NPC-run script loses its protected bits at every
	// suspension, as goscape's bookkeeping did before PtrGuardProtected.
	modelNpcTail bool

	npcRun   bool
	root     string
	memo     map[ptrMemoKey]*ptrMemo
	findings map[string]ptrFinding
	// what the walk could not follow or did not expect
	dynamic   map[string]int // GOSUB / JUMP with a target taken from the stack
	rejected  map[string]int // the compiler's own requirement fails: the model is not the compiler
	instances int
}

type ptrMemoKey struct {
	id     uint32
	in     ptrState
	npcRun bool
}

type ptrMemo struct {
	out     ptrState // meet over the script's returns
	returns bool
	busy    bool
}

func (w *ptrWalker) command(op Opcode, operand int32) *ptrCommand {
	row, ok := w.tb.commands[op]
	if !ok {
		return nil
	}
	if operand == 1 && row[1] != nil {
		return row[1]
	}
	return row[0]
}

// suspends lists the commands after which the script may have been suspended
// and resumed by somebody else.
var ptrSuspends = map[Opcode]bool{
	OpPDelay: true, OpPArriveDelay: true, OpPPauseButton: true, OpPCountDialog: true,
	OpWorldDelay: true, OpNpcDelay: true, OpNpcArriveDelay: true,
}

// walk runs script f from state in and returns the meet of the states at its
// returns (returns == false: no path returns).
func (w *ptrWalker) walk(f *ScriptFile, id uint32, in ptrState, report bool) (ptrState, bool) {
	key := ptrMemoKey{id, in, w.npcRun}
	m := w.memo[key]
	if m != nil && (m.busy || !report) {
		return m.out, m.returns // recursion: the optimistic answer so far
	}
	if m == nil {
		m = &ptrMemo{out: ptrState{ptrTop, ptrTop}}
		w.memo[key] = m
	}
	m.busy = true
	defer func() { m.busy = false }()

	n := len(f.Opcodes)
	states := make([]ptrState, n)
	seen := make([]bool, n)
	var work []int
	push := func(pc int, st ptrState) {
		if pc < 0 || pc >= n {
			return
		}
		if !seen[pc] {
			seen[pc], states[pc] = true, st
			work = append(work, pc)
			return
		}
		if nst := states[pc].meet(st); nst != states[pc] {
			states[pc] = nst
			work = append(work, pc)
		}
	}
	out, returns := ptrState{ptrTop, ptrTop}, false
	ret := func(st ptrState) { out, returns = out.meet(st), true }

	// step applies instruction pc to st and hands the successors to next.
	step := func(pc int, st ptrState, next func(pc int, st ptrState), final bool) {
		op, operand := f.Opcodes[pc], f.IntOperands[pc]
		need := func(req ptrFacts) {
			if !final {
				return
			}
			if st.s&req != req {
				w.rejected[fmt.Sprintf("%s pc %d %s lacks %s", f.Name, pc, op, req&^st.s)]++
				return
			}
			if short := req & ptrRuntimeFacts &^ st.g; short != 0 {
				k := fmt.Sprintf("%s pc %d %s", f.Name, pc, op)
				if _, dup := w.findings[k]; !dup {
					w.findings[k] = ptrFinding{f.Name, pc, op, short, w.root}
				}
			}
		}
		switch op {
		case OpReturn:
			ret(st)
			return
		case OpBranch:
			next(pc+1+int(operand), st)
			return
		case OpBranchNot, OpBranchEquals, OpBranchLessThan, OpBranchGreaterThan, OpBranchLessThanOrEquals, OpBranchGreaterThanOrEquals:
			taken := st
			// GraphGenerator.checkConditional: `command; push 1; branch_equals`
			// sets the command's pointers on the taken edge, and
			// checkInvertedConditional: `command; push 0; branch_equals` on
			// the edge not taken. The compiler decides that before it
			// optimises (runescript 0.9.8), which turns many of them into a
			// branch_not to the other side.
			if (op == OpBranchEquals || op == OpBranchNot) && pc >= 2 && f.Opcodes[pc-1] == OpPushConstantInt {
				c, answer := w.command(f.Opcodes[pc-2], f.IntOperands[pc-2]), f.IntOperands[pc-1]
				if c != nil && c.conditional && (answer == 0 || answer == 1) {
					edge := &st
					if (answer == 1) == (op == OpBranchEquals) {
						edge = &taken
					}
					edge.s |= c.set
					edge.g |= c.set & ptrRuntimeFacts
				}
			}
			next(pc+1+int(operand), taken)
			next(pc+1, st)
			return
		case OpSwitch:
			if int(operand) >= 0 && int(operand) < len(f.SwitchTables) {
				for _, off := range f.SwitchTables[operand] {
					next(pc+1+int(off), st)
				}
			}
			next(pc+1, st)
			return
		case OpGosub, OpJump, OpGosubWithParams, OpJumpWithParams:
			target := uint32(operand)
			if op == OpGosub || op == OpJump {
				// `gosub(proc)` / `jump(label)`: the target is popped. It is
				// known when the instruction before pushed a constant.
				if pc == 0 || f.Opcodes[pc-1] != OpPushConstantInt {
					w.dynamic[fmt.Sprintf("%s pc %d %s", f.Name, pc, op)]++
					if op == OpGosub {
						next(pc+1, st)
					}
					return
				}
				target = uint32(f.IntOperands[pc-1])
			}
			callee := w.scripts(target)
			if callee == nil {
				return
			}
			cst, creturns := w.walk(callee, target, st, final)
			if !creturns {
				return
			}
			if op == OpJumpWithParams || op == OpJump {
				ret(cst) // the label's return is this script's return
				return
			}
			next(pc+1, cst)
			return
		case OpPushVarp, OpPopVarp, OpPushVarbit, OpPopVarbit:
			second := operand>>16&1 == 1
			varp := int(operand & 0xffff)
			if op == OpPushVarbit || op == OpPopVarbit {
				varp = w.varbit(varp)
			}
			req := ptrFact("active_player")
			if second {
				req = ptrFact("active_player2")
			}
			need(req)
			// The protected write is tested by TS itself at run time
			// (CoreOps.ts POP_VARP / POP_VARBIT), against its own pointer;
			// it is the compiler's requirement only.
			if (op == OpPopVarp || op == OpPopVarbit) && varp >= 0 && w.protVarp(varp) && final {
				p := ptrFact("p_active_player")
				if second {
					p = ptrFact("p_active_player2")
				}
				if st.s&p == 0 {
					w.rejected[fmt.Sprintf("%s pc %d %s lacks %s", f.Name, pc, op, p)]++
				}
			}
		case OpPushVarn, OpPopVarn:
			req := ptrFact("active_npc")
			if operand>>16&1 == 1 {
				req = ptrFact("active_npc2")
			}
			need(req)
		default:
			if c := w.command(op, operand); c != nil {
				need(c.require)
				st.s &^= c.corrupt
				if !c.conditional {
					st.s |= c.set
					st.g |= c.set & ptrRuntimeFacts
				}
			}
			if w.modelNpcTail && w.npcRun && ptrSuspends[op] {
				st.g &^= ptrFact("p_active_player") | ptrFact("p_active_player2")
			}
		}
		next(pc+1, st)
	}

	push(0, in)
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		step(pc, states[pc], push, false)
	}
	m.out, m.returns = out, returns
	if report {
		w.instances++
		for pc := range n {
			if seen[pc] {
				step(pc, states[pc], func(int, ptrState) {}, true)
			}
		}
	}
	return out, returns
}

// triggerOf splits "[trigger,subject]".
func triggerOf(name string) (trigger, subject string) {
	name = strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
	trigger, subject, _ = strings.Cut(name, ",")
	return trigger, subject
}

var ptrButtonTriggers = map[string]bool{
	"if_button": true, "inv_button1": true, "inv_button2": true, "inv_button3": true,
	"inv_button4": true, "inv_button5": true, "inv_buttond": true,
}

// run walks every script a trigger starts (procs and labels are walked from
// their callers) and returns the findings, sorted.
func (w *ptrWalker) run(all []*ScriptFile, ids map[*ScriptFile]uint32, overlay func(iface string) bool) (findings []ptrFinding, loose []string) {
	w.memo = map[ptrMemoKey]*ptrMemo{}
	w.findings = map[string]ptrFinding{}
	w.dynamic = map[string]int{}
	w.rejected = map[string]int{}
	for _, f := range all {
		trigger, subject := triggerOf(f.Name)
		if trigger == "proc" || trigger == "label" {
			continue
		}
		start, ok := w.tb.triggers[trigger]
		if !ok {
			loose = append(loose, "unknown trigger: "+f.Name)
			continue
		}
		if ptrButtonTriggers[trigger] {
			// ServerPointerChecker.setsPointerTrigger: a button's script
			// holds protected access unless its interface is an overlay —
			// the engine's `root.overlay == false`. The compiler decides by
			// the subject's interface; a subject that names none is granted
			// it whatever the button's interface turns out to be.
			iface, _, specific := strings.Cut(subject, ":")
			if !specific {
				loose = append(loose, "button script without an interface subject: "+f.Name)
			}
			if !overlay(iface) {
				start |= ptrFact("p_active_player")
			}
		}
		w.npcRun = strings.HasPrefix(trigger, "ai_")
		w.root = f.Name
		// Two passes: the first settles recursion, the second reports.
		in := ptrState{start, start & ptrRuntimeFacts}
		w.walk(f, ids[f], in, false)
		w.walk(f, ids[f], in, true)
	}
	for _, f := range w.findings {
		findings = append(findings, f)
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].script != findings[j].script {
			return findings[i].script < findings[j].script
		}
		return findings[i].pc < findings[j].pc
	})
	return findings, loose
}

// TestPointerFlow_SyntheticScripts runs the walker on small hand-assembled
// scripts: the cases the analysis exists for.
func TestPointerFlow_SyntheticScripts(t *testing.T) {
	tb := loadPtrTables(t)
	type ins struct {
		op      Opcode
		operand int32
	}
	build := func(name string, code ...ins) *ScriptFile {
		f := &ScriptFile{Name: name}
		for _, c := range code {
			f.Opcodes = append(f.Opcodes, c.op)
			f.IntOperands = append(f.IntOperands, c.operand)
		}
		return f
	}
	// if (p_finduid(uid) = true) { p_delay(1); p_telejump(c); }
	guarded := []ins{
		{OpPushConstantInt, 0}, {OpPFindUID, 0}, {OpPushConstantInt, 1}, {OpBranchEquals, 1}, {OpReturn, 0},
		{OpPushConstantInt, 1}, {OpPDelay, 0}, {OpPushConstantInt, 0}, {OpPTeleJump, 0}, {OpReturn, 0},
	}
	cases := []struct {
		name     string
		scripts  []*ScriptFile
		tail     bool
		findings []string
		rejected int
	}{
		{name: "a player's trigger keeps protected access across p_delay",
			scripts: []*ScriptFile{build("[opnpc1,x]", ins{OpPushConstantInt, 1}, ins{OpPDelay, 0}, ins{OpPushConstantInt, 0}, ins{OpPTeleJump, 0}, ins{OpReturn, 0})}},
		{name: "an npc's trigger has no protected access: the compiler refuses p_telejump",
			scripts:  []*ScriptFile{build("[ai_queue1,x]", ins{OpPushConstantInt, 0}, ins{OpPTeleJump, 0}, ins{OpReturn, 0})},
			rejected: 1},
		{name: "an npc's trigger, p_finduid, p_delay, p_telejump: accepted, and granted",
			scripts: []*ScriptFile{build("[ai_queue1,x]", guarded...)}},
		{name: "the same turned round by the optimiser",
			scripts: []*ScriptFile{build("[ai_queue1,x]",
				ins{OpPushConstantInt, 0}, ins{OpPFindUID, 0}, ins{OpPushConstantInt, 1}, ins{OpBranchNot, 2},
				ins{OpPushConstantInt, 0}, ins{OpPTeleJump, 0}, ins{OpReturn, 0})}},
		{name: "and on its other side the compiler refuses p_telejump",
			scripts: []*ScriptFile{build("[ai_queue1,x]",
				ins{OpPushConstantInt, 0}, ins{OpPFindUID, 0}, ins{OpPushConstantInt, 0}, ins{OpBranchNot, 2},
				ins{OpPushConstantInt, 0}, ins{OpPTeleJump, 0}, ins{OpReturn, 0})},
			rejected: 1},
		{name: "the same with the NPC tail clearing the protected bit at the suspension",
			scripts: []*ScriptFile{build("[ai_queue1,x]", guarded...)}, tail: true,
			findings: []string{"[ai_queue1,x] pc 8 P_TELEJUMP p_active_player"}},
		{name: "world_delay corrupts nothing for the compiler",
			scripts: []*ScriptFile{build("[ai_queue1,x]",
				ins{OpPushConstantInt, 0}, ins{OpPFindUID, 0}, ins{OpPushConstantInt, 1}, ins{OpBranchEquals, 1}, ins{OpReturn, 0},
				ins{OpPushConstantInt, 1}, ins{OpWorldDelay, 0}, ins{OpPushConstantInt, 0}, ins{OpPTeleJump, 0}, ins{OpReturn, 0})},
			tail: true, findings: []string{"[ai_queue1,x] pc 8 P_TELEJUMP p_active_player"}},
		{name: "npc_delay corrupts protected access: the compiler refuses what follows",
			scripts:  []*ScriptFile{build("[opnpc1,x]", ins{OpPushConstantInt, 1}, ins{OpNpcDelay, 0}, ins{OpPushConstantInt, 0}, ins{OpPTeleJump, 0}, ins{OpReturn, 0})},
			rejected: 1},
		{name: "a proc's set reaches its caller",
			scripts: []*ScriptFile{
				build("[debugproc,x]", ins{OpGosubWithParams, 1}, ins{OpPushConstantInt, 0}, ins{OpNpcSay, 0}, ins{OpReturn, 0}),
				build("[proc,add]", ins{OpPushConstantInt, 0}, ins{OpNpcAdd, 0}, ins{OpReturn, 0}),
			}},
		{name: "a set on one branch only is not a set",
			scripts: []*ScriptFile{build("[debugproc,x]",
				ins{OpPushConstantInt, 0}, ins{OpPushConstantInt, 1}, ins{OpBranchEquals, 2},
				ins{OpPushConstantInt, 0}, ins{OpNpcAdd, 0},
				ins{OpPushConstantInt, 0}, ins{OpNpcSay, 0}, ins{OpReturn, 0})},
			rejected: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ids := map[*ScriptFile]uint32{}
			for i, f := range tc.scripts {
				ids[f] = uint32(i)
			}
			w := &ptrWalker{tb: tb, modelNpcTail: tc.tail,
				scripts:  func(id uint32) *ScriptFile { return tc.scripts[id] },
				protVarp: func(int) bool { return false }, varbit: func(int) int { return -1 }}
			findings, _ := w.run(tc.scripts, ids, func(string) bool { return false })
			var got []string
			for _, f := range findings {
				got = append(got, fmt.Sprintf("%s pc %d %s %s", f.script, f.pc, f.op, f.short))
			}
			if !slices.Equal(got, tc.findings) {
				t.Errorf("findings = %q, want %q", got, tc.findings)
			}
			if len(w.rejected) != tc.rejected {
				t.Errorf("instructions the compiler would refuse = %v, want %d", w.rejected, tc.rejected)
			}
		})
	}
}

// TestPointerFlow_ReferenceContent walks every script of the reference pack.
// No instruction the compiler accepted may find goscape's bits short.
func TestPointerFlow_ReferenceContent(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF274_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF274_DIR not set")
	}
	pack := filepath.Join(ref, "data", "pack")
	p := NewProvider()
	if _, err := p.Load(filepath.Join(pack, "server")); err != nil {
		t.Fatal(err)
	}
	varps, err := objtype.LoadVarpTypes(pack)
	if err != nil {
		t.Fatal(err)
	}
	varbits, err := objtype.LoadVarBitTypes(pack)
	if err != nil {
		t.Fatal(err)
	}
	comps, err := objtype.LoadComponentTypes(pack)
	if err != nil {
		t.Fatal(err)
	}
	overlays := map[string]bool{}
	for _, c := range comps.Configs {
		if c != nil && c.Overlay {
			overlays[c.ComName] = true
		}
	}
	var all []*ScriptFile
	ids := map[*ScriptFile]uint32{}
	for id, f := range p.scripts {
		if f != nil {
			all = append(all, f)
			ids[f] = uint32(id)
		}
	}
	for _, tail := range []bool{false, true} {
		w := &ptrWalker{tb: loadPtrTables(t), modelNpcTail: tail,
			scripts: p.GetByID,
			protVarp: func(id int) bool {
				return id < len(varps.Configs) && varps.Configs[id] != nil && varps.Configs[id].Protect
			},
			varbit: func(id int) int {
				if id < len(varbits.Configs) && varbits.Configs[id] != nil {
					return varbits.Configs[id].Basevar
				}
				return -1
			}}
		findings, loose := w.run(all, ids, func(iface string) bool { return overlays[iface] })
		t.Logf("NPC tail modelled: %v — %d scripts, %d (script, entry state) pairs walked, %d findings, %d dynamic calls, %d instructions the model's compiler would refuse, %d notes",
			tail, len(all), w.instances, len(findings), len(w.dynamic), len(w.rejected), len(loose))
		for _, f := range findings {
			t.Logf("  short of %s: %s pc %d %s (reached from %s)", f.short, f.script, f.pc, f.op, f.root)
		}
		for _, n := range loose {
			t.Logf("  note: %s", n)
		}
		for _, k := range slices.Sorted(mapKeys(w.rejected)) {
			t.Logf("  model refuses: %s", k)
		}
		// A gosub or jump whose target is not a constant (a proc or label
		// handed over as an argument) is not followed: 34 of them at this pin.
		if !tail && len(findings) != 0 {
			t.Errorf("%d instructions the compiler accepted can be refused by the run-time guard", len(findings))
		}
		// What the guard cost while an NPC's script lost its protected bit at
		// a suspension for good: the instructions after a p_delay or a
		// dialogue in the scripts of the witch, Gujuo, the fight arena, ...
		if tail && len(findings) != 55 {
			t.Errorf("with the old bookkeeping modelled: %d findings, want the 55 of the pinned content", len(findings))
		}
		if len(w.rejected) != 0 {
			t.Errorf("the model refuses %d instructions the reference compiler accepted: it is not the compiler's rule set", len(w.rejected))
		}
	}
}

func mapKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// TestScriptOpcodePointers_MatchReferenceDump holds goscape's own copy of the
// table (opcode_pointers.go, which the compiler reads) against the dump of
// ScriptOpcodePointers.ts made by RUNNING it at the pin.
func TestScriptOpcodePointers_MatchReferenceDump(t *testing.T) {
	var ref map[string]struct {
		Op          int      `json:"op"`
		Require     []string `json:"require"`
		Require2    []string `json:"require2"`
		Set         []string `json:"set"`
		Set2        []string `json:"set2"`
		Corrupt     []string `json:"corrupt"`
		Corrupt2    []string `json:"corrupt2"`
		Conditional bool     `json:"conditional"`
	}
	readJSON(t, "testdata/ts274_command_pointers.json", &ref)
	seen := 0
	for name, r := range ref {
		got, ok := ScriptOpcodePointers[Opcode(r.Op)]
		want := Pointers{Require: r.Require, Require2: r.Require2, Set: r.Set, Set2: r.Set2, Corrupt: r.Corrupt, Corrupt2: r.Corrupt2, Conditional: r.Conditional}
		if !ok {
			if r.Require != nil || r.Set != nil || r.Corrupt != nil {
				t.Errorf("%s (%d): in the reference table, not in ScriptOpcodePointers", name, r.Op)
			}
			continue
		}
		seen++
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s (%d): %+v, reference %+v", name, r.Op, got, want)
		}
	}
	if seen != len(ScriptOpcodePointers) {
		t.Errorf("ScriptOpcodePointers has %d entries, %d of them in the reference table", len(ScriptOpcodePointers), seen)
	}
}
