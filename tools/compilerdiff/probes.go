package main

import (
	"fmt"
	"strings"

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

	// `name*(…)`: a call with a second argument list, or a multiplication —
	// the forms on which ANTLR's prediction and a parenthesis count could part
	star := []string{"foo*(1,)(3)", "foo*(1, 2)", "foo*()", "foo*(1 2)(3)", "foo*(foo*(1))(2)", "foo*(foo*(1)(2))(3)", "foo*((1))(2)",
		"foo*(1)(2)(3)", "foo*(1)", "foo*(1) + 2", "foo*(foo*(foo*(1)))(2)", "foo*(calc(1 + 2))(3)", "foo*(1,", "foo*(", "foo*", "foo*(1))",
		"foo*((1)", "foo*(1)()", "foo*()()", "foo*(~foo(1))(2)", "foo*(\"a\")(2)", "foo*(1 + 2)(3)", "foo*(1 * 2)(3)", "foo * (1)(2)",
		"foo*(1) (2)", "$i*(1)(2)", "~foo*(1)(2)", "5*(1)(2)", "true*(1)(2)", "null*(1)", "foo*(1)*(2)", "foo*(1)(2)*(3)(4)", "foo*(1, 2)(3, 4)",
		"foo*(foo*(1), 2)(3)", "foo*(foo*(1) 2)(3)", "(foo)*(1)(2)", "foo*(1)(", "foo*(1)(2", "foo*[1](2)", "foo*(%tradestatus)(2)"}
	for i, e := range star {
		add(fmt.Sprintf("star-st-%02d", i), "[proc,t](int $i)\n"+e+";\n"+foo)
		add(fmt.Sprintf("star-calc-%02d", i), "[proc,t](int $i)\ndef_int $x = calc("+e+");\n"+foo)
		add(fmt.Sprintf("star-arg-%02d", i), "[proc,t](int $i)\nmes(tostring("+e+"));\n"+foo)
		add(fmt.Sprintf("star-if-%02d", i), "[proc,t](int $i)\nif ("+e+" = 1) {\n    return;\n}\n"+foo)
	}
	add("star-queue-00", "[proc,t]\nqueue*(q, 1)(2);\n\n[queue,q](int $a)\n")
	add("star-queue-01", "[proc,t]\nqueue*(q, 1);\n\n[queue,q](int $a)\n")
	add("star-queue-02", "[proc,t]\nqueue*(q, 1)();\n\n[queue,q]\n")
	add("star-queue-03", "[proc,t]\n.weakqueue*(q, calc(1 * (2)))(calc(3 * (4)));\n\n[queue,q](int $a)\n")

	// where a file's first syntax error is: the first token the grammar
	// cannot take, with the lexer's errors in the order an on-demand lexer
	// reports them
	group("syn", "(int $i)", foo,
		"$i,, $i = 159, 1;", "$i, $= i foo(1);", "switch_npc () {\n    case default :\n}", "def_dbrow ;$i = null;", "%tradestatus = 13;@\n",
		"foo(1)\n", "if ($i = 1) {\n    return;\n", "$i = uid\"\nmes(\"a\");", "mes(\"You open the cage\")\"\nmes(\"The x\");", "mes(\"abc\nmes(\"a\");",
		"foo*#x(1)(2);", "$i = ;", "$i = 1", "$i = 1 2;", "$i = (1;", "$i = 1);", "if ($i) return;", "if $i = 1 { }", "while () { }", "return(;",
		"return 1;", "def_int = 1;", "def_int $ = 1;", "def_int $x 1;", "def_int $x(;", "$i() = 1;", "$i(1 = 1;", "foo(1,);", "foo(,1);", "foo(1 1);",
		"~foo(;", "@foo(1;", "calc(1 +);", "$i = calc(1 + + 2);", "$i = calc();", "$i = calc(1 2);", "case 1 : return;", "else { }", "{ ", "}",
		"switch_int ($i) { case : }", "switch_int ($i) { case 1 return; }", "switch_int ($i) { default : }", "switch_int ($i) case 1 : ;", "switch_int $i { }",
		"mes(\"a<\");", "mes(\"a<$i\");", "mes(\"a<$i\n\");", "mes(\"<col=\");", "mes(\"a\\\");", "mes('ab');", "mes('');", "$i = 1 = 2;", "$i, = 1;",
		", $i = 1;", "%tradestatus, = 1;", "$i $i = 1;", "if ($i = 1) { } else", "if ($i = 1) else { }", "if (($i = 1) { }", "if ($i = 1)) { }",
		"if ($i = ) { }", "if ($i < > 1) { }", "if ($i = 1 &) { }", "if (& $i = 1) { }", "while ($i < 5 { }", "[proc,", "[proc,u", "[proc,u](", "[,u]",
		"[proc u]", "[proc,u]]", "[[proc,u]", "[proc,u](int)", "[proc,u](int $a,)", "[proc,u](int $a)(int,)", "[proc,u](int $a int $b)", "[proc,u*]",
		"[proc,u*](int $a)", "[proc,u v]", "[proc,]", "[proc]", "()", "();", "(1);", "((1));", "1;", "\"a\";", "\"a\"", "^myconst;", "%tradestatus;",
		"$i;", "$i", "~foo;", "~foo", "@foo", "~;", "@;", "$;", "%;", "^;", "calc;", "calc(1);", "if;", "while;", "return", "return(1)", "default;",
		"true;", "null", "0x;", "0x1F;", "0b2;", "1_2_3;", "1_2_3_4_5;", "1_2_3_4;", "intarray;", "def_int;", "switch_int;", "switch_;", "def_;", ".;", "..;",
		".foo(1);", "foo.bar;", ":;", "+;", "-;", "- 1;", "-1;", "--1;", "*;", "/;", "<;", ">;", "<=;", ">=;", "=;", "!;", "&;", "|;", "?;", "`;", "\\;")
	add("syn-eof-00", "[proc,t]\nfoo(1)\n\n")
	add("syn-eof-01", "[proc,t]\nfoo(1)\n\n\n\n")
	add("syn-eof-02", "[proc,t]\nfoo(1)\n   \n")
	add("syn-eof-03", "[proc,t]\nfoo(1)\n// a comment\n")
	add("syn-eof-04", "[proc,t]\nfoo(1)\n/* a\n   comment */\n")
	add("syn-eof-05", "[proc,t]\nif ($i = 1) {\n\n\n")
	add("syn-eof-06", "[proc,t]\nmes(\"a\n\n")
	add("syn-eof-07", "[proc,t]\nmes(\"a<\n\n")
	add("syn-eof-08", "[proc,t]\n/* open\n\n")
	add("syn-eof-09", "\n\n")
	add("syn-eof-10", "// only a comment\n")
	add("syn-eof-11", "mes(\"a\");\n")

	// the macro pass: `#name` outside comments, strings and chars — as the
	// pass, not the lexer, sees them
	group("mac", "(int $i)", foo,
		"#foo;", "foo(#x);", "# foo;", "#;", "// #foo\nfoo(1);", "/* #foo */ foo(1);", "mes(\"#foo\");", "mes(\"<#foo>\");", "def_char $c = '#';",
		"mes(\"a<b\");\n#foo;", "mes(\"a<b\");\n#foo;\nmes(\">\");\n#bar;", "#foo(1, 2);", "#foo #bar;", "#1;", "#+;", "#a.b:c+d;", "#é;",
		"mes(\"é\"); #foo;", "mes(\"\U0001F600\"); #foo;", "\t#foo;", "foo(1);\r#foo;", "foo(1);\r\n#foo;\r\n", "mes(\"a\\\"#x\");",
		"mes(\"a\");#foo", "$i = #foo;", "if (#foo = 1) { }", "#foo\n#bar\n#baz", "'#foo;", "def_char $c = 'a'#foo;", "mes(\"a\n#foo\");\n#bar;",
		"/* #a\n#b */\n#c;", "//\r#foo;\n#bar;", "#foo*(1)(2);", "foo(1); // #x\n", "mes(\"100# sure\");", "#", "#\n", "##foo;", "#_;", "x#y;")
	add("mac-hdr-00", "[proc,#t]\n")
	add("mac-hdr-01", "#x\n[proc,t]\n")
	add("mac-hdr-02", "[proc,t](int #x)\n")
	add("mac-crlf-00", "[proc,t]\r\nmes(\"a\r\nb\");\r\n#x;\r\n")
	add("mac-crlf-01", "[proc,t]\r\nmes(\"a\");\r\nfoo(1);\r\n// #\r\n")
	add("mac-crlf-02", "[proc,t]\r\nmes(\"a<\r\n\");\r\n// #\r\n")

	// what the lexer makes of a char literal that is none, and of a block
	// comment that never ends
	group("lex", "(int $i)", foo,
		"def_char $c = ''a;", "def_char $c = '';", "def_char $c = 'ab';", "def_char $c = 'a;", `def_char $c = '\x';`, `def_char $c = '\\x;`,
		`def_char $c = '\'x;`, "def_char $c = '\nfoo(1);", "def_char $c = 'a'b';", "def_char $c = '''';", "def_char $c = 'é;", `def_char $c = '\';`,
		"mes(\"a\"); /* never closed\nfoo(1);", "$i = calc(1 /* 2);", "$i = calc(1 /* 2 */ + 3);", "/*/ foo(1);", "/**/ foo(1);", "/* a */ /* b\nfoo(1);",
		"$i = calc(4 /*2);\n$i = calc(3 */ 1);", "foo(1); /*", "foo(1); '", `foo(1); '\`, "$i = 1 /", "$i = calc(1 / * 2);", "$i = calc(1 */ 2);",
		"def_char $c = 'a' ;'", "def_char $c = '\r';", "mes('a', 'b');", "mes('a, 'b');", "mes(\"it's\"); mes('s');")

	// the commands whose types the compiler works out from their arguments:
	// db commands with a column that is none, every arm of dump and script,
	// params and enums with arguments missing or of the wrong kind
	const two = "\n[proc,two]()(int, int)\nreturn(1, 2);\n\n[proc,none]\n"
	columns := []string{"levelup:stat", "foo", "coins", "5", "null", `"x"`, "$i", "levelup", "levelup_magic", "drop_table:drop", "drop_table:drop:0",
		"drop_table:drop:9", "levelup:nosuch", "^myconst", "~two", "true", "levelup:stat:0", ":", "levelup:", "calc(1 + 1)"}
	for i, col := range columns {
		add(fmt.Sprintf("db-get-%02d", i), "[proc,t](int $i)\ndef_int $x = db_getfield(levelup_magic, "+col+", 0);\n"+two)
		add(fmt.Sprintf("db-getst-%02d", i), "[proc,t](int $i)\ndb_getfield(levelup_magic, "+col+", 0);\n"+two)
		add(fmt.Sprintf("db-count-%02d", i), "[proc,t](int $i)\ndef_int $x = db_getfieldcount(levelup_magic, "+col+");\n"+two)
		add(fmt.Sprintf("db-find-%02d", i), "[proc,t](int $i)\ndb_find("+col+", 1);\n"+two)
		add(fmt.Sprintf("db-findc-%02d", i), "[proc,t](int $i)\ndef_int $x = db_find_with_count("+col+", magic);\n"+two)
		add(fmt.Sprintf("db-refine-%02d", i), "[proc,t](int $i)\ndb_find_refine("+col+", \"x\");\n"+two)
	}
	group("db-args", "(int $i)", two,
		"def_int $x = db_getfield;", "def_int $x = db_getfield();", "def_int $x = db_getfield(levelup_magic);", "def_int $x = db_getfield(levelup_magic, levelup:stat);",
		"def_int $x = db_getfield(levelup_magic, levelup:stat, 0, 1);", "def_int $x = db_getfield(foo, levelup:stat, 0);", "def_int $x = db_getfield(levelup_magic, levelup:stat, \"x\");",
		"def_int $x = db_getfield(null, levelup:stat, null);", "def_string $x = db_getfield(levelup_magic, levelup:stat, 0);", "$i, $i = db_getfield(levelup_magic, drop_table:drop, 0);",
		"db_find;", "db_find();", "db_find(levelup:stat);", "db_find(levelup:stat, 1, 2);", "db_find(levelup:stat, \"x\");", "db_find(levelup:stat, null);", "db_find(levelup:stat, ~two);",
		"db_find(drop_table:drop, 1);", "def_int $x = db_find(levelup:stat, magic);", "def_int $x = db_find_with_count;", "def_int $x = db_find_refine_with_count(foo, 1);",
		"db_find_with_count(levelup:stat, magic);", "def_int $x = db_getfieldcount(foo, foo);", "def_dbrow $r = db_findnext;", "def_int $x = db_listall_with_count(foo);")
	// dump and script with a declaration, which the content has for neither:
	// without one each ends in an error, and what they compile to is not seen
	for i, x := range []string{"$i", "$i, $s", "coord", "%tradestatus", "^true", "\"a<$s>b\"", "\"abc\"", "true", "0_50_50_0_0", "'a'", "stat(attack)",
		"last_slot", "calc($i + $i)", "($i)", "calc(($i * $i) - $i)", "coins", ".coord", "add($i, $i)", "tostring($i)", "~foo($i)", "add(~foo($i), $i)",
		"\"<tostring($i)>\"", "\"<tostring(~foo($i))>\"", "\"a<br>b\"", "$s, $i, coord", "$a($i)", "@l", "npc_name"} {
		add(fmt.Sprintf("dump-decl-%02d", i), "[command,dump]()(string)\n\n[proc,t](int $i, string $s)\ndef_int $a(5);\nmes(dump("+x+"));\n"+foo)
	}
	add("script-decl-00", "[command,script]()(string)\n\n[proc,t]\nmes(script);\n")
	add("script-decl-01", "[command,script]()(string)\n\n[proc,t](int $i)\ndef_string $s = \"in <script>\";\nmes($s);\n")
	add("script-decl-02", "[command,script]()(string)\n\n[opnpc1,_]\nmes(script);\n")
	add("script-decl-03", "[command,script]()(string)\n\n[proc,t]\nmes(script(1));\n")
	group("dump", "(int $i)", two,
		"mes(dump);", "mes(dump());", "mes(dump($i));", "mes(dump($i, $i));", "mes(dump(~two));", "mes(dump(~none));", "mes(dump(mes(\"a\")));", "mes(dump(null));",
		"mes(dump(foo));", "mes(dump(coins));", "mes(dump(\"a\"));", "mes(dump(\"a<tostring($i)>b\"));", "mes(dump(0x1F));", "mes(dump(0b11));", "mes(dump(-5));",
		"mes(dump(true));", "mes(dump('a'));", "mes(dump(0_50_50_0_0));", "mes(dump(calc(1 + 2 * $i)));", "mes(dump(calc((1 + 2) * $i)));", "mes(dump(^myconst));",
		"mes(dump(^mystr));", "mes(dump(%tradestatus));", "mes(dump(map_clock));", "mes(dump(map_clock()));", "mes(dump(tostring($i)));", "mes(dump(dump($i)));",
		"mes(dump(~two, $i));", "mes(dump($i, ~none));", "mes(dump(inv_total(inv, coins)));", "mes(dump(.inv_total(inv, coins)));", "mes(dump(($i)));",
		"mes(dump(enum(int, obj, cocktail_guide_title, 1)));", "mes(dump(oc_param(coins, broken)));", "dump($i);", "def_int $x = dump($i);", "def_string $s = dump;",
		"mes(dump($nosuch));", "mes(dump(1, \"a\", coins, true));", "mes(dump(queue(q, 1)));", "mes(dump(@l));", "mes(dump(~two()));", "mes(dump(struct_param(null, broken)));",
		"mes(dump(db_getfield(levelup_magic, levelup:stat, 0)));", "mes(dump(db_getfield(levelup_magic, drop_table:drop, 0)));", "mes(dump(uid));", "mes(dump(2147483648));",
		"mes(dump(calc(1 & 2 | 3)));", "mes(dump(calc(10 / 2 % 3 - 1)));", "mes(dump(add(1, 2)));", "mes(dump(\"<br><col=ff0000>x</col>\\\"\"));", "mes(dump(script));",
		"mes(script);", "mes(script());", "mes(script(1));", "def_int $x = script;", "script;", "mes(dump(.coord));", "mes(dump($i  ,  $i));", "mes(dump(/* c */ $i));")
	group("param", "(int $i)", two,
		"def_int $x = oc_param(coins, foo);", "def_int $x = oc_param(coins, coins);", "def_int $x = oc_param(coins);", "def_int $x = oc_param;", "def_int $x = oc_param();",
		"def_int $x = oc_param(coins, broken, 1);", "def_int $x = oc_param(foo, broken);", "def_int $x = oc_param(null, null);", "def_int $x = oc_param(5, 5);",
		"def_int $x = npc_param;", "def_int $x = npc_param(foo);", "def_int $x = npc_param(coins, broken);", "def_string $x = struct_param(foo, lose_cape_message);",
		"def_int $x = struct_param(lose_cape_message, lose_cape_message);", "def_int $x = lc_param(coins, broken);", "def_int $x = nc_param(~two, broken);",
		"def_int $x = obj_param($i);", "def_int $x = loc_param(\"x\");", "oc_param(coins, broken);", "def_obj $x = enum;", "def_obj $x = enum();", "def_obj $x = enum(int);",
		"def_obj $x = enum(int, obj);", "def_obj $x = enum(int, obj, cocktail_guide_title);", "def_obj $x = enum(int, obj, cocktail_guide_title, 1, 2);",
		"def_obj $x = enum(int, obj, foo, 1);", "def_obj $x = enum(1, 2, 3, 4);", "def_obj $x = enum(int, obj, cocktail_guide_title, ~two);", "enum(int, obj, cocktail_guide_title, 1);",
		"def_obj $x = enum(obj, int, cocktail_guide_title, coins);", "def_obj $x = enum(string, obj, cocktail_guide_title, \"a\");", "def_obj $x = enum(int, string, cocktail_guide_title, 1);")

	// a `nothing`-typed expression (a jump), a `unit`-typed one (a command
	// that returns nothing) and — a jump inside a proc — one left without a
	// type, in every position a value is expected: in a label, a proc and a
	// queue script
	const helpers = `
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
	ifc := func(c string) string { return "if (" + c + ") {\n    return;\n}" }
	templates := []struct {
		pos   string
		forms []string
	}{
		{"decl", []string{"def_int $x = X;", "def_string $s = X;", "def_obj $o = X;", "def_boolean $b = X;", "def_long $g = X;"}},
		{"asg", []string{"$i = X;", "def_int $j = 0;\n$i, $j = X, 1;", "def_int $j = 0;\n$i, $j = 1, X;", "def_int $j = 0;\n$i, $j = X;", "def_int $j = 0;\n$i, $j = X, X;"}},
		{"cmd", []string{"mes(X);", "p_delay(X);", "def_int $x = add(X, 1);", "def_int $x = add(1, X);", "def_int $x = add(X, X);", "def_int $x = add(X);", "if_close(X);",
			"def_int $x = map_clock(X);", "mes(tostring(X));", "def_int $x = inv_total(X, coins);", "def_int $x = coordx(X);"}},
		{"proc", []string{"~foo(X);", "~foo2(X, 1);", "~foo2(1, X);", "~foo2(X);", "~foo2(X, X);", "~noarg(X);", "~foo(X, 1);"}},
		{"jarg", []string{"@l1(X);", "@l(X);"}},
		{"calc", []string{"def_int $x = calc(X + 1);", "def_int $x = calc(1 + X);", "def_int $x = calc(X);", "def_int $x = calc(X + X);", "def_int $x = calc((X) * 2);", "$i = calc(X);"}},
		{"str", []string{"mes(\"a<X>\");", "def_string $s = \"<X>\";", "mes(\"<X><X>\");"}},
		{"ret", []string{"return(X);", "return(X, 1);", "return(1, X);", "return(X, X);"}},
		{"cond", []string{ifc("X = 1"), ifc("1 = X"), ifc("X = X"), ifc("X < 1"), ifc("1 > X"), ifc("X ! null"), ifc("X = true"), ifc("X"), ifc("X = 1 & $i = 2"),
			ifc("$i = 1 | X = 2"), "while (X = 1) {\n    $i = 1;\n}", ifc("X = $nosuch"), ifc("X = \"a\""), ifc("\"a\" = X"), ifc("X = mes(\"a\")"), ifc("X = @l"), ifc("$nosuch = X")}},
		{"sw", []string{"switch_int (X) {\n    case 1 : return;\n}", "switch_int ($i) {\n    case X : return;\n}",
			"switch_int ($i) {\n    case 1, X : return;\n    case default : return;\n}", "switch_obj (X) {\n    case coins : return;\n}"}},
		{"arr", []string{"def_int $a(5);\n$a(X) = 1;", "def_int $a(5);\n$i = $a(X);", "def_int $a(X);", "def_int $a(5);\n$a(0) = X;"}},
		{"enum", []string{"def_obj $o = enum(int, obj, cocktail_guide_title, X);", "def_obj $o = enum(int, obj, X, 1);", "def_obj $o = enum(X, obj, cocktail_guide_title, 1);",
			"def_obj $o = enum(int, X, cocktail_guide_title, 1);"}},
		{"param", []string{"def_int $x = oc_param(X, broken);", "def_int $x = oc_param(coins, X);", "def_int $x = nc_param(X, broken);", "def_int $x = lc_param(X, broken);",
			"def_int $x = struct_param(X, broken);", "def_int $x = npc_param(X);", "def_int $x = obj_param(X);"}},
		{"que", []string{"queue(qq, X, 1);", "queue(qq, 0, X);", "queue(X, 0, 1);", "longqueue(qq, 0, X, 0);", "softtimer(tt, X, 1);", "softtimer(tt, 1, X);", "softtimer(X, 1, 1);",
			"walktrigger(X);", "weakqueue*(qq, 0)(X);", "weakqueue*(q0, 0)(X);", "longqueue*(q0, 0, 0)(X);", "softtimer(t0, 1, X);"}},
		{"dbg", []string{"mes(dump(X));", "mes(dump(1, X));", "mes(script(X));", "dump(X);"}},
		{"db", []string{"def_int $x = db_getfield(X, levelup:stat, 0);", "def_int $x = db_getfield(levelup_magic, X, 0);", "def_int $x = db_getfield(levelup_magic, levelup:stat, X);",
			"db_find(X, 1);", "db_find(levelup:stat, X);", "def_int $x = db_getfieldcount(levelup_magic, X);"}},
		{"var", []string{"%tradestatus = X;", ifc("%tradestatus = X"), "$i, %tradestatus = X, X;"}},
		{"stmt", []string{"X;", "(X);", "((X));"}},
	}
	heads := map[string]string{"l": "[label,t](int $i)", "p": "[proc,t](int $i)", "q": "[queue,t](int $i)", "p1": "[proc,t](int $i)(int)", "p2": "[proc,t](int $i)(int, int)"}
	values := []struct{ name, text string }{{"n", "@l"}, {"u", "mes(\"a\")"}, {"n1", "@l1(1)"}, {"n2", "(@l)"}, {"u1", "~noarg"}, {"u2", "~noret(1)"}, {"u3", "(mes(\"a\"))"}, {"u4", "if_close"}}
	for _, h := range []string{"l", "p", "q"} {
		for vi, v := range values {
			for _, t := range templates {
				for n, form := range t.forms {
					if vi >= 2 && (h != "l" || n > 0) {
						continue // the other spellings of the two types: a label, the first form of each position
					}
					add(fmt.Sprintf("val-%s%s-%s-%02d", h, v.name, t.pos, n), heads[h]+"\n"+strings.ReplaceAll(form, "X", v.text)+"\n"+helpers)
				}
			}
		}
	}
	for _, h := range []string{"p1", "p2"} {
		for _, v := range values[:2] {
			for n, form := range templates[7].forms {
				add(fmt.Sprintf("val-%s%s-ret-%02d", h, v.name, n), heads[h]+"\n"+strings.ReplaceAll(form, "X", v.text)+"\n"+helpers)
			}
		}
	}
	// where `unit` is expected: a value, a name that does not resolve, nothing at all
	for _, h := range []string{"l", "p", "q"} {
		for n, st := range []string{"return(1);", "return($nosuch);", "return(null);", "return;", "~noarg($nosuch);", "~noarg(null);", "~noarg(1);", "if_close($nosuch);",
			"if_close(null);", "return(~nosuch);", "return(1, $nosuch);", "return(~noarg);", "return(mes(\"a\"));", "return(@l);", "return(@nosuch);", "return(());"} {
			add(fmt.Sprintf("val-%s-unit-%02d", h, n), heads[h]+"\n"+st+"\n"+helpers)
		}
	}
	// a string, an obj, a long compared with a jump: branches the server's writer has no opcode for
	for n, st := range []string{ifc("\"a\" ! @l"), "def_string $s = \"a\";\n" + ifc("$s = @l"), "while (\"a\" = @l) {\n    $i = 1;\n}", ifc("\"a\" = @l | $i = 1"), ifc("coins = @l"),
		ifc("true = @l"), ifc("null = @l"), ifc("$i = @l"), ifc("$i ! @l"), ifc("$i <= @l")} {
		add(fmt.Sprintf("val-ln-br-%02d", n), heads["l"]+"\n"+st+"\n"+helpers)
	}
	for n, st := range []string{ifc("$g = @l"), ifc("$g < @l"), ifc("@l = $g"), "dump($g);", "mes(dump($g));"} {
		add(fmt.Sprintf("val-ln-long-%02d", n), "[label,t](long $g)\n"+st+"\n"+helpers)
	}

	// the line table of statements written over several lines, and of
	// values that come from a constant (whose text is line 1 of its own)
	group("line", "(int $i)", helpers,
		"add(1,\n    2);", "calc(1 +\n    2);", "$i = calc(1 +\n    2 *\n    3);", "queue(qq, 0,\n    5);", "weakqueue*(qq, 0)(\n    5);", "softtimer(tt, 5,\n    6);",
		"queue(qq, 0, ^myconst);", "weakqueue*(qq, ^myconst)(^myconst);", "softtimer(tt, ^myconst, ^myconst);", "longqueue(qq, 0,\n    5,\n    0);",
		"mes(dump($i,\n    $i));", "mes(dump(^myconst));", "mes(dump(\n    $i));", "db_find(levelup:stat,\n    magic);", "db_find(levelup:unlocks_levels, ^myconst);",
		"$i = db_find_with_count(levelup:stat,\n    magic);", "mes(\"a<tostring(\n    $i)>b\");", "mes(\"<^mystr>\");", "~foo(\n    1);", "~foo2(1,\n    ^myconst);",
		"if ($i =\n    1) {\n    return;\n}", "if ($i = ^myconst) {\n    return;\n}", "while ($i <\n    5) {\n    $i = calc($i +\n        1);\n}",
		"switch_int ($i) {\n    case 1,\n        2 :\n        return;\n    case ^myconst : mes(\"a\");\n}", "$i, $i = 1,\n    2;", "def_int $x =\n    5;",
		"def_int $a(\n    5);", "def_int $a(5);\n$a(\n    1) = 2;", "return(\n    );", "inv_total(inv,\n    coins);", "map_clock\n;", "tostring(^myconst);",
		"def_obj $o = enum(int, obj, cocktail_guide_title,\n    1);", "def_int $x = oc_param(coins,\n    broken);", "mes(script);", "mes(\n    script);",
		"%tradestatus =\n    1;", "%tradestatus = ^myconst;", "mes(^mystr);\nmes(\"b\");", "def_string $s = ^mystr;\nmes($s);", "(add(1,\n    2));", "mes(tostring(\n    add(1,\n        2)));",
		"walktrigger(\n    xw);", "@l1(\n    1);", "@l1(^myconst);", "~noret(\n    ^myconst);", "if_close\n    ;", "p_delay(^myconst);\nmes(\"a\");")
	add("line-ret-00", "[proc,t]()(int, int)\nreturn(1,\n    2);\n")
	add("line-ret-01", "[proc,t]()(int)\nreturn(^myconst);\n")
	add("line-ret-02", "[proc,t]()(string)\nreturn(\"a<tostring(\n    1)>\");\n")
	add("line-hdr-00", "\n\n[proc,t]\n\n\nmes(\"a\");\n\n\n\n[proc,u]\nmes(\"b\");\n")

	// a `*` after a name inside parentheses: a parenthesized condition or
	// arithmetic is read to its end before anything inside it is decided
	group("star-grp", "(int $i)", foo,
		"if ((foo*bar) = 1) {\n    return;\n}", "if ((foo*(1)) = 1) {\n    return;\n}", "if ((foo*(1)(2)) = 1) {\n    return;\n}", "if (((foo*bar)) = 1) {\n    return;\n}",
		"if ($i = (foo*bar)) {\n    return;\n}", "if ($i = 1 & (foo*bar) = 2) {\n    return;\n}", "while ((foo*bar) < 5) {\n    $i = 1;\n}", "if ((foo*bar = 1)) {\n    return;\n}",
		"if ((foo* = 1)) {\n    return;\n}", "if ((foo*) = 1) {\n    return;\n}", "if ((foo*(1) + 2) = 1) {\n    return;\n}", "if ((null*(1)) = 1) {\n    return;\n}",
		"$i = calc((foo*bar));", "$i = calc((foo*(1)));", "$i = calc((foo*(1)(2)));", "$i = calc((foo*) + 1);", "$i = calc(1 + (foo*bar));", "$i = calc(((foo*(1))));",
		"$i = (foo*bar);", "$i = (foo*(1));", "$i = ((foo*bar));", "mes(tostring((foo*bar)));", "mes(tostring((foo*(1))));", "(foo*bar);", "((foo*(1)));",
		"if (foo((bar*baz)) = 1) {\n    return;\n}", "if ((foo(bar*baz)) = 1) {\n    return;\n}", "if ((foo(bar*(1))) = 1) {\n    return;\n}", "if (($i*2) = 1) {\n    return;\n}",
		"if ((foo*bar)) {\n    return;\n}", "if ((foo*bar) {\n    return;\n}", "if ((foo*", "if ((foo*bar", "$i = calc((foo*bar);", "$i = calc(foo*bar));",
		"if ((1 = foo*bar)) {\n    return;\n}", "if ((foo = 1) & (bar*baz = 2)) {\n    return;\n}", "if (((foo) *bar) = 1) {\n    return;\n}", "if ((\"a<foo*bar>\") = \"x\") {\n    return;\n}")
	// a zone's and a mapzone's subject, read with parseInt
	for i, subject := range []string{"0_46_55", "0_46:_55", "0_46_55x", "1_46_55", "0_300_55", "0_-1_55", "x_46_55", "0_x_55", "0__55", "0_46", "0_46_55_1", "00_046_055",
		"0_46_55_0_0", "0_46_55_8_16", "0_46_55_7_0", "0_46_55_64_0", "4_46_55_0_0", "0_46:_55_0_0", "0_46_55_x_0", "0_46_55_0_", "0_46_55_0", "-0_46_55_0_0", "0_4.6_55", "+0_46_55"} {
		add(fmt.Sprintf("zone-m-%02d", i), "[mapzone,"+subject+"]\nmes(\"a\");\n")
		add(fmt.Sprintf("zone-z-%02d", i), "[zone,"+subject+"]\nmes(\"a\");\n")
	}

	// a `*` after a name with no `(` behind it: a literal name still makes
	// it a call where nothing can be multiplied
	group("star-lit", "(int $i)", foo,
		"%tradestatus = null*\ndef_int $a(37);", "def_int $x = null*\nmes(\"a\");", "0_50_50_0_0* a block comment */", "$i = null* 5;", "$i = true*foo;",
		"$i = 0x1F*bar;", "$i = calc(null*5);", "$i = calc(true*foo);", "mes(tostring(null*bar));", "null*;", "null*)", "$i = null*;", "$i = null*);",
		"if (null*foo = 1) {\n}", "if ((null*foo) = 1) {\n}", "$i = foo* 5;", "$i = foo*bar;", "foo*;", "$i = 5*bar;", "$i = default*bar;", "$i = intarray*bar;",
		"$i = def_int*bar;", "$i = 0_50_50*bar;", "$i = null * \"a\";", "$i = null*$i;", "$i = null*~foo(1);", "$i = null*-5;", "$i = null*,;", "$i = null**foo;",
		"$i = calc(1 + null*);", "$i = calc(null*) ;", "return(null*foo);", "~foo(null*bar);", "mes(\"<null*bar>\");", "switch_int (null*bar) {\n}")

	// which error is printed first when the lexer and the parser both have
	// one: the parser's look past the offending token, the reach of its
	// predictions, the parentheses after switch_<type>
	group("ord", "(int $i)", foo,
		"switch_int (loc_ang*e) {\n    case 0 : return;\n}", "switch_char (' 'Z') {\n    case 'a' : return;\n}", "switch_int (foo bar) {\n    case 0 : return;\n}",
		"switch_int (1, 2) {\n    case 0 : return;\n}", "switch_int (1 2) {\n    case 0 : return;\n}", "switch_int ($i ` ) {\n    case 0 : return;\n}",
		"switch_int ($i) ` {\n    case 0 : return;\n}", "switch_int (foo*(1)) {\n    case 0 : return;\n}", "switch_int (foo*bar) {\n    case 0 : return;\n}",
		"switch_int ((foo*bar)) {\n    case 0 : return;\n}", "switch_int (calc(foo*bar)) {\n    case 0 : return;\n}", "switch_int (1) ;", "switch_int (1 ` 2);",
		".strongqueue*(\", sin_deg(163))();\nmes(\"a\");", "foo*(\"abc\n)(1);", "foo*(1, 'x)(2);", "foo*(`)(1);", "foo*(1)(`);", "foo*(1) `;", "foo*`(1)(2);",
		"mes(\"a\");\n/` Climb Up", "mes(\"a\");\n) `", "if ($i = 1) {\n}\n) `", "mes(\"a\");\n= '", "/` x", ") `", "mes(\"a\")\n` x", "mes(\"a\") ` ;",
		"mes(\"a\"); ` mes(\"b\")", "$i = 1 ` 2;", "$i = ` ;", "$i ` = 1;", "if ($i ` = 1) {\n}", "if ($i = 1 `) {\n}", "if (($i `) = 1) {\n}", "if (($i = 1 `)) {\n}",
		"$i = calc((1 `) + 2);", "$i = calc((1 + `) + 2);", "{\n    mes(\"a\");\n    ) `\n}", "switch_int ($i) {\n    case 1 : mes(\"a\");\n    ) `\n}",
		"switch_int ($i) {\n    ) `\n}", "return(1 `);", "return `;", "def_int $x ` = 1;", "def_int ` $x = 1;", "~foo(`);", "~foo `;", "@foo ` ;", "$i, ` $i = 1, 2;",
		"mes(\"a<`>\");", "mes(\"a<$i `>\");", "mes(\"a\" `);", "mes(` \"a\");", "foo(1,` 2);", "foo(1 `, 2);", "$i = foo*bar;", "$i = foo*(1);", "$i, $i = 1, foo*bar;")

	// more of the same: a token no statement begins with right after a
	// `case … :`, and a literal times a literal with star calls around it
	group("ord2", "(int $i)", helpers,
		"switch_int ($i) {\n    case default :\n        /` x\n}", "switch_int ($i) {\n    case 1 :\n        ) `\n}", "switch_int ($i) {\n    case 1 : ` )\n}",
		"switch_int ($i) {\n    case 1 :\n    case 2 :\n        = `\n}", "switch_int ($i) {\n    case 1 : mes(\"a\");\n    case 2 :\n        / `\n    case 3 :\n}",
		"weakqueue*(qq, 0)(1);\n$i = calc(0x84C7 * 0x3AB6);\nweakqueue*(qq, 0)(1);", "$i = calc(0x84C7 * 0x3AB6);", "weakqueue*(qq, 0)(calc(true * null));",
		"$i = calc(0x1 * 0x2 * 0x3);\nweakqueue*(qq, 0)(1);", "weakqueue*(qq, 0)(1);\n$i = calc(null * (1));", "weakqueue*(qq, 0)(1);\n$i = null * (1);",
		"weakqueue*(qq, 0)(1);\n$i = calc(0_1_2_3_4 * 2);")

	// a script's header: its parentheses are parameter list, return list or
	// a statement until one reading stops; its name may end in a `*`
	for i, h := range []string{"[proc,u](coord $c, int $a)(boolean\"\nmes(\"a\");", "[proc,u](int $a \"\nmes(\"a\");", "[proc,u](int \"\nmes(\"a\");",
		"[proc,u](\"\nmes(\"a\");", "[proc,u](boolean `\nmes(\"a\");", "[proc,u](int $a)(int `)\nmes(\"a\");", "[proc,u](int $a)(int, `)\nmes(\"a\");",
		"[proc,u](int $a, `)\nmes(\"a\");", "[proc,u](int $a)(5 `);\nmes(\"a\");", "[proc,u](5 `);\nmes(\"a\");", "[proc,u](foo `);\nmes(\"a\");",
		"[proc,u](foo*bar);\nmes(\"a\");", "[proc,u](int $a)(foo*bar);\nmes(\"a\");", "[proc,u*()\nmes(\"a\");", "[proc,u\n.weakqueue*(q, 1)();\n",
		"[proc,u v*(1)(2)\n", "[proc,u*](int $a)\nmes(\"a\");", "[proc,u*\nmes(\"a\");", "[proc,u*(1)(2)]\nmes(\"a\");", "[proc,u **]\nmes(\"a\");",
		"[proc,u](int $a `\nmes(\"a\");", "[proc,u](int $a)(`\nmes(\"a\");", "[proc,u](int $a)(\nmes(\"a\");", "[proc,u](int $a)(int\nmes(\"a\");"} {
		add(fmt.Sprintf("hdr-%02d", i), h+"\n[proc,foo](int $x)(int)\nreturn($x);\n")
	}

	// a literal the tree builder cannot read — at this pin a char literal of
	// a character outside the BMP, the one AstBuilder throw a source can
	// reach — beside a parser syntax error (the tree is not built: the file
	// is rejected for the syntax error) and beside a lexer error alone (the
	// tree is built: the throw stands)
	const bad = "def_char $c = '\U0001F600';"
	for i, body := range []string{
		bad,                                 // alone
		"foo(;\n" + bad,                     // a parser error before it
		bad + "\nfoo(;",                     // … after it
		"mes(\"a\"); `\n" + bad,             // a lexer error before it
		bad + "\nmes(\"a\"); `",             // … after it
		"foo(; `\n" + bad,                   // both before
		bad + "\nfoo(; `",                   // both after
		"mes(\"a\"); `\n" + bad + "\nfoo(;", // lexer before, parser after
		"foo(;\n" + bad + "\nmes(\"a\"); `", // parser before, lexer after
		bad + "\n" + "def_char $d = '\U0001D11E';", // two of them
		"def_char $d = '\U0001D11E';\n" + bad,
		"def_char $c = '\U0001F600;", // not closed: the lexer's
		"def_char $c = '\U0001F600' ';",
		"mes(\"a\\q\");\n" + bad, // a backslash the lexer refuses
		"#nosuch;\n" + bad,       // a macro error
		bad + "\n#nosuch;",
		"mes(\"a\"); // `\n" + bad, // no error at all: the backquote is in a comment
		"if ($i = '\U0001F600') {\n}",
		"if ($i = '\U0001F600' {\n}",
		"switch_char ('\U0001F600') {\n    case 'a' : return;\n}",
		"switch_char ('a') {\n    case '\U0001F600' : return;\n    case : return;\n}",
		"mes(\"<'\U0001F600'>\");",
		"mes(\"<'\U0001F600'\");",
		"$i = calc('\U0001F600' +);",
		"$i = calc('\U0001F600' + 1);",
		bad + "\nfoo*(1);", // the short-sighted star
		bad + "\nfoo*(1)(2);",
		bad + "\ndef_int;",    // valid syntax, a semantic error
		bad + "\n$i = \"x\";", // a type error
	} {
		add(fmt.Sprintf("tree-one-%02d", i), "[proc,t](int $i)\n"+body+"\n"+foo)
	}
	for i, pair := range [][2]string{
		{bad, "foo(;"}, {"foo(;", bad}, {bad, "mes(\"a\"); `"}, {"mes(\"a\"); `", bad}, {bad, "foo(; `"}, {"foo(; `", bad},
		{bad, "mes(\"a\");"}, {"mes(\"a\");", bad}, {bad, bad}, {bad, "#nosuch;"}, {"#nosuch;", bad}, {bad, "$i = \"x\";"},
	} {
		add(fmt.Sprintf("tree-two-%02d", i), "[proc,t](int $i)\n"+pair[0]+"\n\n[proc,u](int $i)\n"+pair[1]+"\n"+foo)
	}
	add("tree-hdr-00", "[proc,t](int $i)\n"+bad+"\n\n[proc,u\n")
	add("tree-hdr-01", "[proc,t\n"+bad+"\n")
	add("tree-hdr-02", bad+"\n[proc,t]\n")

	// an empty block — a case, a branch or a loop without statements — and
	// what the pointer checker sees behind it
	for i, body := range []string{
		"switch_int ($i) {\n    case 1 : mes(\"a\");\n    case 2 :\n}\nmes(\"b\");",
		"switch_int ($i) {\n    case 1 :\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case 1 : p_delay(0);\n    case 2 :\n}\ndef_obj $o = last_useitem;",
		"if ($i = 1) {\n}\nnpc_say(\"a\");",
		"while ($i = 1) {\n}\nnpc_say(\"a\");",
		"if ($i = 1) {\n} else {\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case default :\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case 1 :\n        switch_int ($i) {\n            case 2 :\n        }\n    case 3 :\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case 1 :\n}\np_delay(0);\ndef_obj $o = last_useitem;",
		"switch_int ($i) {\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case 1 :\n    case 2 :\n    case 3 : npc_say(\"a\");\n}",
		"switch_int ($i) {\n    case 1 : npc_say(\"a\");\n    case 2 :\n}",
		"{\n}\nnpc_say(\"a\");",
		"if ($i = 1) {\n    if ($i = 2) {\n    }\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case 1 :\n}",
		"switch_int ($i) {\n    case 1 : return;\n    case 2 :\n}\nnpc_say(\"a\");",
		"if (npc_find(coord, hans, 5, 0) = true) {\n}\nnpc_say(\"a\");",
		"if (npc_find(coord, hans, 5, 0) = false) {\n}\nnpc_say(\"a\");",
		"switch_int ($i) {\n    case 1 :\n}\n~f;",
		"switch_int ($i) {\n    case 1 : ;\n}\nnpc_say(\"a\");",
	} {
		for j, head := range []string{"[proc,t](int $i)", "[login,_]\ndef_int $i = 1;", "[opheldu,coins]\ndef_int $i = 1;"} {
			add(fmt.Sprintf("empty-%02d-%d", i, j), head+"\n"+body+"\n\n[proc,f]\nnpc_say(\"f\");\n")
		}
	}

	// a statement or an expression that stops while the parser still has two
	// readings of it in hand is reported without a look at the next token: the
	// `#` after the offending token is then the second error, else the first
	for i, start := range []string{
		"def_int", "def_int $x", "def_int $x(1)", "def_int $x(a*", "def_int*", "switch_int", "switch_int ($i)", "switch_int (a*(1)",
		"switch_int ($i) { case default", "switch_int ($i) { case null", "switch_int ($i) { case 1 : $x",
		"$", "$x", "$x(", "$x(1", "$x(1)", "$x(null", "$x(a*", "$x(a*(1)", "$x(null*", "$x(f(a*", "$x, $", "$x, $y", "$x, $y(1)", "%x", ".%x",
		"null", "mes(null", "mes(0x1f", "mes(a", "mes($", "mes($x", "def_int $x = null", "def_int $x = $", "$x = null*", "if (null", "if (a = $", "return (true",
	} {
		for j, token := range []string{"}", ")", "=", "(", ":", "1", "x", "+", "*", "return"} {
			add(fmt.Sprintf("open-%02d-%d", i, j), "[proc,t](int $i)\n"+start+" "+token+" #\n")
		}
	}

	// what the optimiser makes of a script (runescript 0.9.8): each source is
	// valid, or its diagnostics are those of the script as written
	const uses = "\n[proc,foo](int $x)(int)\nreturn($x);\n\n[proc,s](string $s)\nmes($s);\n\n[proc,none]\nmes(\"none\");\n"
	group("opt-math", "(int $i)", uses,
		"$i = calc(1 + 2 * 3);", "$i = calc(7 / 2);", "$i = calc(-7 / 2);", "$i = calc(-7 % 3);", "$i = calc(5 / 0);", "$i = calc(5 % 0);",
		"$i = calc(2147483647 + 1);", "$i = calc(-2147483648 - 1);", "$i = calc(65536 * 65536);", "$i = calc(2147483647 * 2147483647);",
		"$i = calc(6 & 3);", "$i = calc(6 | 1);", "$i = calc(1 + 2 + $i);", "$i = calc($i + 1 + 2);", "$i = calc($i + (1 + 2));", "$i = calc(0 * -5);",
		"$i = add(1, 2);", "$i = sub(1, 2);", "$i = multiply(3, 4);", "$i = divide(7, 2);", "$i = divide(7, 0);", "$i = modulo(-7, 4);", "$i = and(6, 3);", "$i = or(6, 1);",
		"$i = pow(2, 10);", "$i = pow(2, 40);", "$i = pow(2, -1);", "$i = pow(0, -1);", "$i = pow(-2, 31);", "$i = min(3, -4);", "$i = max(3, -4);", "$i = abs(-5);", "$i = abs(-2147483648);",
		"$i = scale(3, 4, 10);", "$i = scale(3, 0, 10);", "$i = scale(2147483647, 3, 2147483647);", "$i = scale($i, 4, 10);",
		"$i = coordx(0_50_51_3_4);", "$i = coordy(1_50_51_3_4);", "$i = coordz(0_50_51_3_4);", "$i = coordx(null);", "$i = coordx(movecoord(0_50_51_3_4, 1, 2, 3));",
		"$i = coordz(movecoord(0_50_51_3_4, -100, -1, 16000));", "$i = coordx(movecoord(0_50_51_3_4, $i, 0, 0));", "$i = bitcount(7);", "$i = addpercent(100, 10);",
		"if (calc(1 + 1) = 2) {\n    mes(\"a\");\n}", "if (1 = 1) {\n    mes(\"a\");\n}", "$i = ~foo(calc(1 + 1));", "mes(tostring(calc(1 + 1)));", "random(calc(10 - 5));")
	group("opt-text", "(string $a, int $i)", uses,
		"mes(append(\"a\", \"b\"));", "mes(append(append(\"a\", \"b\"), \"c\"));", "mes(append(append($a, \"b\"), \"c\"));", "mes(append(\"a\", append(\"b\", $a)));",
		"mes(append(append(append($a, \"b\"), \"c\"), \"d\"));", "mes(append($a, append(\"b\", \"c\")));", "mes(append(append(\"x\", $a), append(\"b\", \"c\")));", "mes(append(\"\", \"\"));",
		"mes(append(append(tostring($i), \"b\"), \"c\"));", "mes(append(append(~str, \"b\"), \"c\"));\n\n[proc,str]()(string)\nreturn(\"s\");",
		"mes(\"a <tostring($i)> b\");", "mes(\"a<tostring($i)>b<tostring(1)>c\");", "mes(\"a<^mystr>b\");", "mes(\"<^mystr><^mystr>\");", "mes(\"a<br>b\");", "mes(\"<$a><br>b\");", "mes(\"<$a>a<^mystr>b<$a>\");",
		"mes(\"a<col=ff0000>b\");", "mes(\"a<append(\"b\", \"c\")>d\");", "mes(\"\");", "mes(\"<append(\"\", \"\")>\");", "mes(append(\"a<tostring($i)>\", \"b\"));", "mes(append(\"\\\"\", \"\\\\\"));")
	group("opt-local", "(int $i)", uses,
		"def_int $x = 1;", "def_int $x = 1;\nmes(tostring($x));", "def_int $x = $i;\n$i = $x;", "def_int $x = 1;\n$x = 2;\nmes(tostring($x));", "def_int $x = ~foo(1);", "def_int $x = ~foo(1);\nmes(tostring($x));",
		"def_int $x = ~foo(1);\n$x = ~foo($x);\nreturn;", "def_string $s = \"a\";", "def_string $s = \"a\";\nmes($s);\nmes($s);", "def_obj $o = coins;", "def_coord $c = coord;",
		"def_int $x = $i;\ndef_int $y = $x;\ndef_int $z = $y;", "def_int $x = 1;\nwhile ($i > 0) {\n    $x = $i;\n    $i = calc($i - 1);\n}\nmes(tostring($x));", "def_int $x = 1;\nwhile ($i > 0) {\n    $x = $i;\n    $i = calc($i - 1);\n}",
		"def_int $x;\nif ($i = 1) {\n    $x = 2;\n}\nmes(tostring($x));", "def_int $x = 5;\nif ($i = 1) {\n    $x = 2;\n} else {\n    $x = 3;\n}\nmes(tostring($x));", "def_int $x = 5;\nif ($i = 1) {\n    return;\n}\nmes(tostring($x));",
		"def_int $x = 5;\nswitch_int ($i) {\n    case 1 : $x = 1;\n    case 2 : mes(tostring($x));\n    case default : $x = 3;\n}", "def_int $a(5);\ndef_int $x = 1;", "def_int $a(5);\n$a(1) = 2;\ndef_int $x = 1;\n$x = 2;",
		"def_int $x = 1;\ndef_int $y = $x;\nmes(tostring($y));\nmes(tostring($y));", "$i = $i;", "$i = 1;\n$i = 2;\n$i = 3;",
		"def_boolean $b = true;\nif ($b = true) {\n    mes(\"a\");\n}")
	group("opt-flow", "(int $i)", uses,
		"if ($i = 1) {\n}", "if ($i = 1) {\n} else {\n    mes(\"b\");\n}", "if ($i = 1) {\n    mes(\"a\");\n} else {\n}", "if ($i = 1) {\n    return;\n}", "if ($i = 1) {\n    return;\n} else {\n    return;\n}", "if ($i = 1) {\n    return;\n} else {\n    return;\n}\nmes(\"never\");",
		"return;\nmes(\"never\");", "return;\nwhile ($i = 1) {\n    mes(\"never\");\n}", "while ($i = 1) {\n}", "while (1 = 1) {\n    mes(\"a\");\n}", "while ($i = 1) {\n    return;\n}", "while ($i > 1) {\n    if ($i = 5) {\n        return;\n    }\n    $i = calc($i - 1);\n}",
		"while ($i > 1) {\n    while ($i > 5) {\n        $i = calc($i - 1);\n    }\n}", "if ($i ! 1) {\n    mes(\"a\");\n}", "if ($i < 1) {\n    mes(\"a\");\n}", "if ($i > 1) {\n    mes(\"a\");\n}", "if ($i <= 1) {\n    mes(\"a\");\n}", "if ($i >= 1) {\n    mes(\"a\");\n}",
		"if ($i = 1 & $i = 2) {\n    mes(\"a\");\n}", "if ($i = 1 | $i = 2) {\n    mes(\"a\");\n}", "if ($i = 1 & $i = 2 | $i = 3) {\n    mes(\"a\");\n}", "if ($i = 1 | $i = 2 & $i = 3) {\n    mes(\"a\");\n}", "if (($i = 1 | $i = 2) & $i = 3) {\n    mes(\"a\");\n}", "if (($i = 1 | $i = 2) & ($i = 3 | $i > 4)) {\n    mes(\"a\");\n} else {\n    mes(\"b\");\n}",
		"if ($i = 1 & ($i = 2 | $i = 3) & $i ! 4) {\n    mes(\"a\");\n}\nmes(\"c\");", "while ($i = 1 & $i = 2 | $i = 3) {\n    mes(\"a\");\n}", "while (($i = 1 | $i = 2) & $i = 3) {\n    mes(\"a\");\n}",
		"if ($i = 1) {\n    mes(\"a\");\n} else if ($i = 2) {\n    mes(\"b\");\n} else if ($i = 3) {\n    mes(\"c\");\n} else {\n    mes(\"d\");\n}", "if ($i = 1) {\n    if ($i = 2) {\n        mes(\"a\");\n    } else {\n        mes(\"b\");\n    }\n} else {\n    mes(\"c\");\n}\nmes(\"d\");",
		"if ($i = 1) {\n    mes(\"a\");\n    return;\n}\nif ($i = 2) {\n    mes(\"b\");\n    return;\n}",
		"switch_int ($i) {\n}", "switch_int ($i) {\n    case 1 : mes(\"a\");\n}", "switch_int ($i) {\n    case 1 : mes(\"a\");\n    case 2 : mes(\"b\");\n}", "switch_int ($i) {\n    case default : mes(\"d\");\n    case 1 : mes(\"a\");\n}", "switch_int ($i) {\n    case 1 : mes(\"a\");\n    case default : mes(\"d\");\n}\nmes(\"after\");",
		"switch_int ($i) {\n    case 1 :\n    case 2 :\n}\nmes(\"after\");", "switch_int ($i) {\n    case 1 : switch_int ($i) {\n        case 1 : mes(\"a\");\n    }\n    case 2 : mes(\"b\");\n}",
		"return;\nswitch_int ($i) {\n    case 1 : mes(\"a\");\n}", "if ($i = 1) {\n    switch_int ($i) {\n        case 1 : mes(\"a\");\n    }\n    return;\n}\nswitch_int ($i) {\n    case 2 : mes(\"b\");\n}", "return;\nswitch_int ($i) {\n    case 1 : mes(\"a\");\n}\n\n[proc,two](int $i)\nswitch_int ($i) {\n    case 2 : mes(\"b\");\n}",
		"switch_int ($i) {\n    case 1 : mes(\"a\");\n    case 1 : mes(\"b\");\n}", "switch_int ($i) {\n    case 1, 1 : mes(\"a\");\n}", "switch_int ($i) {\n    case 1, 0x1 : mes(\"a\");\n    case 2 : mes(\"b\");\n    case 1 : mes(\"c\");\n}", "switch_int ($i) {\n    case ^myconst : mes(\"a\");\n    case ^myconst : mes(\"b\");\n}", "switch_int ($i) {\n    case null, -1 : mes(\"a\");\n}",
		"def_obj $o = coins;\nswitch_obj ($o) {\n    case coins : mes(\"a\");\n    case bones, coins : mes(\"b\");\n    case null : mes(\"c\");\n}", "def_coord $c = coord;\nswitch_coord ($c) {\n    case 0_50_50_0_0 : mes(\"a\");\n    case 0_50_50_0_0 : mes(\"b\");\n}",
		"if ($i = 1) {\n    while ($i = 1) {\n        if ($i = 2) {\n            return;\n        }\n    }\n}", "while ($i = 1) {\n    switch_int ($i) {\n        case 1 : return;\n        case 2 : mes(\"b\");\n    }\n}", "~none;", "~none;\n~none;\nreturn;")
	for i, body := range []string{
		"def_int $x = null;\n@l;\n\n[label,l]\nmes(\"l\");",
		"@l;\nmes(\"never\");\n\n[label,l]\nmes(\"l\");",
		"if ($i = 1) {\n    @l;\n}\nmes(\"a\");\n\n[label,l]\nmes(\"l\");",
		"switch_int ($i) {\n    case 1, 2, 3 : return;\n    case 4 : @l;\n}\n\n[label,l]\nmes(\"l\");",
		"$i = ~foo($i);\n@l;\n\n[label,l]\n@m;\n\n[label,m]\n~none;",
	} {
		add(fmt.Sprintf("opt-jump-%02d", i), "[queue,t](int $i)\n"+body+"\n"+uses)
	}
	group("opt-ret", "(int $i)(int)", uses,
		"if ($i = 1) {\n    return(1);\n}\nreturn(2);", "if ($i = 1) {\n    return(1);\n} else {\n    return(2);\n}", "if ($i = 1) {\n    mes(\"a\");\n}", "while ($i = 1) {\n    return(1);\n}", "switch_int ($i) {\n    case 1 : return(1);\n    case default : return(2);\n}", "switch_int ($i) {\n    case 1 : return(1);\n}\nreturn(calc(1 + 2));", "return($i);\nreturn(1);", "def_int $x = $i;\nreturn($x);")

	macroProbes(add)
	return vs
}
