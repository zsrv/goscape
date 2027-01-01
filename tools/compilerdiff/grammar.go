package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
)

// A random source, written from the grammar of the pin's compiler
// (RuneScriptParser.g4 of the bundled @lostcityrs/runescript): every
// statement and expression form, typed so that most sources are valid —
// each expression is made for the type its place wants, from the pin's
// commands, symbols, types and triggers (world.go).

type local struct {
	name, typ string
	array     bool
}

type scriptDecl struct {
	trigger, name string
	params        []string
	returns       []string
}

type gen struct {
	r      *rand.Rand
	w      *world
	decls  []scriptDecl
	locals []local
	trig   *triggerInfo
	rets   []string
	nextID int
	// wrongAt, when > 0, is the number of the expression site that is given
	// a type other than the one its place wants; sites counts them.
	wrongAt, sites int
	// loose lets a script use commands whose pointers its trigger lacks.
	loose bool
	// wanted are the scripts referred to before any of their trigger was
	// written (need); source appends them, empty.
	wanted []scriptDecl
}

func pick[T any](r *rand.Rand, xs []T) T { return xs[r.IntN(len(xs))] }

func (g *gen) chance(p float64) bool { return g.r.Float64() < p }

// The types a local or a parameter is commonly given; the rest of the
// compiler's type names come up through typeName.
var valueTypes = []string{"int", "int", "int", "int", "string", "string", "boolean", "coord", "obj", "namedobj", "npc", "loc", "inv",
	"seq", "stat", "component", "interface", "category", "spotanim", "enum", "struct", "dbrow", "char", "player_uid", "npc_uid",
	"synth", "idkit", "locshape", "npc_mode", "npc_stat", "fontmetrics", "hunt", "mesanim", "midi", "dbtable"}

func (g *gen) valueType() string {
	if g.chance(0.04) {
		return g.typeName()
	}
	return pick(g.r, valueTypes)
}

// typeName is any type name the compiler knows, or now and then one it
// does not.
func (g *gen) typeName() string {
	if g.chance(0.03) {
		return pick(g.r, []string{"foo", "integer", "str", "player", "bool"})
	}
	return pick(g.r, g.w.types)
}

func (g *gen) fresh(prefix string) string {
	g.nextID++
	return fmt.Sprintf("%s%d", prefix, g.nextID)
}

func (g *gen) localsOf(t string, array bool) []local {
	var out []local
	for _, l := range g.locals {
		if l.typ == t && l.array == array {
			out = append(out, l)
		}
	}
	return out
}

func (g *gen) declsOf(trigger string) []scriptDecl {
	var out []scriptDecl
	for _, d := range g.decls {
		if d.trigger == trigger {
			out = append(out, d)
		}
	}
	return out
}

// usable reports whether the script being written may call c: its trigger
// has the pointers c needs (a loose script calls anything).
func (g *gen) usable(c command) bool {
	if g.loose || g.trig == nil {
		return true
	}
	for _, p := range c.require {
		if !g.trig.pointers[p] {
			return false
		}
	}
	return true
}

func (g *gen) intLiteral() string {
	switch g.r.IntN(20) {
	case 0:
		return fmt.Sprintf("0x%X", g.r.IntN(1<<16))
	case 1:
		return fmt.Sprintf("0b%b", g.r.IntN(64))
	case 2:
		return fmt.Sprint(-g.r.IntN(1000))
	case 3:
		return pick(g.r, []string{"2147483647", "-2147483648", "0", "007", "65535", "-1", "0x7FFFFFFF", "0xFFFFFFFF", "0b0", "2147483647", "-0", "00"})
	case 5:
		if g.chance(0.04) {
			return pick(g.r, []string{"2147483648", "4294967295", "null", "99999999999", "-2147483649"})
		}
	case 4:
		if cs := g.w.constants["int"]; len(cs) > 0 {
			return "^" + pick(g.r, cs)
		}
	}
	return fmt.Sprint(g.r.IntN(200))
}

func (g *gen) coordLiteral() string {
	return fmt.Sprintf("%d_%d_%d_%d_%d", g.r.IntN(4), g.r.IntN(100), g.r.IntN(160), g.r.IntN(64), g.r.IntN(64))
}

var words = []string{"a", "You", "have", "the", "coins", "x", "It's", "100%", "ok.", "Hello,", "world!", "no", "#1", "a/b", "é", "to do", "@red@"}

func (g *gen) stringLiteral(d int) string {
	var b strings.Builder
	b.WriteByte('"')
	for n := g.r.IntN(4); n >= 0; n-- {
		switch g.r.IntN(16) {
		case 0:
			b.WriteString(pick(g.r, []string{"<br>", "<col=ff0000>", "</col>", "<str>", "</str>", "<u=00ff00>", "<img=1>", "<gt>", "<lt>", "<shad=0>", "<p,happy>", "<col=", "<br"}))
		case 1:
			b.WriteString(pick(g.r, []string{`\"`, `\\`, `\<`, " ", "  ", "\t", "'", ">", "=", "]", "%", "$", "^", "~", "//", "/*", "(", ")"}))
		case 2, 3, 4:
			if d > 0 {
				b.WriteString("<" + g.expr("string", d-1) + ">")
				continue
			}
			fallthrough
		case 5:
			if d > 0 {
				b.WriteString("<" + g.expr(pick(g.r, []string{"int", "int", "obj", "boolean", "coord"}), d-1) + ">")
				continue
			}
			fallthrough
		default:
			b.WriteString(pick(g.r, words))
			if g.chance(0.6) {
				b.WriteByte(' ')
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// need returns the name of a script of trigger t for something to refer to,
// one the source will get: it is noted in g.wanted and source writes it.
func (g *gen) need(t string) string {
	if g.chance(0.04) {
		return "nosuch_" + t
	}
	name := g.fresh("x" + t + "_")
	g.wanted = append(g.wanted, scriptDecl{trigger: t, name: name})
	g.decls = append(g.decls, scriptDecl{trigger: t, name: name})
	return name
}

// index is an array index: an int, written without what needs a type hint
// (an index gets none).
func (g *gen) index(d int) string {
	if ls := g.localsOf("int", false); len(ls) > 0 && g.chance(0.5) {
		return "$" + pick(g.r, ls).name
	}
	if g.chance(0.03) {
		return g.expr("int", d)
	}
	return fmt.Sprint(g.r.IntN(50))
}

// symbol is a name of the symbol table type t's values come from.
func (g *gen) symbol(t string) (string, bool) {
	names := g.w.names[symbolKeys[t]]
	if len(names) == 0 {
		return "", false
	}
	return pick(g.r, names), true
}

// literal is a value of type t written out: a literal, a symbol's name, a
// constant, null.
func (g *gen) literal(t string, d int) string {
	switch t {
	case "int", "long":
		return g.intLiteral()
	case "boolean":
		if cs := g.w.constants["boolean"]; len(cs) > 0 && g.chance(0.05) {
			return "^" + pick(g.r, cs)
		}
		return pick(g.r, []string{"true", "false"})
	case "string":
		return g.stringLiteral(d)
	case "coord":
		if cs := g.w.constants["coord"]; len(cs) > 0 && g.chance(0.1) {
			return "^" + pick(g.r, cs)
		}
		return g.coordLiteral()
	case "char":
		return pick(g.r, []string{"'a'", "'Z'", "'0'", "' '", `'\\'`, `'\''`, "'é'", "'\"'"})
	case "mapzone":
		return fmt.Sprintf("%d_%d_%d", g.r.IntN(4), g.r.IntN(100), g.r.IntN(160))
	case "type":
		return pick(g.r, valueTypes)
	case "dbcolumn":
		if names := g.w.names["dbcolumn"]; len(names) > 0 {
			return pick(g.r, names)
		}
	case "param":
		for _, vt := range []string{pick(g.r, valueTypes), "int", "string"} {
			if ps := g.w.params[vt]; len(ps) > 0 {
				return pick(g.r, ps)
			}
		}
	case "intparam":
		if ps := g.w.params["int"]; len(ps) > 0 {
			return pick(g.r, ps)
		}
	case "queue", "timer", "softtimer", "walktrigger", "proc", "label":
		if ds := g.declsOf(t); len(ds) > 0 {
			return pick(g.r, ds).name
		}
		return g.need(t)
	case "any", "dynamic":
		return g.literal(pick(g.r, []string{"int", "string", "obj", "boolean"}), d)
	}
	if g.chance(0.03) {
		return "null"
	}
	if g.chance(0.01) {
		if cs := g.w.constants["name"]; len(cs) > 0 {
			return "^" + pick(g.r, cs)
		}
	}
	if name, ok := g.symbol(t); ok {
		return name
	}
	return "null"
}

// expr is an expression of type t, at most d levels deep.
func (g *gen) expr(t string, d int) string {
	g.sites++
	if g.sites == g.wrongAt {
		for other := g.valueType(); ; other = g.valueType() {
			if other != t {
				t = other
				break
			}
		}
	}
	if d <= 0 {
		if ls := g.localsOf(t, false); len(ls) > 0 && g.chance(0.5) {
			return "$" + pick(g.r, ls).name
		}
		return g.literal(t, 0)
	}
	for range 6 {
		switch g.r.IntN(13) {
		case 0, 1, 2:
			return g.literal(t, d)
		case 3, 4, 5:
			if ls := g.localsOf(t, false); len(ls) > 0 {
				return "$" + pick(g.r, ls).name
			}
		case 6:
			if vs := g.w.vars[t]; len(vs) > 0 && (g.loose || g.trig == nil || g.trig.pointers["active_player"]) {
				v := pick(g.r, vs)
				return v.sigil + v.name
			}
		case 7, 8:
			if s := g.commandCall(t, d); s != "" {
				return s
			}
		case 9:
			if s := g.procCall(t, d); s != "" {
				return s
			}
		case 10:
			if t == "int" {
				return "calc(" + g.arith(d) + ")"
			}
			if ls := g.localsOf(t, true); len(ls) > 0 {
				return "$" + pick(g.r, ls).name + "(" + g.index(d-1) + ")"
			}
		case 11:
			if s := g.dynamicCall(t, d); s != "" {
				return s
			}
		case 12:
			if g.chance(0.3) {
				return "(" + g.expr(t, d-1) + ")"
			}
		}
	}
	return g.literal(t, d)
}

func (g *gen) args(types []string, d int) string {
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = g.expr(t, d-1)
	}
	if g.chance(0.04) {
		return strings.Join(parts, ",\n        ") // over several lines
	}
	return strings.Join(parts, ", ")
}

// call writes a call of c with arguments of its parameters' types.
func (g *gen) call(c command, d int) string {
	switch strings.TrimPrefix(c.name, ".") {
	case "queue", "weakqueue", "strongqueue", "longqueue", "settimer", "softtimer":
		kind := "queue"
		if strings.HasSuffix(c.name, "timer") {
			kind = strings.TrimPrefix(c.name, ".")
			if kind == "settimer" {
				kind = "timer"
			}
		}
		var target scriptDecl
		if ds := g.declsOf(kind); len(ds) > 0 {
			target = pick(g.r, ds)
		} else {
			target = scriptDecl{name: g.need(kind)}
		}
		fixed := g.args(c.params[1:], d)
		if c.star {
			return fmt.Sprintf("%s*(%s, %s)(%s)", c.name, target.name, fixed, g.args(target.params, d))
		}
		if len(target.params) == 0 {
			return fmt.Sprintf("%s(%s, %s)", c.name, target.name, fixed)
		}
		return fmt.Sprintf("%s(%s, %s, %s)", c.name, target.name, fixed, g.args(target.params, d))
	}
	if c.star {
		return fmt.Sprintf("%s*(%s)(%s)", c.name, g.args(c.params, d), g.args([]string{g.valueType()}, d))
	}
	if len(c.params) == 0 && g.chance(0.5) {
		return c.name
	}
	return c.name + "(" + g.args(c.params, d) + ")"
}

func (g *gen) commandCall(t string, d int) string {
	cs := g.w.byReturn[t]
	for range 4 {
		if len(cs) == 0 {
			return ""
		}
		if c := g.w.commands[pick(g.r, cs)]; g.usable(c) {
			return g.call(c, d)
		}
	}
	return ""
}

func (g *gen) procCall(t string, d int) string {
	var fit []scriptDecl
	for _, p := range g.declsOf("proc") {
		if len(p.returns) == 1 && p.returns[0] == t {
			fit = append(fit, p)
		}
	}
	if len(fit) == 0 {
		return ""
	}
	p := pick(g.r, fit)
	if len(p.params) == 0 && g.chance(0.6) {
		return "~" + p.name
	}
	return "~" + p.name + "(" + g.args(p.params, d) + ")"
}

// dynamicCall is a call of one of the commands whose type the compiler works
// out from its arguments, made to return t.
func (g *gen) dynamicCall(t string, d int) string {
	switch g.r.IntN(5) {
	case 0:
		if name, ok := g.symbol("enum"); ok {
			in := pick(g.r, []string{"int", "int", "obj", "stat", "npc", "string"})
			return fmt.Sprintf("enum(%s, %s, %s, %s)", in, t, name, g.expr(in, d-1))
		}
	case 1:
		if ps := g.w.params[t]; len(ps) > 0 {
			p := pick(g.r, ps)
			switch g.r.IntN(7) {
			case 0:
				return fmt.Sprintf("oc_param(%s, %s)", g.expr("obj", d-1), p)
			case 1:
				return fmt.Sprintf("nc_param(%s, %s)", g.expr("npc", d-1), p)
			case 2:
				return fmt.Sprintf("lc_param(%s, %s)", g.expr("loc", d-1), p)
			case 3:
				return fmt.Sprintf("struct_param(%s, %s)", g.expr("struct", d-1), p)
			case 4:
				return fmt.Sprintf("npc_param(%s)", p)
			case 5:
				return fmt.Sprintf("loc_param(%s)", p)
			default:
				return fmt.Sprintf("obj_param(%s)", p)
			}
		}
	case 2:
		if cols := g.w.columns[t]; len(cols) > 0 {
			return fmt.Sprintf("db_getfield(%s, %s, %s)", g.expr("dbrow", d-1), pick(g.r, cols), g.expr("int", d-1))
		}
	case 3:
		if t == "int" && len(g.w.names["dbcolumn"]) > 0 {
			col := pick(g.r, g.w.names["dbcolumn"])
			return pick(g.r, []string{
				fmt.Sprintf("db_getfieldcount(%s, %s)", g.expr("dbrow", d-1), col),
				fmt.Sprintf("db_find_with_count(%s, %s)", col, g.expr(pick(g.r, []string{"int", "string", "obj"}), d-1)),
			})
		}
	case 4:
		if t == "string" {
			return pick(g.r, []string{"dump", "dump(" + g.args([]string{g.valueType(), g.valueType()}, d) + ")", "dump(" + g.expr(g.valueType(), d-1) + ")"})
		}
	}
	return ""
}

func (g *gen) arith(d int) string {
	if d <= 0 {
		return g.expr("int", 0)
	}
	switch g.r.IntN(8) {
	case 0:
		return "(" + g.arith(d-1) + ")"
	case 1, 2, 3, 4:
		return g.arith(d-1) + " " + pick(g.r, []string{"+", "-", "*", "/", "%", "&", "|", "+", "-"}) + " " + g.arith(d-1)
	}
	return g.expr("int", d-1)
}

func (g *gen) cond(d int) string {
	if d > 0 {
		switch g.r.IntN(9) {
		case 0:
			return "(" + g.cond(d-1) + ")"
		case 1, 2:
			return g.cond(d-1) + " " + pick(g.r, []string{"&", "|"}) + " " + g.cond(d-1)
		}
	}
	switch g.r.IntN(10) {
	case 0, 1, 2, 3:
		return g.expr("int", d) + " " + pick(g.r, []string{"<", ">", "<=", ">=", "=", "!"}) + " " + g.expr("int", d)
	case 4:
		if g.chance(0.1) {
			return g.expr("boolean", d) // not a condition: conditions are binary
		}
		return g.expr("boolean", d) + " " + pick(g.r, []string{"=", "!"}) + " " + pick(g.r, []string{"true", "false"})
	default:
		t := g.valueType()
		for t == "string" && !g.chance(0.05) {
			t = g.valueType() // strings do not compare
		}
		left := g.expr(t, d)
		if left == "null" {
			left = g.literal("int", 0) // one side must say the type
			t = "int"
		}
		return left + " " + pick(g.r, []string{"=", "!"}) + " " + g.expr(t, d)
	}
}

func (g *gen) block(depth int, ind string) string {
	mark := len(g.locals)
	var b strings.Builder
	b.WriteString("{\n")
	for n := g.r.IntN(3); n >= 0; n-- {
		b.WriteString(g.stmt(depth-1, ind+"    "))
	}
	b.WriteString(ind + "}")
	g.locals = g.locals[:mark]
	return b.String()
}

func (g *gen) returnStmt(d int) string {
	if len(g.rets) == 0 {
		return "return;"
	}
	return "return(" + g.args(g.rets, d+1) + ");"
}

// stmt is one statement, indented by ind and ending in a line end.
func (g *gen) stmt(depth int, ind string) string {
	d := 2
	if depth <= 0 {
		d = 1
	}
	line := func(s string) string { return ind + s + "\n" }
	for range 8 {
		switch g.r.IntN(26) {
		case 0, 1, 2, 3:
			t := g.valueType()
			name := g.fresh("v")
			var s string
			if g.chance(0.85) {
				s = fmt.Sprintf("def_%s $%s = %s;", t, name, g.expr(t, d))
			} else {
				s = fmt.Sprintf("def_%s $%s;", t, name)
			}
			g.locals = append(g.locals, local{name: name, typ: t})
			return line(s)
		case 4:
			t := pick(g.r, []string{"int", "int", "obj", "boolean", "coord", "npc", "loc", "stat"})
			if g.chance(0.03) {
				t = "string" // may not be an array
			}
			name := g.fresh("a")
			s := fmt.Sprintf("def_%s $%s(%s);", t, name, g.expr("int", d))
			g.locals = append(g.locals, local{name: name, typ: t, array: true})
			return line(s)
		case 5, 6:
			if len(g.locals) > 0 {
				l := pick(g.r, g.locals)
				if l.array {
					return line(fmt.Sprintf("$%s(%s) = %s;", l.name, g.index(d), g.expr(l.typ, d)))
				}
				return line(fmt.Sprintf("$%s = %s;", l.name, g.expr(l.typ, d)))
			}
		case 7:
			// several at once, from a proc that returns several or from a list
			var ls []local
			for _, l := range g.locals {
				if !l.array {
					ls = append(ls, l)
				}
			}
			if len(ls) >= 2 {
				a, b := pick(g.r, ls), pick(g.r, ls)
				for _, p := range g.declsOf("proc") {
					if len(p.returns) == 2 && p.returns[0] == a.typ && p.returns[1] == b.typ {
						return line(fmt.Sprintf("$%s, $%s = ~%s(%s);", a.name, b.name, p.name, g.args(p.params, d)))
					}
				}
				return line(fmt.Sprintf("$%s, $%s = %s, %s;", a.name, b.name, g.expr(a.typ, d), g.expr(b.typ, d)))
			}
		case 8:
			if len(g.w.allVars) > 0 && (g.loose || g.trig == nil || g.trig.pointers["active_player"]) {
				v := pick(g.r, g.w.allVars)
				if !strings.Contains(v.typ, ",") {
					return line(fmt.Sprintf("%s%s = %s;", v.sigil, v.name, g.expr(v.typ, d)))
				}
			}
		case 9, 10, 11, 12, 13, 14:
			c := pick(g.r, g.w.commands)
			if g.usable(c) && (len(c.returns) == 0 || g.chance(0.15)) {
				return line(g.call(c, d) + ";")
			}
		case 15:
			if ps := g.declsOf("proc"); len(ps) > 0 {
				p := pick(g.r, ps)
				if len(p.returns) == 0 || g.chance(0.2) {
					if len(p.params) == 0 && g.chance(0.5) {
						return line("~" + p.name + ";")
					}
					return line("~" + p.name + "(" + g.args(p.params, d) + ");")
				}
			}
		case 16:
			if ls := g.declsOf("label"); len(ls) > 0 && g.chance(0.5) && (g.trig == nil || g.trig.name != "proc" || g.chance(0.05)) {
				l := pick(g.r, ls)
				if len(l.params) == 0 && g.chance(0.5) {
					return line("@" + l.name + ";")
				}
				return line("@" + l.name + "(" + g.args(l.params, d) + ");")
			}
		case 17, 18, 19:
			if depth > 0 {
				var s strings.Builder
				s.WriteString("if (" + g.cond(d) + ") " + g.block(depth, ind))
				for g.chance(0.25) {
					s.WriteString(" else if (" + g.cond(d) + ") " + g.block(depth, ind))
				}
				if g.chance(0.4) {
					s.WriteString(" else " + g.block(depth, ind))
				}
				return line(s.String())
			}
		case 20:
			if depth > 0 {
				return line("while (" + g.cond(d) + ") " + g.block(depth, ind))
			}
		case 21:
			if depth > 0 {
				t := pick(g.r, []string{"int", "int", "obj", "namedobj", "npc", "loc", "stat", "boolean", "coord", "component", "inv", "category", "char", "seq"})
				if g.chance(0.03) {
					t = g.typeName()
				}
				var b strings.Builder
				fmt.Fprintf(&b, "switch_%s (%s) {\n", t, g.expr(t, d))
				hasDefault := false
				for n := g.r.IntN(3); n >= 0; n-- {
					keys := g.literal(t, 0)
					for g.chance(0.3) {
						keys += ", " + g.literal(t, 0)
					}
					if g.chance(0.2) && (!hasDefault || g.chance(0.03)) {
						keys = "default"
						hasDefault = true
					}
					fmt.Fprintf(&b, "%s    case %s :\n", ind, keys)
					mark := len(g.locals)
					for m := g.r.IntN(3); m > 0; m-- {
						b.WriteString(g.stmt(depth-1, ind+"        "))
					}
					g.locals = g.locals[:mark]
				}
				b.WriteString(ind + "}")
				return line(b.String())
			}
		case 22:
			if depth > 0 && g.chance(0.4) {
				return line(g.block(depth, ind))
			}
		case 23:
			if g.chance(0.15) {
				return line(";")
			}
			if g.chance(0.2) {
				return line(g.expr(g.valueType(), d) + ";")
			}
		case 24:
			if g.chance(0.25) {
				return line(g.returnStmt(d))
			}
		case 25:
			if g.chance(0.3) {
				return line(pick(g.r, []string{"// a comment", "/* a block comment */", "// TODO: <not a tag> \"quote", "/* two\n" + ind + "   lines */"}))
			}
		}
	}
	return line("mes(" + g.expr("string", d) + ");")
}

// subject is a subject for a script of trigger t.
func (g *gen) subject(t *triggerInfo) string {
	switch t.subject {
	case "none":
		return "_"
	case "name":
		return g.fresh(t.name + "_")
	}
	if t.global && g.chance(0.1) {
		return "_"
	}
	if t.category && g.chance(0.15) {
		if name, ok := g.symbol("category"); ok {
			return "_" + name
		}
	}
	switch t.subject {
	case "coord":
		return g.coordLiteral()
	case "mapzone":
		return fmt.Sprintf("%d_%d_%d", g.r.IntN(4), g.r.IntN(100), g.r.IntN(160))
	}
	if name, ok := g.symbol(t.subject); ok {
		return name
	}
	return "_"
}

// script writes one script of trigger t. Its declaration is added to
// g.decls before the body is written when it can call itself.
func (g *gen) script(t *triggerInfo, body int) string {
	g.trig, g.locals, g.rets = t, nil, nil
	g.loose = g.chance(0.12)
	d := scriptDecl{trigger: t.name, name: g.subject(t)}
	var params []string
	if t.allowParams && g.chance(0.6) {
		for n := g.r.IntN(4); n > 0; n-- {
			l := local{name: g.fresh("p"), typ: g.valueType()}
			text := l.typ
			if g.chance(0.06) {
				l.typ, l.array = pick(g.r, []string{"int", "obj", "coord", "boolean"}), true
				text = l.typ + "array"
			} else if g.chance(0.04) {
				l.typ, text = "long", "long"
			}
			g.locals = append(g.locals, l)
			d.params = append(d.params, text)
			params = append(params, text+" $"+l.name)
		}
	}
	if t.allowReturns && g.chance(0.6) {
		for n := 1 + g.r.IntN(5)/3; n > 0; n-- {
			d.returns = append(d.returns, g.valueType())
		}
		g.rets = d.returns
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%s,%s]", t.name, d.name)
	if len(params) > 0 || len(d.returns) > 0 || g.chance(0.1) {
		fmt.Fprintf(&b, "(%s)", strings.Join(params, ", "))
	}
	if len(d.returns) > 0 || (t.allowReturns && g.chance(0.05)) {
		fmt.Fprintf(&b, "(%s)", strings.Join(d.returns, ", "))
	}
	b.WriteByte('\n')
	if slices.ContainsFunc(d.params, func(p string) bool { return strings.HasSuffix(p, "array") }) {
		d.params = nil // not called by the rest of the source
		d.name += "_"
	}
	g.decls = append(g.decls, d)
	for n := g.r.IntN(body + 1); n > 0; n-- {
		b.WriteString(g.stmt(2, ""))
	}
	if len(g.rets) > 0 || g.chance(0.2) {
		b.WriteString(g.returnStmt(1) + "\n")
	}
	return b.String()
}

func (g *gen) trigger(name string) *triggerInfo {
	for i := range g.w.triggers {
		if g.w.triggers[i].name == name {
			return &g.w.triggers[i]
		}
	}
	return &g.w.triggers[0]
}

// source writes a whole file: the scripts the main one can refer to (procs,
// labels, queue and timer scripts, a walktrigger), then a main script of any
// trigger.
func (g *gen) source() string {
	var parts []string
	for n := g.r.IntN(4); n > 0; n-- {
		parts = append(parts, g.script(g.trigger(pick(g.r, []string{"proc", "proc", "proc", "label", "label", "queue", "timer", "softtimer", "walktrigger"})), 3))
	}
	main := &g.w.triggers[g.r.IntN(len(g.w.triggers))]
	if g.chance(0.45) {
		main = g.trigger(pick(g.r, []string{"proc", "proc", "label"}))
	}
	parts = append(parts, g.script(main, 7))
	for _, d := range g.wanted {
		parts = append(parts, fmt.Sprintf("[%s,%s]\n", d.trigger, d.name))
	}
	if g.chance(0.3) {
		g.r.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
	}
	return strings.Join(parts, "\n")
}
