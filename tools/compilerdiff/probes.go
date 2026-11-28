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

	_ = group
	_ = foo
	return vs
}
