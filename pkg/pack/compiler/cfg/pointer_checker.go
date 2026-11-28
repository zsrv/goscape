// pkg/pack/compiler/cfg/pointer_checker.go
package cfg

import (
	"slices"

	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/pointer"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// PointerChecker is the PointerChecker of the runescript 0.9.4 this pin
// bundles (PointerChecker.ts at RuneScriptTS 497c0a3), method for method and
// in its order of evaluation. One instance per codegen run.
//
// The order matters. What a script requires, sets and corrupts is worked out
// the first time something asks (GetPointers) and kept. While a script is
// being worked out it counts, to anything that asks, as requiring, setting
// and corrupting nothing — and what is worked out for another script in
// that state is kept too. Among scripts that call each other the kept
// answers therefore depend on which node of which script was looked at
// first, and so do the diagnostics. The later compilers analyse each script
// once into per-pointer node lists (RuneScriptTS 8341c5c), which asks in
// another order; goscape was a port of that and gave other diagnostics for
// such scripts (RUN: accepted a source 0.9.4 rejects with "Attempt to access
// corrupted pointer").
//
// It has neither of two later additions: the checking of label references
// passed as arguments (RuneScriptTS 50c9bb1), and the server checker's rule
// that an if_button / inv_button script has p_active_player only when its
// interface is no overlay (fe0ae0a) — in 0.9.4 those triggers simply list
// p_active_player (trigger.ServerTriggerIfButton ...). The pinned content
// was written against 0.9.4 and does not compile with either.
//
// NAI-208-D-SYMBOL-NO-METHOD-CYCLE-AVOID: TS adds a
// ScriptSymbol.pointers(checker) method; goscape exposes the equivalent as
// PointerChecker.GetPointers(sym) to keep pkg/pack/compiler/symbol free of
// a symbol→cfg import cycle.
type PointerChecker struct {
	diagnostics     *diagnostics.Diagnostics
	scripts         []*codegen.RuneScript
	commandPointers map[string]*pointer.PointerHolder

	scriptsBySymbol map[symbol.Symbol]*codegen.RuneScript
	graphGenerator  *GraphGenerator

	scriptGraphs   map[symbol.Symbol][]*InstructionNode
	scriptPointers map[symbol.Symbol]*pointer.PointerHolder
	pendingScripts map[symbol.Symbol]struct{}
}

// NewPointerChecker constructs a PointerChecker. commandPointers may be
// nil/empty; trigger.Pointers may be nil (treated as no implicit set).
func NewPointerChecker(
	d *diagnostics.Diagnostics,
	scripts []*codegen.RuneScript,
	commandPointers map[string]*pointer.PointerHolder,
	features semantics.StrictFeatureLevel,
) *PointerChecker {
	if commandPointers == nil {
		commandPointers = map[string]*pointer.PointerHolder{}
	}
	scriptsBySymbol := make(map[symbol.Symbol]*codegen.RuneScript, len(scripts))
	for _, s := range scripts {
		// `new Map(scripts.map(s => [s.symbol, s]))`: the last of two
		// scripts with one symbol
		scriptsBySymbol[s.Symbol] = s
	}
	return &PointerChecker{
		diagnostics:     d,
		scripts:         scripts,
		commandPointers: commandPointers,
		scriptsBySymbol: scriptsBySymbol,
		graphGenerator:  NewGraphGenerator(commandPointers, features),
		scriptGraphs:    map[symbol.Symbol][]*InstructionNode{},
		scriptPointers:  map[symbol.Symbol]*pointer.PointerHolder{},
		pendingScripts:  map[symbol.Symbol]struct{}{},
	}
}

// GetGraph returns the cached CFG for script, building it on first call
// (PointerChecker.ts:40-47).
func (p *PointerChecker) GetGraph(script *codegen.RuneScript) []*InstructionNode {
	if cached, ok := p.scriptGraphs[script.Symbol]; ok {
		return cached
	}
	g := p.graphGenerator.Generate(script.Blocks)
	p.scriptGraphs[script.Symbol] = g
	return g
}

// GetPointers returns the PointerHolder for sym, calculating it on first
// call (PointerChecker.ts:49-56). What calculatePointers answers for a
// script that is being calculated — nothing — is kept as well, until the
// calculation it is part of ends and replaces it.
func (p *PointerChecker) GetPointers(sym symbol.Symbol) *pointer.PointerHolder {
	if cached, ok := p.scriptPointers[sym]; ok {
		return cached
	}
	h := p.calculatePointers(sym)
	p.scriptPointers[sym] = h
	return h
}

// Run validates every script's pointer flow (PointerChecker.ts:58-64).
func (p *PointerChecker) Run() {
	for _, s := range p.scripts {
		for _, pt := range pointer.All {
			p.validatePointer(s, pt)
		}
	}
}

// calculatePointers is PointerChecker.ts:66-90.
func (p *PointerChecker) calculatePointers(sym symbol.Symbol) *pointer.PointerHolder {
	if _, pending := p.pendingScripts[sym]; pending {
		return &pointer.PointerHolder{
			Required:  pointer.NewPointerSet(),
			Set:       pointer.NewPointerSet(),
			Corrupted: pointer.NewPointerSet(),
		}
	}
	script, ok := p.scriptsBySymbol[sym]
	if !ok {
		name := ""
		if sym != nil {
			name = sym.SymbolName()
		}
		panic("Unable to find script from symbol: " + name)
	}

	required := pointer.NewPointerSet()
	set := pointer.NewPointerSet()
	corrupted := pointer.NewPointerSet()

	p.pendingScripts[sym] = struct{}{}
	for _, pt := range pointer.All {
		if p.requiresPointerScript(script, pt) {
			required.Add(pt)
		}
		if p.setsPointerScript(script, pt) {
			set.Add(pt)
		}
		if p.corruptsPointerScript(script, pt) {
			corrupted.Add(pt)
		}
	}
	delete(p.pendingScripts, sym)

	return &pointer.PointerHolder{Required: required, Set: set, Corrupted: corrupted}
}

// filter is `graph.filter(pred)`: pred is asked of every node, in order.
func filter(graph []*InstructionNode, pred func(*InstructionNode) bool) []*InstructionNode {
	var out []*InstructionNode
	for _, n := range graph {
		if pred(n) {
			out = append(out, n)
		}
	}
	return out
}

// pointerArg is how a pointer's name comes out in a diagnostic. The
// reference hands the name to Diagnostic in an array (`[pointer
// .representation]` where the constructor takes `...messageArgs`), and
// util.format prints an array under %s as `[ 'name' ]`.
func pointerArg(pt *pointer.PointerType) string {
	return "[ '" + pt.Representation + "' ]"
}

// validatePointer verifies that pt is available everywhere it is required
// (PointerChecker.ts:98-168).
func (p *PointerChecker) validatePointer(script *codegen.RuneScript, pt *pointer.PointerType) {
	graph := p.GetGraph(script)
	required := filter(graph, func(n *InstructionNode) bool { return p.requiresPointerNode(n, pt) })
	set := filter(graph, func(n *InstructionNode) bool { return p.setsPointerNode(n, pt) })
	corrupted := filter(graph, func(n *InstructionNode) bool { return p.corruptsPointerNode(n, pt) })

	if !p.SetsPointerTrigger(script, pt) {
		// the trigger does not give pt: the start counts as corrupting it
		if len(graph) > 0 {
			corrupted = append(corrupted, graph[0])
		}
	}

	path := p.findEdgePath(
		required,
		func(n *InstructionNode) bool { return slices.Contains(corrupted, n) },
		func(n *InstructionNode) []*InstructionNode {
			return filter(n.Previous, func(prev *InstructionNode) bool { return !slices.Contains(set, prev) })
		},
	)
	if path == nil {
		return
	}

	errorNode := path[0]
	if errorNode.Instruction == nil {
		panic("Unknown instruction source.")
	}
	corruptedNode := path[len(path)-1]
	isCorrupted := corruptedNode != graph[0] && corruptedNode != errorNode

	msg := diagnostics.MessagePointerUninitialized
	if isCorrupted {
		msg = diagnostics.MessagePointerCorrupted
	}
	p.diagnostics.Report(diagnostics.NewDiagnostic(errorNode.Instruction.Source, diagnostics.DiagnosticError, msg, pointerArg(pt)))

	if isCorrupted {
		if corruptedNode.Instruction == nil {
			panic("Unknown instruction source.")
		}
		p.diagnostics.Report(diagnostics.NewDiagnostic(corruptedNode.Instruction.Source, diagnostics.DiagnosticHint,
			diagnostics.MessagePointerCorruptedLoc, pointerArg(pt)))
	}

	p.logProcRequirement(errorNode, pt, map[*InstructionNode]struct{}{})
}

// logProcRequirement walks the call graph downward from node, emitting a
// MessagePointerRequiredLoc HINT in each called script at the place that
// requires pt (PointerChecker.ts:140-168), its throws included: a called
// script that is not among the compiled ones, and one whose recorded
// requirement has no path to its start.
//
// The reference recurses with no guard. Where the place found in the called
// script is itself a call that leads back to a place already visited — two
// procs that call each other first thing and need the pointer after — it
// never ends, and the compile dies of "Maximum call stack size exceeded."
// (RUN). A place met a second time is that case: the walk is a function of
// the place alone.
func (p *PointerChecker) logProcRequirement(node *InstructionNode, pt *pointer.PointerType, seen map[*InstructionNode]struct{}) {
	inst := node.Instruction
	if inst == nil || (inst.Opcode != codegen.Gosub && inst.Opcode != codegen.Jump) {
		return
	}
	if _, again := seen[node]; again {
		panic("Maximum call stack size exceeded.")
	}
	seen[node] = struct{}{}

	sym, _ := inst.Operand.(symbol.Symbol)
	// `this.scripts.find(s => s.symbol === symbol)`: the first
	i := slices.IndexFunc(p.scripts, func(s *codegen.RuneScript) bool { return s.Symbol == sym })
	if i < 0 {
		panic("Unable to find script.")
	}
	calledScript := p.scripts[i]

	scriptPath := p.requiresPointerPathScript(calledScript, pt)
	if scriptPath == nil {
		panic("Unable to find requirement path?")
	}

	requiredNode := scriptPath[0]
	if requiredNode.Instruction == nil {
		panic("Invalid instruction/source.")
	}
	p.diagnostics.Report(diagnostics.NewDiagnostic(requiredNode.Instruction.Source, diagnostics.DiagnosticHint,
		diagnostics.MessagePointerRequiredLoc, pointerArg(pt)))
	p.logProcRequirement(requiredNode, pt, seen)
}

// SetsPointerTrigger reports whether the trigger of script implicitly sets
// pt: whether the trigger lists it (PointerChecker.ts:170-173).
func (p *PointerChecker) SetsPointerTrigger(script *codegen.RuneScript, pt *pointer.PointerType) bool {
	return script.Trigger.Pointers.Has(pt)
}

// requiresPointerScript is PointerChecker.ts:175-177.
func (p *PointerChecker) requiresPointerScript(script *codegen.RuneScript, pt *pointer.PointerType) bool {
	return p.requiresPointerPathScript(script, pt) != nil
}

// requiresPointerPathScript is PointerChecker.ts:179-188: a path from a node
// that requires pt back to the start that passes no node setting it.
func (p *PointerChecker) requiresPointerPathScript(script *codegen.RuneScript, pt *pointer.PointerType) []*InstructionNode {
	graph := p.GetGraph(script)
	usages := filter(graph, func(n *InstructionNode) bool { return p.requiresPointerNode(n, pt) })
	return p.findEdgePath(
		usages,
		func(n *InstructionNode) bool { return n == graph[0] },
		func(n *InstructionNode) []*InstructionNode {
			return filter(n.Previous, func(prev *InstructionNode) bool { return !p.setsPointerNode(prev, pt) })
		},
	)
}

// setsPointerScript is PointerChecker.ts:190-201: no return is reachable
// from the start, or from a node corrupting pt, without passing a node that
// sets it.
func (p *PointerChecker) setsPointerScript(script *codegen.RuneScript, pt *pointer.PointerType) bool {
	graph := p.GetGraph(script)
	returns := filter(graph, isReturn)
	return p.findEdgePath(
		returns,
		func(n *InstructionNode) bool { return n == graph[0] || p.corruptsPointerNode(n, pt) },
		func(n *InstructionNode) []*InstructionNode {
			return filter(n.Previous, func(prev *InstructionNode) bool { return !p.setsPointerNode(prev, pt) })
		},
	) == nil
}

// corruptsPointerScript is PointerChecker.ts:203-214.
func (p *PointerChecker) corruptsPointerScript(script *codegen.RuneScript, pt *pointer.PointerType) bool {
	graph := p.GetGraph(script)
	returns := filter(graph, isReturn)
	return p.findEdgePath(
		returns,
		func(n *InstructionNode) bool { return p.corruptsPointerNode(n, pt) },
		func(n *InstructionNode) []*InstructionNode {
			return filter(n.Previous, func(prev *InstructionNode) bool { return !p.setsPointerNode(prev, pt) })
		},
	) != nil
}

func isReturn(n *InstructionNode) bool {
	return n.Instruction != nil && n.Instruction.Opcode == codegen.Return
}

// requiresPointerNode is PointerChecker.ts:216-268.
func (p *PointerChecker) requiresPointerNode(node *InstructionNode, pt *pointer.PointerType) bool {
	inst := node.Instruction
	if inst == nil {
		return false
	}
	switch inst.Opcode {
	case codegen.Command:
		sym, _ := inst.Operand.(symbol.Symbol)
		if sym == nil {
			return false
		}
		holder := p.commandPointers[sym.SymbolName()]
		return holder != nil && holder.Required.Has(pt)
	case codegen.Gosub, codegen.Jump:
		sym, _ := inst.Operand.(symbol.Symbol)
		return p.GetPointers(sym).Required.Has(pt)
	case codegen.PushVar, codegen.PopVar, codegen.PushVar2, codegen.PopVar2:
		sym, ok := inst.Operand.(*symbol.BasicSymbol)
		if !ok {
			return false
		}
		pop := inst.Opcode == codegen.PopVar || inst.Opcode == codegen.PopVar2
		two := inst.Opcode == codegen.PushVar2 || inst.Opcode == codegen.PopVar2
		switch sym.Type.(type) {
		case *typ.VarPlayerType, *typ.VarBitType:
			switch {
			case pop && sym.IsProtected && two:
				return pt == pointer.PActivePlayer2
			case pop && sym.IsProtected:
				return pt == pointer.PActivePlayer
			case two:
				return pt == pointer.ActivePlayer2
			}
			return pt == pointer.ActivePlayer
		case *typ.VarNpcType:
			if two {
				return pt == pointer.ActiveNpc2
			}
			return pt == pointer.ActiveNpc
		}
		return false
	}
	return false
}

// setsPointerNode is PointerChecker.ts:270-292. A jump sets nothing: only a
// gosub comes back.
func (p *PointerChecker) setsPointerNode(node *InstructionNode, pt *pointer.PointerType) bool {
	if node.Instruction == nil && node.PointerSet != nil {
		return node.PointerSet.Has(pt)
	}
	inst := node.Instruction
	if inst == nil {
		return false
	}
	switch inst.Opcode {
	case codegen.Command:
		sym, _ := inst.Operand.(symbol.Symbol)
		if sym == nil {
			return false
		}
		holder := p.commandPointers[sym.SymbolName()]
		return holder != nil && holder.Set.Has(pt) && !holder.ConditionalSet
	case codegen.Gosub:
		sym, _ := inst.Operand.(symbol.Symbol)
		return p.GetPointers(sym).Set.Has(pt)
	}
	return false
}

// corruptsPointerNode is PointerChecker.ts:294-312.
func (p *PointerChecker) corruptsPointerNode(node *InstructionNode, pt *pointer.PointerType) bool {
	inst := node.Instruction
	if inst == nil {
		return false
	}
	switch inst.Opcode {
	case codegen.Command:
		sym, _ := inst.Operand.(symbol.Symbol)
		if sym == nil {
			return false
		}
		holder := p.commandPointers[sym.SymbolName()]
		return holder != nil && holder.Corrupted.Has(pt)
	case codegen.Gosub:
		sym, _ := inst.Operand.(symbol.Symbol)
		return p.GetPointers(sym).Corrupted.Has(pt)
	}
	return false
}

// findEdgePath is PointerChecker.ts:314-355: a breadth-first search from the
// neighbours of starts to the first node end accepts; the path found, from
// the start it left to that node, or nil.
func (p *PointerChecker) findEdgePath(
	starts []*InstructionNode,
	end func(*InstructionNode) bool,
	getNeighbors func(*InstructionNode) []*InstructionNode,
) []*InstructionNode {
	if len(starts) == 0 {
		return nil
	}

	sources := map[*InstructionNode]*InstructionNode{}
	startSource := map[*InstructionNode]*InstructionNode{}
	var queue []*InstructionNode

	for _, start := range starts {
		for _, neighbor := range getNeighbors(start) {
			if _, seen := sources[neighbor]; !seen {
				startSource[neighbor] = start
				sources[neighbor] = nil
				queue = append(queue, neighbor)
			}
		}
	}

	for i := 0; i < len(queue); i++ {
		current := queue[i]
		if end(current) {
			var result []*InstructionNode
			for node := current; node != nil; node = sources[node] {
				result = append(result, node)
			}
			result = append(result, startSource[result[len(result)-1]])
			slices.Reverse(result)
			return result
		}
		for _, neighbor := range getNeighbors(current) {
			if _, seen := sources[neighbor]; !seen {
				sources[neighbor] = current
				queue = append(queue, neighbor)
			}
		}
	}
	return nil
}
