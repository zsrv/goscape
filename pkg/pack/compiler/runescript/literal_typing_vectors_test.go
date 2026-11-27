package runescript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
)

// TestLiteralTyping_ReferenceCompilerVectors: which small sources the
// compiler this pin bundles accepts. Every row was RUN through
// @lostcityrs/runescript 0.9.4 — Engine-TS e1dea19f's own
// tools/pack/Compiler.ts (runServerCompiler) under bun, on a content tree
// holding the reference's pack/*.pack name tables, engine.rs2, the constants
// below and the one source — next to `goscape-cli compile` on the same tree;
// "accept" is the reference exiting 0. Where both accept, the decoded scripts
// were compared instruction for instruction as well (not repeated here).
//
// goscape differed on 16 of the first 146 before this test: it rejected the
// four integer literals outside the int range and accepted nine sources the
// reference rejects (an int, boolean or symbol literal where a string or a
// boolean is wanted), resolved a name that is both an obj and a dbrow to the
// dbrow where no hint decides, accepted `0b101`, and accepted a switch key
// outside the int range.
//
// The symbols here are a cut of that tree's: bronze_axe is an obj and a
// dbrow, as in the 225 content.
func TestLiteralTyping_ReferenceCompilerVectors(t *testing.T) {
	cases := []struct {
		name, src string
		accept    bool
	}{
		{"int-5", "[proc,t]()(int)\nreturn(5);\n", true},
		{"int-neg", "[proc,t]()(int)\nreturn(-5);\n", true},
		{"int-max", "[proc,t]()(int)\nreturn(2147483647);\n", true},
		{"int-max+1", "[proc,t]()(int)\nreturn(2147483648);\n", true},
		{"int-min", "[proc,t]()(int)\nreturn(-2147483648);\n", true},
		{"int-min-1", "[proc,t]()(int)\nreturn(-2147483649);\n", true},
		{"int-huge", "[proc,t]()(int)\nreturn(99999999999);\n", true},
		{"int-hex", "[proc,t]()(int)\nreturn(0x7fffffff);\n", true},
		{"int-hex-ffffffff", "[proc,t]()(int)\nreturn(0xffffffff);\n", true},
		{"int-hex-upper", "[proc,t]()(int)\nreturn(0X1F);\n", true},
		{"int-hex-9digits", "[proc,t]()(int)\nreturn(0x100000000);\n", true},
		{"int-leading-zero", "[proc,t]()(int)\nreturn(007);\n", true},
		{"int-plus", "[proc,t]()(int)\nreturn(+5);\n", false},
		{"int-underscore", "[proc,t]()(int)\nreturn(1_000);\n", false},
		{"int-decimal", "[proc,t]()(int)\nreturn(1.5);\n", false},
		{"int-as-boolean", "[proc,t]()(boolean)\nreturn(1);\n", false},
		{"int0-as-boolean", "[proc,t]()(boolean)\nreturn(0);\n", false},
		{"int-as-string", "[proc,t]()(string)\nreturn(5);\n", false},
		{"int-as-obj", "[proc,t]()(obj)\nreturn(5);\n", false},
		{"int-as-coord", "[proc,t]()(coord)\nreturn(5);\n", false},
		{"int-as-char", "[proc,t]()(char)\nreturn(65);\n", false},
		{"int-def-boolean", "[proc,t]\ndef_boolean $b = 1;\n", false},
		{"int-arg-boolean", "[proc,t]\n~u(1);\n\n[proc,u](boolean $b)\n", false},
		{"int-cmp-boolean", "[proc,t](boolean $b)\nif ($b = 1) {\n  return;\n}\n", false},
		{"bool-true", "[proc,t]()(boolean)\nreturn(true);\n", true},
		{"bool-false", "[proc,t]()(boolean)\nreturn(false);\n", true},
		{"bool-as-int", "[proc,t]()(int)\nreturn(true);\n", false},
		{"bool-as-string", "[proc,t]()(string)\nreturn(true);\n", false},
		{"bool-def-int", "[proc,t]\ndef_int $i = false;\n", false},
		{"bool-cmp", "[proc,t](boolean $b)\nif ($b = true) {\n  return;\n}\n", true},
		{"bool-cmp-int", "[proc,t](int $i)\nif ($i = true) {\n  return;\n}\n", false},
		{"bool-calc", "[proc,t]()(int)\nreturn(calc(true + 1));\n", false},
		{"bool-upper", "[proc,t]()(boolean)\nreturn(TRUE);\n", false},
		{"str-plain", "[proc,t]()(string)\nreturn(\"hi\");\n", true},
		{"str-empty", "[proc,t]()(string)\nreturn(\"\");\n", true},
		{"str-tag", "[proc,t]()(string)\nreturn(\"a<br>b\");\n", true},
		{"str-interp-int", "[proc,t]()(string)\nreturn(\"x<5>y\");\n", false},
		{"str-escape-quote", "[proc,t]()(string)\nreturn(\"a\\\"b\");\n", true},
		{"str-escape-lt", "[proc,t]()(string)\nreturn(\"a\\<b\");\n", true},
		{"str-escape-backslash", "[proc,t]()(string)\nreturn(\"a\\\\b\");\n", true},
		{"str-as-int", "[proc,t]()(int)\nreturn(\"5\");\n", false},
		{"str-as-boolean", "[proc,t]()(boolean)\nreturn(\"true\");\n", false},
		{"str-as-obj", "[proc,t]()(obj)\nreturn(\"bronze_axe\");\n", true},
		{"str-def-int", "[proc,t]\ndef_int $i = \"5\";\n", false},
		{"char-lit", "[proc,t]()(char)\nreturn('a');\n", true},
		{"char-as-int", "[proc,t]()(int)\nreturn('a');\n", false},
		{"char-as-string", "[proc,t]()(string)\nreturn('a');\n", false},
		{"null-int", "[proc,t]()(int)\nreturn(null);\n", true},
		{"null-string", "[proc,t]()(string)\nreturn(null);\n", true},
		{"null-boolean", "[proc,t]()(boolean)\nreturn(null);\n", true},
		{"null-obj", "[proc,t]()(obj)\nreturn(null);\n", true},
		{"null-namedobj", "[proc,t]()(namedobj)\nreturn(null);\n", true},
		{"null-coord", "[proc,t]()(coord)\nreturn(null);\n", true},
		{"null-npc", "[proc,t]()(npc)\nreturn(null);\n", true},
		{"null-char", "[proc,t]()(char)\nreturn(null);\n", true},
		{"null-def-int", "[proc,t]\ndef_int $i = null;\n", true},
		{"null-def-string", "[proc,t]\ndef_string $s = null;\n", true},
		{"null-def-boolean", "[proc,t]\ndef_boolean $b = null;\n", true},
		{"null-arg-obj", "[proc,t]\n~u(null);\n\n[proc,u](obj $o)\n", true},
		{"null-arg-string", "[proc,t]\n~u(null);\n\n[proc,u](string $s)\n", true},
		{"null-cmp-int", "[proc,t](int $i)\nif ($i = null) {\n  return;\n}\n", true},
		{"null-cmp-obj", "[proc,t](obj $o)\nif ($o = null) {\n  return;\n}\n", true},
		{"null-calc", "[proc,t]()(int)\nreturn(calc(null + 1));\n", true},
		{"null-cmp-null", "[proc,t]\nif (null = null) {\n  return;\n}\n", true},
		{"null-upper", "[proc,t]()(int)\nreturn(NULL);\n", false},
		{"sym-obj", "[proc,t]()(obj)\nreturn(bronze_axe);\n", true},
		{"sym-namedobj", "[proc,t]()(namedobj)\nreturn(bronze_axe);\n", true},
		{"sym-obj-as-int", "[proc,t]()(int)\nreturn(bronze_axe);\n", false},
		{"sym-obj-as-string", "[proc,t]()(string)\nreturn(bronze_axe);\n", false},
		{"sym-obj-as-boolean", "[proc,t]()(boolean)\nreturn(bronze_axe);\n", false},
		{"sym-npc", "[proc,t]()(npc)\nreturn(man);\n", true},
		{"sym-npc-as-obj", "[proc,t]()(obj)\nreturn(man);\n", false},
		{"sym-inv", "[proc,t]()(inv)\nreturn(inv);\n", true},
		{"sym-inv-as-obj", "[proc,t]()(obj)\nreturn(bank);\n", false},
		{"sym-coord", "[proc,t]()(coord)\nreturn(0_50_50_22_22);\n", true},
		{"sym-coord-as-int", "[proc,t]()(int)\nreturn(0_50_50_22_22);\n", false},
		{"sym-coord-bad", "[proc,t]()(coord)\nreturn(4_50_50_22_22);\n", true},
		{"sym-coord-bad2", "[proc,t]()(coord)\nreturn(0_50_50_64_22);\n", true},
		{"sym-unknown", "[proc,t]()(obj)\nreturn(no_such_thing);\n", false},
		{"sym-unknown-int", "[proc,t]()(int)\nreturn(no_such_thing);\n", false},
		{"sym-def-obj", "[proc,t]\ndef_obj $o = bronze_axe;\n", true},
		{"sym-def-int", "[proc,t]\ndef_int $i = bronze_axe;\n", false},
		{"sym-def-namedobj-from-obj", "[proc,t](obj $o)\ndef_namedobj $n = $o;\n", false},
		{"sym-def-obj-from-namedobj", "[proc,t](namedobj $n)\ndef_obj $o = $n;\n", true},
		{"sym-arg-obj", "[proc,t]\n~u(bronze_axe);\n\n[proc,u](obj $o)\n", true},
		{"sym-arg-int", "[proc,t]\n~u(bronze_axe);\n\n[proc,u](int $i)\n", false},
		{"sym-arg-int-for-obj", "[proc,t]\n~u(1351);\n\n[proc,u](obj $o)\n", false},
		{"sym-cmp-obj", "[proc,t](obj $o)\nif ($o = bronze_axe) {\n  return;\n}\n", true},
		{"sym-cmp-int", "[proc,t](int $i)\nif ($i = bronze_axe) {\n  return;\n}\n", false},
		{"sym-cmp-obj-npc", "[proc,t](obj $o)\nif ($o = man) {\n  return;\n}\n", false},
		{"sym-cmp-lit-first", "[proc,t](obj $o)\nif (bronze_axe = $o) {\n  return;\n}\n", false},
		{"sym-cmp-two-lits", "[proc,t]\nif (bronze_axe = coins) {\n  return;\n}\n", true},
		{"sym-cmp-int-lits", "[proc,t]\nif (1 = 1) {\n  return;\n}\n", true},
		{"sym-calc", "[proc,t]()(int)\nreturn(calc(1 + bronze_axe));\n", false},
		{"sym-switch-obj", "[proc,t](obj $o)\nswitch_obj ($o) {\n  case bronze_axe, coins : return;\n  case default : return;\n}\n", true},
		{"sym-switch-int-obj", "[proc,t](int $i)\nswitch_int ($i) {\n  case bronze_axe : return;\n}\n", false},
		{"sym-switch-int", "[proc,t](int $i)\nswitch_int ($i) {\n  case 1, 2 : return;\n  case default : return;\n}\n", true},
		{"sym-switch-int-null", "[proc,t](int $i)\nswitch_int ($i) {\n  case null : return;\n}\n", true},
		{"sym-switch-obj-null", "[proc,t](obj $o)\nswitch_obj ($o) {\n  case null : return;\n}\n", true},
		{"sym-switch-obj-int", "[proc,t](obj $o)\nswitch_obj ($o) {\n  case 5 : return;\n}\n", false},
		{"sym-switch-bool", "[proc,t](boolean $b)\nswitch_boolean ($b) {\n  case true : return;\n  case false : return;\n}\n", false},
		{"sym-switch-string", "[proc,t](string $s)\nswitch_string ($s) {\n  case \"a\" : return;\n}\n", false},
		{"const-int", "[proc,t]()(int)\nreturn(^myconst);\n", true},
		{"const-int-as-string", "[proc,t]()(string)\nreturn(^myconst);\n", true},
		{"const-int-as-boolean", "[proc,t]()(boolean)\nreturn(^myconst);\n", false},
		{"const-str", "[proc,t]()(string)\nreturn(^mystr);\n", true},
		{"const-str-as-int", "[proc,t]()(int)\nreturn(^mystr);\n", false},
		{"const-obj", "[proc,t]()(obj)\nreturn(^myobj);\n", true},
		{"const-obj-as-int", "[proc,t]()(int)\nreturn(^myobj);\n", false},
		{"const-bool", "[proc,t]()(boolean)\nreturn(^mybool);\n", true},
		{"const-bool-as-int", "[proc,t]()(int)\nreturn(^mybool);\n", false},
		{"const-null-int", "[proc,t]()(int)\nreturn(^mynull);\n", true},
		{"const-null-obj", "[proc,t]()(obj)\nreturn(^mynull);\n", true},
		{"const-unknown", "[proc,t]()(int)\nreturn(^nosuch);\n", false},
		{"ret-two", "[proc,t]()(int, string)\nreturn(5, \"a\");\n", true},
		{"ret-two-swapped", "[proc,t]()(int, string)\nreturn(\"a\", 5);\n", false},
		{"ret-none-given", "[proc,t]()(int)\nreturn;\n", false},
		{"ret-extra", "[proc,t]\nreturn(5);\n", false},
		{"int-bin", "[proc,t]()(int)\nreturn(0b101);\n", false},
		{"int-neg-hex", "[proc,t]()(int)\nreturn(-0x1F);\n", false},
		{"int-20-digits", "[proc,t]()(int)\nreturn(12345678901234567890);\n", true},
		{"int-2p53+1", "[proc,t]()(int)\nreturn(9007199254740993);\n", true},
		{"int-40-digits", "[proc,t]()(int)\nreturn(1234567890123456789012345678901234567890);\n", true},
		{"int-hex-17", "[proc,t]()(int)\nreturn(0x1ffffffffffffffff);\n", true},
		{"int-neg-huge", "[proc,t]()(int)\nreturn(-99999999999);\n", true},
		{"int-hex-80000000", "[proc,t]()(int)\nreturn(0x80000000);\n", true},
		{"int-switch-big", "[proc,t](int $i)\nswitch_int ($i) {\n  case 4294967297 : return;\n  case 1 : return;\n}\n", false},
		{"int-const-big", "[proc,t]()(int)\nreturn(calc(2147483648 + 1));\n", true},
		{"int-mes-style", "[proc,t](string $s)\n~t(5);\n", false},
		{"int-arg-string-join", "[proc,t]()(string)\ndef_int $i = 5;\nreturn(\"<$i>\");\n", false},
		{"sym-unhinted-first", "[proc,t](obj $o)\nif (bronze_axe = $o) {\n  return;\n}\n", false},
		{"sym-unhinted-dbrow", "[proc,t](dbrow $r)\nif (bronze_axe = $r) {\n  return;\n}\n", false},
		{"sym-hinted-dbrow", "[proc,t](dbrow $r)\nif ($r = bronze_axe) {\n  return;\n}\n", true},
		{"sym-def-dbrow", "[proc,t]\ndef_dbrow $r = bronze_axe;\n", true},
		{"sym-ident-as-string-arg", "[proc,t]\n~u(bronze_axe);\n\n[proc,u](string $s)\n", false},
		{"sym-quoted-as-obj", "[proc,t]\ndef_obj $o = \"bronze_axe\";\n", true},
		{"bool-arg-string", "[proc,t]\n~u(true);\n\n[proc,u](string $s)\n", false},
		{"bool-join", "[proc,t]()(string)\nreturn(\"<true>\");\n", false},
		{"int-switch-hex-ffffffff", "[proc,t](int $i)\nswitch_int ($i) {\n  case 0xffffffff : return;\n}\n", false},
		{"int-switch-max+1", "[proc,t](int $i)\nswitch_int ($i) {\n  case 2147483648 : return;\n}\n", false},
		{"int-switch-min-1", "[proc,t](int $i)\nswitch_int ($i) {\n  case -2147483649 : return;\n}\n", false},
		{"int-switch-min", "[proc,t](int $i)\nswitch_int ($i) {\n  case -2147483648, 2147483647 : return;\n}\n", true},
		{"int-switch-const-big", "[proc,t](int $i)\nswitch_int ($i) {\n  case ^mybig : return;\n}\n", false},
		{"int-const-big-value", "[proc,t]()(int)\nreturn(^mybig);\n", true},
		{"int-bin-def", "[proc,t]\ndef_int $i = 0b1;\n", false},
	}
	symbols := func() map[string]*CompilerTypeInfo {
		return map[string]*CompilerTypeInfo{
			// one command with a pointer requirement: without any, the
			// compile stops before its writer, as the reference's does
			"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
			"runescript": {Map: map[string]string{"0": "[proc,t]", "1": "[proc,u]"}},
			"constant": {Map: map[string]string{
				"myconst": "5", "mystr": "hi", "myobj": "bronze_axe", "mybool": "true", "mynull": "null", "mybig": "4294967298",
			}},
			"npc":   {Map: map[string]string{"1": "man"}},
			"obj":   {Map: map[string]string{"995": "coins", "1351": "bronze_axe"}},
			"inv":   {Map: map[string]string{"93": "inv", "95": "bank"}},
			"dbrow": {Map: map[string]string{"914": "bronze_axe"}},
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tmp := t.TempDir()
			scripts := filepath.Join(tmp, "scripts")
			if err := os.MkdirAll(scripts, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scripts, "t.rs2"), []byte(c.src), 0o644); err != nil {
				t.Fatal(err)
			}
			err := Compile(Config{
				SourcePaths: []string{scripts},
				Symbols:     symbols(),
				// what compiler.ServerFeatures() sets for this pin
				Features: semantics.StrictFeatureLevel{
					DisableOverlayInterfaceProtection: true,
					DisableStaticLabelArgPropagation:  true,
					DisableLiteralHintConversion:      true,
				},
				Writer: WriterConfig{Jag: &JagWriterConfig{Output: filepath.Join(tmp, "pack")}},
			})
			if (err == nil) != c.accept {
				t.Errorf("accepted = %v, the reference: %v (err: %v)\n%s", err == nil, c.accept, err, c.src)
			}
		})
	}
}
