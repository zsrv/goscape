package parser

import (
	"fmt"
	"testing"
)

// malformedCorpus is a script that touches every statement and expression
// production; the tests below damage it in every position.
const malformedCorpus = `[proc,t](int $a, string $s)(int, string)
def_int $x = calc((1 + 2) * $a / 3 % 4 & 5 | 6 - ~p(1));
def_string $str = "a<tostring($x)>b";
def_int $arr(5);
$arr(0) = ^const;
$x, $str = ~q($x), "y";
%var = 0x10;
.%var2 = 0_50_50_1_2;
if (($x = 1 | $x ! 2) & $a <= 3) {
    return(1, "a");
} else if (~p(1) > 2) {
    @jump($x);
} else {
    cmd*(1)(2);
}
while ($x < 10) $x = calc($x + 1);
switch_int ($x) {
    case 1, 2 : return(null, 'c');
    case default : ;
}
{ foo(true); }
return;
`

// parseNoPanic runs ParseScriptFile on src and converts a panic into a
// test failure naming the input.
func parseNoPanic(t *testing.T, src string) (nilResult bool, errs int) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("parser panicked on %q: %v", src, r)
		}
	}()
	p, cl := newTestParserCollecting(t, src)
	sf := p.ParseScriptFile()
	return sf == nil, len(cl.Errors)
}

// TestMalformed_NoPanic pins that a malformed script is a syntax
// diagnostic, never a panic or a hang. The interface-returning dispatchers
// (parseStatement, parseExpression, tryParseAssignableVariable) used to
// hand back a typed-nil pointer from a failed production, which passed
// every `== nil` check and was dereferenced later (the statement loops,
// the if/while bodies and the binary-operator span builders).
func TestMalformed_NoPanic(t *testing.T) {
	for _, src := range []string{
		"[proc,t] { return }",
		"[proc,t] if (1 = 1) return",
		"[proc,t] if (1 = 1) return; else return",
		"[proc,t] while (1 < 2) return",
		"[proc,t] def_int $x = calc(1 + ~);",
		"[proc,t] def_int $x = calc(1 * ~);",
		"[proc,t] def_int $x = calc(1 & (2 + ));",
		"[proc,t] if (~ = 1) { }",
		"[proc,t] if (1 = ~) { }",
		"[proc,t] if (1 = 1 | @) { }",
		"[proc,t] $x = ~;",
		"[proc,t] $x, $ = 1;",
		"[proc,t] switch_int ($x) { case ~ : }",
		"[proc,t] switch_int ($x) { case 1 : return }",
		"[proc,t] foo(~);",
		"[proc,t] def_int $x(~);",
		`[proc,t] "a<~>b";`,
		// These two used to spin forever in a statement loop: the sync
		// stopped on a boundary token the loop did not stop on.
		"[proc,t] }",
		"[proc,t] switch_int ($x) { case 1 : [proc,u] return;",
	} {
		nilResult, errs := parseNoPanic(t, src)
		if !nilResult || errs == 0 {
			t.Errorf("%q: nilResult=%v errs=%d, want a nil file and at least one syntax error", src, nilResult, errs)
		}
	}
}

// TestMalformed_TruncationAndDeletion_NoPanic cuts the corpus at every
// byte and deletes every byte in turn; whatever the damage, the parser
// must return (with or without diagnostics) instead of panicking.
func TestMalformed_TruncationAndDeletion_NoPanic(t *testing.T) {
	if nilResult, errs := parseNoPanic(t, malformedCorpus); nilResult || errs != 0 {
		t.Fatalf("corpus itself does not parse: nilResult=%v errs=%d", nilResult, errs)
	}
	for i := range len(malformedCorpus) {
		t.Run(fmt.Sprintf("truncate_%d", i), func(t *testing.T) {
			parseNoPanic(t, malformedCorpus[:i])
		})
		t.Run(fmt.Sprintf("delete_%d", i), func(t *testing.T) {
			parseNoPanic(t, malformedCorpus[:i]+malformedCorpus[i+1:])
		})
	}
}
