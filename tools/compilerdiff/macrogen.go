package main

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
)

// A macro source is a grammar or content source with parts of it moved into
// macros — a `.macro` file beside it holds the parts, the source uses them —
// and then, more often than not, one thing done to it that the macro pass
// has an answer to: a wrong number of arguments, a name no macro has, a
// macro that uses itself, a definition written twice or not closed, a use
// inside a string or a comment, a token or a character changed.
//
// Moving text into a macro and using the macro in its place is the one
// operation that reaches every place of the grammar: the text moved is a
// line or several (statements, a script's header, whole scripts), a run of
// tokens inside a line (an expression, an argument list, a type, a name,
// half a string) — and the names in it may become parameters, the use
// passing them back.

// macroNames are the names macros are given: plain ones, names of keywords,
// types and commands, digits, and names with the characters only the macro
// pass reads as part of a name.
var macroNames = []string{"m", "mac", "say", "one", "two", "x", "y", "if", "while", "int", "string", "mes", "calc", "def_int", "return",
	"proc", "1", "0x1", "a.b", "a+b", "x:y", "_", "M", "p0", "define", "enddef", "null", "true", "m2", "long_name_of_a_macro"}

var macroIdent = regexp.MustCompile(`^[a-zA-Z0-9_+.:]+$`)

// macroDef is one definition being written.
type macroDef struct {
	name   string
	params []string
	body   string
}

func (d macroDef) text(r *rand.Rand) string {
	var params strings.Builder
	for i, p := range d.params {
		if i > 0 {
			params.WriteString(",")
		}
		params.WriteString(pick(r, []string{" ", " ", ""}) + p)
	}
	body := d.body
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return "#define " + d.name + "," + params.String() + "\n" + body + "#enddef\n"
}

// macroSource makes a macro source of src: the source and its macro files,
// in a vector's form.
func (w *world) macroSource(r *rand.Rand, src string) string {
	names := slices.Clone(macroNames)
	r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	name := func() string {
		n := names[0]
		names = names[1:]
		return n
	}
	var defs []macroDef

	// move one to four parts of the source into macros
	for n := 1 + r.IntN(4); n > 0; n-- {
		toks := tokenRE.FindAllString(src, -1)
		if len(toks) == 0 {
			break
		}
		from, to := 0, 0
		switch r.IntN(10) {
		case 0, 1, 2: // whole lines
			var starts []int
			for i := range toks {
				if i == 0 || strings.Contains(toks[i-1], "\n") {
					starts = append(starts, i)
				}
			}
			a := r.IntN(len(starts))
			b := min(a+1+r.IntN(3), len(starts))
			from, to = starts[a], len(toks)
			if b < len(starts) {
				to = starts[b] - 1 // without the line end
			}
		case 3: // any run of tokens
			from = r.IntN(len(toks))
			to = min(from+1+r.IntN(12), len(toks))
		default: // a run of tokens inside a line
			from = r.IntN(len(toks))
			to = from + 1
			for want := r.IntN(8); want > 0 && to < len(toks) && !strings.Contains(toks[to], "\n"); want-- {
				to++
			}
		}
		for from < to && strings.TrimSpace(toks[from]) == "" {
			from++
		}
		for to > from && strings.TrimSpace(toks[to-1]) == "" {
			to--
		}
		if from >= to {
			continue
		}
		// a `;` after the use is taken with it: mostly, take it into the body
		if next := to; next < len(toks) {
			if strings.TrimSpace(toks[next]) == "" && next+1 < len(toks) {
				next++
			}
			if toks[next] == ";" && r.IntN(5) > 0 {
				to = next + 1
			}
		}
		d := macroDef{name: name()}
		part := slices.Clone(toks[from:to])
		// some of its names become parameters
		var args []string
		if r.IntN(5) < 2 {
			for want := 1 + r.IntN(3); want > 0; want-- {
				i := r.IntN(len(part))
				if !macroIdent.MatchString(part[i]) || slices.Contains(d.params, part[i]) {
					continue
				}
				param := pick(r, []string{"p", "q", "arg", "a", "b", "x", "$x", "mes", "p q", "1"}) + fmt.Sprint(len(d.params))
				if r.IntN(12) == 0 {
					param = part[i] // the name itself
				}
				d.params = append(d.params, param)
				args = append(args, part[i])
				part[i] = param
			}
		}
		d.body = strings.Join(part, "")
		use := "#" + d.name
		if len(d.params) > 0 {
			use += pick(r, []string{"", "", "", " ", "\n"}) + "(" + strings.Join(args, pick(r, []string{", ", ",", " , ", ",\n"})) + ")"
		}
		switch r.IntN(12) {
		case 0:
			use += ";"
		case 1:
			use += " ;"
		case 2:
			use = " " + use + " "
		}
		src = strings.Join(toks[:from], "") + use + strings.Join(toks[to:], "")
		defs = append(defs, d)
	}

	// one macro through another: the body moves to a second macro, the
	// arguments passed on
	for i := 0; i < len(defs) && len(names) > 4; i++ {
		if r.IntN(4) > 0 {
			continue
		}
		d := &defs[i]
		inner := macroDef{name: name(), params: d.params, body: d.body}
		d.body = "#" + inner.name
		if len(d.params) > 0 {
			d.body += "(" + strings.Join(d.params, ", ") + ")"
		}
		switch r.IntN(4) {
		case 0:
			d.body = "// through " + inner.name + "\n" + d.body
		case 1:
			d.body += ";"
		}
		defs = append(defs, inner)
	}
	// a macro nothing uses, sometimes
	if r.IntN(4) == 0 && len(names) > 0 {
		defs = append(defs, macroDef{name: name(), params: pick(r, [][]string{nil, {"a"}, {"a", "b"}}), body: pick(r, []string{
			"mes(\"a\");", "", "1", "// nothing", "mes(a);\nmes(b);", "\"a<b\"", "/* a\nb */", "'", "#nosuch", "[proc,unused]"})})
	}
	r.Shuffle(len(defs), func(i, j int) { defs[i], defs[j] = defs[j], defs[i] })

	files := []string{"m.macro"}
	texts := []string{""}
	for _, d := range defs {
		at := 0
		if r.IntN(6) == 0 {
			if len(files) == 1 {
				files = append(files, pick(r, []string{"a.macro", "z.macro", "sub/b.macro", "zz/top/c.macro", "m.rs2.macro"}))
				texts = append(texts, "")
			}
			at = 1
		}
		if r.IntN(8) == 0 {
			texts[at] += pick(r, []string{"\n", "// macros\n", "\n\n", "some text\n", "  \n"})
		}
		texts[at] += d.text(r)
	}

	// and one thing the macro pass has an answer to
	if len(defs) > 0 {
		d := pick(r, defs)
		f := r.IntN(len(texts))
		switch r.IntN(26) {
		case 0: // an argument less, or more
			if at := strings.Index(src, "#"+d.name+"("); at >= 0 {
				at += len(d.name) + 2
				src = src[:at] + pick(r, []string{"", "1, ", ",", "(", ")", "\"a\", \"b\", "}) + src[at:]
			} else {
				src = strings.Replace(src, "#"+d.name, "#"+d.name+pick(r, []string{"()", "(1)", "(", " (\n1,2)", "(1, 2, 3)"}), 1)
			}
		case 1: // the arguments dropped
			if at := strings.Index(src, "#"+d.name+"("); at >= 0 {
				if end := strings.IndexByte(src[at:], ')'); end >= 0 {
					src = src[:at+len(d.name)+1] + src[at+end+1:]
				}
			}
		case 2: // a name no macro has
			src = strings.Replace(src, "#"+d.name, "#"+d.name+pick(r, []string{"x", "_", "0", ".a", "+"}), 1)
		case 3: // a macro that uses itself, or two each other
			use := func(d macroDef) string {
				if len(d.params) == 0 {
					return "#" + d.name
				}
				return "#" + d.name + "(" + strings.Join(d.params, ", ") + ")"
			}
			again := macroDef{name: d.name + "r", params: d.params}
			if r.IntN(2) == 0 {
				again.body = use(pick(r, defs)) + "\n" + use(again)
			} else {
				back := macroDef{name: d.name + "s", params: d.params, body: "mes(\"s\");\n  " + use(again)}
				again.body = use(back)
				texts[r.IntN(len(texts))] += back.text(r)
			}
			texts[f] += again.text(r)
			src = strings.Replace(src, "#"+d.name, "#"+again.name, 1)
		case 4: // a definition written twice
			texts[r.IntN(len(texts))] += d.text(r)
		case 5: // a definition not closed
			if at := strings.LastIndex(texts[f], "#enddef\n"); at >= 0 {
				texts[f] = texts[f][:at] + texts[f][at+len("#enddef\n"):]
			}
		case 6: // an #enddef too many
			texts[f] = pick(r, []string{"#enddef\n", "  #enddef // x\n", "#enddef;\n"}) + texts[f]
		case 7: // a definition without its comma
			texts[f] = strings.Replace(texts[f], "#define "+d.name+",", "#define "+d.name, 1)
		case 8: // a use in a comment, in a string, in a char
			use := "#" + d.name
			src = strings.Replace(src, use, pick(r, []string{"// " + use + "\n", "/* " + use + " */", "\"" + use + "\"", "\"<" + use + ">\"", "'" + use + "'", "\"a<b\" " + use}), 1)
		case 9: // other line ends in the macro file
			texts[f] = strings.ReplaceAll(texts[f], "\n", "\r\n")
		case 10:
			texts[f] = strings.Replace(texts[f], "\n", "\r", 1+r.IntN(2))
		case 11: // a use written twice, or two side by side
			use := "#" + d.name
			src = strings.Replace(src, use, use+pick(r, []string{"", " ", ";", "\n"})+use, 1)
		case 12, 13: // a token of the macro file changed
			texts[f] = mutateToken(r, w, texts[f])
		case 14: // a character of it
			texts[f] = mutateChar(r, texts[f])
		case 15, 16: // a token of the source
			src = mutateToken(r, w, src)
		case 17: // a character of it
			src = mutateChar(r, src)
		case 18: // other line ends in the source
			src = strings.ReplaceAll(src, "\n", "\r\n")
		case 19: // a comment, a string or a line end in a body
			texts[f] = strings.Replace(texts[f], "\n#enddef", pick(r, []string{" // c\n#enddef", "\n\n\n#enddef", " /* c\n */\n#enddef", "\n\"a<\n#enddef", " // #enddef\n#enddef", "\n// " + "#" + d.name + "\n#enddef"}), 1)
		case 20: // the use over several lines
			src = strings.Replace(src, "#"+d.name, "#"+d.name+pick(r, []string{"\n\n;", "\n;", " \n\t ;"}), 1)
		}
	}
	if !strings.HasSuffix(src, "\n") {
		src += "\n"
	}
	var b strings.Builder
	b.WriteString(src)
	for i, f := range files {
		if texts[i] != "" && !strings.HasSuffix(texts[i], "\n") {
			texts[i] += "\n"
		}
		b.WriteString("+++ " + f + "\n" + texts[i])
	}
	return b.String()
}
