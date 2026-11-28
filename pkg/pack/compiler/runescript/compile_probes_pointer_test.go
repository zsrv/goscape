package runescript

import "testing"

// TestProbe_PointerCheckerIsTheJars: the pointer checker asks its questions
// in the jar's order (cfg.jarPointerChecker). Among procs that call each
// other that order decides what is reported, and where the chain of
// "… required here." hints comes back to a call it has been at the jar's
// recursion has no end: java.lang.StackOverflowError, and none of the
// pointer diagnostics printed. Every expectation is from a RUN of the jar
// over the same source (testdata/vectors245.2 r-ptr-a2 … -a7); goscape's kept
// per-script analysis reported a diagnostic for each of the three throws.
func TestProbe_PointerCheckerIsTheJars(t *testing.T) {
	commands := []string{
		"[command,npc_say](string $text)",
		"[command,loc_del](int $duration)",
		"[command,map_clock]()(int)",
	}
	symbols := probeSymbols()
	symbols["command"] = &CompilerTypeInfo{
		Map:     map[string]string{"0": "return", "1": "npc_say", "2": "loc_del", "3": "map_clock"},
		Require: map[string]string{"1": "active_npc", "2": "active_loc"},
	}
	const overflow = "throw: java.lang.StackOverflowError"
	checkProbes(t, []probeCase{
		// a proc that calls itself before it needs the pointer: the hint chain never ends
		{"[queue,s]\n~a;\n\n[proc,a]\n~a;\nnpc_say(\"x\");\n", []string{overflow}},
		// … after it needs the pointer: the first requiring node is the command
		{"[queue,s]\n~a;\n\n[proc,a]\nnpc_say(\"x\");\n~a;\n", []string{
			"2:1: ERROR: Attempt to access uninitialized pointer active_npc.",
			"5:1: HINT: active_npc required here.",
		}},
		// three procs in a ring
		{"[queue,s]\n~c;\n\n[proc,a]\n~b;\n\n[proc,b]\n~c;\nnpc_say(\"x\");\n\n[proc,c]\n~a;\n", []string{overflow}},
		// two labels that jump to each other: a jump ends its script, the chain ends at the command
		{"[queue,s]\n@l;\n\n[label,l]\n@m;\n\n[label,m]\nnpc_say(\"x\");\n@l;\n", []string{
			"2:1: ERROR: Attempt to access uninitialized pointer active_npc.",
			"5:1: HINT: active_npc required here.",
			"8:1: HINT: active_npc required here.",
		}},
		// two pointers, two branches: one error for each pointer, in the pointers' order
		{"[queue,s]\nif (map_clock > 1) {\n    ~a;\n} else {\n    ~b;\n}\n\n[proc,a]\nnpc_say(\"x\");\n\n[proc,b]\n~a;\nloc_del(1);\n", []string{
			"3:5: ERROR: Attempt to access uninitialized pointer active_npc.",
			"9:1: HINT: active_npc required here.",
			"5:5: ERROR: Attempt to access uninitialized pointer active_loc.",
			"13:1: HINT: active_loc required here.",
		}},
		// the procs come first: their pointers are worked out before the script that lacks one is checked
		{"[proc,a]\n~b;\n\n[proc,b]\n~a;\nnpc_say(\"x\");\n\n[queue,s]\n~a;\n~b;\n", []string{
			"10:1: ERROR: Attempt to access uninitialized pointer active_npc.",
			"6:1: HINT: active_npc required here.",
		}},
	}, commands, symbols)
}
