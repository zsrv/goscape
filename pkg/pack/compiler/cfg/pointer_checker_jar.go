package cfg

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/pointer"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// jarPointerChecker is the pointer checker of the compiler this pin runs —
// RuneScriptKt's PointerChecker.kt inside RuneScriptCompiler.jar — ported
// statement by statement. PointerChecker.Run uses it.
//
// The rest of this package's checker follows the later TypeScript compiler:
// it works out, once per script, which nodes require, set and corrupt each
// pointer and keeps that. The jar keeps nothing per node. It asks every node
// again each time (`graph.filter { it.requiresPointer(pointer) }`), and a
// call node answers from what is cached for the called script AT THAT MOMENT:
// a script's pointers are worked out on first use, a script met again while
// its own pointers are being worked out counts as needing nothing ("temporary
// fix for recursive scripts"), and that empty answer is itself cached until
// the outer calculation ends. Among scripts that call each other the result
// therefore depends on the order of the questions, and only asking them in
// the jar's order gives the jar's diagnostics. RUN (tools/compilerdiff,
// sources not held to the pointer rules; testdata/vectors245.2 r-ptr-*): the
// kept analysis missed requirements the jar reports and reported others.
//
// Three more things are the jar's own:
//   - a jump neither sets nor corrupts a pointer for its caller, a gosub does
//     both (PointerChecker.kt, setsPointer / corruptsPointer);
//   - the chain of "… required here." hints follows the first requiring node
//     of each called script, and has no end when that chain comes back to a
//     node it has been at: the jar recurses until its stack overflows and
//     dies with java.lang.StackOverflowError, printing none of the pointer
//     diagnostics. So does this, in the same case;
//   - a called script that was cached as requiring a pointer and has no
//     requiring path when the hint is written ends the compile in
//     "Unable to find requirement path?".
type jarPointerChecker struct {
	p        *PointerChecker
	pointers map[symbol.Symbol]*pointer.PointerHolder
	pending  map[symbol.Symbol]struct{}
}

func (j *jarPointerChecker) run() {
	for _, script := range j.p.scripts {
		for _, pt := range pointer.All {
			j.validatePointer(script, pt)
		}
	}
}

// symbolPointers is the jar's `ScriptSymbol.pointers`.
func (j *jarPointerChecker) symbolPointers(sym symbol.Symbol) *pointer.PointerHolder {
	if cached, ok := j.pointers[sym]; ok {
		return cached
	}
	calculated := j.calculatePointers(sym)
	j.pointers[sym] = calculated
	return calculated
}

func (j *jarPointerChecker) calculatePointers(sym symbol.Symbol) *pointer.PointerHolder {
	h := &pointer.PointerHolder{Required: pointer.NewPointerSet(), Set: pointer.NewPointerSet(), Corrupted: pointer.NewPointerSet()}
	// temporary fix for recursive scripts to prevent stack overflow
	if _, pending := j.pending[sym]; pending {
		return h
	}
	script, ok := j.p.scriptsBySymbol[sym]
	if !ok {
		panic("java.lang.IllegalStateException: Unable to find script from sym: " + sym.SymbolName())
	}
	j.pending[sym] = struct{}{}
	for _, pt := range pointer.All {
		if j.requiresPointerPath(script, pt) != nil {
			h.Required.Add(pt)
		}
		if j.scriptSetsPointer(script, pt) {
			h.Set.Add(pt)
		}
		if j.scriptCorruptsPointer(script, pt) {
			h.Corrupted.Add(pt)
		}
	}
	delete(j.pending, sym)
	return h
}

func (j *jarPointerChecker) validatePointer(script *codegen.RuneScript, pt *pointer.PointerType) {
	graph := j.p.GetGraph(script)
	var required []*InstructionNode
	for _, n := range graph {
		if j.nodeRequires(n, pt) {
			required = append(required, n)
		}
	}
	set := map[*InstructionNode]struct{}{}
	for _, n := range graph {
		if j.nodeSets(n, pt) {
			set[n] = struct{}{}
		}
	}
	corrupted := map[*InstructionNode]struct{}{}
	for _, n := range graph {
		if j.nodeCorrupts(n, pt) {
			corrupted[n] = struct{}{}
		}
	}
	// a pointer the trigger does not provide is corrupted from the start
	if !j.p.SetsPointerTrigger(script, pt) {
		corrupted[graph[0]] = struct{}{}
	}
	path := findEdgePathJar(required,
		func(n *InstructionNode) bool { _, ok := corrupted[n]; return ok },
		func(n *InstructionNode) []*InstructionNode {
			var out []*InstructionNode
			for _, prev := range n.Previous {
				if _, isSet := set[prev]; !isSet {
					out = append(out, prev)
				}
			}
			return out
		})
	if path == nil {
		return
	}
	errorNode := path[0]
	if errorNode.Instruction == nil {
		panic("java.lang.IllegalStateException: Unknown instruction source.")
	}
	corruptedNode := path[len(path)-1]
	isCorrupted := corruptedNode != graph[0] && corruptedNode != errorNode
	message := diagnostics.MessagePointerUninitialized
	if isCorrupted {
		message = diagnostics.MessagePointerCorrupted
	}
	j.p.diagnostics.Report(diagnostics.NewDiagnostic(errorNode.Instruction.Source, diagnostics.DiagnosticError, message, pt.Representation))
	if isCorrupted {
		if corruptedNode.Instruction == nil {
			panic("java.lang.IllegalStateException: Unknown instruction source.")
		}
		j.p.diagnostics.Report(diagnostics.NewDiagnostic(corruptedNode.Instruction.Source, diagnostics.DiagnosticHint,
			diagnostics.MessagePointerCorruptedLoc, pt.Representation))
	}
	j.logProcRequirement(errorNode, pt, map[*InstructionNode]struct{}{})
}

// logProcRequirement writes the "… required here." hint for the script a
// call node names and follows that script's first requiring node. visited
// holds the nodes of the chain so far.
func (j *jarPointerChecker) logProcRequirement(node *InstructionNode, pt *pointer.PointerType, visited map[*InstructionNode]struct{}) {
	if node.Instruction == nil || (node.Instruction.Opcode != codegen.Gosub && node.Instruction.Opcode != codegen.Jump) {
		return
	}
	if _, again := visited[node]; again {
		// the jar's recursion never ends from here
		panic("java.lang.StackOverflowError")
	}
	visited[node] = struct{}{}
	sym, _ := node.Instruction.Operand.(symbol.Symbol)
	script, ok := j.p.scriptsBySymbol[sym]
	if !ok {
		panic("java.lang.IllegalStateException: Unable to find script.")
	}
	scriptPath := j.requiresPointerPath(script, pt)
	if scriptPath == nil {
		panic("java.lang.IllegalStateException: Unable to find requirement path?")
	}
	requireNode := scriptPath[0]
	if requireNode.Instruction == nil {
		panic("java.lang.IllegalStateException: Invalid instruction/source")
	}
	j.p.diagnostics.Report(diagnostics.NewDiagnostic(requireNode.Instruction.Source, diagnostics.DiagnosticHint,
		diagnostics.MessagePointerRequiredLoc, pt.Representation))
	j.logProcRequirement(requireNode, pt, visited)
}

func (j *jarPointerChecker) unsetPrevious(pt *pointer.PointerType) func(*InstructionNode) []*InstructionNode {
	return func(n *InstructionNode) []*InstructionNode {
		var out []*InstructionNode
		for _, prev := range n.Previous {
			if !j.nodeSets(prev, pt) {
				out = append(out, prev)
			}
		}
		return out
	}
}

func (j *jarPointerChecker) requiresPointerPath(script *codegen.RuneScript, pt *pointer.PointerType) []*InstructionNode {
	graph := j.p.GetGraph(script)
	var usages []*InstructionNode
	for _, n := range graph {
		if j.nodeRequires(n, pt) {
			usages = append(usages, n)
		}
	}
	return findEdgePathJar(usages, func(n *InstructionNode) bool { return n == graph[0] }, j.unsetPrevious(pt))
}

func returnNodes(graph []*InstructionNode) []*InstructionNode {
	var out []*InstructionNode
	for _, n := range graph {
		if n.Instruction != nil && n.Instruction.Opcode == codegen.Return {
			out = append(out, n)
		}
	}
	return out
}

// scriptSetsPointer: every path from the start to a return passes a node that
// sets the pointer.
func (j *jarPointerChecker) scriptSetsPointer(script *codegen.RuneScript, pt *pointer.PointerType) bool {
	graph := j.p.GetGraph(script)
	return findEdgePathJar(returnNodes(graph),
		func(n *InstructionNode) bool { return n == graph[0] || j.nodeCorrupts(n, pt) },
		j.unsetPrevious(pt)) == nil
}

func (j *jarPointerChecker) scriptCorruptsPointer(script *codegen.RuneScript, pt *pointer.PointerType) bool {
	graph := j.p.GetGraph(script)
	return findEdgePathJar(returnNodes(graph),
		func(n *InstructionNode) bool { return j.nodeCorrupts(n, pt) },
		j.unsetPrevious(pt)) != nil
}

func (j *jarPointerChecker) commandHolder(inst *codegen.Instruction) *pointer.PointerHolder {
	sym, ok := inst.Operand.(symbol.Symbol)
	if !ok {
		return nil
	}
	return j.p.commandPointers[sym.SymbolName()]
}

func (j *jarPointerChecker) nodeRequires(n *InstructionNode, pt *pointer.PointerType) bool {
	inst := n.Instruction
	if inst == nil {
		return false
	}
	switch inst.Opcode {
	case codegen.Command:
		h := j.commandHolder(inst)
		return h != nil && h.Required.Has(pt)
	case codegen.Gosub, codegen.Jump:
		sym, _ := inst.Operand.(symbol.Symbol)
		return j.symbolPointers(sym).Required.Has(pt)
	case codegen.PushVar, codegen.PopVar, codegen.PushVar2, codegen.PopVar2:
		sym, ok := inst.Operand.(*symbol.BasicSymbol)
		if !ok {
			return false
		}
		pop := inst.Opcode == codegen.PopVar || inst.Opcode == codegen.PopVar2
		two := inst.Opcode == codegen.PushVar2 || inst.Opcode == codegen.PopVar2
		switch sym.Type.(type) {
		case *typ.VarPlayerType:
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
	}
	return false
}

func (j *jarPointerChecker) nodeSets(n *InstructionNode, pt *pointer.PointerType) bool {
	if n.Instruction == nil {
		// the node put in for a command that sets a pointer on one branch
		return n.PointerSet != nil && n.PointerSet.Has(pt)
	}
	switch n.Instruction.Opcode {
	case codegen.Command:
		h := j.commandHolder(n.Instruction)
		return h != nil && h.Set.Has(pt) && !h.ConditionalSet
	case codegen.Gosub:
		sym, _ := n.Instruction.Operand.(symbol.Symbol)
		return j.symbolPointers(sym).Set.Has(pt)
	}
	return false
}

func (j *jarPointerChecker) nodeCorrupts(n *InstructionNode, pt *pointer.PointerType) bool {
	if n.Instruction == nil {
		return false
	}
	switch n.Instruction.Opcode {
	case codegen.Command:
		h := j.commandHolder(n.Instruction)
		return h != nil && h.Corrupted.Has(pt)
	case codegen.Gosub:
		sym, _ := n.Instruction.Operand.(symbol.Symbol)
		return j.symbolPointers(sym).Corrupted.Has(pt)
	}
	return false
}

// findEdgePathJar is the jar's findEdgePath: a breadth-first search against
// the edges from the neighbours of the start nodes to the first node end
// accepts. The path returned runs from the start node to that node.
func findEdgePathJar(starts []*InstructionNode, end func(*InstructionNode) bool, neighbours func(*InstructionNode) []*InstructionNode) []*InstructionNode {
	if len(starts) == 0 {
		return nil
	}
	startSource := map[*InstructionNode]*InstructionNode{}
	sources := map[*InstructionNode]*InstructionNode{}
	var queue []*InstructionNode
	for _, start := range starts {
		for _, n := range neighbours(start) {
			if _, seen := sources[n]; !seen {
				startSource[n] = start
				sources[n] = nil
				queue = append(queue, n)
			}
		}
	}
	for i := 0; i < len(queue); i++ {
		current := queue[i]
		if end(current) {
			result := []*InstructionNode{current}
			for sources[current] != nil {
				current = sources[current]
				result = append(result, current)
			}
			result = append(result, startSource[current])
			for a, b := 0, len(result)-1; a < b; a, b = a+1, b-1 {
				result[a], result[b] = result[b], result[a]
			}
			return result
		}
		for _, n := range neighbours(current) {
			if _, seen := sources[n]; !seen {
				sources[n] = current
				queue = append(queue, n)
			}
		}
	}
	return nil
}
