package main

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The grammar walker writes sources by a random walk through the jar's
// parser grammar itself: atn/parser.atn is the augmented transition network
// of the RuneScriptParser class inside RuneScriptCompiler.jar, printed rule
// by rule by java/DumpAtn.java. Every sentence the walk produces is one the
// jar's parser derives (the precedence predicates of the left-recursive rules
// only choose between parse trees, never between sentences), and every
// alternative of every rule is taken sooner or later: the walk is not a list
// of forms someone thought of.
//
// What the grammar leaves open — which identifier, which number — is filled
// in from the pin's symbols by the role the token plays (a trigger name
// after `[`, a type name in a parameter, a command name before `(`, …), so
// that a fair share of the sentences also mean something.

// atnTransition is one edge: an epsilon (label ""), a token (label is a
// token name, a quoted literal or a `{set}`) or a rule call (rule set).
type atnTransition struct {
	label  string
	rule   string
	target int
}

type atnState struct {
	kind  string
	trans []atnTransition
	rule  string
}

type atn struct {
	states map[int]*atnState
	start  map[string]int // rule -> start state
	stop   map[string]int
	rules  []string
	cost   map[int]int // fewest tokens from a state to its rule's stop
}

var (
	atnStateLine  = regexp.MustCompile(`^  (\d+) ([A-Z_]+)(?: d-?\d+)?:(.*)$`)
	atnTransRegex = regexp.MustCompile(`('[^']*'|\{[^}]*\}\??|<[^>]+>|[A-Z_]+|e)->(\d+)`)
)

// parseATN reads the dump java/DumpAtn.java prints.
func parseATN(text string) (*atn, error) {
	a := &atn{states: map[int]*atnState{}, start: map[string]int{}, stop: map[string]int{}, cost: map[int]int{}}
	rule := ""
	for line := range strings.SplitSeq(text, "\n") {
		if name, ok := strings.CutPrefix(line, "rule "); ok {
			rule, _, _ = strings.Cut(name, " ")
			a.rules = append(a.rules, rule)
			continue
		}
		m := atnStateLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		st := &atnState{kind: m[2], rule: rule}
		a.states[id] = st
		switch st.kind {
		case "RULE_START":
			a.start[rule] = id
		case "RULE_STOP":
			a.stop[rule] = id
			continue // its edges are the follow links of the whole network
		}
		for _, t := range atnTransRegex.FindAllStringSubmatch(m[3], -1) {
			target, _ := strconv.Atoi(t[2])
			label := t[1]
			tr := atnTransition{target: target}
			switch {
			case label == "e", strings.HasPrefix(label, "{prec"), strings.HasPrefix(label, "{act"), strings.HasPrefix(label, "{pred"):
			case strings.HasPrefix(label, "<") && label != "<EOF>":
				tr.rule, _, _ = strings.Cut(label[1:len(label)-1], "[")
			default:
				tr.label = label
			}
			st.trans = append(st.trans, tr)
		}
	}
	if len(a.rules) == 0 {
		return nil, fmt.Errorf("no rules in the grammar dump")
	}
	// fewest tokens to the rule's stop, by relaxation
	const far = 1 << 20
	for id := range a.states {
		a.cost[id] = far
	}
	for _, id := range a.stop {
		a.cost[id] = 0
	}
	for changed := true; changed; {
		changed = false
		for id, st := range a.states {
			for _, t := range st.trans {
				c := a.cost[t.target]
				switch {
				case t.rule != "":
					c += a.cost[a.start[t.rule]]
				case t.label != "":
					c++
				}
				if c < a.cost[id] {
					a.cost[id] = c
					changed = true
				}
			}
		}
	}
	return a, nil
}

// alternatives lists the grammar's decision alternatives as "state/edge":
// the outgoing edges of every state that has more than one, in the rules a
// script file derives (singleExpression and clientScript are entry points of
// their own, which the compiler never enters for a server script).
func (a *atn) alternatives() []string {
	reach := map[string]bool{}
	var visit func(rule string)
	visit = func(rule string) {
		if reach[rule] {
			return
		}
		reach[rule] = true
		for _, st := range a.states {
			if st.rule != rule {
				continue
			}
			for _, t := range st.trans {
				if t.rule != "" {
					visit(t.rule)
				}
			}
		}
	}
	visit("scriptFile")
	var out []string
	for id, st := range a.states {
		if len(st.trans) > 1 && reach[st.rule] {
			for k := range st.trans {
				out = append(out, strconv.Itoa(id)+"/"+strconv.Itoa(k))
			}
		}
	}
	slices.Sort(out)
	return out
}

// walker is one random walk.
type walker struct {
	a      *atn
	d      *genData
	r      *rand.Rand
	budget int
	out    strings.Builder
	// taken counts each decision alternative taken, by "state/edge"
	taken map[string]int

	inString int      // nesting of open strings
	exprs    []int    // inString at each open interpolation
	locals   []string // names declared in the current script
	prev     string   // the previous token's text
	scripts  map[string][]string
	lineOpen bool
}

func newWalker(a *atn, d *genData, r *rand.Rand, taken map[string]int) *walker {
	return &walker{a: a, d: d, r: r, taken: taken, scripts: map[string][]string{}}
}

// emit writes a token's text, separated from the previous one unless both
// are inside a string.
func (w *walker) emit(text string, raw bool) {
	if w.out.Len() > 0 && !raw {
		switch {
		case w.prev == ";" || w.prev == "{" || w.prev == "}":
			if w.r.IntN(5) > 0 {
				w.out.WriteString("\n")
			} else {
				w.out.WriteString(" ")
			}
		case text == "[" && w.r.IntN(8) > 0:
			w.out.WriteString("\n")
		case w.r.IntN(40) == 0:
			w.out.WriteString(pick(w.r, []string{"\n", "\t", "  ", " // c\n", " /* c */ ", ""}))
		default:
			tight := (text == "(" || text == ")" || text == "," || text == ";" || text == "]" || w.prev == "(" || w.prev == "[" ||
				w.prev == "$" || w.prev == "^" || w.prev == "~" || w.prev == "@" || w.prev == "%" || w.prev == ".%") && w.r.IntN(6) > 0
			if !tight {
				w.out.WriteString(" ")
			}
		}
	}
	w.out.WriteString(text)
	w.prev = text
}

// token turns a token label into text; role says what an identifier is for.
func (w *walker) token(label, role string) {
	if strings.HasPrefix(label, "{") {
		opts := strings.Split(strings.Trim(label, "{}"), ", ")
		choice := pick(w.r, opts)
		// most of the time an identifier is an identifier
		for _, o := range opts {
			if o == "IDENTIFIER" && w.r.IntN(6) > 0 {
				choice = o
			}
		}
		label = choice
	}
	inStr := w.inString > 0 && (len(w.exprs) == 0 || w.exprs[len(w.exprs)-1] < w.inString)
	if strings.HasPrefix(label, "'") {
		w.emit(label[1:len(label)-1], false)
		return
	}
	switch label {
	case "<EOF>":
		return
	case "IDENTIFIER":
		w.emit(w.identifier(role), false)
	case "TYPE_ARRAY":
		w.emit(pick(w.r, w.d.typeNames)+"array", false)
	case "DEF_TYPE":
		w.emit("def_"+w.typeName(), false)
	case "SWITCH_TYPE":
		w.emit("switch_"+w.typeName(), false)
	case "INTEGER_LITERAL":
		w.emit(pick(w.r, []string{"0", "1", "5", "-1", "42", "2147483647", "2147483648", "-2147483648", "-2147483649", "007", "99999999999"}), false)
	case "HEX_LITERAL":
		w.emit(pick(w.r, []string{"0x0", "0x1F", "0XfF", "0xFFFFFFFF", "0x7fffffff", "0x100000000", "0xff0000"}), false)
	case "COORD_LITERAL":
		w.emit(pick(w.r, []string{"0_50_50_22_33", "3_99_99_63_63", "0_0_0_0_0", "4_50_50_0_0", "0_256_50_1_1", "1_40_60_64_5"}), false)
	case "MAPZONE_LITERAL":
		w.emit(pick(w.r, []string{"0_50_50", "3_1_1", "0_0_0"}), false)
	case "BOOLEAN_LITERAL":
		w.emit(pick(w.r, []string{"true", "false"}), false)
	case "CHAR_LITERAL":
		w.emit(pick(w.r, []string{"'a'", "'Z'", "'0'", "' '", `'\''`, `'\\'`, "'é'", "'\"'"}), false)
	case "GT":
		w.emit(">", false)
	case "LT":
		w.emit("<", false)
	case "QUOTE_OPEN":
		w.emit(`"`, inStr)
		w.inString++
	case "QUOTE_CLOSE":
		w.inString--
		w.emit(`"`, true)
	case "STRING_TEXT":
		w.emit(pick(w.r, []string{"a", "Hello ", "x y", `\\`, `\"`, `\<`, "100%", "it's", " ", "é", "q?", "a=b", "p,", "/", "[", "$v", "^c"}), true)
	case "STRING_TAG":
		w.emit(pick(w.r, []string{"<br>", "<col=ff0000>", "<gt>", "<lt>", "<shad=0>", "<u>", "<str>", "<img=1>", "<col=a b>"}), true)
	case "STRING_CLOSE_TAG":
		w.emit(pick(w.r, []string{"</col>", "</u>", "</str>", "</shad>", "</br>", "</img>"}), true)
	case "STRING_PARTIAL_TAG":
		w.emit(pick(w.r, []string{"<col=", "<img=", "<shad=", "<u=", "<br="}), true)
	case "STRING_P_TAG":
		w.emit(pick(w.r, []string{"<p,neutral>", "<p,happy>", "<p,a b>"}), true)
	case "STRING_EXPR_START":
		w.emit("<", true)
		w.exprs = append(w.exprs, w.inString)
	case "STRING_EXPR_END":
		if len(w.exprs) > 0 {
			w.exprs = w.exprs[:len(w.exprs)-1]
		}
		w.emit(">", true)
	default:
		w.emit(label, false)
	}
}

func (w *walker) typeName() string {
	if w.r.IntN(10) == 0 {
		return pick(w.r, []string{"nothing", "foo", "any", "type", "param", "dbcolumn", "varp", "proc", "label"})
	}
	return pick(w.r, w.d.typeNames)
}

var commonTypes = []string{"int", "int", "int", "string", "boolean", "obj", "npc", "loc", "coord", "namedobj", "stat", "inv", "seq", "component"}

// identifier picks a name that suits the role.
func (w *walker) identifier(role string) string {
	if w.r.IntN(25) == 0 {
		return pick(w.r, []string{"foo", "x", "int", "a.b", "a:b", "1a", "a+b", "_", "5", "nul", "TRUE", "Proc"})
	}
	switch role {
	case "trigger":
		if w.r.IntN(3) > 0 {
			return pick(w.r, []string{"proc", "proc", "label", "queue", "timer", "softtimer", "debugproc", "walktrigger"})
		}
		return pick(w.r, w.d.triggers).name
	case "subject":
		name := "s" + strconv.Itoa(w.r.IntN(6))
		switch w.r.IntN(8) {
		case 0:
			name = "_"
		case 1:
			name = pick(w.r, w.d.names[pick(w.r, []string{"obj", "npc", "loc", "component", "interface", "stat"})])
		case 2:
			name = "_" + pick(w.r, w.d.names["category"])
		}
		return name
	case "type":
		if w.r.IntN(3) > 0 {
			return pick(w.r, commonTypes)
		}
		return w.typeName()
	case "newlocal":
		name := pick(w.r, []string{"a", "b", "c", "i", "n", "s", "o"})
		w.locals = append(w.locals, name)
		return name
	case "local":
		if len(w.locals) > 0 && w.r.IntN(8) > 0 {
			return pick(w.r, w.locals)
		}
		return pick(w.r, []string{"a", "b", "i", "zz"})
	case "gamevar":
		switch w.r.IntN(4) {
		case 0:
			if len(w.d.varns) > 0 {
				return pick(w.r, w.d.varns).name
			}
		case 1:
			if len(w.d.varss) > 0 {
				return pick(w.r, w.d.varss).name
			}
		}
		return pick(w.r, w.d.varps).name
	case "constant":
		return pick(w.r, w.d.constants)[0]
	case "proc":
		if list := w.scripts["proc"]; len(list) > 0 && w.r.IntN(5) > 0 {
			return pick(w.r, list)
		}
		return "s" + strconv.Itoa(w.r.IntN(6))
	case "jump":
		if list := w.scripts["label"]; len(list) > 0 && w.r.IntN(5) > 0 {
			return pick(w.r, list)
		}
		return "s" + strconv.Itoa(w.r.IntN(6))
	case "command":
		return pick(w.r, w.d.commands).name
	}
	// a name where a value is expected
	switch w.r.IntN(10) {
	case 0, 1, 2:
		kind := pick(w.r, []string{"obj", "npc", "loc", "inv", "seq", "stat", "enum", "struct", "category", "interface", "component", "param", "dbtable", "dbrow", "synth"})
		if names := w.d.names[kind]; len(names) > 0 {
			return pick(w.r, names)
		}
	case 3:
		return pick(w.r, commonTypes)
	case 4:
		return pick(w.r, w.d.columnList)
	case 5:
		return "s" + strconv.Itoa(w.r.IntN(6))
	}
	return pick(w.r, w.d.commands).name
}

// role names what an identifier called from the given rule is for.
func (w *walker) role(rule string, nth int) string {
	switch rule {
	case "script":
		if nth == 0 {
			return "trigger"
		}
		return "subject"
	case "parameter", "declarationStatement", "arrayDeclarationStatement":
		return "newlocal"
	case "localVariable", "localArrayVariable":
		return "local"
	case "gameVariable":
		return "gamevar"
	case "constantVariable":
		return "constant"
	case "call":
		switch w.prev {
		case "~":
			return "proc"
		case "@":
			return "jump"
		}
		return "command"
	}
	return "value"
}

// walk derives one sentence of the rule.
func (w *walker) walk(rule, role string, depth int) {
	state := w.a.start[rule]
	stop := w.a.stop[rule]
	nth := 0
	if rule == "script" {
		w.locals = w.locals[:0]
	}
	header := w.out.Len()
	for state != stop {
		st := w.a.states[state]
		k := 0
		if len(st.trans) > 1 {
			if w.budget <= 0 || depth > 40 {
				// out of budget: the cheapest way out
				best := 1 << 30
				for i, t := range st.trans {
					c := w.a.cost[t.target]
					if t.rule != "" {
						c += w.a.cost[w.a.start[t.rule]]
					} else if t.label != "" {
						c++
					}
					if c < best {
						best, k = c, i
					}
				}
			} else {
				k = w.r.IntN(len(st.trans))
			}
			w.taken[strconv.Itoa(state)+"/"+strconv.Itoa(k)]++
		}
		t := st.trans[k]
		switch {
		case t.rule != "":
			sub := role
			if t.rule == "identifier" || t.rule == "advancedIdentifier" {
				if rule != "advancedIdentifier" {
					sub = w.role(rule, nth)
				}
				nth++
			}
			w.walk(t.rule, sub, depth+1)
		case t.label != "":
			w.budget--
			r := role
			if rule == "parameter" || rule == "typeList" {
				r = "type"
			}
			w.token(t.label, r)
		}
		state = t.target
	}
	if rule == "script" {
		// remember proc and label names for the calls of later scripts
		text := w.out.String()[header:]
		if open, rest, ok := strings.Cut(text, "["); ok && strings.TrimSpace(open) == "" {
			if head, _, ok := strings.Cut(rest, "]"); ok {
				if trigger, name, ok := strings.Cut(head, ","); ok {
					w.scripts[strings.TrimSpace(trigger)] = append(w.scripts[strings.TrimSpace(trigger)], strings.TrimSpace(name))
				}
			}
		}
	}
}

// walkSource writes one source of about budget tokens.
func walkSource(a *atn, d *genData, r *rand.Rand, taken map[string]int, budget int) string {
	w := newWalker(a, d, r, taken)
	w.budget = budget
	w.walk("scriptFile", "", 0)
	return w.out.String() + "\n"
}
