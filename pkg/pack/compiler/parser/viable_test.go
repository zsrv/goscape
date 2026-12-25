package parser

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

func defaultTokens(src string) []lexer.Token {
	lx := lexer.NewLexer(src, "t.rs2")
	var out []lexer.Token
	for {
		t := lx.NextToken()
		if t.Channel == lexer.ChannelDefault {
			out = append(out, t)
		}
		if t.Type == lexer.EOF {
			return out
		}
	}
}

// TestFirstNonViable: the first token the grammar cannot take is where the
// reference reports its first syntax error. Every position is from a RUN of
// the bundled runescript 0.9.7 (tools/compilerdiff; the fixture vectors
// named, and the r-syn- probes).
func TestFirstNonViable(t *testing.T) {
	for _, tt := range []struct {
		src       string
		line, col int // 0, 0: the grammar takes the whole file
	}{
		{"[proc,t]\nmes(\"a\");\n", 0, 0},
		{"[proc,t](int $a, objarray $b)(int, string)\nif ($a < 1 & ($a = 2 | $a ! 3)) { return(calc(1 + (2 * $a)), \"x<tostring($a)>y\"); }\n", 0, 0},
		// ANTLR reads `$a,` as the start of an assignment: the second comma is the error
		{"[proc,t]\n    $p4,, $p4 = 159, 1;\n", 2, 9},
		// … and here it is the `=`, where a variable's name should be
		{"[proc,t]\n    $coord1, $= coord2 db_getfield(1);\n", 2, 15},
		// `switch_npc ()` is the call of a command named switch_npc, and wants its `;`
		{"[proc,t]\nswitch_npc () {\n    case default :\n}\n", 2, 15},
		// a def_ keyword without `$` is an identifier expression
		{"[proc,t]\ndef_dbrow ;$v13 = null;\n", 0, 0},
		// a `*` after a name nothing multiplies: the `*` — unless a
		// parenthesized condition is still being read with both readings
		{"[proc,t]\nif (foo*bar = 1) {\n}\n", 2, 8},
		{"[proc,t]\nif ((foo*bar) = 1) {\n}\n", 2, 10},
		{"[proc,t]\nif ((1 = foo*bar)) {\n}\n", 2, 13},
		{"[proc,t]\nfoo*(1);\n", 2, 4},
		{"[proc,t]\nmes(tostring(null*(1)));\n", 2, 22},
		{"[proc,t]\nfoo*(1)(2);\n", 0, 0},
		// a literal times a literal is a product, star calls elsewhere in the file or not
		{"[proc,t](int $i)\nqueue*(q, 1)(2);\n$i = calc(0x84C7 * 0x3AB6);\nqueue*(q, 1)(2);\n", 0, 0},
		// the end of the file is on the line after its last line end
		{"[proc,t]\n%if3 = 13;@\n\n", 4, 1},
		{"[proc,t]\nnpc_setmode(opnpc3)\n", 3, 1},
	} {
		toks := defaultTokens(tt.src)
		types := make([]lexer.TokenType, len(toks))
		for i, tok := range toks {
			types[i] = tok.Type
		}
		at := firstNonViable(types)
		line, col := 0, 0
		if at >= 0 {
			line, col = toks[at].Source.Line, toks[at].Source.Column
		}
		if line != tt.line || col != tt.col {
			t.Errorf("%q: first token the grammar cannot take at %d:%d, want %d:%d", tt.src, line, col, tt.line, tt.col)
		}
	}
}

// TestFirstNonViable_ReferenceContent: the grammar takes every script file of
// the reference content — the files the reference compiler compiles. Needs
// GOSCAPE_REF244_DIR (the reference `engine` directory).
func TestFirstNonViable_ReferenceContent(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF244_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF244_DIR not set")
	}
	files, tokens := 0, 0
	start := time.Now()
	err := filepath.WalkDir(filepath.Join(ref, "..", "content", "scripts"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".rs2") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		toks := defaultTokens(string(b))
		types := make([]lexer.TokenType, len(toks))
		for i, tok := range toks {
			types[i] = tok.Type
		}
		files++
		tokens += len(types)
		if at := firstNonViable(types); at >= 0 {
			t.Errorf("%s: the grammar stops at %d:%d (%s)", path, toks[at].Source.Line, toks[at].Source.Column, toks[at].Type)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d files, %d tokens, %v", files, tokens, time.Since(start))
}
