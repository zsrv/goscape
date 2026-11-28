package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

// The typed generator writes sources that are meant to compile: scripts of
// every kind the jar's trigger table has, whose statements and expressions
// are chosen by type from the pin's symbols — every statement form of the
// grammar, every expression form, every type name that can hold a value and
// every declared command.
//
// Two switches turn a valid source into a nearly valid one:
//
//   - poison: at one expression site (chosen at random) the expression is
//     generated for another type than the one wanted there;
//   - unsafe: commands and game variables are used without regard to the
//     pointers the script's trigger provides, so that the pointer checker
//     has something to refuse.

type typedLocal struct {
	name, typ string
	array     bool
}

type typedScript struct {
	trigger string
	name    string
	params  []genParam
	returns []string
}

type typed struct {
	d *genData
	r *rand.Rand

	procs                              []typedScript // every script of the file, by kind
	byKind                             map[string][]typedScript
	scopes                             [][]typedLocal
	seq                                int
	cur                                typedScript
	have                               map[string]bool // pointers the current script still has (safe mode)
	safe                               bool
	poison                             int // the expression site to poison, 0 for none
	site                               int
	valueOf                            map[string][]*genCommand // commands by their single return type
	tuples                             []*genCommand            // commands with two or more returns
	units                              []*genCommand            // commands with no return
	declTypes, arrayTypes, switchTypes []string
	// valueTypes are the declarable types a source can write a value of: a
	// literal or a symbol's name
	valueTypes []string
}

// dynamicCommands are typed by a handler of the jar, not by their
// declaration; the generator writes each by its own rule.
var dynamicCommands = map[string]bool{
	"queue": true, "weakqueue": true, "strongqueue": true, "longqueue": true, "settimer": true, "softtimer": true,
	"lc_param": true, "loc_param": true, "nc_param": true, "npc_param": true, "oc_param": true, "obj_param": true,
	"struct_param": true, "enum": true, "db_find": true, "db_find_refine": true, "db_getfield": true,
	"dump": true, "script": true,
}

func newTyped(d *genData, r *rand.Rand) *typed {
	g := &typed{d: d, r: r, byKind: map[string][]typedScript{}, valueOf: map[string][]*genCommand{}}
	for _, c := range d.commands {
		base := strings.TrimSuffix(strings.TrimPrefix(c.name, "."), "*")
		if !c.declared || dynamicCommands[base] || strings.HasSuffix(c.name, "*") {
			continue
		}
		switch len(c.returns) {
		case 0:
			g.units = append(g.units, c)
		case 1:
			g.valueOf[c.returns[0]] = append(g.valueOf[c.returns[0]], c)
		default:
			g.tuples = append(g.tuples, c)
		}
	}
	for _, name := range d.typeNames {
		t := d.types[name]
		if t.class != "PrimitiveType" && t.class != "ScriptVarType" {
			continue
		}
		if t.decl {
			g.declTypes = append(g.declTypes, name)
		}
		if t.array {
			g.arrayTypes = append(g.arrayTypes, name)
		}
		if t.sw {
			g.switchTypes = append(g.switchTypes, name)
		}
	}
	for _, name := range g.declTypes {
		// a writeinv's names are inv symbols, and a mapzone is written only
		// as a script's subject
		if name != "writeinv" && name != "mapzone" && g.literal(name, 0) != "" {
			g.valueTypes = append(g.valueTypes, name)
		}
	}
	return g
}

func pick[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

func (g *typed) chance(p float64) bool { return g.r.Float64() < p }

func (g *typed) fresh(prefix string) string {
	g.seq++
	return prefix + strconv.Itoa(g.seq)
}

// intLiteral is an integer in one of the forms the lexer reads.
func (g *typed) intLiteral() string {
	switch g.r.IntN(12) {
	case 0:
		return "0"
	case 1:
		return "-" + strconv.Itoa(g.r.IntN(1000))
	case 2:
		return "2147483647"
	case 3:
		return "-2147483648"
	case 4:
		return fmt.Sprintf("0x%X", g.r.IntN(1<<16))
	case 5:
		return fmt.Sprintf("0x%x", g.r.Uint32())
	case 6:
		return "00" + strconv.Itoa(g.r.IntN(100))
	default:
		return strconv.Itoa(g.r.IntN(200))
	}
}

var stringWords = []string{"a", "Hello", "you have", "100%", "it's", "x y", "ok.", "#1", "a-b", "(z)", "q?", "tab\there", "é", "日本"}

// stringLiteral is a string, plain or joined with tags and interpolations.
func (g *typed) stringLiteral(depth int) string {
	var b strings.Builder
	b.WriteString(`"`)
	for range g.r.IntN(4) {
		switch g.r.IntN(14) {
		case 0:
			b.WriteString(pick(g.r, []string{`\\`, `\"`, `\<`}))
		case 1:
			b.WriteString(pick(g.r, []string{"<br>", "<col=ff0000>", "</col>", "<gt>", "<lt>", "<shad=0>", "<u>", "</u>", "<str>", "<img=1>"}))
		case 2:
			b.WriteString("<p," + pick(g.r, []string{"neutral", "happy", "sad"}) + ">")
		case 3, 4:
			if depth > 0 {
				b.WriteString("<" + g.expr("string", depth-1) + ">")
			}
		case 5:
			if depth > 0 {
				b.WriteString("<tostring(" + g.expr("int", depth-1) + ")>")
			}
		default:
			b.WriteString(pick(g.r, stringWords))
		}
	}
	b.WriteString(`"`)
	return b.String()
}

// literal is a constant expression of type t, or "" when the type has none.
func (g *typed) literal(t string, depth int) string {
	switch t {
	case "int":
		return g.intLiteral()
	case "boolean":
		return pick(g.r, []string{"true", "false"})
	case "string":
		return g.stringLiteral(depth)
	case "coord":
		return fmt.Sprintf("%d_%d_%d_%d_%d", g.r.IntN(4), g.r.IntN(100), g.r.IntN(100), g.r.IntN(64), g.r.IntN(64))
	case "char":
		return pick(g.r, []string{"'a'", "'Z'", "'0'", "' '", `'\''`, `'\\'`, "'é'"})
	}
	if kind := g.d.types[t]; kind != nil && kind.class == "Script" {
		if list := g.byKind[t]; len(list) > 0 {
			return pick(g.r, list).name
		}
		return ""
	}
	if names := g.d.names[t]; len(names) > 0 {
		return pick(g.r, names)
	}
	return ""
}

func (g *typed) locals(t string, array bool) []typedLocal {
	var out []typedLocal
	for _, scope := range g.scopes {
		for _, l := range scope {
			if l.typ == t && l.array == array {
				out = append(out, l)
			}
		}
	}
	return out
}

func (g *typed) declare(l typedLocal) {
	g.scopes[len(g.scopes)-1] = append(g.scopes[len(g.scopes)-1], l)
}

// usable reports whether the current script may use something that needs the
// given pointers (always, when the source is not held to the pointer rules).
func (g *typed) usable(required []string) bool {
	if !g.safe {
		return true
	}
	for _, p := range required {
		if !g.have[p] {
			return false
		}
	}
	return true
}

// used records a command's effect on the pointers the script still has. A
// pointer a command sets is not counted as gained: it may be set on one
// branch only.
func (g *typed) used(c *genCommand) {
	for _, p := range c.corrupts {
		delete(g.have, p)
	}
}

func (g *typed) commandOK(c *genCommand) bool {
	if !g.usable(c.required) {
		return false
	}
	if g.safe && (g.cur.trigger == "proc" || g.cur.trigger == "label") && (len(c.required)+len(c.corrupts)+len(c.sets) > 0) {
		return false
	}
	for _, p := range c.params {
		// a proc or a label is no argument (`gosub`, `jump` are the compiler's own)
		if strings.HasSuffix(p.typ, "array") || p.typ == "proc" || p.typ == "label" {
			return false
		}
	}
	return true
}

// call writes a call of the declared command c.
func (g *typed) call(c *genCommand, depth int) string {
	args := make([]string, len(c.params))
	for i, p := range c.params {
		args[i] = g.expr(p.typ, depth-1)
	}
	g.used(c)
	if len(args) == 0 && g.chance(0.5) {
		return c.name
	}
	return c.name + "(" + strings.Join(args, ", ") + ")"
}

func (g *typed) procCall(p typedScript, depth int) string {
	args := make([]string, len(p.params))
	for i, q := range p.params {
		args[i] = g.expr(q.typ, depth-1)
	}
	if len(args) == 0 && g.chance(0.5) {
		return "~" + p.name
	}
	return "~" + p.name + "(" + strings.Join(args, ", ") + ")"
}

// otherType is a value type that is not t.
func (g *typed) otherType(t string) string {
	for {
		if u := pick(g.r, g.valueTypes); u != t {
			return u
		}
	}
}

// constantFor is a constant whose value reads as type t, or "".
func (g *typed) constantFor(t string) string {
	for range 6 {
		c := pick(g.r, g.d.constants)
		ok := false
		switch t {
		case "int":
			_, err := strconv.ParseInt(c[1], 10, 32)
			ok = err == nil
		case "string":
			ok = !strings.ContainsAny(c[1], `"<\`)
		case "boolean":
			ok = c[1] == "true" || c[1] == "false"
		default:
			ok = slices.Contains(g.d.names[t], c[1])
		}
		if ok {
			return "^" + c[0]
		}
	}
	return ""
}

// gameVar is a game variable of type t the script may read, or "".
func (g *typed) gameVar(t string) string {
	for range 4 {
		switch g.r.IntN(3) {
		case 0:
			if v := pick(g.r, g.d.varps); v.typ == t && g.usable([]string{"active_player"}) {
				return "%" + v.name
			}
		case 1:
			if len(g.d.varns) > 0 {
				if v := pick(g.r, g.d.varns); v.typ == t && g.usable([]string{"active_npc"}) {
					return "%" + v.name
				}
			}
		default:
			if len(g.d.varss) > 0 {
				if v := pick(g.r, g.d.varss); v.typ == t {
					return "%" + v.name
				}
			}
		}
	}
	return ""
}

// intBased reports whether a value of the type is an int on the stack.
func (g *typed) intBased(t string) bool {
	k := g.d.types[t]
	return k != nil && k.base == "INTEGER"
}

// expr is an expression of type t.
func (g *typed) expr(t string, depth int) string {
	g.site++
	if g.site == g.poison {
		t = g.otherType(t)
	}
	if depth > 0 {
		for range 3 {
			s := ""
			switch g.r.IntN(16) {
			case 0, 1, 2:
				if ls := g.locals(t, false); len(ls) > 0 {
					s = "$" + pick(g.r, ls).name
				}
			case 3, 4:
				if cs := g.valueOf[t]; len(cs) > 0 {
					if c := pick(g.r, cs); g.commandOK(c) {
						s = g.call(c, depth)
					}
				}
			case 5:
				var ps []typedScript
				for _, p := range g.byKind["proc"] {
					if len(p.returns) == 1 && p.returns[0] == t {
						ps = append(ps, p)
					}
				}
				if len(ps) > 0 {
					s = g.procCall(pick(g.r, ps), depth)
				}
			case 6:
				if t == "int" {
					s = "calc(" + g.arith(depth-1) + ")"
				}
			case 7:
				s = "(" + g.expr(t, depth-1) + ")"
			case 8:
				s = g.gameVar(t)
			case 9:
				s = g.constantFor(t)
			case 10:
				if ls := g.locals(t, true); len(ls) > 0 {
					s = "$" + pick(g.r, ls).name + "(" + g.expr("int", depth-1) + ")"
				}
			case 11:
				s = g.special(t, depth)
			case 12:
				if g.intBased(t) && t != "int" && t != "boolean" {
					s = "null"
				}
			}
			if s != "" {
				return s
			}
		}
	}
	if s := g.literal(t, depth); s != "" {
		return s
	}
	if ls := g.locals(t, false); len(ls) > 0 {
		return "$" + pick(g.r, ls).name
	}
	if t == "long" || !g.intBased(t) {
		return `""`
	}
	return "null"
}

// special is a call of one of the commands a handler types, of type t, or "".
func (g *typed) special(t string, depth int) string {
	switch g.r.IntN(4) {
	case 0: // enum(inputtype, outputtype, enum, key)
		in := pick(g.r, []string{"int", "obj", "npc", "loc", "stat", "coord", "boolean", "namedobj"})
		if names := g.d.names["enum"]; len(names) > 0 && t != "long" {
			return fmt.Sprintf("enum(%s, %s, %s, %s)", in, t, pick(g.r, names), g.expr(in, depth-1))
		}
	case 1: // the param commands: the result has the param's type
		var ps []genParam
		for _, p := range g.d.params {
			if p.typ == t {
				ps = append(ps, p)
			}
		}
		if len(ps) == 0 {
			return ""
		}
		p := pick(g.r, ps).name
		switch g.r.IntN(7) {
		case 0:
			return fmt.Sprintf("oc_param(%s, %s)", g.expr("obj", depth-1), p)
		case 1:
			return fmt.Sprintf("nc_param(%s, %s)", g.expr("npc", depth-1), p)
		case 2:
			return fmt.Sprintf("lc_param(%s, %s)", g.expr("loc", depth-1), p)
		case 3:
			return fmt.Sprintf("struct_param(%s, %s)", g.expr("struct", depth-1), p)
		case 4:
			if g.usable([]string{"active_obj"}) {
				return fmt.Sprintf("obj_param(%s)", p)
			}
		case 5:
			if g.usable([]string{"active_npc"}) {
				return fmt.Sprintf("npc_param(%s)", p)
			}
		default:
			if g.usable([]string{"active_loc"}) {
				return fmt.Sprintf("loc_param(%s)", p)
			}
		}
	case 2: // db_getfield(row, column, n): the column's types
		for range 8 {
			col := pick(g.r, g.d.columnList)
			if ts := g.d.columns[col]; len(ts) == 1 && ts[0] == t {
				return fmt.Sprintf("db_getfield(%s, %s, %s)", g.expr("dbrow", depth-1), col, g.expr("int", depth-1))
			}
		}
	default: // db_find(column, value): the number of rows
		if t == "int" && g.usable(nil) && !g.safe {
			for range 8 {
				col := pick(g.r, g.d.columnList)
				if ts := g.d.columns[col]; len(ts) == 1 {
					return fmt.Sprintf("%s(%s, %s)", pick(g.r, []string{"db_find", "db_find_refine"}), col, g.expr(ts[0], depth-1))
				}
			}
		}
	}
	return ""
}

// selfTyped is an expression of type t whose type does not depend on a hint
// (a symbol's bare name, a constant and `null` do), or "".
func (g *typed) selfTyped(t string, depth int) string {
	for range 5 {
		s := ""
		switch g.r.IntN(7) {
		case 0, 1:
			if ls := g.locals(t, false); len(ls) > 0 {
				s = "$" + pick(g.r, ls).name
			}
		case 2:
			if cs := g.valueOf[t]; len(cs) > 0 && depth > 0 {
				if c := pick(g.r, cs); g.commandOK(c) {
					s = g.call(c, depth)
				}
			}
		case 3:
			for _, p := range g.byKind["proc"] {
				if len(p.returns) == 1 && p.returns[0] == t && depth > 0 && g.chance(0.5) {
					s = g.procCall(p, depth)
					break
				}
			}
		case 4:
			s = g.gameVar(t)
		case 5:
			if t == "int" && depth > 0 {
				s = "calc(" + g.arith(depth-1) + ")"
			}
		default:
			if t == "int" || t == "boolean" || t == "coord" || t == "char" {
				s = g.literal(t, 0)
			}
		}
		if s != "" {
			return s
		}
	}
	if t == "int" {
		return g.intLiteral()
	}
	return ""
}

// arith is the inside of a calc.
func (g *typed) arith(depth int) string {
	if depth <= 0 {
		return g.expr("int", 0)
	}
	switch g.r.IntN(8) {
	case 0, 1, 2, 3:
		return g.arith(depth-1) + " " + pick(g.r, []string{"+", "-", "*", "/", "%", "&", "|"}) + " " + g.arith(depth-1)
	case 4:
		return "(" + g.arith(depth-1) + ")"
	default:
		return g.expr("int", depth-1)
	}
}

// cond is a condition.
func (g *typed) cond(depth int) string {
	if depth > 0 {
		switch g.r.IntN(8) {
		case 0:
			return g.cond(depth-1) + " & " + g.cond(depth-1)
		case 1:
			return g.cond(depth-1) + " | " + g.cond(depth-1)
		case 2:
			return "(" + g.cond(depth-1) + ")"
		}
	}
	// the left operand is typed on its own and is the right operand's hint
	if t := pick(g.r, g.valueTypes); t != "string" && t != "int" && g.chance(0.5) {
		if left := g.selfTyped(t, depth); left != "" {
			return left + " " + pick(g.r, []string{"=", "!"}) + " " + g.expr(t, depth)
		}
	}
	return g.selfTyped("int", depth) + " " + pick(g.r, []string{"=", "!", "<", ">", "<=", ">="}) + " " + g.expr("int", depth)
}

func (g *typed) block(b *strings.Builder, indent string, n, depth int) {
	g.scopes = append(g.scopes, nil)
	for range n {
		g.stmt(b, indent, depth)
	}
	g.scopes = g.scopes[:len(g.scopes)-1]
}

func (g *typed) returnStmt(depth int) string {
	if len(g.cur.returns) == 0 {
		if g.chance(0.3) {
			return "return();"
		}
		return "return;"
	}
	vals := make([]string, len(g.cur.returns))
	for i, t := range g.cur.returns {
		vals[i] = g.expr(t, depth)
	}
	return "return(" + strings.Join(vals, ", ") + ");"
}

// scriptRef writes a call of a command that takes a script and its
// arguments: queue, the timers, the star forms.
func (g *typed) scriptRef(depth int) string {
	dot := ""
	need := "active_player"
	if g.chance(0.2) {
		dot, need = ".", "active_player2"
	}
	if !g.usable([]string{need}) {
		return ""
	}
	args := func(s typedScript) string {
		out := ""
		for _, p := range s.params {
			out += ", " + g.expr(p.typ, depth-1)
		}
		return out
	}
	switch g.r.IntN(6) {
	case 0, 1:
		if qs := g.byKind["queue"]; len(qs) > 0 {
			q := pick(g.r, qs)
			name := dot + pick(g.r, []string{"queue", "weakqueue", "strongqueue"})
			if g.chance(0.5) {
				list := strings.TrimPrefix(args(q), ", ")
				return fmt.Sprintf("%s*(%s, %s)(%s);", name, q.name, g.expr("int", depth-1), list)
			}
			// the plain form takes one int, whatever the queue's parameters
			return fmt.Sprintf("%s(%s, %s, %s);", name, q.name, g.expr("int", depth-1), g.expr("int", depth-1))
		}
	case 2:
		if qs := g.byKind["queue"]; len(qs) > 0 {
			q := pick(g.r, qs)
			if g.chance(0.5) {
				list := strings.TrimPrefix(args(q), ", ")
				return fmt.Sprintf("%slongqueue*(%s, %s, %s)(%s);", dot, q.name, g.expr("int", depth-1), g.expr("int", depth-1), list)
			}
			return fmt.Sprintf("%slongqueue(%s, %s, %s, %s);", dot, q.name, g.expr("int", depth-1), g.expr("int", depth-1), g.expr("int", depth-1))
		}
	case 3:
		if ts := g.byKind["timer"]; len(ts) > 0 {
			t := pick(g.r, ts)
			return fmt.Sprintf("%ssettimer(%s, %s%s);", dot, t.name, g.expr("int", depth-1), args(t))
		}
	case 4:
		if ts := g.byKind["softtimer"]; len(ts) > 0 {
			t := pick(g.r, ts)
			return fmt.Sprintf("%ssofttimer(%s, %s%s);", dot, t.name, g.expr("int", depth-1), args(t))
		}
	default:
		if ws := g.byKind["walktrigger"]; len(ws) > 0 && g.usable([]string{"active_player"}) {
			return fmt.Sprintf("walktrigger(%s);", pick(g.r, ws).name)
		}
	}
	return ""
}

// stmt writes one statement.
func (g *typed) stmt(b *strings.Builder, indent string, depth int) {
	line := func(s string) { b.WriteString(indent + s + "\n") }
	for range 4 {
		switch g.r.IntN(26) {
		case 0, 1, 2: // declaration
			t := pick(g.r, g.valueTypes)
			if g.chance(0.1) {
				t = pick(g.r, g.declTypes)
			}
			name := g.fresh("v")
			if g.chance(0.25) {
				line(fmt.Sprintf("def_%s $%s;", t, name))
			} else {
				line(fmt.Sprintf("def_%s $%s = %s;", t, name, g.expr(t, depth)))
			}
			g.declare(typedLocal{name: name, typ: t})
			return
		case 3: // array declaration
			if g.cur.trigger != "proc" && g.safe {
				continue
			}
			t := pick(g.r, g.arrayTypes)
			name := g.fresh("a")
			line(fmt.Sprintf("def_%s $%s(%s);", t, name, g.expr("int", depth)))
			g.declare(typedLocal{name: name, typ: t, array: true})
			return
		case 4, 5: // assignment to a local
			t := pick(g.r, g.valueTypes)
			if ls := g.locals(t, false); len(ls) > 0 {
				line(fmt.Sprintf("$%s = %s;", pick(g.r, ls).name, g.expr(t, depth)))
				return
			}
		case 6: // assignment to an array element
			t := pick(g.r, g.arrayTypes)
			if ls := g.locals(t, true); len(ls) > 0 {
				line(fmt.Sprintf("$%s(%s) = %s;", pick(g.r, ls).name, g.expr("int", depth), g.expr(t, depth)))
				return
			}
		case 7: // assignment to a game variable
			v := pick(g.r, g.d.varps)
			need := "active_player"
			if v.protected {
				need = "p_active_player"
			}
			if g.usable([]string{need}) && g.d.types[v.typ] != nil {
				line(fmt.Sprintf("%%%s = %s;", v.name, g.expr(v.typ, depth)))
				return
			}
		case 8: // assignment to several variables
			var left, right []string
			for range 2 + g.r.IntN(2) {
				t := pick(g.r, g.declTypes)
				if ls := g.locals(t, false); len(ls) > 0 {
					left = append(left, "$"+pick(g.r, ls).name)
					right = append(right, g.expr(t, depth))
				}
			}
			if len(left) > 1 {
				line(strings.Join(left, ", ") + " = " + strings.Join(right, ", ") + ";")
				return
			}
		case 9: // assignment from a call that returns several values
			var sources []string
			var types [][]string
			for _, p := range g.byKind["proc"] {
				if len(p.returns) > 1 {
					sources, types = append(sources, g.procCall(p, depth)), append(types, p.returns)
				}
			}
			if len(g.tuples) > 0 {
				if c := pick(g.r, g.tuples); g.commandOK(c) {
					sources, types = append(sources, g.call(c, depth)), append(types, c.returns)
				}
			}
			if len(sources) > 0 {
				k := g.r.IntN(len(sources))
				var left []string
				for _, t := range types[k] {
					ls := g.locals(t, false)
					if len(ls) == 0 {
						break
					}
					left = append(left, "$"+pick(g.r, ls).name)
				}
				if len(left) == len(types[k]) {
					line(strings.Join(left, ", ") + " = " + sources[k] + ";")
					return
				}
			}
		case 10, 11: // if
			if depth <= 0 {
				continue
			}
			line("if (" + g.cond(depth-1) + ") {")
			g.block(b, indent+"    ", 1+g.r.IntN(2), depth-1)
			switch g.r.IntN(4) {
			case 0:
				line("} else {")
				g.block(b, indent+"    ", 1+g.r.IntN(2), depth-1)
				line("}")
			case 1:
				line("} else if (" + g.cond(depth-1) + ") {")
				g.block(b, indent+"    ", 1, depth-1)
				line("}")
			default:
				line("}")
			}
			return
		case 12: // if without braces
			if depth <= 0 {
				continue
			}
			line("if (" + g.cond(depth-1) + ")")
			g.block(b, indent+"    ", 1, 0)
			if g.chance(0.3) {
				line("else")
				g.block(b, indent+"    ", 1, 0)
			}
			return
		case 13: // while
			if depth <= 0 {
				continue
			}
			line("while (" + g.cond(depth-1) + ") {")
			g.block(b, indent+"    ", 1+g.r.IntN(2), depth-1)
			line("}")
			return
		case 14: // switch
			if depth <= 0 {
				continue
			}
			t := pick(g.r, g.switchTypes)
			if !slices.Contains(g.valueTypes, t) || t == "string" {
				continue
			}
			line(fmt.Sprintf("switch_%s (%s) {", t, g.expr(t, depth-1)))
			seen := map[string]bool{}
			for range 1 + g.r.IntN(3) {
				var keys []string
				for range 1 + g.r.IntN(2) {
					if k := g.literal(t, 0); !seen[k] {
						seen[k] = true
						keys = append(keys, k)
					}
				}
				if len(keys) == 0 {
					continue
				}
				if g.chance(0.5) {
					line("    case " + strings.Join(keys, ", ") + " :")
					g.block(b, indent+"        ", g.r.IntN(3), depth-1)
				} else {
					g.scopes = append(g.scopes, nil)
					var one strings.Builder
					g.stmt(&one, "", 0)
					g.scopes = g.scopes[:len(g.scopes)-1]
					line("    case " + strings.Join(keys, ", ") + " : " + strings.TrimSpace(strings.ReplaceAll(one.String(), "\n", " ")))
				}
			}
			if g.chance(0.5) {
				line("    case default :")
				g.block(b, indent+"        ", 1, depth-1)
			}
			line("}")
			return
		case 15: // return
			if g.chance(0.3) && depth > 0 {
				line("if (" + g.cond(depth-1) + ") {")
				line("    " + g.returnStmt(depth))
				line("}")
				return
			}
		case 16, 17, 18: // a command as a statement
			var c *genCommand
			if g.chance(0.6) {
				c = pick(g.r, g.units)
			} else {
				c = pick(g.r, g.d.commands)
				if !c.declared || dynamicCommands[strings.TrimSuffix(strings.TrimPrefix(c.name, "."), "*")] || strings.HasSuffix(c.name, "*") {
					continue
				}
			}
			if g.commandOK(c) {
				line(g.call(c, depth) + ";")
				return
			}
		case 19: // a proc as a statement
			if ps := g.byKind["proc"]; len(ps) > 0 {
				line(g.procCall(pick(g.r, ps), depth) + ";")
				return
			}
		case 20: // a jump
			if ls := g.byKind["label"]; len(ls) > 0 && g.cur.trigger != "proc" {
				l := pick(g.r, ls)
				args := make([]string, len(l.params))
				for i, p := range l.params {
					args[i] = g.expr(p.typ, depth)
				}
				if len(args) == 0 && g.chance(0.5) {
					line("@" + l.name + ";")
				} else {
					line("@" + l.name + "(" + strings.Join(args, ", ") + ");")
				}
				return
			}
		case 21: // a block
			if depth > 0 {
				line("{")
				g.block(b, indent+"    ", g.r.IntN(3), depth-1)
				line("}")
				return
			}
		case 22: // an empty statement
			line(";")
			return
		case 23, 24: // queue, timers, walktrigger
			if s := g.scriptRef(depth); s != "" {
				line(s)
				return
			}
		case 25: // a value nobody uses
			t := pick(g.r, g.declTypes)
			if s := g.special(t, depth); s != "" {
				line(s + ";")
				return
			}
		}
	}
	line(";")
}

// subject is a subject for a script of the given trigger.
func (g *typed) subject(t *genTrigger) string {
	switch t.subject {
	case "None":
		return "_"
	case "Name":
		return g.fresh(t.name[:1] + "s")
	}
	if t.global && g.chance(0.15) {
		return "_"
	}
	if t.category && g.chance(0.2) && len(g.d.names["category"]) > 0 {
		return "_" + pick(g.r, g.d.names["category"])
	}
	switch t.subjectType {
	case "coord": // a zone: its local coordinates are multiples of 8
		return fmt.Sprintf("%d_%d_%d_%d_%d", g.r.IntN(4), g.r.IntN(100), g.r.IntN(100), 8*g.r.IntN(8), 8*g.r.IntN(8))
	case "mapzone": // a map square, on level 0
		return fmt.Sprintf("0_%d_%d", g.r.IntN(100), g.r.IntN(100))
	}
	if names := g.d.names[t.subjectType]; len(names) > 0 {
		return pick(g.r, names)
	}
	return "_"
}

func (g *typed) paramList(max int) []genParam {
	var out []genParam
	for range g.r.IntN(max + 1) {
		out = append(out, genParam{typ: pick(g.r, g.valueTypes), name: g.fresh("p")})
	}
	return out
}

func header(s typedScript) string {
	h := "[" + s.trigger + "," + s.name + "]"
	if len(s.params) > 0 || len(s.returns) > 0 {
		ps := make([]string, len(s.params))
		for i, p := range s.params {
			ps[i] = p.typ + " $" + p.name
		}
		h += "(" + strings.Join(ps, ", ") + ")"
	}
	if len(s.returns) > 0 {
		h += "(" + strings.Join(s.returns, ", ") + ")"
	}
	return h
}

// source writes one source: a handful of scripts that name each other.
func (g *typed) source(poison, unsafePointers bool) string {
	g.safe = !unsafePointers
	g.procs, g.byKind, g.seq, g.site, g.poison = nil, map[string][]typedScript{}, 0, 0, 0

	var scripts []typedScript
	add := func(s typedScript) {
		scripts = append(scripts, s)
		g.byKind[s.trigger] = append(g.byKind[s.trigger], s)
	}
	for range 1 + g.r.IntN(3) {
		s := typedScript{trigger: "proc", name: g.fresh("pr"), params: g.paramList(3)}
		for range g.r.IntN(3) {
			s.returns = append(s.returns, pick(g.r, g.valueTypes))
		}
		add(s)
	}
	for _, kind := range []string{"label", "queue", "timer", "softtimer", "walktrigger", "debugproc"} {
		for range g.r.IntN(2) {
			s := typedScript{trigger: kind, name: g.fresh(kind[:2])}
			if g.d.triggerBy[kind].allowParams {
				s.params = g.paramList(2)
			}
			add(s)
		}
	}
	for range g.r.IntN(3) {
		t := pick(g.r, g.d.triggers)
		if t.name == "command" || t.subject == "Name" {
			continue
		}
		s := typedScript{trigger: t.name, name: g.subject(t)}
		if t.allowReturns && t.returns != "-" {
			s.returns = []string{t.returns}
		}
		add(s)
	}
	g.r.Shuffle(len(scripts), func(i, j int) { scripts[i], scripts[j] = scripts[j], scripts[i] })

	// count the expression sites first, to place the poison
	var out strings.Builder
	write := func() {
		out.Reset()
		g.site = 0
		for _, s := range scripts {
			g.cur = s
			g.have = map[string]bool{}
			// a proc and a label are checked again from every script that
			// names them: held to the pointer rules, they use no pointer
			if t := g.d.triggerBy[s.trigger]; t != nil && s.trigger != "proc" && s.trigger != "label" {
				for _, p := range t.pointers {
					g.have[p] = true
				}
			}
			g.scopes = [][]typedLocal{nil}
			for _, p := range s.params {
				g.declare(typedLocal{name: p.name, typ: p.typ})
			}
			out.WriteString(header(s) + "\n")
			for range g.r.IntN(6) {
				g.stmt(&out, "", 2)
			}
			if len(s.returns) > 0 || g.chance(0.2) {
				out.WriteString(g.returnStmt(1) + "\n")
			}
			out.WriteString("\n")
		}
	}
	if !poison {
		write()
		return out.String()
	}
	// generate once with a copy of the generator's random state to learn the
	// number of sites, then again with the poison placed
	seed1, seed2 := g.r.Uint64(), g.r.Uint64()
	saved, seq := g.r, g.seq
	g.r = rand.New(rand.NewPCG(seed1, seed2))
	write()
	sites := g.site
	g.r, g.seq = rand.New(rand.NewPCG(seed1, seed2)), seq
	g.poison = 1 + saved.IntN(max(sites, 1))
	write()
	g.r = saved
	return out.String()
}
