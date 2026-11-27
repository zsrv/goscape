package script

import (
	"strings"
	"testing"
)

// TestRandomBounds: RANDOM and RANDOMINC clamp their operand at 0 before
// they call JavaRandom.nextInt (NumberOps.ts:32-40 @3c16994c), and nextInt
// refuses a bound above 0x7fffffff. RUN on the pinned util/JavaRandom.ts:
// nextInt(0) is 0, nextInt(1) is 0, nextInt(2147483648) throws RangeError
// "number must be > 0".
func TestRandomBounds(t *testing.T) {
	run := func(op Opcode, operand int) (int, error) {
		s := newTestState(minimalScript(op))
		s.PushInt(operand)
		if err := handlers[op](s); err != nil {
			return 0, err
		}
		return s.PopInt(), nil
	}
	for _, operand := range []int{0, -1, -2147483648} {
		if got, err := run(OpRandom, operand); err != nil || got != 0 {
			t.Errorf("RANDOM(%d) = %d, %v; want 0", operand, got, err)
		}
		if got, err := run(OpRandomInc, operand); err != nil || got != 0 {
			t.Errorf("RANDOMINC(%d) = %d, %v; want 0", operand, got, err)
		}
	}
	for range 200 {
		if got, err := run(OpRandom, 5); err != nil || got < 0 || got > 4 {
			t.Fatalf("RANDOM(5) = %d, %v", got, err)
		}
		if got, err := run(OpRandomInc, 5); err != nil || got < 0 || got > 5 {
			t.Fatalf("RANDOMINC(5) = %d, %v", got, err)
		}
	}
	if _, err := run(OpRandom, 2147483647); err != nil {
		t.Errorf("RANDOM(2147483647): %v; want a number (nextInt(0x7fffffff) is allowed)", err)
	}
	if _, err := run(OpRandomInc, 2147483647); err == nil || !strings.Contains(err.Error(), "number must be > 0") {
		t.Errorf("RANDOMINC(2147483647): err = %v; want the RangeError (bound 2^31)", err)
	}
}
