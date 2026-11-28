package main

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
)

// The generator. It walks the grammar of the runescript this pin bundles
// (RuneScriptParser.g4 / RuneScriptLexer.g4 at 0.9.4) — every statement and
// expression alternative, in proc, label and trigger scripts — choosing, at
// each place a value is wanted, something the pin's symbols make of that
// type: a literal, a local, a game variable, a constant, a command or proc
// call, a calc, a name. From such a source it makes the kinds below.
const (
	kindValid   = "v" // the source as generated
	kindToken   = "t" // one token changed, dropped, duplicated or swapped with its neighbour
	kindType    = "w" // an expression of another type in one position
	kindSpacing = "s" // the same tokens run together or pulled apart, or a comment put between two
	kindContent = "c" // scripts of the reference content, with the procs and labels they call
	kindMutated = "m" // the same with one piece changed, dropped, duplicated or swapped
)

type tok struct {
	s    string
	glue bool // no space before
}

type sig struct {
	trigger, name   string
	params, returns []string
	pnames          []string
}

type gen struct {
	w *world
	r *rand.Rand

	out    []tok
	glued  bool
	scopes []map[string]string // local name -> type ("int", "intarray", ...)
	order  []string            // locals in declaration order, innermost last
	procs  []sig
	labels []sig
	queues []sig // queue, timer, softtimer, walktrigger scripts
	cur    sig
	avail  map[string]bool // the pointers the current script's trigger gives; nil: do not care
	budget int             // statements left
	wrong  int             // expression sites until one gets another type; < 0 never
	plain  int             // > 0: where a constant has no type to be read as (no hint reaches it)
}

func (g *gen) n(n int) int    { return g.r.IntN(n) }
func (g *gen) p(pct int) bool { return g.r.IntN(100) < pct }
func (g *gen) pick(l []string) string {
	if len(l) == 0 {
		return "null"
	}
	return l[g.n(len(l))]
}

// t appends tokens.
func (g *gen) t(tokens ...string) {
	for _, s := range tokens {
		g.out = append(g.out, tok{s: s, glue: g.glued})
		g.glued = false
	}
}

// j appends a token with no space before it.
func (g *gen) j(s string) {
	g.out = append(g.out, tok{s: s, glue: true})
	g.glued = false
}

func (g *gen) nl() { g.out = append(g.out, tok{s: "\n"}) }

func render(tokens []tok) string {
	var b strings.Builder
	for i, t := range tokens {
		if t.s == "\n" {
			b.WriteByte('\n')
			continue
		}
		if i > 0 && !t.glue && tokens[i-1].s != "\n" {
			b.WriteByte(' ')
		}
		b.WriteString(t.s)
	}
	if s := b.String(); !strings.HasSuffix(s, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

// names a source may give its locals, scripts and subjects: plain ones and
// every other alternative of the grammar's `identifier` and
// `advancedIdentifier`.
var (
	plainNames = []string{"a", "b", "c", "i", "n", "x", "y", "count", "total", "msg", "ok", "tmp", "val", "last", "slot", "who"}
	oddNames   = []string{"if", "else", "while", "return", "calc", "default", "true", "false", "null", "def_int", "switch_int", "intarray",
		"0x1f", "1_2_3", "0_1_2_3_4", "a.b", "a:b", "a+b", "x1", "_", "def_", "array", "int", "string"}
	// identifiers of the grammar (`identifier`, without the keywords only
	// `advancedIdentifier` has): what a script or a command may be called
	oddScriptNames = []string{"default", "true", "false", "null", "def_int", "switch_int", "intarray", "0x1f", "1_2_3", "0_1_2_3_4", "a.b", "x1", "int"}
	scriptNames    = []string{"alpha", "beta", "gamma", "delta", "util_a", "util_b", "helper", "check", "do_it", "next_step"}
)

func (g *gen) localName() string {
	if g.p(6) {
		return g.pick(oddNames)
	}
	return g.pick(plainNames)
}

func (g *gen) push() { g.scopes = append(g.scopes, map[string]string{}) }
func (g *gen) pop() {
	top := g.scopes[len(g.scopes)-1]
	g.order = g.order[:len(g.order)-len(top)]
	g.scopes = g.scopes[:len(g.scopes)-1]
}

func (g *gen) declare(name, t string) bool {
	for _, s := range g.scopes {
		if _, ok := s[name]; ok {
			return false
		}
	}
	g.scopes[len(g.scopes)-1][name] = t
	g.order = append(g.order, name)
	return true
}

func (g *gen) typeOf(name string) string {
	for _, s := range g.scopes {
		if t, ok := s[name]; ok {
			return t
		}
	}
	return ""
}

// localsOf lists the locals of a type.
func (g *gen) localsOf(t string) []string {
	var out []string
	for _, name := range g.order {
		if g.typeOf(name) == t {
			out = append(out, name)
		}
	}
	return out
}

func (g *gen) valueType() string {
	switch r := g.n(100); {
	case r < 40:
		return "int"
	case r < 55:
		return "string"
	case r < 63:
		return "boolean"
	case r < 70:
		return "coord"
	case r < 78:
		return g.pick([]string{"obj", "namedobj"})
	}
	return g.pick(g.w.valueTypes)
}

// ---- expressions ----

func (g *gen) intLiteral() string {
	switch g.n(20) {
	case 0:
		return "0"
	case 1:
		return "-1"
	case 2:
		return fmt.Sprintf("0x%X", g.n(1<<16))
	case 3:
		return "2147483647"
	case 4:
		return "-2147483648"
	case 5:
		return fmt.Sprintf("%03d", g.n(100))
	case 6:
		return fmt.Sprintf("-%d", g.n(1000))
	case 7:
		return fmt.Sprintf("0x%x", g.r.Uint32())
	}
	return fmt.Sprint(g.n(200))
}

var stringTexts = []string{"hello", "You can't do that.", "a", "", " ", "Nothing interesting happens", "x y z", "100%", "it's", "@red@text", "a\\\\b", "say \\\"hi\\\"", "1 \\< 2", "#1", "ça"}

// stringLit emits a string: plain, or joined with tags and interpolated
// expressions.
func (g *gen) stringLit(depth int) {
	g.t("\"")
	parts := 1
	if depth > 0 && g.p(40) {
		parts = 1 + g.n(4)
	}
	for range parts {
		switch r := g.n(100); {
		case r < 45 || depth <= 0:
			g.j(g.pick(stringTexts))
		case r < 55:
			g.j(g.pick([]string{"<br>", "<col=ff0000>", "</col>", "<str>", "</str>", "<u=00ff00>", "<img=1>", "<gt>", "<lt>", "<shad=0>", "<col=", "<p,neutral>", "<p,happy>"}))
		default:
			g.j("<")
			g.glued = true
			if g.p(70) {
				g.expr("string", depth-1)
			} else {
				g.call("tostring", []string{"int"}, depth-1)
			}
			g.j(">")
		}
	}
	g.j("\"")
}

func (g *gen) literal(t string, depth int) {
	switch t {
	case "int":
		g.t(g.intLiteral())
	case "string":
		g.stringLit(depth)
	case "boolean":
		g.t(g.pick([]string{"true", "false"}))
	case "coord":
		g.t(fmt.Sprintf("%d_%d_%d_%d_%d", g.n(4), g.n(100), g.n(100), g.n(64), g.n(64)))
	case "char":
		g.t(g.pick([]string{"'a'", "'Z'", "'0'", "' '", "'\\\\'", "'\\''", "'é'"}))
	case "obj":
		g.t(g.pick(g.w.symbols["namedobj"]))
	default:
		if names := g.w.symbols[t]; len(names) > 0 && g.p(92) {
			g.t(g.pick(names))
		} else {
			g.t("null")
		}
	}
}

// usable reports whether the current script may call c: every pointer c
// requires is one the trigger gives.
func (g *gen) usable(c *command) bool {
	if g.avail == nil {
		return true
	}
	for _, p := range c.require {
		if !g.avail[p] {
			return false
		}
	}
	return true
}

func (g *gen) commandReturning(t string) *command {
	list := g.w.byReturn[t]
	for range 8 {
		if len(list) == 0 {
			return nil
		}
		if c := list[g.n(len(list))]; g.usable(c) && len(c.params) <= 4 {
			return c
		}
	}
	return nil
}

func (g *gen) args(params []string, depth int) {
	for i, p := range params {
		if i > 0 {
			g.j(",")
		}
		g.expr(p, depth)
	}
}

func (g *gen) call(name string, params []string, depth int) {
	g.t(name)
	if len(params) == 0 && g.p(50) {
		return
	}
	g.j("(")
	g.glued = true
	g.args(params, depth)
	g.j(")")
}

func (g *gen) procCall(s sig, depth int) {
	g.t("~")
	g.j(s.name)
	if len(s.params) == 0 && g.p(50) {
		return
	}
	g.j("(")
	g.glued = true
	g.args(s.params, depth)
	g.j(")")
}

func (g *gen) procsReturning(t string) []sig {
	var out []sig
	for _, p := range g.procs {
		if len(p.returns) == 1 && p.returns[0] == t {
			out = append(out, p)
		}
	}
	return out
}

// expr emits an expression of type t.
func (g *gen) expr(t string, depth int) {
	if g.wrong >= 0 {
		if g.wrong == 0 {
			g.wrong = -1
			other := g.valueType()
			for other == t {
				other = g.valueType()
			}
			t = other
		} else {
			g.wrong--
		}
	}
	if strings.HasSuffix(t, "array") && t != "array" {
		if names := g.localsOf(t); len(names) > 0 {
			g.t(g.pick(names))
		} else {
			g.t("null")
		}
		return
	}
	if !slices.Contains(g.w.typeNames, t) || slices.Contains([]string{"proc", "label", "queue", "timer", "softtimer", "walktrigger", "ai_walktrigger", "varp", "varbit", "dbcolumn"}, t) {
		g.special(t)
		return
	}
	if depth <= 0 {
		if names := g.localsOf(t); len(names) > 0 && g.p(40) {
			g.local(g.pick(names))
		} else {
			g.literal(t, 0)
		}
		return
	}
	for range 6 {
		switch r := g.n(100); {
		case r < 28:
			g.literal(t, depth-1)
			return
		case r < 48:
			if names := g.localsOf(t); len(names) > 0 {
				g.local(g.pick(names))
				return
			}
		case r < 54:
			var vars []gameVar
			for _, v := range g.w.vars {
				if v.typ == t && (g.avail == nil || v.kind == "vars" || v.kind == "varp" && g.avail["active_player"] || v.kind == "varn" && g.avail["active_npc"]) {
					vars = append(vars, v)
				}
			}
			if len(vars) > 0 {
				g.t("%")
				g.j(vars[g.n(len(vars))].name)
				return
			}
		case r < 60:
			if g.plain > 0 && g.p(95) {
				continue
			}
			var names []string
			for _, c := range g.w.constants {
				if c.typ == t {
					names = append(names, c.name)
				}
			}
			if len(names) > 0 {
				g.t("^")
				g.j(g.pick(names))
				return
			}
		case r < 78:
			if c := g.commandReturning(t); c != nil {
				g.call(c.name, c.params, depth-1)
				return
			}
		case r < 86:
			if procs := g.procsReturning(t); len(procs) > 0 {
				g.procCall(procs[g.n(len(procs))], depth-1)
				return
			}
		case r < 92:
			if t == "int" {
				g.t("calc")
				g.j("(")
				g.glued = true
				g.arith(depth - 1)
				g.j(")")
				return
			}
		case r < 95:
			g.t("(")
			g.glued = true
			g.expr(t, depth-1)
			g.j(")")
			return
		case r < 97:
			if arrays := g.localsOf(t + "array"); len(arrays) > 0 {
				g.t("$")
				g.j(g.pick(arrays))
				g.j("(")
				g.glued = true
				g.plain++
				g.expr("int", depth-1)
				g.plain--
				g.j(")")
				return
			}
		case r < 99:
			if g.dynamic(t, depth-1) {
				return
			}
		default:
			g.t("null")
			return
		}
	}
	g.literal(t, depth-1)
}

func (g *gen) local(name string) {
	g.t("$")
	if g.p(3) {
		g.t(name)
	} else {
		g.j(name)
	}
}

// special emits something for a parameter type that is no value type: a
// script reference, a variable reference, a column.
func (g *gen) special(t string) {
	names := func(list []sig, trig string) []string {
		var out []string
		for _, s := range list {
			if trig == "" || s.trigger == trig {
				out = append(out, s.name)
			}
		}
		return out
	}
	switch t {
	case "proc":
		g.t(g.pick(names(g.procs, "")))
	case "label":
		g.t(g.pick(names(g.labels, "")))
	case "queue", "timer", "softtimer", "walktrigger":
		g.t(g.pick(names(g.queues, t)))
	case "varp", "varbit":
		g.t(g.w.vars[g.n(len(g.w.vars))].name)
	case "dbcolumn":
		if len(g.w.columns) > 0 {
			g.t(g.w.columns[g.n(len(g.w.columns))].name)
			return
		}
		g.t("null")
	default:
		g.t(g.pick([]string{"null", "0", "foo"}))
	}
}

// dynamic emits a call of a command a dynamic handler types, giving t.
func (g *gen) dynamic(t string, depth int) bool {
	switch g.n(3) {
	case 0: // a param command
		var fit []typedName
		for _, p := range g.w.params {
			if p.typ == t {
				fit = append(fit, p)
			}
		}
		if len(fit) == 0 {
			return false
		}
		param := fit[g.n(len(fit))].name
		switch g.n(7) {
		case 0:
			g.t("oc_param")
			g.j("(")
			g.glued = true
			g.expr("obj", depth)
		case 1:
			g.t("nc_param")
			g.j("(")
			g.glued = true
			g.expr("npc", depth)
		case 2:
			g.t("lc_param")
			g.j("(")
			g.glued = true
			g.expr("loc", depth)
		case 3:
			g.t("struct_param")
			g.j("(")
			g.glued = true
			g.expr("struct", depth)
		default:
			g.t(g.pick([]string{"npc_param", "loc_param", "obj_param"}))
			g.j("(")
			g.j(param)
			g.j(")")
			return true
		}
		g.j(",")
		g.t(param)
		g.j(")")
		return true
	case 1: // enum(input, output, enum, key)
		in := g.pick([]string{"int", "int", "namedobj", "obj", "npc", "loc", "stat", "coord", "string", "component"})
		g.t("enum")
		g.j("(")
		g.j(in)
		g.j(",")
		g.t(t)
		g.j(",")
		g.expr("enum", depth)
		g.j(",")
		g.expr(in, depth)
		g.j(")")
		return true
	default: // db_getfield(row, column, n)
		var fit []column
		for _, c := range g.w.columns {
			if len(c.types) == 1 && c.types[0] == t {
				fit = append(fit, c)
			}
		}
		if len(fit) == 0 {
			return false
		}
		g.t("db_getfield")
		g.j("(")
		g.glued = true
		g.expr("dbrow", depth)
		g.j(",")
		g.t(fit[g.n(len(fit))].name)
		g.j(",")
		g.t(fmt.Sprint(g.n(2)))
		g.j(")")
		return true
	}
}

// arith emits the inside of a calc: the grammar's `arithmetic`.
func (g *gen) arith(depth int) {
	if depth <= 0 || g.p(35) {
		g.expr("int", depth)
		return
	}
	if g.p(15) {
		g.t("(")
		g.glued = true
		g.arith(depth - 1)
		g.j(")")
		return
	}
	g.arith(depth - 1)
	g.t(g.pick([]string{"+", "-", "*", "/", "%", "&", "|", "+", "-", "*"}))
	g.arith(depth - 1)
}

// cond emits the grammar's `condition`.
func (g *gen) cond(depth int) {
	if depth > 0 && g.p(25) {
		g.cond(depth - 1)
		g.t(g.pick([]string{"&", "|"}))
		g.cond(depth - 1)
		return
	}
	if depth > 0 && g.p(10) {
		g.t("(")
		g.glued = true
		g.cond(depth - 1)
		g.j(")")
		return
	}
	// The left side of `=` / `!` is read without a hint and the right side
	// as what the left turned out to be: no constant on the left, and for
	// an obj a variable or a command there (a name is a namedobj, which an
	// obj is not).
	t := g.valueType()
	for t == "string" || t == "obj" && len(g.localsOf("obj")) == 0 {
		t = g.valueType()
	}
	g.plain++
	if t == "obj" {
		g.local(g.pick(g.localsOf("obj")))
	} else {
		g.expr(t, depth)
	}
	g.plain--
	if t == "int" {
		g.t(g.pick([]string{"=", "!", "<", ">", "<=", ">="}))
	} else {
		g.t(g.pick([]string{"=", "!"}))
	}
	g.expr(t, depth)
}

// ---- statements ----

func (g *gen) block(depth int) {
	g.t("{")
	g.nl()
	g.push()
	for range 1 + g.n(3) {
		g.statement(depth - 1)
	}
	g.pop()
	g.t("}")
	g.nl()
}

func (g *gen) returnStmt() {
	g.t("return")
	if len(g.cur.returns) > 0 || g.p(10) {
		g.j("(")
		g.glued = true
		if len(g.cur.returns) >= 2 && g.p(30) {
			// a call that gives all the values at once
			for _, p := range g.procs {
				if slices.Equal(p.returns, g.cur.returns) && p.name != g.cur.name {
					g.procCall(p, 1)
					g.j(")")
					g.j(";")
					g.nl()
					return
				}
			}
		}
		g.args(g.cur.returns, 2)
		g.j(")")
	}
	g.j(";")
	g.nl()
}

func (g *gen) statement(depth int) {
	g.budget--
	if g.budget < 0 || depth <= 0 {
		g.simple()
		return
	}
	switch r := g.n(100); {
	case r < 12:
		g.t("if")
		g.t("(")
		g.glued = true
		g.cond(2)
		g.j(")")
		if g.p(80) {
			g.block(depth)
		} else {
			g.simple()
		}
		if g.p(35) {
			g.t("else")
			if g.p(25) {
				g.t("if")
				g.t("(")
				g.glued = true
				g.cond(1)
				g.j(")")
			}
			g.block(depth)
		}
	case r < 16:
		g.t("while")
		g.t("(")
		g.glued = true
		g.cond(2)
		g.j(")")
		g.block(depth)
	case r < 22:
		g.switchStmt(depth)
	case r < 25:
		g.block(depth)
	case r < 29:
		g.returnStmt()
	default:
		g.simple()
	}
}

func (g *gen) switchStmt(depth int) {
	t := g.pick([]string{"int", "int", "int", "obj", "namedobj", "coord", "boolean", "stat", "loc", "npc", "component", "char", "seq", "inv"})
	if g.p(8) {
		t = g.valueType()
	}
	g.t("switch_" + t)
	g.t("(")
	g.glued = true
	g.expr(t, 2)
	g.j(")")
	g.t("{")
	g.nl()
	hasDefault := false
	for range g.n(4) {
		g.t("case")
		if !hasDefault && g.p(20) {
			g.t("default")
			hasDefault = true
		} else {
			for k := range 1 + g.n(3) {
				if k > 0 {
					g.j(",")
				}
				if g.p(10) {
					var names []string
					for _, c := range g.w.constants {
						if c.typ == t {
							names = append(names, c.name)
						}
					}
					if len(names) > 0 {
						g.t("^")
						g.j(g.pick(names))
						continue
					}
				}
				g.literal(t, 0)
			}
		}
		g.t(":")
		g.nl()
		g.push()
		for range g.n(3) {
			g.statement(depth - 1)
		}
		g.pop()
	}
	g.t("}")
	g.nl()
}

// simple emits a statement without a body.
func (g *gen) simple() {
	for range 6 {
		switch r := g.n(100); {
		case r < 24: // declaration
			t := g.valueType()
			name := g.localName()
			if g.typeOf(name) != "" {
				continue
			}
			g.t("def_" + t)
			g.t("$")
			g.j(name)
			if g.p(75) {
				g.t("=")
				g.expr(t, 3)
			}
			g.j(";")
			g.nl()
			g.declare(name, t)
			return
		case r < 28: // array declaration
			t := g.pick([]string{"int", "int", "int", "obj", "coord", "boolean", "npc", "loc"})
			if g.p(4) {
				t = "string"
			}
			name := g.localName()
			if g.typeOf(name) != "" {
				continue
			}
			g.t("def_" + t)
			g.t("$")
			g.j(name)
			g.j("(")
			g.glued = true
			g.expr("int", 2)
			g.j(")")
			g.j(";")
			g.nl()
			g.declare(name, t+"array")
			return
		case r < 42: // assignment
			if g.assign() {
				return
			}
		case r < 78: // command
			c := g.w.commands[g.n(len(g.w.commands))]
			if !g.usable(c) || len(c.params) > 5 {
				continue
			}
			g.call(c.name, c.params, 3)
			g.j(";")
			g.nl()
			return
		case r < 86: // proc call
			if len(g.procs) == 0 {
				continue
			}
			g.procCall(g.procs[g.n(len(g.procs))], 3)
			g.j(";")
			g.nl()
			return
		case r < 89: // jump (a proc may not: "Unable to jump to labels from within a proc.")
			if len(g.labels) == 0 || g.cur.trigger == "proc" && g.p(85) {
				continue
			}
			l := g.labels[g.n(len(g.labels))]
			g.t("@")
			g.j(l.name)
			if len(l.params) > 0 || g.p(50) {
				g.j("(")
				g.glued = true
				g.args(l.params, 2)
				g.j(")")
			}
			g.j(";")
			g.nl()
			return
		case r < 95: // a queue, timer or walktrigger
			if g.queueCall() {
				return
			}
		case r < 97: // a bare value
			g.expr(g.valueType(), 2)
			g.j(";")
			g.nl()
			return
		case r < 98:
			g.t(";")
			g.nl()
			return
		default:
			if g.dbFind() {
				return
			}
		}
	}
	g.t("mes")
	g.j("(")
	g.glued = true
	g.expr("string", 2)
	g.j(")")
	g.j(";")
	g.nl()
}

func (g *gen) assign() bool {
	type target struct {
		emit func()
		t    string
	}
	var targets []target
	for _, name := range g.order {
		t := g.typeOf(name)
		if elem, ok := strings.CutSuffix(t, "array"); ok && elem != "" {
			targets = append(targets, target{func() {
				g.t("$")
				g.j(name)
				g.j("(")
				g.glued = true
				g.plain++
				g.expr("int", 1)
				g.plain--
				g.j(")")
			}, elem})
		} else {
			targets = append(targets, target{func() { g.local(name) }, t})
		}
	}
	if g.p(30) || len(targets) == 0 {
		v := g.w.vars[g.n(len(g.w.vars))]
		if g.avail == nil || v.kind == "vars" || v.kind == "varp" && g.avail["p_active_player"] || v.kind == "varn" && g.avail["active_npc"] {
			targets = append(targets, target{func() {
				g.t("%")
				g.j(v.name)
			}, v.typ})
		}
	}
	if len(targets) == 0 {
		return false
	}
	n := 1
	if g.p(15) {
		n = 2 + g.n(2)
	}
	var types []string
	for i := range n {
		if i > 0 {
			g.j(",")
		}
		tg := targets[g.n(len(targets))]
		tg.emit()
		types = append(types, tg.t)
	}
	g.t("=")
	if n > 1 && g.p(40) {
		// one call that gives all the values
		for _, p := range g.procs {
			if slices.Equal(p.returns, types) {
				g.procCall(p, 2)
				g.j(";")
				g.nl()
				return true
			}
		}
		for _, c := range g.w.tuples {
			if slices.Equal(c.returns, types) && g.usable(c) {
				g.call(c.name, c.params, 2)
				g.j(";")
				g.nl()
				return true
			}
		}
	}
	g.args(types, 3)
	g.j(";")
	g.nl()
	return true
}

func (g *gen) queueCall() bool {
	if len(g.queues) == 0 {
		return false
	}
	q := g.queues[g.n(len(g.queues))]
	dot := ""
	if g.p(15) {
		dot = "."
	}
	switch q.trigger {
	case "walktrigger":
		g.t("walktrigger")
		g.j("(")
		g.j(q.name)
		g.j(")")
	case "timer", "softtimer":
		name := dot + map[string]string{"timer": "settimer", "softtimer": "softtimer"}[q.trigger]
		g.t(name)
		g.j("(")
		g.j(q.name)
		g.j(",")
		g.expr("int", 1)
		if len(q.params) > 0 {
			g.j(",")
			g.plain++
			g.args(q.params, 2)
			g.plain--
		}
		g.j(")")
	default:
		name := dot + g.pick([]string{"queue", "weakqueue", "strongqueue", "longqueue"})
		long := strings.HasSuffix(name, "longqueue")
		star := len(q.params) != 1 || q.params[0] != "int" || g.p(30)
		if star {
			g.t(name + "*")
		} else {
			g.t(name)
		}
		g.j("(")
		g.j(q.name)
		g.j(",")
		g.expr("int", 1)
		if !star {
			g.j(",")
			g.expr("int", 2)
		}
		if long {
			g.j(",")
			g.t(g.pick([]string{"^discard", "^accelerate", "0", "1"}))
		}
		g.j(")")
		if star {
			// the second list is read without hints
			g.j("(")
			g.glued = true
			g.plain++
			g.args(q.params, 2)
			g.plain--
			g.j(")")
		}
	}
	g.j(";")
	g.nl()
	return true
}

func (g *gen) dbFind() bool {
	if len(g.w.columns) == 0 {
		return false
	}
	c := g.w.columns[g.n(len(g.w.columns))]
	if strings.Count(c.name, ":") != 1 || len(c.types) != 1 && g.p(90) {
		return false
	}
	name := g.pick([]string{"db_find", "db_find_refine", "db_find_with_count", "db_find_refine_with_count"})
	g.t(name)
	g.j("(")
	g.j(c.name)
	g.j(",")
	g.args(c.types[:1], 2)
	g.j(")")
	g.j(";")
	g.nl()
	return true
}

// ---- scripts ----

func (g *gen) paramList() (types, names []string) {
	seen := map[string]bool{}
	for range g.n(4) {
		t := g.valueType()
		if g.p(6) {
			t = g.pick([]string{"intarray", "objarray", "coordarray", "label", "proc"})
		}
		name := g.localName()
		if seen[name] {
			continue
		}
		seen[name] = true
		types, names = append(types, t), append(names, name)
	}
	return types, names
}

// subject picks a script's subject for its trigger's subject mode.
func (g *gen) subject(tr *trigger.TriggerType) string {
	mode, typed := trigger.IsTypeMode(tr.SubjectMode)
	switch {
	case tr.SubjectMode == trigger.ModeNone:
		if g.p(92) {
			return "_"
		}
		return g.pick(scriptNames)
	case !typed:
		return g.pick(scriptNames)
	}
	t := mode.Type.Representation()
	switch r := g.n(100); {
	case r < 12:
		return "_"
	case r < 24 && len(g.w.categories) > 0:
		return "_" + g.pick(g.w.categories)
	case r < 27:
		return g.pick(scriptNames)
	}
	switch t {
	case "coord":
		return fmt.Sprintf("0_%d_%d_%d_%d", g.n(100), g.n(100), g.n(64), g.n(64))
	case "mapzone":
		return fmt.Sprintf("0_%d_%d", g.n(100), g.n(100))
	case "obj":
		t = "namedobj"
	}
	return g.pick(g.w.symbols[t])
}

func (g *gen) header(s sig) {
	g.nl()
	g.t("[")
	g.j(s.trigger)
	g.j(",")
	g.j(s.name)
	g.j("]")
	if len(s.params) > 0 || len(s.returns) > 0 || g.p(15) {
		g.j("(")
		for i, p := range s.params {
			if i > 0 {
				g.j(",")
			}
			if i == 0 {
				g.j(p)
			} else {
				g.t(p)
			}
			g.t("$")
			g.j(s.pnames[i])
		}
		g.j(")")
		if len(s.returns) > 0 || g.p(15) {
			g.j("(")
			for i, r := range s.returns {
				if i > 0 {
					g.j(",")
					g.t(r)
				} else {
					g.j(r)
				}
			}
			g.j(")")
		}
	}
	g.nl()
}

// source generates one source: a few scripts that may call each other.
func (g *gen) source() []tok {
	g.out, g.procs, g.labels, g.queues = nil, nil, nil, nil
	taken := map[string]bool{}
	var scripts []sig
	name := func() string {
		for {
			n := g.pick(scriptNames)
			if g.p(5) {
				n = g.pick(oddScriptNames)
			}
			if !taken[n] {
				taken[n] = true
				return n
			}
			if len(taken) >= len(scriptNames) {
				n = fmt.Sprintf("s%d", len(taken))
				taken[n] = true
				return n
			}
		}
	}
	for range 1 + g.n(4) {
		var s sig
		switch r := g.n(100); {
		case r < 40:
			s.trigger, s.name = "proc", name()
			s.params, s.pnames = g.paramList()
			for range g.n(10) / 4 {
				s.returns = append(s.returns, g.valueType())
			}
			g.procs = append(g.procs, s)
		case r < 50:
			s.trigger, s.name = "label", name()
			s.params, s.pnames = g.paramList()
			g.labels = append(g.labels, s)
		case r < 62:
			s.trigger, s.name = g.pick([]string{"queue", "queue", "timer", "softtimer", "walktrigger"}), name()
			if s.trigger != "walktrigger" {
				s.params, s.pnames = g.paramList()
			}
			g.queues = append(g.queues, s)
		default:
			tr := g.w.triggers[g.n(len(g.w.triggers))]
			if g.p(3) {
				// trigger names of other versions of the compiler, and none at all
				s.trigger = g.pick([]string{"ai_walktrigger", "if_button1", "if_button5", "if_buttond", "opnpc6", "clientscript", "command", "proc2"})
				s.name = g.pick(scriptNames)
			} else {
				s.trigger, s.name = tr.Identifier, g.subject(tr)
				if tr.AllowParameters && g.p(30) {
					s.params, s.pnames = g.paramList()
				}
				if tr.AllowReturns && tr.Returns != nil {
					s.returns = []string{tr.Returns.Representation()}
				}
			}
		}
		scripts = append(scripts, s)
	}
	// The pointers a script may use: those its trigger gives. A proc or a
	// label is called from the other scripts, so in most sources every
	// script keeps to what all the triggers of the source give; in some each
	// keeps to its own (and a call may then fail the caller); in some none
	// is kept to.
	pointers := func(trig string) map[string]bool {
		out := map[string]bool{}
		for _, tr := range g.w.triggers {
			if tr.Identifier == trig && tr.Pointers != nil {
				for _, p := range tr.Pointers.All() {
					out[p.Representation] = true
				}
			}
		}
		return out
	}
	mode := g.n(100)
	var common map[string]bool
	for _, s := range scripts {
		own := pointers(s.trigger)
		if common == nil {
			common = own
			continue
		}
		for p := range common {
			if !own[p] {
				delete(common, p)
			}
		}
	}
	for _, s := range scripts {
		g.cur = s
		switch {
		case mode < 65:
			g.avail = common
		case mode < 85:
			g.avail = pointers(s.trigger)
		default:
			g.avail = nil
		}
		g.header(s)
		g.scopes, g.order = nil, nil
		g.push()
		for i, p := range s.params {
			g.declare(s.pnames[i], p)
		}
		g.budget = 2 + g.n(10)
		for range 1 + g.n(6) {
			g.statement(3)
		}
		if len(s.returns) > 0 && g.p(90) {
			g.returnStmt()
		}
		g.pop()
	}
	return g.out
}

// replacements are what a changed token may become.
var replacements = []string{"(", ")", "{", "}", "[", "]", ",", ";", ":", "=", "!", "<", ">", "<=", ">=", "+", "-", "*", "/", "%", ".%", "&", "|", "$", "^", "~", "@", "\"",
	"if", "else", "while", "case", "default", "return", "calc", "true", "false", "null", "0", "1", "-1", "0x1F", "0_50_50_0_0", "1_2_3", "'a'",
	"def_int", "def_string", "switch_int", "intarray", "foo", "int", "string", "mes", "coins", "\"x\"", "<br>", "//", "/*", "*/", "\\", "#", "'"}

// mutate changes one token of a source.
func (g *gen) mutate(tokens []tok) []tok {
	out := slices.Clone(tokens)
	var at []int
	for i, t := range out {
		if t.s != "\n" {
			at = append(at, i)
		}
	}
	if len(at) < 2 {
		return out
	}
	i := at[g.n(len(at))]
	switch g.n(5) {
	case 0: // change
		out[i].s = g.pick(replacements)
	case 1: // change to another token of the source
		out[i].s = out[at[g.n(len(at))]].s
	case 2: // drop
		out = slices.Delete(out, i, i+1)
	case 3: // duplicate
		out = slices.Insert(out, i, out[i])
	default: // swap with the next
		k := slices.Index(at, i)
		if k+1 < len(at) {
			j := at[k+1]
			out[i].s, out[j].s = out[j].s, out[i].s
		}
	}
	return out
}

// respace renders the tokens with other spacing: run together, pulled
// apart, on separate lines, or with a comment between two.
func (g *gen) respace(tokens []tok) string {
	out := slices.Clone(tokens)
	header := false
	style := g.n(4)
	for i := range out {
		// a header stays as it is: the pack numbers a script by its header line
		if out[i].s == "[" {
			header = true
		} else if out[i].s == "\n" {
			header = false
		}
		if header || out[i].s == "\n" || i == 0 || out[i-1].s == "\n" {
			continue
		}
		switch style {
		case 0:
			out[i].glue = true
		case 1:
			out[i].glue = false
		case 2:
			out[i].glue = g.p(50)
		}
	}
	if style == 3 {
		var at []int
		for i := range out {
			if out[i].s != "\n" && out[i].s != "[" && !out[i].glue {
				at = append(at, i)
			}
		}
		if len(at) > 0 {
			i := at[g.n(len(at))]
			comment := g.pick([]string{"// a comment", "/* c */", "/* two\nlines */", "//", "/**/", "// [proc,x]", "/* \" */"})
			ins := []tok{{s: comment}}
			if strings.HasPrefix(comment, "//") {
				ins = append(ins, tok{s: "\n"})
			}
			out = slices.Insert(out, i, ins...)
		}
	}
	return render(out)
}

var (
	callRef  = regexp.MustCompile(`[~@]([A-Za-z0-9_+.:]+)`)
	pieceRE  = regexp.MustCompile(`\s+|//[^\n]*|/\*(?s:.*?)\*/|[A-Za-z0-9_+.:]+|<=|>=|\.%|.`)
	wordOnly = regexp.MustCompile(`^[A-Za-z0-9_+.:]+$`)
)

// content takes a run of scripts from one file of the reference content and
// adds the procs and labels they call, as far as a small source holds them.
func (g *gen) content() string {
	w := g.w
	i := g.n(len(w.scripts))
	var chosen []*contentScript
	have := map[string]bool{}
	size := 0
	add := func(s *contentScript) bool {
		if have[s.head] || size+len(s.text) > 6000 {
			return false
		}
		have[s.head] = true
		chosen = append(chosen, s)
		size += len(s.text)
		return true
	}
	for k := range 1 + g.n(3) {
		if i+k >= len(w.scripts) || w.scripts[i+k].file != w.scripts[i].file {
			break
		}
		add(&w.scripts[i+k])
	}
	for k := 0; k < len(chosen) && len(chosen) < 12; k++ {
		for _, m := range callRef.FindAllStringSubmatch(chosen[k].text, -1) {
			kind := "proc"
			if m[0][0] == '@' {
				kind = "label"
			}
			if s := w.byName["["+kind+","+m[1]+"]"]; s != nil {
				add(s)
			}
		}
	}
	var b strings.Builder
	for _, s := range chosen {
		b.WriteString(s.text)
		if !strings.HasSuffix(s.text, "\n\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// mutateText changes one piece of a source's text: a word, a punctuation
// mark, a quote.
func (g *gen) mutateText(src string) string {
	pieces := pieceRE.FindAllString(src, -1)
	var at []int
	for i, p := range pieces {
		if strings.TrimSpace(p) != "" && !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "/*") {
			at = append(at, i)
		}
	}
	if len(at) < 2 {
		return src
	}
	k := g.n(len(at))
	i := at[k]
	switch g.n(5) {
	case 0:
		pieces[i] = g.pick(replacements)
	case 1:
		pieces[i] = pieces[at[g.n(len(at))]]
	case 2:
		pieces[i] = ""
	case 3:
		if wordOnly.MatchString(pieces[i]) {
			pieces[i] += " " + pieces[i]
		} else {
			pieces[i] += pieces[i]
		}
	default:
		if k+1 < len(at) {
			j := at[k+1]
			pieces[i], pieces[j] = pieces[j], pieces[i]
		}
	}
	return strings.Join(pieces, "")
}

// generate makes n sources from a seed, as vectors labelled
// g<seed>-<kind><index>.
func generate(w *world, seed uint64, n int, kinds string) []difftest.Vector {
	g := &gen{w: w, r: rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)), wrong: -1}
	var out []difftest.Vector
	for len(out) < n {
		kind := string(kinds[g.n(len(kinds))])
		var src string
		switch kind {
		case kindContent:
			src = g.content()
		case kindMutated:
			src = g.mutateText(g.content())
		default:
			g.wrong = -1
			if kind == kindType {
				g.wrong = g.n(25)
			}
			tokens := g.source()
			g.wrong = -1
			switch kind {
			case kindToken:
				src = render(g.mutate(tokens))
			case kindSpacing:
				src = g.respace(tokens)
			default:
				src = render(tokens)
			}
		}
		src = strings.TrimLeft(src, "\n")
		if difftest.ValidSource(src) != "" {
			continue
		}
		out = append(out, difftest.Vector{Label: fmt.Sprintf("g%d-%s%05d", seed, kind, len(out)), Src: src})
	}
	return out
}

// defaultKinds is the mix of a batch: each letter a kind, as often as it
// stands here.
const defaultKinds = "vvvvvvttttttwwwssccccmmmmmm"

func writeBatch(file string, vectors []difftest.Vector, seed uint64) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# flavour: %s\n# seed: %d\n", flavourContent, seed)
	for _, v := range vectors {
		b.WriteString(v.String())
	}
	return os.WriteFile(file, []byte(b.String()), 0o644)
}

// cmdGen writes generated sources.
func cmdGen(e *env, args []string) error {
	fs := flag.NewFlagSet("gen", flag.ExitOnError)
	seed := fs.Uint64("seed", 1, "seed")
	n := fs.Int("n", 1000, "how many sources")
	out := fs.String("o", "", "the vectors file to write")
	kinds := fs.String("kinds", defaultKinds, "the mix: a letter per kind (v valid, t one token changed, w a wrong type, s other spacing, c reference content, m reference content with one piece changed), as often as it is to come")
	fs.Parse(args)
	if *out == "" {
		return errors.New("usage: gen -seed S -n N -o <vectors>")
	}
	w, err := e.loadWorld()
	if err != nil {
		return err
	}
	return writeBatch(*out, generate(w, *seed, *n, *kinds), *seed)
}

// cmdBatch generates a batch, runs both compilers over it and compares.
func cmdBatch(e *env, args []string) error {
	fs := flag.NewFlagSet("batch", flag.ExitOnError)
	seed := fs.Uint64("seed", 1, "seed")
	n := fs.Int("n", 10000, "how many sources")
	out := fs.String("o", "", "the vectors file to write (default <work>/batch-<seed>.txt)")
	kinds := fs.String("kinds", defaultKinds, "the mix (see gen)")
	fs.Parse(args)
	file := *out
	if file == "" {
		file = fmt.Sprintf("%s/batch-%d.txt", e.work, *seed)
	}
	w, err := e.loadWorld()
	if err != nil {
		return err
	}
	if err := writeBatch(file, generate(w, *seed, *n, *kinds), *seed); err != nil {
		return err
	}
	if err := e.runRef(file, file+".ref", false); err != nil {
		return err
	}
	if err := e.runGo(file, file+".go", false); err != nil {
		return err
	}
	differing, err := compare(file, false, "", 0)
	if err != nil {
		return err
	}
	if differing > 0 {
		os.Exit(1)
	}
	return nil
}
