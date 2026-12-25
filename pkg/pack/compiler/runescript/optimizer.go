package runescript

import (
	"math"

	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// optimize shortens a script without changing what it does: conditions are
// turned round to fall through, chains of branches cut short, code nothing
// reaches removed, constant math done, appended constants joined and stores
// of locals nobody reads dropped.
//
// It runs after pointer checking, so the diagnostics are those of the script
// as written. Ports ServerScriptOptimizer.ts of runescript 0.9.8 at its
// highest level, which is the one Engine-TS compiles with. The order in which
// blocks are visited is part of the port: rewriting one changes what the next
// one sees.
func optimize(script *codegen.RuneScript) {
	// An instruction without a source is on the line of the one before it.
	// That has to be written down before instructions start to move.
	count := 0
	var source lexer.NodeSourceLocation
	for _, block := range script.Blocks {
		for i := range block.Instructions {
			ins := &block.Instructions[i]
			if ins.Source != (lexer.NodeSourceLocation{}) {
				source = ins.Source
			} else {
				ins.Source = source
			}
		}
		count += len(block.Instructions)
	}

	for {
		previous := count
		simplifyControlFlow(script)
		simplifyValues(script)
		count = 0
		for _, block := range script.Blocks {
			count += len(block.Instructions)
		}
		if count >= previous {
			break
		}
	}

	script.SwitchTables = script.SwitchTables[:0]
	for _, block := range script.Blocks {
		for _, ins := range block.Instructions {
			if table, ok := ins.Operand.(*codegen.SwitchTable); ok {
				table.ID = len(script.SwitchTables)
				script.SwitchTables = append(script.SwitchTables, table)
			}
		}
	}
}

func isTerminal(op codegen.Opcode) bool {
	return op == codegen.Branch || op == codegen.Jump || op == codegen.Return
}

// invertedBranches maps a conditional branch to the one taken when it is not.
var invertedBranches = map[codegen.Opcode]codegen.Opcode{
	codegen.BranchNot:                 codegen.BranchEquals,
	codegen.BranchEquals:              codegen.BranchNot,
	codegen.BranchLessThan:            codegen.BranchGreaterThanOrEquals,
	codegen.BranchGreaterThan:         codegen.BranchLessThanOrEquals,
	codegen.BranchLessThanOrEquals:    codegen.BranchGreaterThan,
	codegen.BranchGreaterThanOrEquals: codegen.BranchLessThan,
}

func simplifyControlFlow(script *codegen.RuneScript) {
	blocks := script.Blocks
	indexes := make(map[*codegen.Label]int, len(blocks))
	for i, block := range blocks {
		indexes[block.Label] = i
	}

	// target is the block a branch to label ends up in: past blocks with
	// nothing in them and blocks that only branch on.
	target := func(label *codegen.Label) int {
		visited := map[int]bool{}
		for {
			i := indexes[label]
			for len(blocks[i].Instructions) == 0 {
				i++
			}
			first := blocks[i].Instructions[0]
			if first.Opcode != codegen.Branch || visited[i] {
				return i
			}
			visited[i] = true
			label = first.Operand.(*codegen.Label)
		}
	}

	reachable := make([]bool, len(blocks))
	pending := []int{0}
	for len(pending) > 0 {
		index := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reachable[index] {
			continue
		}
		reachable[index] = true

		block := blocks[index]
		terminated := false
		for i := 0; i < len(block.Instructions) && !terminated; i++ {
			ins := &block.Instructions[i]
			terminated = isTerminal(ins.Opcode)
			switch operand := ins.Operand.(type) {
			case *codegen.Label:
				to := target(operand)
				if ins.Opcode == codegen.Branch && blocks[to].Instructions[0].Opcode == codegen.Return {
					*ins = codegen.Instruction{Opcode: codegen.Return, Source: ins.Source}
				} else {
					ins.Operand = blocks[to].Label
					pending = append(pending, to)
				}
			case *codegen.SwitchTable:
				for c, switchCase := range operand.Cases() {
					to := target(switchCase.Label)
					operand.SetLabel(c, blocks[to].Label)
					pending = append(pending, to)
				}
			}
			if terminated {
				block.Instructions = block.Instructions[:i+1]
			}
		}
		if !terminated {
			pending = append(pending, index+1)
		}
	}

	var remaining []*codegen.Block
	for i, block := range blocks {
		if reachable[i] && len(block.Instructions) > 0 {
			remaining = append(remaining, block)
		}
	}
	referenced := map[*codegen.Label]bool{}
	for i, block := range remaining {
		var next *codegen.Label
		if i+1 < len(remaining) {
			next = remaining[i+1].Label
		}

		n := len(block.Instructions)
		if last := block.Instructions[n-1]; last.Opcode == codegen.Branch {
			if last.Operand == next {
				block.Instructions = block.Instructions[:n-1]
			} else if n >= 2 {
				condition := block.Instructions[n-2]
				if inverted, ok := invertedBranches[condition.Opcode]; ok && condition.Operand == next {
					block.Instructions[n-2] = codegen.Instruction{Opcode: inverted, Operand: last.Operand, Source: condition.Source}
					block.Instructions = block.Instructions[:n-1]
				}
			}
		}

		for _, ins := range block.Instructions {
			switch operand := ins.Operand.(type) {
			case *codegen.Label:
				referenced[operand] = true
			case *codegen.SwitchTable:
				for _, switchCase := range operand.Cases() {
					referenced[switchCase.Label] = true
				}
			}
		}
	}

	script.Blocks = nil
	for _, block := range remaining {
		if n := len(script.Blocks); n > 0 && !referenced[block.Label] {
			script.Blocks[n-1].Instructions = append(script.Blocks[n-1].Instructions, block.Instructions...)
		} else {
			script.Blocks = append(script.Blocks, block)
		}
	}
}

func simplifyValues(script *codegen.RuneScript) {
	unused := localsUnusedAfter(script)
	for b, block := range script.Blocks {
		out := make([]codegen.Instruction, 0, len(block.Instructions))
		for i, ins := range block.Instructions {
			if len(out) > 0 && unused[position{b, i}] {
				previous := out[len(out)-1]
				restoresStoredValue := ins.Opcode == codegen.PushLocalVar && previous.Opcode == codegen.PopLocalVar && previous.Operand == ins.Operand
				storesUnusedValue := ins.Opcode == codegen.PopLocalVar && isPurePush(previous.Opcode)
				if restoresStoredValue || storesUnusedValue {
					out = out[:len(out)-1]
					continue
				}
			}

			command := commandName(ins)
			if folded, args, ok := foldConstants(ins, command, out); ok {
				out = append(out[:len(out)-args], folded)
				continue
			}

			if n := len(out); command == "append" && n > 0 && out[n-1].Opcode == codegen.PushConstantString {
				// The text before is the last thing pushed, or the last
				// thing appended.
				text := n - 2
				if text >= 0 && commandName(out[text]) == "append" {
					text--
				}
				if text >= 0 && out[text].Opcode == codegen.PushConstantString {
					out[text].Operand = out[text].Operand.(string) + out[n-1].Operand.(string)
					out = out[:n-1]
					continue
				}
			}
			out = append(out, ins)
		}
		block.Instructions = out
	}
}

func isPurePush(op codegen.Opcode) bool {
	switch op {
	case codegen.PushConstantInt, codegen.PushConstantString, codegen.PushConstantSymbol, codegen.PushLocalVar:
		return true
	}
	return false
}

// commandName is the name of the command ins runs, "" if it runs none.
func commandName(ins codegen.Instruction) string {
	if ins.Opcode != codegen.Command {
		return ""
	}
	return ins.Operand.(symbol.Symbol).SymbolName()
}

// position is an instruction of a script: a block and an index in it.
type position struct{ block, index int }

// localsUnusedAfter finds the reads and writes of local variables after which
// nothing reads the variable before it is written again. A script with an
// array has none, as its elements are written one at a time.
func localsUnusedAfter(script *codegen.RuneScript) map[position]bool {
	unused := map[position]bool{}
	if len(script.Locals.All) == 0 {
		return unused
	}
	for _, local := range script.Locals.All {
		if _, isArray := local.Type.(*typ.ArrayType); isArray {
			return unused
		}
	}

	type locals = map[*symbol.LocalVariableSymbol]bool
	liveAtStart := make(map[*codegen.Label]locals, len(script.Blocks))
	addLive := func(live locals, label *codegen.Label) {
		for local := range liveAtStart[label] {
			live[local] = true
		}
	}
	for changed := true; changed; {
		changed = false
		clear(unused)

		live := locals{}
		for b := len(script.Blocks) - 1; b >= 0; b-- {
			block := script.Blocks[b]
			for i := len(block.Instructions) - 1; i >= 0; i-- {
				ins := block.Instructions[i]
				if isTerminal(ins.Opcode) {
					clear(live)
				}
				switch operand := ins.Operand.(type) {
				case *codegen.Label:
					addLive(live, operand)
				case *codegen.SwitchTable:
					for _, switchCase := range operand.Cases() {
						addLive(live, switchCase.Label)
					}
				case *symbol.LocalVariableSymbol:
					switch ins.Opcode {
					case codegen.PushLocalVar:
						if !live[operand] {
							unused[position{b, i}] = true
						}
						live[operand] = true
					case codegen.PopLocalVar:
						if !live[operand] {
							unused[position{b, i}] = true
						}
						delete(live, operand)
					}
				}
			}
			if len(live) != len(liveAtStart[block.Label]) {
				atStart := make(locals, len(live))
				for local := range live {
					atStart[local] = true
				}
				liveAtStart[block.Label] = atStart
				changed = true
			}
		}
	}
	return unused
}

// foldConstants does the math of ins when out ends with all its arguments as
// constants, and returns the push of the result that takes their place.
//
// The math is JavaScript's: done on doubles, and kept if it is a number,
// which it is not for a division by zero or a coordinate below zero.
func foldConstants(ins codegen.Instruction, command string, out []codegen.Instruction) (folded codegen.Instruction, args int, ok bool) {
	op, ok := constantOpcodes[ins.Opcode]
	if !ok {
		if op, ok = constantCommands[command]; !ok {
			return folded, 0, false
		}
	}
	if len(out) < op.args {
		return folded, 0, false
	}
	var a [4]float64
	for i, arg := range out[len(out)-op.args:] {
		if arg.Opcode != codegen.PushConstantInt {
			return folded, 0, false
		}
		a[i] = float64(int32(arg.Operand.(int)))
	}
	result := op.run(a)
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return folded, 0, false
	}
	return codegen.Instruction{
		Opcode:  codegen.PushConstantInt,
		Operand: int(int32(jsnum.ToInt(result))),
		Source:  ins.Source,
	}, op.args, true
}

type constantOperation struct {
	args int
	run  func(a [4]float64) float64
}

var (
	constantAdd      = constantOperation{2, func(a [4]float64) float64 { return a[0] + a[1] }}
	constantSub      = constantOperation{2, func(a [4]float64) float64 { return a[0] - a[1] }}
	constantMultiply = constantOperation{2, func(a [4]float64) float64 { return a[0] * a[1] }}
	constantDivide   = constantOperation{2, func(a [4]float64) float64 { return a[0] / a[1] }}
	constantModulo   = constantOperation{2, func(a [4]float64) float64 { return math.Mod(a[0], a[1]) }}
	constantAnd      = constantOperation{2, func(a [4]float64) float64 { return float64(int32(a[0]) & int32(a[1])) }}
	constantOr       = constantOperation{2, func(a [4]float64) float64 { return float64(int32(a[0]) | int32(a[1])) }}
)

var constantOpcodes = map[codegen.Opcode]constantOperation{
	codegen.Add:      constantAdd,
	codegen.Sub:      constantSub,
	codegen.Multiply: constantMultiply,
	codegen.Divide:   constantDivide,
	codegen.Modulo:   constantModulo,
	codegen.And:      constantAnd,
	codegen.Or:       constantOr,
}

var constantCommands = map[string]constantOperation{
	"add":      constantAdd,
	"sub":      constantSub,
	"multiply": constantMultiply,
	"divide":   constantDivide,
	"modulo":   constantModulo,
	"and":      constantAnd,
	"or":       constantOr,
	"pow":      {2, func(a [4]float64) float64 { return math.Pow(a[0], a[1]) }},
	"min":      {2, func(a [4]float64) float64 { return min(a[0], a[1]) }},
	"max":      {2, func(a [4]float64) float64 { return max(a[0], a[1]) }},
	"abs":      {1, func(a [4]float64) float64 { return math.Abs(a[0]) }},
	"scale":    {3, func(a [4]float64) float64 { return a[0] * a[2] / a[1] }},
	"coordx":   {1, onCoord(func(c, _, _, _ int32) int32 { return c >> 14 & 0x3fff })},
	"coordy":   {1, onCoord(func(c, _, _, _ int32) int32 { return c >> 28 & 0x3 })},
	"coordz":   {1, onCoord(func(c, _, _, _ int32) int32 { return c & 0x3fff })},
	"movecoord": {4, onCoord(func(c, x, y, z int32) int32 {
		return (c>>28+y)&0x3<<28 | (c>>14+x)&0x3fff<<14 | (c+z)&0x3fff
	})},
}

// onCoord is an operation on a coordinate, which has no result for one below
// zero.
func onCoord(run func(coord, x, y, z int32) int32) func(a [4]float64) float64 {
	return func(a [4]float64) float64 {
		if a[0] < 0 {
			return math.NaN()
		}
		return float64(run(int32(a[0]), int32(a[1]), int32(a[2]), int32(a[3])))
	}
}
