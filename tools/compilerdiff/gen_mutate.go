package main

import (
	"math/rand/v2"
	"strings"
	"unicode/utf8"
)

// The mutator makes a nearly valid source out of a valid one: one token
// changed, dropped, duplicated or swapped with its neighbour, one character
// of a token changed, or the white space between two tokens changed. Its
// tokens are cut by its own small scanner — the mutations must not depend on
// either compiler's idea of a token.

// mutToken is a piece of a source: space (white space and comments are kept
// as they are, and are not what gets mutated) or a token.
type mutToken struct {
	text  string
	space bool
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '+' || c == '.' || c == ':'
}

// scanTokens cuts src into tokens and the space between them.
func scanTokens(src string) []mutToken {
	var out []mutToken
	i := 0
	for i < len(src) {
		start := i
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
				i++
			}
			out = append(out, mutToken{text: src[start:i], space: true})
			continue
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out = append(out, mutToken{text: src[start:i], space: true})
			continue
		case strings.HasPrefix(src[i:], "/*"):
			if end := strings.Index(src[i+2:], "*/"); end >= 0 {
				i += end + 4
			} else {
				i = len(src)
			}
			out = append(out, mutToken{text: src[start:i], space: true})
			continue
		case c == '"':
			i++
			for i < len(src) && src[i] != '"' && src[i] != '\n' {
				if src[i] == '\\' && i+1 < len(src) {
					i++
				}
				i++
			}
			if i < len(src) && src[i] == '"' {
				i++
			}
		case c == '\'':
			i++
			for i < len(src) && src[i] != '\'' && src[i] != '\n' {
				if src[i] == '\\' && i+1 < len(src) {
					i++
				}
				i++
			}
			if i < len(src) && src[i] == '\'' {
				i++
			}
		case isNameByte(c) && !(c == '.' && strings.HasPrefix(src[i:], ".%")):
			for i < len(src) && isNameByte(src[i]) {
				i++
			}
		case strings.HasPrefix(src[i:], "<="), strings.HasPrefix(src[i:], ">="), strings.HasPrefix(src[i:], ".%"):
			i += 2
		default:
			_, n := utf8.DecodeRuneInString(src[i:])
			i += n
		}
		out = append(out, mutToken{text: src[start:i]})
	}
	return out
}

// mutPool: tokens of every kind, for the "one token changed" mutation.
var mutPool = []string{
	"(", ")", ":", ";", ",", "[", "]", "{", "}", "+", "-", "*", "/", ".%", "%", "&", "|", "=", "!", "$", "^", "~", "@", ">", ">=", "<", "<=",
	"if", "else", "while", "case", "default", "return", "calc", "intarray", "def_int", "def_string", "def_obj", "switch_int", "switch_obj",
	"0", "1", "-1", "0x10", "2147483648", "0_50_50_22_33", "0_50_50", "true", "false", "'a'", "null", `""`, `"a"`, `"<br>"`, `"<$i>"`,
	"int", "string", "boolean", "obj", "npc", "loc", "coord", "x", "_", "proc", "label",
}

// mutChars: the characters the lexer treats specially.
const mutChars = "\"'\\<>()[]{};,$^~@%=!*/-_.:+ \n\ta0"

// mutate applies one mutation to src and returns the result and the
// mutation's short name.
func mutate(r *rand.Rand, d *genData, src string) (string, string) {
	toks := scanTokens(src)
	var real []int
	for i, t := range toks {
		if !t.space {
			real = append(real, i)
		}
	}
	if len(real) < 2 {
		return src + ";", "append"
	}
	k := real[r.IntN(len(real))]
	kind := ""
	switch r.IntN(16) {
	case 0, 1, 2: // dropped
		toks[k].text, kind = "", "drop"
	case 3, 4: // duplicated
		toks[k].text, kind = toks[k].text+" "+toks[k].text, "dup"
	case 5, 6: // swapped with the next token
		n := r.IntN(len(real) - 1)
		a, b := real[n], real[n+1]
		toks[a].text, toks[b].text = toks[b].text, toks[a].text
		kind = "swap"
	case 7, 8: // changed to another token of the source
		toks[k].text, kind = toks[real[r.IntN(len(real))]].text, "other"
	case 9, 10: // changed to a token of another kind
		toks[k].text, kind = pick(r, mutPool), "pool"
	case 11: // changed to a name of some symbol table: a wrong type in one position
		kinds := []string{"obj", "npc", "loc", "inv", "seq", "stat", "enum", "struct", "category", "interface", "component", "param", "varp", "dbtable"}
		toks[k].text, kind = pick(r, d.names[pick(r, kinds)]), "name"
	case 12, 13: // one character changed, dropped or inserted
		t := []rune(toks[k].text)
		p := r.IntN(len(t))
		c := rune(mutChars[r.IntN(len(mutChars))])
		switch r.IntN(3) {
		case 0:
			t = append(t[:p], t[p+1:]...)
		case 1:
			t[p] = c
		default:
			t = append(t[:p], append([]rune{c}, t[p:]...)...)
		}
		toks[k].text, kind = string(t), "char"
	default: // the white space after the token changed
		if k+1 < len(toks) && toks[k+1].space {
			toks[k+1].text = pick(r, []string{"", " ", "\n", "\r\n", "\t", " // c\n", "/* c */", "/*", "\n\n", "\r"})
		} else {
			toks[k].text += pick(r, []string{" ", "\n", "\r\n", "\t", " // c\n", "/* c */", "\r"})
		}
		kind = "space"
	}
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.text)
	}
	out := b.String()
	if r.IntN(40) == 0 {
		out, kind = strings.TrimRight(out, "\n"), kind+"+noeol"
	}
	if r.IntN(60) == 0 {
		out, kind = strings.ReplaceAll(out, "\n", "\r\n"), kind+"+crlf"
	}
	return out, kind
}

// referable are the triggers whose scripts another script names.
var referable = map[string]bool{"proc": true, "label": true, "queue": true, "timer": true, "softtimer": true, "walktrigger": true}

// defaultValue is a value of the type for a stub's return.
func defaultValue(t string) string {
	switch t {
	case "int":
		return "0"
	case "boolean":
		return "false"
	case "string":
		return `""`
	case "coord":
		return "0_0_0_0_0"
	}
	return "null"
}

// contentSource puts n scripts of the reference content into one source,
// followed by a stub — the header and, for a proc that returns values, a
// return of defaults — for every script of the content they name, so that
// the source compiles on its own. It returns the scripts' text and the
// stubs' apart.
func contentSource(r *rand.Rand, d *genData, n int) (scripts, stubs string) {
	var chosen []*genScript
	defined := map[string]bool{}
	for len(chosen) < n {
		s := pick(r, d.scripts)
		if strings.Count(s.text, "\n") > 80 || defined[s.header] {
			continue
		}
		// a trigger script's subject is taken once
		key := "[" + s.trigger + "," + s.name + "]"
		if defined[key] {
			continue
		}
		defined[key] = true
		chosen = append(chosen, s)
	}
	var body, tail strings.Builder
	for _, s := range chosen {
		body.WriteString(s.text + "\n")
	}
	for _, t := range scanTokens(body.String()) {
		if t.space {
			continue
		}
		for _, ref := range d.scriptBy[t.text] {
			key := "[" + ref.trigger + "," + ref.name + "]"
			if !referable[ref.trigger] || defined[key] {
				continue
			}
			defined[key] = true
			tail.WriteString(ref.header + "\n")
			if len(ref.returns) > 0 {
				vals := make([]string, len(ref.returns))
				for i, t := range ref.returns {
					vals[i] = defaultValue(t)
				}
				tail.WriteString("return(" + strings.Join(vals, ", ") + ");\n")
			}
			tail.WriteString("\n")
		}
	}
	return body.String(), tail.String()
}
