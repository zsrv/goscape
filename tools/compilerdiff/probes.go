package main

import (
	"fmt"

	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

// probes are the hand-written sources: questions the generated batches
// raised, each group written to pin one behaviour of the reference from
// several sides, and the questions earlier comparisons had only read an
// answer to. Their labels start with `r-`.
func probes() []vectors.Vector {
	var vs []vectors.Vector
	add := func(label, src string) {
		vs = append(vs, vectors.Vector{Label: "r-" + label, Src: src})
	}
	// group adds numbered sources: each body in a `[proc,t]` with the given
	// header tail, followed by `more`.
	group := func(label, head, more string, bodies ...string) {
		for i, body := range bodies {
			add(fmt.Sprintf("%s-%02d", label, i), "[proc,t]"+head+"\n"+body+"\n"+more)
		}
	}
	const foo = "\n[proc,foo](int $x)(int)\nreturn($x);\n"

	// a carriage return is not a line end: only a line feed is
	add("cr-00", "[proc,t]\rdef_int $x = \"a\";\n")
	add("cr-01", "[proc,t]\r\ndef_int $x = \"a\";\r\nfoo(1);\r\n")
	add("cr-02", "[proc,t]\n// a comment\rmes(\"a\");\nfoo(1);\n")
	add("cr-03", "[proc,t]\nmes(\"a\rb\");\n")
	add("cr-04", "[proc,t]\ndef_char $c = '\r';\n")
	add("cr-05", "[proc,t]\r\r\rfoo(1);\rfoo(2);\n")
	add("cr-06", "[proc,t]\n/* a\r comment */ foo(1);\n")
	add("cr-07", "[proc,t]\nmes(\"a\");\r[proc,u]\nfoo(1);\n")
	add("cr-08", "[proc,t]\n// a comment\r\nfoo(1);\n")
	add("cr-09", "[proc,t]\nmes(\"<tostring(1)\r>\");\nfoo(1);\n")
	add("cr-10", "[proc,t]\n\tfoo(1);\r\tfoo(2);\n")
	add("cr-11", "[proc,t]\n// a comment\rfoo(1);\nmes(\"a\");\n")

	// the pointer checker's four diagnostics name the pointer as util.format
	// prints the one-element array they are given
	add("ptr-00", "[login,_]\nnpc_say(\"a\");\n")
	add("ptr-01", "[opnpc1,hans]\nnpc_say(\"a\");\np_delay(0);\nnpc_say(\"b\");\n")
	add("ptr-02", "[login,_]\n~f;\n\n[proc,f]\nnpc_say(\"a\");\n")
	add("ptr-03", "[login,_]\n~f;\n\n[proc,f]\n~g;\n\n[proc,g]\nnpc_say(\"a\");\n")
	add("ptr-04", "[login,_]\n@l;\n\n[label,l]\nnpc_say(\"a\");\n")
	add("ptr-05", "[opnpc1,hans]\nif (npc_find(coord, hans, 5, 0) = true) {\n    npc_say(\"a\");\n}\n.npc_say(\"b\");\n")
	add("ptr-06", "[opnpc1,hans]\np_delay(0);\n~f;\n\n[proc,f]\nnpc_say(\"a\");\n")
	add("ptr-07", "[login,_]\nnpc_say(\"a\");\n.npc_say(\"b\");\nloc_del(1);\nobj_del;\n")
	add("ptr-08", "[ai_queue1,hans]\nmes(\"a\");\n%tradestatus = 1;\n")
	add("ptr-09", "[opnpc1,hans]\nqueue(q, 0);\n\n[queue,q]\nnpc_say(\"a\");\n")
	add("ptr-10", "[opnpc1,hans]\nif (p_finduid(uid) = true) {\n    npc_say(\"a\");\n}\np_delay(0);\nmes(\"a\");\n")
	add("ptr-11", "[opheldu,coins]\np_delay(0);\ndef_obj $o = last_useitem;\n")
	add("ptr-12", "[opheldu,coins]\n~f;\ndef_obj $o = last_useitem;\n\n[proc,f]\np_delay(0);\n")
	add("ptr-13", "[opnpc1,hans]\nnpc_huntall(coord, 5, 0);\np_delay(0);\nif (npc_huntnext = true) {\n    npc_say(\"a\");\n}\n")

	// which triggers take a global (`_`) or a category (`_name`) subject:
	// the component triggers take neither
	for i, trig := range []string{"if_button", "inv_button1", "if_button1", "inv_button2", "if_button2", "inv_button3", "if_button3", "inv_button4",
		"if_button4", "inv_button5", "if_button5", "inv_buttond", "if_buttond", "opheldt", "opnpct", "if_close", "opnpc1", "opheld1", "oploc1",
		"opobj1", "advancestat", "zone", "mapzone", "login", "queue", "ai_queue1", "walktrigger", "opplayer1", "tutorial", "proc"} {
		add(fmt.Sprintf("subj-%02d", 2*i), "["+trig+",_]\nmes(\"a\");\n")
		add(fmt.Sprintf("subj-%02d", 2*i+1), "["+trig+",_weapon_slash]\nmes(\"a\");\n")
	}

	// an array's index is checked without a type hint
	for i, index := range []string{"^myconst", "null", "coins", "true", `"x"`, "calc(1 + 1)", "$i", "~foo(1)", "5", "0x1F", "^mystr", "^nosuch",
		"foo", "'a'", "0_50_50_0_0", "map_clock", "(^myconst)", "calc(^myconst)", "^mybig"} {
		add(fmt.Sprintf("idx-%02d", 2*i), "[proc,t](int $i)\ndef_int $a(5);\n$a("+index+") = 1;\n"+foo)
		add(fmt.Sprintf("idx-%02d", 2*i+1), "[proc,t](int $i)(int)\ndef_int $a(5);\nreturn($a("+index+"));\n"+foo)
	}
	add("idx-size-00", "[proc,t]\ndef_int $a(^myconst);\n")
	add("idx-size-01", "[proc,t]\ndef_int $a(null);\n")
	add("idx-size-02", "[proc,t]\ndef_int $a(coins);\n")
	add("idx-param", "[proc,t](intarray $a)(int)\nreturn($a(^myconst));\n")

	_ = group
	_ = foo
	return vs
}
