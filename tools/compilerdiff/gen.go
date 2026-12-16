package main

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

// The kinds of source a batch is made of. A label is the kind's letter, the
// batch's seed and the source's number: every source is made from (seed,
// number) alone, so a label names its source for good.
var kindLetters = map[string]string{
	"valid":      "g", // written from the grammar, every expression of the type its place wants
	"wrong":      "w", // the same with one expression of another type
	"mutate":     "m", // a grammar source with one token changed, dropped, duplicated, swapped or inserted
	"content":    "c", // a script of the reference content with the scripts it refers to
	"contentmut": "d", // the same with one token mutation
	"chars":      "h", // a grammar or content source with one character changed, dropped or inserted
	"macro":      "x", // a grammar or content source with parts of it moved into macros (macrogen.go)
}

func kinds() []string {
	return []string{"mix", "valid", "wrong", "mutate", "content", "contentmut", "chars", "macro", "probes", "fixture"}
}

// mix is the make-up of a mixed batch, in percent — of the sources that are
// not macro sources: those are macroShare percent of the batch, drawn first
// and on their own, so that the other numbers of a batch are the sources
// they were before there were macro sources.
var mix = []struct {
	kind  string
	share int
}{{"valid", 28}, {"wrong", 14}, {"mutate", 22}, {"content", 4}, {"contentmut", 22}, {"chars", 10}}

const macroShare = 12

// generate makes a batch of n sources of the given kind from the seed.
func (e *env) generate(kind string, seed uint64, n int) ([]vectors.Vector, error) {
	switch kind {
	case "fixture":
		vs, err := vectors.Read(filepath.Join(e.root, fixtureDir, "vectors.txt"))
		if err != nil {
			return nil, err
		}
		for i := range vs {
			vs[i].Verdict, vs[i].Out, vs[i].TreeOnly = "", nil, false
		}
		return vs, nil
	case "probes":
		return probes(), nil
	}
	if _, ok := kindLetters[kind]; !ok && kind != "mix" {
		return nil, fmt.Errorf("unknown kind %q (one of %s)", kind, strings.Join(kinds(), ", "))
	}
	w, err := e.loadWorld()
	if err != nil {
		return nil, err
	}
	vs := make([]vectors.Vector, 0, n)
	for i := range n {
		k := kind
		if kind == "mix" {
			at := rand.New(rand.NewPCG(seed, uint64(i))).IntN(100)
			for _, m := range mix {
				if k = m.kind; at < m.share {
					break
				}
				at -= m.share
			}
			if rand.New(rand.NewPCG(seed^0x6d6163726f, uint64(i))).IntN(100) < macroShare {
				k = "macro"
			}
		}
		vs = append(vs, vectors.Vector{Label: fmt.Sprintf("%s%d-%05d", kindLetters[k], seed, i), Src: w.make(k, seed, uint64(i))})
	}
	return vs, nil
}

// make writes source number i of a batch: the first attempt that can be a
// vector's source.
func (w *world) make(kind string, seed, i uint64) string {
	for attempt := uint64(0); ; attempt++ {
		rng := func(stream uint64) *rand.Rand { return rand.New(rand.NewPCG(seed<<8|stream, i<<8|attempt)) }
		grammar := func(wrongAt int) (string, int) {
			g := &gen{r: rng(1), w: w, wrongAt: wrongAt}
			return g.source(), g.sites
		}
		content := func(r *rand.Rand) string {
			for {
				if src := w.closure(r.IntN(len(w.content)), 120); src != "" {
					return src
				}
			}
		}
		r := rng(2)
		var src string
		switch kind {
		case "valid":
			src, _ = grammar(0)
		case "wrong":
			_, sites := grammar(0)
			src, _ = grammar(1 + r.IntN(max(sites, 1)))
		case "mutate":
			src, _ = grammar(0)
			src = mutateToken(r, w, src)
		case "content":
			src = content(r)
		case "contentmut":
			src = mutateToken(r, w, content(r))
		case "chars":
			if r.IntN(2) == 0 {
				src, _ = grammar(0)
			} else {
				src = content(r)
			}
			src = mutateChar(r, src)
		case "macro":
			if r.IntN(3) > 0 {
				src, _ = grammar(0)
			} else {
				src = content(r)
			}
			// its line ends are its own business
			if src = w.macroSource(r, src); vectors.ValidSource(src) {
				return src
			}
			continue
		}
		// now and then, other line ends
		switch r.IntN(60) {
		case 0:
			src = strings.ReplaceAll(src, "\n", "\r\n")
		case 1:
			if kind != "valid" && kind != "content" {
				src = strings.Replace(src, "\n", "\r", 1+r.IntN(2))
			}
		}
		if !strings.HasSuffix(src, "\n") {
			src += "\n"
		}
		if vectors.ValidSource(src) {
			return src
		}
	}
}

var tokenRE = regexp.MustCompile(`[a-zA-Z0-9_+.:]+|[ \t\r\n]+|.`)

// tokenPool is what a mutation puts in: every token of the grammar, in the
// forms its lexer tells apart, and characters it has no rule for.
var tokenPool = []string{"(", ")", ":", ";", ",", "[", "]", "{", "}", "+", "-", "*", "/", ".%", "%", "&", "|", "=", "!", "$", "^", "~", "@",
	">", ">=", "<", "<=", "if", "else", "while", "case", "default", "return", "calc", "intarray", "objarray", "def_int", "def_string", "def_obj",
	"switch_int", "switch_obj", "0", "1", "-1", "5", "0x1F", "0b11", "0_50_50_0_0", "0_50_50", "true", "false", "'a'", "null", `"x"`, `"`, "'",
	`\`, "#", "#foo", "//", "/*", "*/", "é", "_", ".", "..", "proc", "label", "int", "string", "obj", "coins", "$x", "%x", "^x", "~x", "@x", "x",
	"<br>", "<", "\t", "?", "`", "calc(1 + 2)", "mes", "()", "(1)", "{}", ";;", "case default :", "return;", "1 2", "- 1", "-", "$"}

// mutateToken changes one token of src: another token in its place, the
// token dropped, written twice, swapped with the next, or a token put in
// before it.
func mutateToken(r *rand.Rand, w *world, src string) string {
	toks := tokenRE.FindAllString(src, -1)
	var at []int // the tokens that are not white space
	for i, t := range toks {
		if strings.TrimSpace(t) != "" {
			at = append(at, i)
		}
	}
	if len(at) == 0 {
		return src
	}
	k := r.IntN(len(at))
	i := at[k]
	other := func() string {
		switch r.IntN(10) {
		case 0, 1, 2:
			return toks[at[r.IntN(len(at))]] // a token of the source itself
		case 3:
			return pick(r, w.types)
		case 4:
			return pick(r, w.commands).name
		}
		return pick(r, tokenPool)
	}
	switch r.IntN(6) {
	case 0, 1:
		toks[i] = other()
	case 2:
		toks[i] = ""
	case 3:
		toks[i] = toks[i] + pick(r, []string{"", " "}) + toks[i]
	case 4:
		if k+1 < len(at) {
			toks[i], toks[at[k+1]] = toks[at[k+1]], toks[i]
		} else {
			toks[i] = ""
		}
	case 5:
		toks[i] = other() + pick(r, []string{"", " "}) + toks[i]
	}
	return strings.Join(toks, "")
}

var charPool = []rune("()[]{}:;,+-*/%.&|=!$^~@<>\"'\\#_ \t\n\r09azAZ?`é😀 \x00")

// mutateChar changes one character of src: another in its place, the
// character dropped, or a character put in.
func mutateChar(r *rand.Rand, src string) string {
	rs := []rune(src)
	if len(rs) == 0 {
		return src
	}
	i := r.IntN(len(rs))
	c := string(pick(r, charPool))
	switch r.IntN(3) {
	case 0:
		return string(rs[:i]) + c + string(rs[i+1:])
	case 1:
		return string(rs[:i]) + string(rs[i+1:])
	}
	return string(rs[:i]) + c + string(rs[i:])
}
