package runescript

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// The tests of this file hold goscape to what the compiler this pin runs —
// the Kotlin RuneScriptCompiler.jar — makes of an expression of the type
// `nothing` (a jump, `@l`) or `unit` (a command or proc that returns no
// value, `mes("a")`) wherever a value is expected. Every expected verdict,
// diagnostic, exception text and instruction is from a RUN of that jar over
// the same source (the vectors q-* and o-jumpl-* of the literal fixture, see
// ../literal_vectors_ref_test.go; the label after each row names the vector),
// not from reading it.

// valueProbeScripts follows the probed script in every source: the scripts
// its statements name. With the probed script first, `[label,l]` is script 5
// and `[label,l1]` script 6 — the operands of the jumps below.
const valueProbeScripts = `
[proc,foo](int $x)(int)
return($x);

[proc,foo2](int $x, int $y)(int)
return($x);

[proc,noarg]

[proc,noret](int $x)

[label,l]

[label,l1](int $x)

[queue,qq](int $a)

[softtimer,tt](int $a)

[queue,q0]

[softtimer,t0]
`

// The headers of the probed script.
const (
	label     = "[label,t](int $i)"
	proc      = "[proc,t](int $i)"
	queue     = "[queue,t](int $i)"
	labelLong = "[label,t](long $g)"
)

// valueProbe is one source — head, the statement, valueProbeScripts — and
// what the jar made of it: its diagnostics, or the one line `throw: <class:
// message>`, or, compiled, the instructions it wrote for the probed script
// (`opcode:operand`, as Engine-TS's ScriptFile.decode reads them back).
type valueProbe struct {
	head, stmt string
	want       []string
	code       string
}

// valueProbeCommands: the commands the statements call, as the 245.2 content
// declares them, under the ids its commands.sym gives them — the opcodes in
// the expected instructions.
var valueProbeCommands = map[int]string{
	1000: "[command,coordx](coord $coord)(int)",
	1011: "[command,map_clock]()(int)",
	2035: "[command,if_close]",
	2066: "[command,mes](string $text)",
	2073: "[command,p_delay](int $delay)",
	2095: "[command,walktrigger](walktrigger $trigger)",
	4505: "[command,tostring](int $int0)(string)",
	4600: "[command,add](int $n1, int $n2)(int)",
	4602: "[command,multiply](int $n1, int $n2)(int)",
	7500: "[command,db_find_with_count]",
	7501: "[command,db_findnext]()(dbrow)",
	7502: "[command,db_getfield]",
	7508: "[command,db_find]",
	7507: "[command,db_find_refine_with_count]",
	7509: "[command,db_find_refine]",
}

// checkValueProbes compiles each probe and holds goscape to the jar's
// verdict, diagnostics, exception text and instructions.
func checkValueProbes(t *testing.T, cases []valueProbe) {
	t.Helper()
	// the entry with a requirement is compileProbe's: without one the pointer
	// check has nothing to check and the pipeline ends before the writer
	cmds := &CompilerTypeInfo{Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}}
	var decls []string
	for _, id := range slices.Sorted(maps.Keys(valueProbeCommands)) {
		decl := valueProbeCommands[id]
		name, _, _ := strings.Cut(strings.TrimPrefix(decl, "[command,"), "]")
		cmds.Map[strconv.Itoa(id)] = name
		decls = append(decls, decl)
	}
	symbols := probeSymbols()
	symbols["command"] = cmds
	for _, tc := range cases {
		tmp := t.TempDir()
		got, err := compileProbeIn(t, tmp, tc.head+"\n"+tc.stmt+"\n"+valueProbeScripts, decls, symbols)
		code := ""
		if internal, ok := errors.AsType[*InternalError](err); ok {
			got = []string{"throw: " + fmt.Sprint(internal.Value)}
		} else if err == nil {
			got, code = nil, probedScriptCode(t, filepath.Join(tmp, "pack"))
		}
		if !slices.Equal(got, tc.want) || code != tc.code {
			t.Errorf("%s %q (err %v)\n  goscape: %q %s\n  the jar: %q %s", tc.head, tc.stmt, err, got, code, tc.want, tc.code)
		}
	}
}

// probedScriptCode reads script 0 back from the script.dat / script.idx in
// dir and prints its instructions the way the reference run's dump does.
func probedScriptCode(t *testing.T, dir string) string {
	t.Helper()
	dat, err := os.ReadFile(filepath.Join(dir, "script.dat"))
	if err != nil {
		t.Fatal(err)
	}
	idx, err := os.ReadFile(filepath.Join(dir, "script.idx"))
	if err != nil {
		t.Fatal(err)
	}
	size := int(binary.BigEndian.Uint32(idx[4:]))
	s, err := script.Decode(dat[8 : 8+size])
	if err != nil {
		t.Fatal(err)
	}
	code := make([]string, len(s.Opcodes))
	for i, op := range s.Opcodes {
		if op == script.OpPushConstantString {
			code[i] = fmt.Sprintf("%d:%q", op, s.StringOperands[i])
		} else {
			code[i] = fmt.Sprintf("%d:%d", op, s.IntOperands[i])
		}
	}
	out := strings.Join(code, " | ")
	for _, table := range s.SwitchTables {
		keys := slices.Sorted(maps.Keys(table))
		cells := make([]string, len(keys))
		for i, k := range keys {
			cells[i] = fmt.Sprintf("%d->%d", k, table[k])
		}
		out += " SWITCH{" + strings.Join(cells, ",") + "}"
	}
	return out
}

// TestProbe_NothingAndUnitAreOneType: the jar's checkTypeMatch (RuneScriptKt
// 6024cda TypeChecking.kt:1170-1172) compares a TupleType child by child and
// anything else as one type — `unit` and `nothing` too. `nothing` is the
// bottom type (ScriptCompiler.kt:100), so a jump is taken wherever ONE value
// is expected: a declaration, an assignment, an argument, a calc operand, a
// string part, the right side of a comparison, a switch condition, an array
// index or size. It compiles, to the jump followed by what would have used
// the value. goscape made `unit` and `nothing` a list of no types
// (typ.TupleToList) and refused every one of them with "Type mismatch:
// 'nothing' was given but … was expected"; the same emptying made `error`
// where `unit` is expected a mismatch (`return($nosuch);` in a script that
// returns nothing drew a second diagnostic).
//
// What does not change is here too: several values against one or one
// against several is still a mismatch, a call that takes no arguments still
// refuses a `nothing`, the LEFT side of a comparison still has to take the
// right one's type (nothing takes only nothing), and `unit` is still given
// only where `unit` is expected — `~noarg(mes("a"))` and `return(mes("a"))`
// in a script without a return value compile.
func TestProbe_NothingAndUnitAreOneType(t *testing.T) {
	checkValueProbes(t, []valueProbe{
		// every type takes a `nothing`: goscape refused these
		{label, `def_int $x = @l;`, nil, `41:5 | 34:1 | 21:0`},                                                                 // ln-decl-00
		{label, `def_string $s = @l;`, nil, `41:5 | 36:0 | 21:0`},                                                              // ln-decl-01
		{label, `def_obj $o = @l;`, nil, `41:5 | 34:1 | 21:0`},                                                                 // ln-decl-02
		{label, `def_boolean $b = @l;`, nil, `41:5 | 34:1 | 21:0`},                                                             // ln-decl-03
		{label, `$i = @l;`, nil, `41:5 | 34:0 | 21:0`},                                                                         // ln-asg-00
		{label, `mes(@l);`, nil, `41:5 | 2066:0 | 21:0`},                                                                       // ln-cmd-00
		{label, `p_delay(@l);`, nil, `41:5 | 2073:0 | 21:0`},                                                                   // ln-cmd-01
		{label, `mes(tostring(@l));`, nil, `41:5 | 4505:0 | 2066:0 | 21:0`},                                                    // ln-cmd-08
		{label, `def_int $x = coordx(@l);`, nil, `41:5 | 1000:0 | 34:1 | 21:0`},                                                // ln-cmd-10
		{label, `~foo(@l);`, nil, `41:5 | 40:1 | 38:0 | 21:0`},                                                                 // ln-proc-00
		{label, `@l1(@l);`, nil, `41:5 | 41:6 | 21:0`},                                                                         // ln-jarg-00
		{label, `def_int $x = calc(@l + 1);`, nil, `41:5 | 0:1 | 4600:0 | 34:1 | 21:0`},                                        // ln-calc-00
		{label, `def_int $x = calc(1 + @l);`, nil, `0:1 | 41:5 | 4600:0 | 34:1 | 21:0`},                                        // ln-calc-01
		{label, `def_int $x = calc(@l);`, nil, `41:5 | 34:1 | 21:0`},                                                           // ln-calc-02
		{label, `def_int $x = calc(@l + @l);`, nil, `41:5 | 41:5 | 4600:0 | 34:1 | 21:0`},                                      // ln-calc-03
		{label, `def_int $x = calc((@l) * 2);`, nil, `41:5 | 0:2 | 4602:0 | 34:1 | 21:0`},                                      // ln-calc-04
		{label, `$i = calc(@l);`, nil, `41:5 | 34:0 | 21:0`},                                                                   // ln-calc-05
		{label, `mes("a<@l>");`, nil, `3:"a" | 41:5 | 37:2 | 2066:0 | 21:0`},                                                   // ln-str-00
		{label, `def_string $s = "<@l>";`, nil, `41:5 | 36:0 | 21:0`},                                                          // ln-str-01
		{label, `mes("<@l><@l>");`, nil, `41:5 | 41:5 | 37:2 | 2066:0 | 21:0`},                                                 // ln-str-02
		{label, "if (1 = @l) {\n    return;\n}", nil, `0:1 | 41:5 | 8:1 | 6:2 | 21:0 | 6:0 | 21:0`},                            // ln-cond-01
		{label, "if (1 > @l) {\n    return;\n}", nil, `0:1 | 41:5 | 10:1 | 6:2 | 21:0 | 6:0 | 21:0`},                           // ln-cond-04
		{label, "if (coins = @l) {\n    return;\n}", nil, `0:995 | 41:5 | 8:1 | 6:2 | 21:0 | 6:0 | 21:0`},                      // ln-objbr-05
		{label, "if (true = @l) {\n    return;\n}", nil, `0:1 | 41:5 | 8:1 | 6:2 | 21:0 | 6:0 | 21:0`},                         // ln-objbr-06
		{label, "if (null = @l) {\n    return;\n}", nil, `0:-1 | 41:5 | 8:1 | 6:2 | 21:0 | 6:0 | 21:0`},                        // ln-objbr-07
		{label, "if ($i = @l) {\n    return;\n}", nil, `33:0 | 41:5 | 8:1 | 6:2 | 21:0 | 6:0 | 21:0`},                          // ln-objbr-08
		{label, "if ($i ! @l) {\n    return;\n}", nil, `33:0 | 41:5 | 7:1 | 6:2 | 21:0 | 6:0 | 21:0`},                          // ln-objbr-09
		{label, "if ($i <= @l) {\n    return;\n}", nil, `33:0 | 41:5 | 31:1 | 6:2 | 21:0 | 6:0 | 21:0`},                        // ln-objbr-10
		{label, "switch_int (@l) {\n    case 1 : return;\n}", nil, `41:5 | 24:0 | 6:2 | 21:0 | 6:0 | 21:0 SWITCH{1->1}`},       // ln-sw-00
		{label, "switch_obj (@l) {\n    case coins : return;\n}", nil, `41:5 | 24:0 | 6:2 | 21:0 | 6:0 | 21:0 SWITCH{995->1}`}, // ln-sw-03
		{label, "def_int $a(5);\n$a(@l) = 1;", nil, `0:5 | 44:105 | 41:5 | 0:1 | 46:0 | 21:0`},                                 // ln-arr-00
		{label, "def_int $a(5);\n$i = $a(@l);", nil, `0:5 | 44:105 | 41:5 | 45:0 | 34:0 | 21:0`},                               // ln-arr-01
		{label, `def_int $a(@l);`, nil, `41:5 | 44:105 | 21:0`},                                                                // ln-arr-02
		{label, "def_int $a(5);\n$a(0) = @l;", nil, `0:5 | 44:105 | 0:0 | 41:5 | 46:0 | 21:0`},                                 // ln-arr-03
		{label, `walktrigger(@l);`, nil, `41:5 | 2095:0 | 21:0`},                                                               // ln-que-07
		{label, `def_int $x = @l1(1);`, nil, `0:1 | 41:6 | 34:1 | 21:0`},                                                       // ln1-00
		{label, `def_int $x = (@l);`, nil, `41:5 | 34:1 | 21:0`},                                                               // ln2-00
		{queue, `def_int $x = @l;`, nil, `41:5 | 34:1 | 21:0`},                                                                 // qn-decl-00
		{queue, `~foo(@l);`, nil, `41:5 | 40:1 | 38:0 | 21:0`},                                                                 // qn-proc-00
		// goscape added a mismatch of its own to these
		{label, `def_long $g = @l;`, []string{`2:1: ERROR: 'long' is not allowed to be declared as a type.`}, ``},                      // ln-decl-04
		{label, "if (@l = $nosuch) {\n    return;\n}", []string{`2:10: ERROR: '$nosuch' cannot be resolved to a local variable.`}, ``}, // ln-cond-11
		{label, "if (@l = \"a\") {\n    return;\n}", []string{`2:10: ERROR: 'a' could not be resolved to a symbol.`}, ``},              // ln-cond-12
		{label, `return($nosuch);`, []string{`2:8: ERROR: '$nosuch' cannot be resolved to a local variable.`}, ``},                     // l-unit-01
		{label, `return(~nosuch);`, []string{`2:8: ERROR: '~nosuch' cannot be resolved to a proc.`}, ``},                               // l-unit-09
		{proc, `return($nosuch);`, []string{`2:8: ERROR: '$nosuch' cannot be resolved to a local variable.`}, ``},                      // p-unit-01
		{queue, `return(~nosuch);`, []string{`2:8: ERROR: '~nosuch' cannot be resolved to a proc.`}, ``},                               // q-unit-09
		// and stopped these before the writer threw
		{labelLong, "if ($g = @l) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: LocalVariableSymbol(name=g, type=LONG)`}, ``}, // ln-longbr-00
		{labelLong, "if ($g < @l) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: LocalVariableSymbol(name=g, type=LONG)`}, ``}, // ln-longbr-01
		// the same before and after: a `nothing` among several values, or where none is expected
		{label, "def_int $j = 0;\n$i, $j = @l, 1;", nil, `0:0 | 34:1 | 41:5 | 0:1 | 34:1 | 34:0 | 21:0`},                                     // ln-asg-01
		{label, "def_int $j = 0;\n$i, $j = @l;", []string{`3:1: ERROR: Type mismatch: 'nothing' was given but 'int,int' was expected.`}, ``}, // ln-asg-03
		{label, "def_int $j = 0;\n$i, $j = @l, @l;", nil, `0:0 | 34:1 | 41:5 | 41:5 | 34:1 | 34:0 | 21:0`},                                   // ln-asg-04
		{label, `def_int $x = add(@l);`, []string{`2:14: ERROR: Type mismatch: 'nothing' was given but 'int,int' was expected.`}, ``},        // ln-cmd-05
		{label, `if_close(@l);`, []string{`2:1: ERROR: 'if_close' is expected to have no arguments but has 'nothing'.`}, ``},                 // ln-cmd-06
		{label, `~foo2(1, @l);`, nil, `0:1 | 41:5 | 40:2 | 38:0 | 21:0`},                                                                     // ln-proc-02
		{label, `~foo2(@l);`, []string{`2:1: ERROR: Type mismatch: 'nothing' was given but 'int,int' was expected.`}, ``},                    // ln-proc-03
		{label, `~noarg(@l);`, []string{`2:1: ERROR: '~noarg' is expected to have no arguments but has 'nothing'.`}, ``},                     // ln-proc-05
		{label, `~foo(@l, 1);`, []string{`2:1: ERROR: Type mismatch: 'nothing,int' was given but 'int' was expected.`}, ``},                  // ln-proc-06
		{label, `@l(@l);`, []string{`2:1: ERROR: '@l' is expected to have no arguments but has 'nothing'.`}, ``},                             // ln-jarg-01
		{label, `return(@l);`, nil, `41:5 | 21:0 | 21:0`},                                                                                    // ln-ret-00
		{label, `return(@l, 1);`, []string{`2:1: ERROR: Type mismatch: 'nothing,int' was given but 'unit' was expected.`}, ``},               // ln-ret-01
		{label, "if (@l = 1) {\n    return;\n}", []string{`2:8: ERROR: Operator '=' cannot be applied to 'nothing', 'int'.`}, ``},            // ln-cond-00
		{label, "if (@l = @l) {\n    return;\n}", nil, `41:5 | 41:5 | 8:1 | 6:2 | 21:0 | 6:0 | 21:0`},                                        // ln-cond-02
		{label, "if (@l < 1) {\n    return;\n}", []string{`2:8: ERROR: Operator '<' cannot be applied to 'nothing', 'int'.`}, ``},            // ln-cond-03
		{label, "if (@l ! null) {\n    return;\n}", nil, `41:5 | 0:-1 | 7:1 | 6:2 | 21:0 | 6:0 | 21:0`},                                      // ln-cond-05
		{label, "if (@l = mes(\"a\")) {\n    return;\n}", []string{`2:8: ERROR: Operator '=' cannot be applied to 'nothing', 'unit'.`}, ``},  // ln-cond-14
		{labelLong, "if (@l = $g) {\n    return;\n}", []string{`2:8: ERROR: Operator '=' cannot be applied to 'nothing', 'long'.`}, ``},      // ln-longbr-02
		{label, "switch_int ($i) {\n    case @l : return;\n}", []string{`3:10: ERROR: Switch case value is not a constant expression.`}, ``}, // ln-sw-01
		{label, `@l;`, nil, `41:5 | 21:0`}, // ln-stmt-00
		// the same before and after: a `unit` is given only where `unit` is expected
		{label, `def_int $x = mes("a");`, []string{`2:14: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``},                                                            // lu-decl-00
		{label, `$i = mes("a");`, []string{`2:1: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``},                                                                     // lu-asg-00
		{label, "def_int $j = 0;\n$i, $j = mes(\"a\"), 1;", []string{`3:1: ERROR: Type mismatch: 'unit,int' was given but 'int,int' was expected.`}, ``},                                     // lu-asg-01
		{label, `mes(mes("a"));`, []string{`2:1: ERROR: Type mismatch: '<unit>' was given but 'string' was expected.`}, ``},                                                                  // lu-cmd-00
		{label, `if_close(mes("a"));`, nil, `3:"a" | 2066:0 | 2035:0 | 21:0`},                                                                                                                // lu-cmd-06
		{label, `~foo(mes("a"));`, []string{`2:1: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``},                                                                    // lu-proc-00
		{label, `~noarg(mes("a"));`, nil, `3:"a" | 2066:0 | 40:3 | 21:0`},                                                                                                                    // lu-proc-05
		{label, `@l(mes("a"));`, nil, `3:"a" | 2066:0 | 41:5 | 21:0`},                                                                                                                        // lu-jarg-01
		{label, `def_int $x = calc(mes("a") + 1);`, []string{`2:28: ERROR: Operator '+' cannot be applied to 'unit', 'int'.`}, ``},                                                           // lu-calc-00
		{label, `def_int $x = calc(mes("a"));`, []string{`2:19: ERROR: Type mismatch: 'unit' was given but 'int' or 'long' was expected.`}, ``},                                              // lu-calc-02
		{label, `mes("a<mes("a")>");`, []string{`2:8: ERROR: Type mismatch: '<unit>' was given but 'string' was expected.`}, ``},                                                             // lu-str-00
		{label, `return(mes("a"));`, nil, `3:"a" | 2066:0 | 21:0 | 21:0`},                                                                                                                    // lu-ret-00
		{label, `return(mes("a"), 1);`, []string{`2:1: ERROR: Type mismatch: 'unit,int' was given but 'unit' was expected.`}, ``},                                                            // lu-ret-01
		{label, "if (mes(\"a\") = 1) {\n    return;\n}", []string{`2:14: ERROR: Operator '=' cannot be applied to 'unit', 'int'.`}, ``},                                                      // lu-cond-00
		{label, "if (mes(\"a\") = @l) {\n    return;\n}", []string{`2:14: ERROR: Operator '=' cannot be applied to 'unit', 'nothing'.`}, ``},                                                 // lu-cond-15
		{label, "switch_int (mes(\"a\")) {\n    case 1 : return;\n}", []string{`2:13: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``},                                // lu-sw-00
		{label, "def_int $a(5);\n$a(mes(\"a\")) = 1;", []string{`3:4: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``},                                                // lu-arr-00
		{proc, `def_int $x = mes("a");`, []string{`2:14: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``},                                                             // pu-decl-00
		{proc, `~noarg(mes("a"));`, nil, `3:"a" | 2066:0 | 40:3 | 21:0`},                                                                                                                     // pu-proc-05
		{proc, `return(mes("a"));`, nil, `3:"a" | 2066:0 | 21:0 | 21:0`},                                                                                                                     // pu-ret-00
		{label, `return(1);`, []string{`2:1: ERROR: Type mismatch: 'int' was given but 'unit' was expected.`}, ``},                                                                           // l-unit-00
		{label, `return(null);`, []string{`2:1: ERROR: Type mismatch: 'int' was given but 'unit' was expected.`}, ``},                                                                        // l-unit-02
		{label, `~noarg($nosuch);`, []string{`2:8: ERROR: '$nosuch' cannot be resolved to a local variable.`, `2:1: ERROR: '~noarg' is expected to have no arguments but has 'error'.`}, ``}, // l-unit-04
		{label, `~noarg(null);`, nil, `0:-1 | 40:3 | 21:0`},                                                                                                                                  // l-unit-05
		{label, `~noarg(1);`, []string{`2:1: ERROR: '~noarg' is expected to have no arguments but has 'int'.`}, ``},                                                                          // l-unit-06
	})
}

// TestProbe_StringBranchThrowsInTheJarsWords: two strings may not be
// compared ("Operator '=' cannot be applied to 'string', 'string'"), but a
// string on the left takes a `nothing` on the right, and then the code
// generator emits the branch for a string comparison — which the server's
// writer has no opcode for: `else -> error(opcode)` (BinaryScriptWriter.kt:
// 197), an IllegalStateException whose message is the opcode object's class
// and identity hash (written `@*`; it differs from run to run). goscape
// failed at the same place with "BinaryScriptWriter: unsupported branch
// opcode ObjBranchEquals".
func TestProbe_StringBranchThrowsInTheJarsWords(t *testing.T) {
	checkValueProbes(t, []valueProbe{
		{label, "if (\"a\" = @l) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$ObjBranchEquals@*`}, ``},                      // ln-cond-13
		{label, "if (\"a\" ! @l) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$ObjBranchNot@*`}, ``},                         // ln-objbr-00
		{label, "def_string $s = \"a\";\nif ($s = @l) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$ObjBranchEquals@*`}, ``}, // ln-objbr-01
		{label, "def_string $s = \"a\";\nif ($s ! @l) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$ObjBranchNot@*`}, ``},    // ln-objbr-02
		{label, "while (\"a\" = @l) {\n    $i = 1;\n}", []string{`throw: java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$ObjBranchEquals@*`}, ``},                   // ln-objbr-03
		{label, "if (\"a\" = @l | $i = 1) {\n    return;\n}", []string{`throw: java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$ObjBranchEquals@*`}, ``},             // ln-objbr-04
	})
}

// TestProbe_DumpOfAUnitAndALong: what the jar's `dump` says of an argument
// (serverscript DumpCommandHandler.typeCheck, read from its bytecode): a
// tuple is "Unable to dump multi-value types"; else a base type that is
// neither integer nor string is "Unable to debug '<type>' expressions."; else
// `unit` — an integer by base type, as every meta type is — is "Unable to
// debug expression with no return value.". goscape said nothing of a `unit`
// and gave a long the `unit` wording. (`dump` and `script` are in no
// commands.sym at this pin, so every call of them also draws "Custom command
// handler did not assign symbol.")
func TestProbe_DumpOfAUnitAndALong(t *testing.T) {
	checkValueProbes(t, []valueProbe{
		{label, "script(mes(\"a\"));\ndump(mes(\"a\"));", []string{`2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`, `3:6: ERROR: Unable to debug expression with no return value.`, `3:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``},                                                             // l-dbg-01
		{label, `dump(1, mes("a"), "a", $i);`, []string{`2:9: ERROR: Unable to debug expression with no return value.`, `2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``},                                                                                                                                                              // l-dbg-mix
		{label, "script(@l);\ndump(@l);", []string{`2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`, `3:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``},                                                                                                                                             // l-dbg-00
		{label, "script($nosuch);\ndump($nosuch);", []string{`2:8: ERROR: '$nosuch' cannot be resolved to a local variable.`, `2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`, `3:6: ERROR: '$nosuch' cannot be resolved to a local variable.`, `3:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``}, // l-dbg-02
		{label, "script(1);\ndump(1);", []string{`2:1: ERROR: Type mismatch: 'int' was given but 'unit' was expected.`, `2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`, `3:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``},                                                                        // l-dbg-03
		{label, "script();\ndump();", []string{`2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`, `3:1: ERROR: Type mismatch: '<unit>' was given but 'any...' was expected.`, `3:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``},                                                                     // l-dbg-04
		{labelLong, `dump($g);`, []string{`2:6: ERROR: Unable to debug 'long' expressions.`, `2:1: ERROR: Internal compiler error: Custom command handler did not assign symbol.`}, ``},                                                                                                                                                                                         // l-dbg-long
	})
}

// TestProbe_DbColumnThatIsNoColumn: the column argument of db_find,
// db_find_refine and db_getfield is checked against `dbcolumn<any>`, which a
// `nothing` passes (and an `error`, with its own diagnostic). What the jar
// does with a column whose type is then no dbcolumn: db_getfield's type check
// reports "Unable to extract type from argument." on it; db_find's code
// generator casts the type (DbFindCommandHandler.kt:43) and the compile ends
// in the ClassCastException. goscape compiled both to a command with the
// jump as its column.
func TestProbe_DbColumnThatIsNoColumn(t *testing.T) {
	checkValueProbes(t, []valueProbe{
		{label, `db_find(@l, 1);`, []string{`throw: java.lang.ClassCastException: class me.filby.neptune.runescript.compiler.type.MetaType$Nothing cannot be cast to class me.filby.neptune.serverscript.compiler.type.DbColumnType (me.filby.neptune.runescript.compiler.type.MetaType$Nothing and me.filby.neptune.serverscript.compiler.type.DbColumnType are in unnamed module of loader 'app')`}, ``},              // l-db0-00
		{label, `db_find_refine(@l, 1);`, []string{`throw: java.lang.ClassCastException: class me.filby.neptune.runescript.compiler.type.MetaType$Nothing cannot be cast to class me.filby.neptune.serverscript.compiler.type.DbColumnType (me.filby.neptune.runescript.compiler.type.MetaType$Nothing and me.filby.neptune.serverscript.compiler.type.DbColumnType are in unnamed module of loader 'app')`}, ``},       // l-dbf-01
		{label, `def_int $x = db_find(@l, 1);`, []string{`throw: java.lang.ClassCastException: class me.filby.neptune.runescript.compiler.type.MetaType$Nothing cannot be cast to class me.filby.neptune.serverscript.compiler.type.DbColumnType (me.filby.neptune.runescript.compiler.type.MetaType$Nothing and me.filby.neptune.serverscript.compiler.type.DbColumnType are in unnamed module of loader 'app')`}, ``}, // l-dbf-03
		{label, `db_find(@l, @l);`, []string{`throw: java.lang.ClassCastException: class me.filby.neptune.runescript.compiler.type.MetaType$Nothing cannot be cast to class me.filby.neptune.serverscript.compiler.type.DbColumnType (me.filby.neptune.runescript.compiler.type.MetaType$Nothing and me.filby.neptune.serverscript.compiler.type.DbColumnType are in unnamed module of loader 'app')`}, ``},             // l-dbf-04
		{label, `db_find(@l);`, []string{`2:1: ERROR: Type mismatch: 'nothing' was given but 'dbcolumn<any>,any' was expected.`}, ``},                                                                       // l-dbf-05
		{label, `db_find($nosuch, 1);`, []string{`2:9: ERROR: '$nosuch' cannot be resolved to a local variable.`}, ``},                                                                                      // l-db0-02
		{label, `def_int $x = db_getfield(db_findnext, @l, 0);`, []string{`2:39: ERROR: Unable to extract type from argument.`}, ``},                                                                        // l-db3-00
		{label, `def_int $x = db_getfield(@l, @l, @l);`, []string{`2:30: ERROR: Unable to extract type from argument.`}, ``},                                                                                // l-db3-03
		{label, `mes(db_getfield(db_findnext, @l, 0));`, []string{`2:30: ERROR: Unable to extract type from argument.`}, ``},                                                                                // l-db3-04
		{label, `def_int $x = db_getfield(db_findnext, $nosuch, 0);`, []string{`2:39: ERROR: '$nosuch' cannot be resolved to a local variable.`, `2:39: ERROR: Unable to extract type from argument.`}, ``}, // l-db3-02
		{label, `def_int $x = db_getfield(db_findnext, mes("a"), 0);`, []string{`2:14: ERROR: Type mismatch: 'dbrow,unit,int' was given but 'dbrow,dbcolumn<any>,int' was expected.`}, ``},                  // l-db3-01
	})
}

// TestProbe_DbFindWithCountHasNoHandler: the jar types three db commands by a
// handler — db_find, db_find_refine, db_getfield. db_find_with_count and
// db_find_refine_with_count have none: they are the plain commands engine.rs2
// declares, without parameters and without a value, so an argument is one too
// many and the call is a `unit`. goscape had registered the db_find handler
// for both and compiled `db_find_with_count(column, value)` to a command that
// returns the row count (the vectors q-l-dbf-00, -02 and r-dbfc-00 … -06).
func TestProbe_DbFindWithCountHasNoHandler(t *testing.T) {
	checkValueProbes(t, []valueProbe{
		{label, `db_find_with_count(@l, 1);`, []string{`2:1: ERROR: 'db_find_with_count' is expected to have no arguments but has 'nothing,int'.`}, ``},               // q-l-dbf-00
		{label, `db_find_refine_with_count(@l, 1);`, []string{`2:1: ERROR: 'db_find_refine_with_count' is expected to have no arguments but has 'nothing,int'.`}, ``}, // q-l-dbf-02
		{label, `db_find_with_count;`, nil, `7500:0 | 21:0`},                                                                                // r-dbfc-00
		{label, `db_find_refine_with_count();`, nil, `7507:0 | 21:0`},                                                                       // r-dbfc-03
		{label, `def_int $n = db_find_with_count;`, []string{`2:14: ERROR: Type mismatch: '<unit>' was given but 'int' was expected.`}, ``}, // r-dbfc-02
	})
}
