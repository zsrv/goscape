package runescript

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
)

// TestCompile_Concurrent: Compile may run more than once at a time in one
// process — the server compiles in process, and a test binary wants to run
// its vectors on every core. Setup used to change the options of the shared
// primitive type `long` (and so did every compile after the first, to the
// same values): a data race between two compiles, and between a compile and
// anything reading the type. Run under `-race`.
//
// Eight compiles at once, of sources that take every phase's exit — a
// compile to the end, a syntax error, a type error, a pointer error, a
// thrown literal — each held to what it gives alone.
func TestCompile_Concurrent(t *testing.T) {
	commands := []string{
		"[command,mes](string $text)",
		"[command,p_delay](int $delay)",
		"[command,tostring](int $n)(string)",
	}
	sources := []string{
		"[proc,a](int $x)(int)\ndef_long $bad;\nreturn($x);\n",
		"[proc,a](long $l, int $x)(int)\ndef_int $y = calc($x + 1);\nif ($y > 2) {\n    mes(\"<tostring($y)>\");\n}\nreturn($y);\n",
		"[proc,a]\nmes(\"a\";\n",
		"[proc,a]\ndef_string $s = 5;\n",
		"[proc,a]\ndef_int $i = 99999999999;\n",
		"[label,a](obj $o)\nswitch_obj ($o) {\n    case coins : mes(\"c\");\n    case default : mes(\"d\");\n}\n",
		"[proc,a]\ndef_int $a(5);\n$a(0) = ^myconst;\nmes(^mystr);\n",
		"[softtimer,a]\np_delay(1);\n",
	}
	type result struct {
		diags []string
		err   string
	}
	run := func(src string) result {
		diags, err := compileProbe(t, src, commands, probeSymbols())
		r := result{diags: diags}
		if internal, ok := errors.AsType[*InternalError](err); ok {
			r.err = "throw: " + fmt.Sprint(internal.Value)
		} else if err != nil {
			r.err = err.Error()
		}
		return r
	}
	alone := make([]result, len(sources))
	for i, src := range sources {
		alone[i] = run(src)
	}
	for round := range 4 {
		together := make([]result, len(sources))
		var wg sync.WaitGroup
		for i, src := range sources {
			wg.Go(func() { together[i] = run(src) })
		}
		wg.Wait()
		for i := range sources {
			if !slices.Equal(together[i].diags, alone[i].diags) || together[i].err != alone[i].err {
				t.Errorf("round %d, %q:\n  with others: %q %q\n  alone:       %q %q", round, sources[i],
					together[i].diags, together[i].err, alone[i].diags, alone[i].err)
			}
		}
	}
	// the sources above are not all rejected, nor all accepted
	verdicts := map[bool]int{}
	for _, r := range alone {
		verdicts[r.err == ""]++
	}
	if verdicts[true] == 0 || verdicts[false] == 0 {
		t.Errorf("the sources do not take both ways out: %v", verdicts)
	}
}
