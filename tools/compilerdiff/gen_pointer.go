package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// The pointer batch (`gen -pointers`) is not random: for every command the
// reference's commands.sym gives a pointer requirement — its plain form and
// its dot form — and for the game variables, it writes one source for every
// way the symbols allow that requirement to be broken or met:
//
//	uninit    the call in a script whose trigger does not provide the pointer
//	proc      … in a proc that such a script calls (the "required here" hint)
//	label     … in a label that such a script jumps to
//	chain     … two procs down
//	cycle     … in a proc that calls itself through another
//	corrupt   after a command that corrupts the pointer
//	branch    after a command that corrupts it on one branch only
//	set       after a command that sets the pointer
//	cond      inside `if (<command that sets it conditionally> = true)`
//	condelse  in the else of that
//	condfalse inside `if (… = false)`
//	condafter after that if
//	proccorrupt after a proc that corrupts the pointer
//	procset   after a proc that sets it
//
// Label: <name>-<command>-<way>.
func pointerSources(d *genData, name string) []vectors.Source {
	g := newTyped(d, rand.New(rand.NewPCG(1, 1)))
	g.safe = false
	g.scopes = [][]typedLocal{nil}

	// a trigger that lacks pointer p, with a subject
	lacking := func(p string) (string, bool) {
		for _, t := range d.triggers {
			if t.name == "command" || t.name == "proc" || t.name == "label" || slices.Contains(t.pointers, p) {
				continue
			}
			if t.subject == "Name" && !t.allowParams {
				return "[" + t.name + ",s]", true
			}
		}
		for _, t := range d.triggers {
			if t.subject == "None" && !slices.Contains(t.pointers, p) {
				return "[" + t.name + ",_]", true
			}
		}
		return "", false
	}
	// a trigger that provides pointer p and nothing a helper needs
	providing := func(p string) (string, bool) {
		for _, t := range d.triggers {
			if t.subject == "None" && slices.Contains(t.pointers, p) {
				return "[" + t.name + ",_]", true
			}
		}
		for _, t := range d.triggers {
			if t.subject == "Name" && !t.allowParams && slices.Contains(t.pointers, p) {
				return "[" + t.name + ",s]", true
			}
		}
		return "", false
	}
	call := func(c *genCommand) string {
		args := make([]string, len(c.params))
		for i, p := range c.params {
			args[i] = g.expr(p.typ, 0)
		}
		if len(args) == 0 {
			return c.name
		}
		return c.name + "(" + strings.Join(args, ", ") + ")"
	}
	// the first declared command that does `what` to pointer p and requires nothing
	find := func(p string, what func(*genCommand) []string, conditional bool) *genCommand {
		for _, c := range d.commands {
			if c.declared && !dynamicCommands[strings.TrimPrefix(c.name, ".")] && !strings.HasSuffix(c.name, "*") &&
				slices.Contains(what(c), p) && c.conditional == conditional && len(c.required) == 0 && g.commandOK(c) {
				return c
			}
		}
		return nil
	}
	sets := func(c *genCommand) []string { return c.sets }
	corrupts := func(c *genCommand) []string { return c.corrupts }

	var out []vectors.Source
	add := func(label, way, src string) {
		out = append(out, vectors.Source{Label: fmt.Sprintf("%s-%s-%s", name, strings.ReplaceAll(label, ".", "dot_"), way), Src: src})
	}
	// the ways, for a statement `use` that requires pointer p
	ways := func(label, p, use string) {
		if head, ok := lacking(p); ok {
			add(label, "uninit", head+"\n"+use+"\n")
			add(label, "proc", head+"\n~p;\n\n[proc,p]\n"+use+"\n")
			add(label, "label", head+"\n@l;\n\n[label,l]\n"+use+"\n")
			add(label, "chain", head+"\n~p;\n\n[proc,p]\n~q;\n\n[proc,q]\n"+use+"\n")
			add(label, "cycle", head+"\n~p;\n\n[proc,p]\n~q;\n\n[proc,q]\n~p;\n"+use+"\n")
			if c := find(p, sets, false); c != nil {
				add(label, "set", head+"\n"+call(c)+";\n"+use+"\n")
				add(label, "procset", head+"\n~p;\n"+use+"\n\n[proc,p]\n"+call(c)+";\n")
			}
			if c := find(p, sets, true); c != nil && len(c.returns) == 1 && c.returns[0] == "boolean" {
				test := call(c)
				add(label, "cond", head+"\nif ("+test+" = true) {\n    "+use+"\n}\n")
				add(label, "condelse", head+"\nif ("+test+" = true) {\n    mes(\"a\");\n} else {\n    "+use+"\n}\n")
				add(label, "condfalse", head+"\nif ("+test+" = false) {\n    "+use+"\n}\n")
				add(label, "condafter", head+"\nif ("+test+" = true) {\n    mes(\"a\");\n}\n"+use+"\n")
			}
		}
		if c := find(p, corrupts, false); c != nil {
			if head, ok := providing(p); ok {
				add(label, "corrupt", head+"\n"+call(c)+";\n"+use+"\n")
				add(label, "branch", head+"\nif (map_clock > 5) {\n    "+call(c)+";\n}\n"+use+"\n")
				add(label, "proccorrupt", head+"\n~p;\n"+use+"\n\n[proc,p]\n"+call(c)+";\n")
			}
		}
	}
	for _, c := range d.commands {
		if !c.declared || len(c.required) == 0 || !g.commandOK(c) || strings.HasSuffix(c.name, "*") || dynamicCommands[strings.TrimPrefix(c.name, ".")] {
			continue
		}
		for _, p := range c.required {
			label := c.name
			if len(c.required) > 1 {
				label += "+" + p
			}
			ways(label, p, call(c)+";")
		}
	}
	// the game variables: a read, a write, a write of a protected one, and
	// the same through the secondary pointer
	var plain, protected, npc string
	for _, v := range d.varps {
		if v.typ == "int" && v.protected && protected == "" {
			protected = v.name
		}
		if v.typ == "int" && !v.protected && plain == "" {
			plain = v.name
		}
	}
	for _, v := range d.varns {
		if v.typ == "int" && npc == "" {
			npc = v.name
		}
	}
	for _, v := range []struct{ label, p, use string }{
		{"varp_read", "active_player", "def_int $x = %" + plain + ";"},
		{"varp_write", "active_player", "%" + plain + " = 1;"},
		{"varp_write_protected", "p_active_player", "%" + protected + " = 1;"},
		{"varp2_read", "active_player2", "def_int $x = .%" + plain + ";"},
		{"varp2_write", "active_player2", ".%" + plain + " = 1;"},
		{"varp2_write_protected", "p_active_player2", ".%" + protected + " = 1;"},
		{"varn_read", "active_npc", "def_int $x = %" + npc + ";"},
		{"varn_write", "active_npc", "%" + npc + " = 1;"},
		{"varn2_read", "active_npc2", "def_int $x = .%" + npc + ";"},
		{"varn2_write", "active_npc2", ".%" + npc + " = 1;"},
	} {
		ways(v.label, v.p, v.use)
	}
	return out
}
