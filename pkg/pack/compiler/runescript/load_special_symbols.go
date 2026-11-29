// pkg/pack/compiler/runescript/load_special_symbols.go
package runescript

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/pointer"
)

// LoadSpecialSymbols populates commandPointers from commandInfo and seeds
// SymbolMapper command + script maps. Mirrors TS
// src/runescript/ServerScriptCompilerApplication.ts L93-127.
//
// Iteration is sorted by numeric id (NAI-210-D-LOADER-SORTED-ITERATION) for
// reproducibility.
func LoadSpecialSymbols(
	commandInfo, scriptInfo *CompilerTypeInfo,
	mapper *SymbolMapper,
	commandPointers map[string]*pointer.PointerHolder,
	checkPointers bool,
) error {
	commandKeys := sortedNumericKeys(commandInfo.Map)
	for _, key := range commandKeys {
		name := commandInfo.Map[key]
		id, err := strconv.Atoi(key)
		if err != nil {
			return fmt.Errorf("LoadSpecialSymbols: invalid command id %q: %w", key, err)
		}

		hasPtrInfo := commandInfo.Require[key] != "" ||
			commandInfo.Set[key] != "" ||
			commandInfo.Corrupt[key] != ""

		if checkPointers && hasPtrInfo {
			required, err := parsePointerList(commandInfo.Require[key])
			if err != nil {
				return fmt.Errorf("command %q Require: %w", name, err)
			}
			required2, err := parsePointerList(secondList(commandInfo.Require[key], commandInfo.Require2[key]))
			if err != nil {
				return fmt.Errorf("command %q Require2: %w", name, err)
			}
			setter, err := parsePointerList(commandInfo.Set[key])
			if err != nil {
				return fmt.Errorf("command %q Set: %w", name, err)
			}
			setter2, err := parsePointerList(secondList(commandInfo.Set[key], commandInfo.Set2[key]))
			if err != nil {
				return fmt.Errorf("command %q Set2: %w", name, err)
			}
			corrupted, err := parsePointerList(commandInfo.Corrupt[key])
			if err != nil {
				return fmt.Errorf("command %q Corrupt: %w", name, err)
			}
			corrupted2, err := parsePointerList(secondList(commandInfo.Corrupt[key], commandInfo.Corrupt2[key]))
			if err != nil {
				return fmt.Errorf("command %q Corrupt2: %w", name, err)
			}
			conditionalSet := commandInfo.Conditional[key]

			commandPointers[name] = &pointer.PointerHolder{
				Required:       required,
				Set:            setter,
				ConditionalSet: conditionalSet,
				Corrupted:      corrupted,
			}
			if required2.Len() > 0 || setter2.Len() > 0 || corrupted2.Len() > 0 {
				commandPointers["."+name] = &pointer.PointerHolder{
					Required:       required2,
					Set:            setter2,
					ConditionalSet: conditionalSet,
					Corrupted:      corrupted2,
				}
			}
		}

		if !mapper.PutCommand(id, name) {
			return &InternalError{Value: "java.lang.IllegalStateException: Duplicate command: " + name}
		}
	}

	scriptKeys := sortedNumericKeys(scriptInfo.Map)
	for _, key := range scriptKeys {
		name := scriptInfo.Map[key]
		id, err := strconv.Atoi(key)
		if err != nil {
			return fmt.Errorf("LoadSpecialSymbols: invalid script id %q: %w", key, err)
		}
		// The jar numbers the scripts from runescript.sym and ends the
		// compile at a name it has seen (SymbolMapper.putScript, called from
		// loadSpecialSymbols before any source is read):
		//
		//	Exception in thread "main" java.lang.IllegalStateException: Duplicate script: [
		//
		// A line of runescript.sym is `id<TAB>name`, and the jar takes the
		// name as far as the next tab (`line.split("\t")[1]`): the headers
		// `[<TAB>proc,a]` and `[<TAB>proc,b]`, which Engine-TS packs under
		// their whole text, are both the name `[` to it. RUN (testdata
		// vectors r-dupscript-*). goscape kept the first id and compiled on.
		name, _, _ = strings.Cut(name, "\t")
		if !mapper.PutScript(id, name) {
			return &InternalError{Value: "java.lang.IllegalStateException: Duplicate script: " + name}
		}
	}
	return nil
}

// parsePointerList resolves a comma-separated pointer name list. Empty
// strings and the literal "none" produce an empty set (TS L121-122).
// Unknown names return error (TS L131 throws).
// secondList is the pointer list the jar reads for the dot form of a command
// (`.name`) from one field of commands.sym. Engine-TS writes a field as
// `first:second`, as `first` alone when the command has no second list, and
// as `none` when it has no first one (tools/pack/CompilerSymbols.ts:285-320);
// the jar takes `substringBefore(':')` for the command and
// `substringAfter(':')` for its dot form — and Kotlin's substringAfter gives
// the WHOLE text when there is no ':'. A command with one list therefore
// requires (sets, corrupts) the same pointers in its dot form: `.clearqueue`
// requires active_player, `.npc_findnext` requires find_npc. RUN
// (testdata/vectors245.2 r-ptr-*): the jar reports "Attempt to access
// uninitialized pointer active_player." for `.clearqueue(null);` in a script
// without one; goscape gave the dot form no requirement.
func secondList(first, second string) string {
	switch {
	case first == "" || first == "none":
		return ""
	case second == "" || second == "none":
		return first
	}
	return second
}

func parsePointerList(s string) (*pointer.PointerSet, error) {
	if s == "" || s == "none" {
		return pointer.NewPointerSet(), nil
	}
	ps := pointer.NewPointerSet()
	for name := range strings.SplitSeq(s, ",") {
		p := pointer.ForName(strings.TrimSpace(name))
		if p == nil {
			return nil, fmt.Errorf("invalid pointer name: %s", name)
		}
		ps.Add(p)
	}
	return ps, nil
}
