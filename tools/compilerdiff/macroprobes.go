package main

import (
	"fmt"
	"strings"
)

// macroProbes are the hand-written sources that have macro definitions: a
// source and, beside it, one or more `.macro` files (labels `r-md…`).
func macroProbes(add func(label, src string)) {
	// with adds a source with the given files beside it: name, text, name,
	// text, …
	with := func(src string, files ...string) string {
		var b strings.Builder
		b.WriteString(src)
		for i := 0; i < len(files); i += 2 {
			b.WriteString("+++ " + files[i] + "\n" + files[i+1])
		}
		return b.String()
	}
	// group adds numbered sources that share one macro file, m.macro.
	group := func(label, macros string, sources ...string) {
		for i, src := range sources {
			add(fmt.Sprintf("%s-%02d", label, i), with(src, "m.macro", macros))
		}
	}
	// defs adds numbered macro files for one source.
	defs := func(label, src string, files ...string) {
		for i, macros := range files {
			add(fmt.Sprintf("%s-%02d", label, i), with(src, "m.macro", macros))
		}
	}
	const (
		hello = "#define hello,\nmes(\"a\");\n#enddef\n"
		say   = "#define say, x\nmes(x);\n#enddef\n"
		two   = "#define two, x, y\nmes(x);\nmes(y);\n#enddef\n"
		one   = "#define one,\n1\n#enddef\n"
		bad   = "#define bad,\ndef_int $b = \"a\";\n#enddef\n"
		lines = "#define lines,\nmes(\"a\");\n\nmes(\"b\");\n// a comment\nmes(\"c\");\n#enddef\n"
	)

	// a use: with and without the `;` after it, with white space and line
	// ends before the `(` and the `;`
	group("md-use", hello+say+two+one+lines,
		"[proc,t]\n#hello;\n",
		"[proc,t]\n#hello\n",
		"[proc,t]\n#hello\nmes(\"b\");\n",
		"[proc,t]\n#hello ;\nmes(\"b\");\n",
		"[proc,t]\n#hello\n\n;\nmes(\"b\");\n",
		"[proc,t]\n#hello;;\n",
		"[proc,t]\n#hello #hello\n",
		"[proc,t]\n#hello#hello\n",
		"[proc,t]\n#hello;#hello;\n",
		"[proc,t]\n##hello\n",
		"[proc,t]\n#say(\"b\");\n",
		"[proc,t]\n#say (\"b\");\n",
		"[proc,t]\n#say\n\t(\"b\")\n\n;\nmes(\"c\");\n",
		"[proc,t]\n#say(\"b\")#say(\"c\")\n",
		"[proc,t]\n#two(\"b\", \"c\");\n",
		"[proc,t]\n#two(\n    \"b\",\n    \"c\"\n);\nmes(\"d\");\n",
		"[proc,t]\n#two(\"b, c\", \"d)\");\n",
		"[proc,t]\n#two(tostring(calc(1 + (2 * 3))), \"c\");\n",
		"[proc,t]\n#two(\"b\" /* , */, \"c\" // , \"d\"\n);\n",
		"[proc,t]\n#two(\"b<tostring(1)>\", \"c\");\n",
		"[proc,t]\n#two(\"b<\", \">c\");\n",
		"[proc,t]\n#two(\"\\\"\", \"\\\\\");\n",
		"[proc,t]\ndef_int $i = #one;\nmes(tostring($i));\n",
		"[proc,t]\ndef_int $i = #one\n;\nmes(tostring($i));\n",
		"[proc,t]\ndef_int $i = calc(#one + #one);\nmes(tostring($i));\n",
		"[proc,t]\n#lines\nmes(\"d\");\n",
		"[proc,t]\nmes(\"0\");\n#lines;\nmes(\"d\");\n#lines\n",
		"[proc,t]\nif (#one = 1) {\n    #hello\n}\n",
		"[proc,t]\nif (#one = 1) #hello else #say(\"b\");\n",
		"[proc,t]\nwhile (#one < 1) {\n    #lines\n}\n",
		"[proc,t](int $i)\nswitch_int ($i) {\n    case #one : #hello\n    case 2, 3 : #lines\n    case default : #say(\"z\")\n}\n",
		"[proc,t](int $i)(int)\nreturn(#one);\n",
		"[proc,t](int $i)(int)\nreturn (calc($i * #one));\n",
		"[proc,t]\ndef_intarray $a(#one);\n$a(0) = #one;\nmes(tostring($a(calc(#one - 1))));\n",
		"[proc,t]\ndef_int $i = 0;\n$i = #one;\n$i, $i = #one, #one;\n",
		"[proc,t]\n{\n    #hello\n    {\n        #lines\n    }\n}\n",
		"[proc,t]\nmes(tostring(#one));\nmes(\"<tostring(calc(#one + 1))>\");\n",
		"[proc,t]\n~u(#one);\n\n[proc,u](int $i)\n#hello\n",
		"[proc,t]\n@u(#one);\n\n[label,u](int $i)\n#hello\n",
	)

	// not a use: in a comment, a string, a string's expression, a char
	group("md-notuse", hello+one,
		"[proc,t]\n// #hello\nmes(\"b\");\n",
		"[proc,t]\n/* #hello\n#hello */\nmes(\"b\");\n",
		"[proc,t]\nmes(\"#hello\");\n",
		"[proc,t]\nmes(\"<tostring(#one)>\");\n",
		"[proc,t]\ndef_char $c = '#';\n#hello\n",
		"[proc,t]\nmes(\"a<b\");\n#hello\n",
		"[proc,t]\nmes(\"a<b\");\n#hello\nmes(\">\");\n#hello\n",
		"[proc,t]\nmes(\"it's\");\n#hello\n",
		"[proc,t]\ndef_char $c = '\"';\n#hello\n",
		"[proc,t]\nmes(\"a\\\"\");\n#hello\n",
		"[proc,t]\n# hello\n",
		"[proc,t]\n#\nhello\n",
		"[proc,t]\n#hello2\n",
		"[proc,t]\n#Hello\n",
		"[proc,t]\n#hello.x\n",
	)

	// in a script's header
	group("md-head", "#define name,\nt\n#enddef\n#define head,\n[proc,t]\n#enddef\n#define params,\n(int $i)\n#enddef\n#define type,\nint\n#enddef\n#define all,\n[proc,t](int $i)(int)\nreturn($i);\n#enddef\n#define trig, x\n[x,t]\n#enddef\n",
		"[proc,#name]\nmes(\"a\");\n",
		"#head\nmes(\"a\");\n",
		"#head;\nmes(\"a\");\n",
		"[proc,t]#params\nmes(tostring($i));\n",
		"[proc,t](#type $i)(#type)\nreturn($i);\n",
		"#all\n",
		"#all\n\n[proc,u]\n~t(1);\n",
		"[proc,u]\n~t(1);\n\n#all\n",
		"#trig(proc)\nmes(\"a\");\n",
		"#trig(label)\nmes(\"a\");\n",
		"[#name,t]\nmes(\"a\");\n",
		"[proc,t]\nmes(\"a\");\n\n[proc,#name]\nmes(\"b\");\n",
	)

	// arguments: how many, and what is one
	group("md-arity", hello+say+two,
		"[proc,t]\n#say;\n",
		"[proc,t]\n#say\nmes(\"b\");\n",
		"[proc,t]\n#say();\n",
		"[proc,t]\n#say(\"b\", \"c\");\n",
		"[proc,t]\n#two(\"b\");\n",
		"[proc,t]\n#two(\"b\",);\n",
		"[proc,t]\n#two(,\"c\");\n",
		"[proc,t]\n#two(,);\n",
		"[proc,t]\n#two();\n",
		"[proc,t]\n#two(\"b\", \"c\", \"d\");\n",
		"[proc,t]\n#hello();\n",
		"[proc,t]\n#hello(1);\n",
		"[proc,t]\n#hello (1);\n",
		"[proc,t]\n#hello\n(1);\n",
		"[proc,t]\n#say(\"b\";\n",
		"[proc,t]\n#say(\n",
		"[proc,t]\n#say(\"b);\nmes(\"c\");\n",
		"[proc,t]\n#say((\"b\");\n",
		"[proc,t]\n#say(\"b\"));\n",
		"[proc,t]\n#two(\"b\", \"c\"\nmes(\"d\");\n",
		"[proc,t]\n#say('(');\n",
		"[proc,t]\n#say(')');\n",
		"[proc,t]\n#say(\")\");\n",
		"[proc,t]\n#say(// )\n\"b\");\n",
		"[proc,t]\n#say(/* ) */ \"b\");\n",
		"[proc,t]\n#say(\"b\")(\"c\");\n",
		"[proc,t]\n#say(   \"b\"   );\n",
		"[proc,t]\n#say(\"b\"\n);\nmes(\"c\");\n",
	)

	// names: undefined, like a keyword, a type, a command; names with `+`,
	// `.` and `:`; digits
	group("md-name", "#define if,\nmes(\"if\");\n#enddef\n#define int,\nmes(\"int\");\n#enddef\n#define mes,\nmes(\"mes\");\n#enddef\n"+
		"#define define,\nmes(\"define\");\n#enddef\n#define 1,\nmes(\"1\");\n#enddef\n#define a.b,\nmes(\"a.b\");\n#enddef\n"+
		"#define a+b,\nmes(\"a+b\");\n#enddef\n#define a:b,\nmes(\"a:b\");\n#enddef\n#define a,\n1\n#enddef\n#define A,\n2\n#enddef\n#define _,\n3\n#enddef\n",
		"[proc,t]\n#if\n",
		"[proc,t]\n#int\n",
		"[proc,t]\n#mes\n",
		"[proc,t]\n#define\n",
		"[proc,t]\n#enddef\n",
		"[proc,t]\n#1\n",
		"[proc,t]\n#a.b\n",
		"[proc,t]\n#a+b\n",
		"[proc,t]\n#a:b\n",
		"[proc,t]\ndef_int $i = calc(#a + #A + #_);\n",
		"[proc,t]\ndef_int $i = calc(#a+#A);\n",
		"[proc,t]\ndef_int $i = calc(#a+1);\n",
		"[proc,t]\ndef_int $i = calc(#a +1);\n",
		"[proc,t]\ndef_int $i = calc(#a-1);\n",
		"[proc,t]\ndef_int $i = calc(#a.5);\n",
		"[proc,t]\n#nosuch\n",
		"[proc,t]\n#nosuch(1, 2);\nmes(\"b\");\n",
		"[proc,t]\n#if#nosuch#int\n",
		"[proc,t]\n#IF\n",
	)

	// what a definition is
	defs("md-def", "[proc,t]\n#m\nmes(\"z\");\n",
		"#define m,\nmes(\"a\");\n#enddef\n",
		"#define m\nmes(\"a\");\n#enddef\n",
		"#define m ,\nmes(\"a\");\n#enddef\n",
		"  #define   m  ,  \nmes(\"a\");\n  #enddef  \n",
		"\t#define\tm,\nmes(\"a\");\n\t#enddef\n",
		"#definem,\nmes(\"a\");\n#enddef\n",
		"#define m,\nmes(\"a\");\n#enddef // done\n",
		"#define m, // nothing\nmes(\"a\");\n#enddef\n",
		"#define m // , x\nmes(\"a\");\n#enddef\n",
		"#define m,\nmes(\"a\");\n#enddefx\n#enddef\n",
		"#define m,\nmes(\"a\");\n#enddef x\n",
		"#define m,\nmes(\"a\");\n#enddef;\n",
		"#define m,\nmes(\"a\");\n#enddef_\n",
		"#define m,\nmes(\"a\");\n#ENDDEF\n",
		"#DEFINE m,\nmes(\"a\");\n#enddef\n",
		"#define m,\nmes(\"a\");\n",
		"#define m,\n",
		"#enddef\n",
		"mes(\"x\");\n#enddef\n#define m,\nmes(\"a\");\n#enddef\n#enddef\n",
		"#define m,\n#enddef\n",
		"#define m,\n\n\n#enddef\n",
		"#define m,\n// only a comment\n#enddef\n",
		"#define m,\n/* only a comment */\n#enddef\n",
		"#define m,\nmes(\"a\");\n#enddef\n#define m,\nmes(\"b\");\n#enddef\n",
		"#define m,\nmes(\"a\");\n#define n,\nmes(\"b\");\n#enddef\n",
		"#define m,\nmes(\"a\");\n#define n,\nmes(\"b\");\n#enddef\n#enddef\n",
		"// macros\n\n#define m,\nmes(\"a\");\n#enddef\n\nsome text\n[proc,x]\n",
		"#define m,\r\nmes(\"a\");\r\nmes(\"b\");\r\n#enddef\r\n",
		"#define m,\rmes(\"a\");\r#enddef\n",
		"#define m,\nmes(\"a\");\rmes(\"b\");\n#enddef\n",
		"\ufeff#define m,\nmes(\"a\");\n#enddef\n",
		"\u00a0#define\u00a0m\u00a0,\nmes(\"a\");\n\u00a0#enddef\u00a0\n",
		"x #define m,\nmes(\"a\");\n#enddef\n",
		"#define m,\nmes(\"a\");\nx #enddef\n#enddef\n",
		"#define m,\nmes(\"a\"); #enddef\n#enddef\n",
		"#define m,\nmes(\"//\"); // #enddef\n#enddef\n",
		"#define m,\nmes(\"a\");\n// #enddef\n#enddef\n",
		"#define m,\nmes(\"a\");\n\"//\" #enddef\n",
		"#define m,\nmes(\"a\");\n'//' #enddef\n",
		"#define m,\nmes(\"a\");\n\\// #enddef\n#enddef\n",
		"#define m, \"//\nmes(\"a\");\n#enddef\n",
		"#define m,\nmes(\"a\");\n#enddef /\n",
		"#define m,\nmes(\"a\");\n#enddef //\n",
		"#define m,\nmes(\"a\");\n/\n#enddef\n",
		"#define m!,\nmes(\"a\");\n#enddef\n",
		"#define m n,\nmes(\"a\");\n#enddef\n",
		"#define ,\nmes(\"a\");\n#enddef\n",
		"#define m,,,\nmes(\"a\");\n#enddef\n",
		"#define m, , ,\nmes(\"a\");\n#enddef\n",
		"#define #m,\nmes(\"a\");\n#enddef\n",
		"",
		"\n",
	)

	// parameters: what is replaced in a body
	defs("md-param", "[proc,t]\ndef_int $x = 5;\ndef_string $s = \"s\";\n#m(7, \"b\");\n",
		"#define m, a, b\nmes(b);\n$x = a;\n#enddef\n",
		"#define m,a,b\nmes(b);\n$x = a;\n#enddef\n",
		"#define m, a , , b ,\nmes(b);\n$x = a;\n#enddef\n",
		"#define m, a, b\nmes(\"b\");\nmes(\"<tostring(a)>\");\n$x = a; // a b\n/* a b */\n#enddef\n",
		"#define m, x, s\nmes(s);\n$x = x;\n#enddef\n",
		"#define m, $x, $s\nmes($s);\n$x = $x;\n#enddef\n",
		"#define m, a, b\n$x = calc(a + 1);\n$x = calc(a+1);\n$x = calc(1+a);\n$x = calc(a +1);\n$x = calc(a- 1);\n#enddef\n",
		"#define m, a, a\nmes(a);\n#enddef\n",
		"#define m, a, b\nmes(b);\ndef_char $c = 'a';\n$x = a;\n#enddef\n",
		"#define m, a b, c\nmes(c);\n$x = a;\n#enddef\n",
		"#define m, mes, b\nmes(b);\n$x = mes;\n#enddef\n",
		"#define m, a, b\n$x = aa;\n#enddef\n",
		"#define m, a, b\n$x = a.b;\n#enddef\n",
		"#define m, a, b\n$x = a_;\n#enddef\n",
		"#define m, a, b\nmes(b)a;\n#enddef\n",
		"#define m, 7, b\n$x = 7;\nmes(b);\n#enddef\n",
		"#define m, a, b\nmes(\"x<b>y\");\nmes(\"x<\");\nmes(b);\n#enddef\n",
		"#define m, a, b\nmes(\"x<\");\nmes(\">\");\n$x = a;\n#enddef\n",
	)

	// a body: its lines on one line, its comments, uses of other macros,
	// recursion
	defs("md-body", "[proc,t]\nmes(\"0\");\n#m\nmes(\"z\");\n",
		"#define m,\nmes(\"a\");\nmes(\"b\");\n\n\nmes(\"c\");\n#enddef\n",
		"#define m,\nmes(\"a\"); // one\nmes(\"b\"); // two\n#enddef\n",
		"#define m,\nmes(\"a\"); /* one\ntwo */ mes(\"b\");\n#enddef\n",
		"#define m,\nmes(\"a\n b\");\n#enddef\n",
		"#define m,\nmes(\"//a\");\nmes(\"b\");\n#enddef\n",
		"#define m,\n#n\n#n;\n#enddef\n#define n,\nmes(\"n\");\n#enddef\n",
		"#define n,\nmes(\"n\");\n#enddef\n#define m,\n#n\n#n;\n#enddef\n",
		"#define m,\nmes(\"#n\"); // #n\n/* #n */\n#enddef\n#define n,\nmes(\"n\");\n#enddef\n",
		"#define m,\n#m\n#enddef\n",
		"#define m,\nmes(\"a\");\n#n\n#enddef\n#define n,\nmes(\"b\");\n  #m\n#enddef\n",
		"#define m,\n#n\n#enddef\n#define n,\n#o\n#enddef\n#define o,\n\n\n   #n #m\n#enddef\n",
		"#define m,\nmes(\"a\");\n#nosuch\n#enddef\n",
		"#define m,\nmes(\"a\");\n\n  #nosuch(1);\n#enddef\n",
		"#define m,\n#n(\"a\", \"b\");\n#n(\"c\");\n#n;\n#enddef\n#define n, x, y\nmes(x);\nmes(y);\n#enddef\n",
		"#define m,\n#n(#o)\n#enddef\n#define n, x\nmes(x);\n#enddef\n#define o,\n\"o\"\n#enddef\n",
		"#define m,\n#n(#m)\n#enddef\n#define n, x\nmes(\"n\");\nx\n#enddef\n",
		"#define m,\n#n(m)\n#enddef\n#define n, x\n#x\n#enddef\n",
		"#define m,\n#n(o)\n#enddef\n#define n, x\n#x\n#enddef\n#define o,\nmes(\"o\");\n#enddef\n",
		"#define m,\n#n(\n#enddef\n#define n, x\nmes(x);\n#enddef\n",
		"#define m,\n#n(1)\n#enddef\n#define n,\nmes(\"n\");\n#enddef\n",
		"#define m,\nmes(\"a\");\r\nmes(\"b\");\n#enddef\n",
		"#define m,\nmes(\"a<\n\");\nmes(\">b\");\n#enddef\n",
		"#define m,\ndef_char $c = '\n';\n#enddef\n",
		"#define m,\nmes(\"a\\\n\");\n#enddef\n",
		"#define m,\n}\n#enddef\n",
		"#define m,\nmes(\"a\");\n\n[proc,u]\nmes(\"u\");\n#enddef\n",
		"#define m,\n#\n#enddef\n",
		"#define m,\nmes(\"é😀\"); #nosuch\n#enddef\n",
	)

	// several macro files, and where they are
	add("md-files-00", with("[proc,t]\n#a\n#b\n", "a.macro", "#define a,\nmes(\"a\");\n#enddef\n", "b.macro", "#define b,\nmes(\"b\");\n#enddef\n"))
	add("md-files-01", with("[proc,t]\n#m\n", "a.macro", "#define m,\nmes(\"a\");\n#enddef\n", "b.macro", "\n#define m,\nmes(\"b\");\n#enddef\n"))
	add("md-files-02", with("[proc,t]\n#m\n", "b.macro", "\n#define m,\nmes(\"b\");\n#enddef\n", "a.macro", "#define m,\nmes(\"a\");\n#enddef\n"))
	add("md-files-03", with("[proc,t]\n#m\n", "sub/dir/z.macro", "#define m,\nmes(\"sub\");\n#enddef\n", "z.macro", "\n\n#define m,\nmes(\"top\");\n#enddef\n"))
	add("md-files-04", with("[proc,t]\n#m\n", "a/m.macro", "#define m,\n#n\n#enddef\n", "b/n.macro", "#define n,\nmes(\"n\");\n#enddef\n"))
	add("md-files-05", with("[proc,t]\n#m\n", "m.macro.txt", "#define m,\nmes(\"a\");\n#enddef\n"))
	add("md-files-06", with("[proc,t]\n#m\n", "m.MACRO", "#define m,\nmes(\"a\");\n#enddef\n"))
	add("md-files-07", with("[proc,t]\n#m\n", ".macro", "#define m,\nmes(\"a\");\n#enddef\n"))
	add("md-files-08", with("[proc,t]\n#m\n", "m.rs2.macro", "#define m,\nmes(\"a\");\n#enddef\n"))
	add("md-files-09", with("[proc,t]\nmes(\"a\");\n", "m.macro", "#define m,\n#nosuch\n#enddef\n#enddef\n", "n.macro", "#define n,\n"))
	add("md-files-10", with("[proc,t]\n#m\n", "a.macro", "#enddef\n", "b.macro", "#define m,\ndef_int $i = \"a\";\n#enddef\n", "c.macro", "#define m,\n#enddef\n"))
	add("md-files-11", with("[proc,t]\n#m\n", "zz/a.macro", "#define m,\nmes(\"zz\");\n#enddef\n", "aa/b.macro", "#define m,\nmes(\"aa\");\n#enddef\n"))

	// where a diagnostic is: inside an expansion, after one on its line,
	// below a use written over several lines; warnings; the other phases
	group("md-diag", bad+hello+say+two+lines+"#define warn,\ncalc(1 + 2);\n#enddef\n#define npc,\nnpc_say(\"a\");\n#enddef\n#define deep,\nmes(\"a\");\n#bad\n#enddef\n"+
		"#define late,\nmes(\"a\");\nmes(\"b\");\ndef_int $l = \"l\";\n#enddef\n#define syn,\nmes(\"a\"\n#enddef\n#define id, x\nx\n#enddef\n",
		"[proc,t]\n#bad\n",
		"[proc,t]\nmes(\"a\");\n    #bad\nmes(\"b\");\n",
		"[proc,t]\nmes(\"a\"); #bad mes(\"b\");\n",
		"[proc,t]\n#hello def_int $i = \"a\";\n",
		"[proc,t]\n#hello; def_int $i = \"a\";\n",
		"[proc,t]\n#hello\ndef_int $i = \"a\";\n",
		"[proc,t]\n#lines\ndef_int $i = \"a\";\n",
		"[proc,t]\n#two(\"b\",\n\n\"c\")\ndef_int $i = \"a\";\n",
		"[proc,t]\n#hello\n\n\n;\ndef_int $i = \"a\";\n",
		"[proc,t]\n#say(1);\n#say(\"a\");\n#say(null);\n",
		"[proc,t]\n#say(calc(\"a\" + 1));\n",
		"[proc,t]\n#two(\"a\", calc(\"a\" + 1));\n",
		"[proc,t]\n#id(def_int $i = \"a\";)\n",
		"[proc,t]\n#id(#bad)\n",
		"[proc,t]\n#id(  #id(   #bad))\n",
		"[proc,t]\n#deep\n",
		"[proc,t]\n#late\n",
		"[proc,t]\nmes(\"a\"); #late\n",
		"[proc,t]\n#warn\n",
		"[proc,t]\n#hello #warn #hello\ncalc(1 + 2);\n",
		"[proc,t]\n#warn\n#two(\"a\",\n\"b\")\n#warn\ncalc(3 + 4);\n",
		"[login,_]\n#npc\n",
		"[login,_]\n#hello #npc\n",
		"[login,_]\n#two(\"a\",\n\"b\")\nnpc_say(\"a\");\n",
		"[proc,t]\n#syn\n",
		"[proc,t]\n#hello #syn\n",
		"[proc,t]\n#hello )\n",
		"[proc,t]\n#two(\"a\",\n\"b\")\n)\n",
		"[proc,t]\n#bad #bad\n#bad\n",
		"[proc,t]\n#hello\n#nosuch\ndef_int $i = \"a\";\n",
		"[proc,t]\n#two(\"a\",\n\"b\")\n#nosuch\n#two(\"a\")\n",
		"[proc,t]\n\t#bad\n",
		"[proc,t]\nmes(\"é😀\"); #bad\n",
		"[proc,t]\n#say(\"é😀\") def_int $i = \"a\";\n",
		"[proc,t]\r\n#hello\r\n#bad\r\n",
		"[proc,t]\n#bad\r#bad\n",
	)

	// how deep macros nest: a chain of 2314, each using the next, is the
	// longest a fresh reference process compiles (one that has compiled
	// other sources takes more, so a longer one has no one answer)
	var chain strings.Builder
	const deep = 2314
	for k := range deep - 1 {
		fmt.Fprintf(&chain, "#define m%d,\n#m%d\n#enddef\n", k, k+1)
	}
	fmt.Fprintf(&chain, "#define m%d,\nmes(\"a\");\n#enddef\n", deep-1)
	add("md-deep-00", with("[proc,t]\n#m0\n", "m.macro", chain.String()))

	// the line table of a compiled script
	group("md-line", hello+two+lines+"#define block,\nif (1 = 1) {\n    mes(\"a\");\n} else {\n    mes(\"b\");\n}\n#enddef\n",
		"[proc,t]\n#lines\n#lines\nmes(\"z\");\n",
		"[proc,t]\n#two(\"a\",\n\"b\")\nmes(\"y\");\n\nmes(\"z\");\n",
		"[proc,t]\n#two(\n\n\n\"a\",\n\"b\"\n)\n\n;\nmes(\"y\");\n\n[proc,u]\nmes(\"z\");\n",
		"[proc,t]\n#block\nmes(\"z\");\n",
		"[proc,t]\nmes(\"a\"); #block mes(\"z\");\n#block\n",
		"[proc,t]\n#hello\n\n[proc,u]\n#two(\"a\",\n\"b\")\n\n[proc,v]\n#hello\n",
	)
}
