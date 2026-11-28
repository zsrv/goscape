package main

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

func vec(verdict string, out ...string) vectors.Vector {
	return vectors.Vector{Label: "t", Src: "[proc,t]\n", Verdict: verdict, Out: out}
}

// classify names what differs first, and nothing where only what is left out
// of the comparison differs: a syntax error's wording, and the syntax errors
// after a file's first.
func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		ref, got vectors.Vector
		want     string // a prefix of the class; "" for no difference
	}{
		{vec("accept", "SCRIPT 0 a"), vec("accept", "SCRIPT 0 a"), ""},
		{vec("accept", "SCRIPT 0 a"), vec("accept", "SCRIPT 0 b"), "CODE"},
		{vec("accept", "1:1: WARNING: Value is discarded.", "SCRIPT 0 a"), vec("accept", "SCRIPT 0 a"), "DIAGNOSTIC"},
		{vec("reject", "2:5: SYNTAX_ERROR: mismatched input"), vec("reject", "2:5: SYNTAX_ERROR: expected X", "3:1: SYNTAX_ERROR: more"), ""},
		{vec("reject", "2:5: SYNTAX_ERROR: mismatched input"), vec("reject", "2:6: SYNTAX_ERROR: expected X"), "POSITION"},
		{vec("reject", "2:5: ERROR: 'a' x"), vec("reject", "2:5: ERROR: 'b' x"), "POSITION"},
		{vec("reject", "2:5: ERROR: one thing"), vec("reject", "2:5: ERROR: another"), "DIAGNOSTIC"},
		{vec("reject", "2:5: ERROR: x"), vec("accept", "SCRIPT 0 a"), "VERDICT"},
		{vec("throw", "a b"), vec("throw", "a c"), "THROW TEXT"},
		{vec("accept", "SCRIPT 0 a"), vec("panic", "runtime error: index out of range"), "GOSCAPE PANIC"},
		{vec("accept", "SCRIPT 0 a"), vec("hang", ""), "GOSCAPE HANG"},
		{vec("crash", "crash: x"), vec("reject", "1:1: ERROR: x"), "REFERENCE CRASH"},
	} {
		if got := classify(tt.ref, tt.got); (tt.want == "") != (got == "") || !strings.HasPrefix(got, tt.want) {
			t.Errorf("classify(%v, %v) = %q, want %q…", tt.ref.Out, tt.got.Out, got, tt.want)
		}
	}
}

// A mutation changes the source, and the same random state makes the same
// change.
func TestMutations_Deterministic(t *testing.T) {
	w := &world{types: []string{"int"}, commands: []command{{name: "mes"}}}
	src := "[proc,t](int $i)\nif ($i = 1) {\n    mes(\"a<tostring($i)>b\");\n}\n"
	changed := 0
	for seed := range uint64(200) {
		a := mutateToken(rand.New(rand.NewPCG(seed, 1)), w, src)
		b := mutateToken(rand.New(rand.NewPCG(seed, 1)), w, src)
		c := mutateChar(rand.New(rand.NewPCG(seed, 2)), src)
		d := mutateChar(rand.New(rand.NewPCG(seed, 2)), src)
		if a != b || c != d {
			t.Fatalf("seed %d: a mutation is not a function of its random state", seed)
		}
		if a != src {
			changed++
		}
	}
	if changed < 150 {
		t.Errorf("only %d of 200 token mutations changed the source", changed)
	}
}

// TestGenerate_Deterministic: a batch is a function of its kind, seed and
// size, and every source of it can be a vector's. Needs the reference (the
// generator draws its names from it).
func TestGenerate_Deterministic(t *testing.T) {
	e, err := newEnv(t.TempDir(), 2, false)
	if err != nil {
		t.Skip(err)
	}
	a, err := e.generate("mix", 5, 300)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.generate("mix", 5, 300)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[byte]int{}
	for i := range a {
		if a[i].Label != b[i].Label || a[i].Src != b[i].Src {
			t.Fatalf("source %d differs between two generations of the same batch", i)
		}
		if !vectors.ValidSource(a[i].Src) {
			t.Errorf("%s cannot be a vector's source", a[i].Label)
		}
		kinds[a[i].Label[0]]++
	}
	if len(kinds) != len(kindLetters) {
		t.Errorf("a mixed batch of 300 has the kinds %v, want all %d", kinds, len(kindLetters))
	}
}
